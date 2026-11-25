#!/usr/bin/env python3
"""Pinned root helper. Broker can only start/probe/verify an opaque backup ID."""
import calendar, configparser, hashlib, importlib.util, json, os, pathlib, re, shutil, sqlite3, subprocess, sys, tarfile, tempfile, time, urllib.request, urllib.error
sys.dont_write_bytecode=True
ROOT=pathlib.Path('/var/lib/mcpshka')
PROFILE=pathlib.Path('/etc/mcpshka/state-backup.json')
SELF='/usr/local/libexec/mcpshka-state-backup.py'
spec=importlib.util.spec_from_file_location('state','/usr/local/libexec/mcpshka-state-store.py');state=importlib.util.module_from_spec(spec);spec.loader.exec_module(state)
LIMIT=96*1024*1024
# Job logs are bounded artifacts, not authority: newest first up to this
# budget, the rest is counted as skipped instead of failing the backup.
LOG_BUDGET=32*1024*1024

def require_active():
 marker=state.safe_path(ROOT/'state.mode')
 if not marker.is_file() or marker.read_bytes().strip()!=b'sqlite-v1':raise ValueError('active SQLite authority required')

def get(identifier):
 require_active()
 with state.connect(ROOT/'state.db') as db:
  row=db.execute('SELECT payload,sha256 FROM records WHERE path=?',('backups/'+identifier+'.json',)).fetchone()
 if not row:raise FileNotFoundError('backup not found')
 if hashlib.sha256(row[0]).hexdigest()!=row[1]:raise ValueError('backup checksum mismatch')
 return json.loads(row[0])

def save(identifier,data):
 require_active();state.write(ROOT,'backups/'+identifier+'.json',(json.dumps(data,sort_keys=True)+'\n').encode())

def retryable(error):
 # Google Drive answers quota pressure with 403 rateLimitExceeded/userRateLimitExceeded,
 # 429 or 5xx and asks for exponential backoff (first daily backup 26.10 failed on it).
 if error.code==429 or error.code>=500:return True
 if error.code!=403:return False
 try:body=error.read(4096).decode('utf-8','replace')
 except Exception:return False
 return 'ateLimitExceeded' in body

def api(url,token,data=None,content_type=None,attempts=5,sleep=time.sleep):
 headers={'Authorization':'Bearer '+token}
 if content_type:headers['Content-Type']=content_type
 for attempt in range(attempts):
  request=urllib.request.Request(url,data=data,headers=headers)
  try:
   with urllib.request.urlopen(request,timeout=30) as response:
    raw=response.read(LIMIT+1)
    if len(raw)>LIMIT:raise ValueError('network budget exceeded')
    return raw
  except urllib.error.HTTPError as error:
   if attempt==attempts-1 or not retryable(error):raise
   sleep(2**(attempt+1))

def profile():
 p=state.safe_path(PROFILE)
 if p.stat().st_uid!=0 or p.stat().st_mode&0o077:raise ValueError('private root profile required')
 cfg=json.loads(p.read_text())
 if cfg['folder_id']!='1dmGZnMvzAWIfOmBeYmOHq6-CmWb67wUg':raise ValueError('unapproved destination')
 return cfg

def token(cfg):
 # rclone performs refresh with its existing client; no OAuth secret is logged.
 subprocess.run(['/usr/bin/rclone','about','gdrive:','--config',cfg['rclone_config'],'--contimeout','3s','--timeout','5s','--retries','1','--low-level-retries','1'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=10)
 parser=configparser.ConfigParser(interpolation=None);parser.read(cfg['rclone_config'])
 return json.loads(parser['gdrive']['token'])['access_token']

def snapshot(destination):
 with state.connect(ROOT/'state.db') as db:
  target=sqlite3.connect(destination/'state.db')
  try:db.backup(target,pages=128,sleep=0.01)
  finally:target.close()
 os.chmod(destination/'state.db',0o600)
 state.atomic(destination/'state.mode',b'sqlite-v1\n')
 # Output files are bounded artifacts, not a second record authority. Completed
 # outputs are immutable; active outputs are copied only up to observed bytes.
 with state.connect(destination/'state.db') as db:data=state.records(db)
 logs=[]
 for key,payload,_ in data:
  if not key.startswith('jobs/') or not key.endswith('/metadata.json'):continue
  folder=pathlib.PurePosixPath(key).parent
  for name in ('stdout.log','stderr.log'):
   source=state.safe_path(ROOT/folder/name)
   if source.exists():logs.append((source.stat().st_mtime,folder,name,source))
 total=skipped=0
 for _,folder,name,source in sorted(logs,key=lambda x:x[0],reverse=True):
   size=source.stat().st_size
   if total+size>LOG_BUDGET:skipped+=1;continue
   total+=size
   target=destination/folder/name;target.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
   fd=os.open(source,os.O_RDONLY|os.O_NOFOLLOW)
   try:
    with os.fdopen(fd,'rb') as stream,open(target,'wb') as out:
     remaining=size
     while remaining:
      chunk=stream.read(min(remaining,1024*1024))
      if not chunk:raise ValueError('artifact changed')
      out.write(chunk);remaining-=len(chunk)
   except Exception:raise ValueError('artifact snapshot failed')
 # Audit is evidence; record its bounded current prefix without raw output.
 source=ROOT/'audit.jsonl'
 if source.exists():
  size=source.stat().st_size
  if size>LIMIT:raise ValueError('audit budget exceeded')
  with open(source,'rb') as f:state.atomic(destination/'audit.jsonl',f.read(size))
 out=state.status(destination);out['logs_skipped']=skipped
 return out

def unpack(archive,target):
 target.mkdir(mode=0o700);total=0
 with tarfile.open(archive,'r:gz') as tar:
  for index,member in enumerate(tar):
   name=member.name;path=pathlib.PurePosixPath(name)
   if index>=20000 or path.is_absolute() or '..' in path.parts or str(path)!=name or not member.isfile():raise ValueError('unsafe archive member')
   total+=member.size
   if total>LIMIT:raise ValueError('restore budget exceeded')
   source=tar.extractfile(member)
   state.atomic(target/path,source.read(member.size+1))
 with state.connect(target/'state.db') as db:state.records(db)
 return state.status(target)

def verify(identifier,cfg,receipt,temp):
 ciphertext=temp/'download.age'
 access=token(cfg)
 raw=api('https://www.googleapis.com/drive/v3/files/'+receipt['file_id']+'?alt=media',access)
 if hashlib.sha256(raw).hexdigest()!=receipt['ciphertext_sha256']:raise ValueError('off-node ciphertext mismatch')
 state.atomic(ciphertext,raw)
 archive=temp/'restore.tar.gz'
 subprocess.run(['/usr/local/libexec/mcpshka-age','-d','-i',cfg['identity_ref'],'-o',str(archive),str(ciphertext)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,check=True,timeout=15)
 if hashlib.sha256(archive.read_bytes()).hexdigest()!=receipt['archive_sha256']:raise ValueError('decrypted archive mismatch')
 restored=unpack(archive,temp/'restored')
 with sqlite3.connect('file:'+str(temp/'restored'/'state.db')+'?mode=ro',uri=True) as db:restored['schema_version']=db.execute('PRAGMA user_version').fetchone()[0]
 return restored

def measured(receipt,started,result):
 # MCP-071: RPO = age of the restorable data when verified (what a restore
 # now would lose); RTO = measured download+decrypt+restore-verify time.
 now=time.time();receipt.update(rto_seconds=round(time.monotonic()-started,3),schema_version=result.get('schema_version'))
 try:receipt['rpo_seconds']=max(0,int(now-calendar.timegm(time.strptime(receipt['created_at'],'%Y-%m-%dT%H:%M:%SZ'))))
 except (KeyError,ValueError):receipt['rpo_seconds']=None

def worker(identifier,restore=False):
 receipt=get(identifier);cfg=profile();
 if restore:receipt.update(restore_state='running')
 else:receipt.update(state='running')
 save(identifier,receipt)
 scratch=ROOT/'backup-work';scratch.mkdir(mode=0o700,exist_ok=True)
 with tempfile.TemporaryDirectory(prefix=identifier+'-',dir=scratch) as td:
  temp=pathlib.Path(td)
  if restore:
   started=time.monotonic();result=verify(identifier,cfg,receipt,temp);measured(receipt,started,result)
   # No overwrite/activation: restore verifies a fresh isolated destination.
   receipt.update(restore_state='verified',restore_verified_at=time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),restored_records=result['records'])
   for field in ('restore_error','error_class','http_status','error_reason'):receipt.pop(field,None)
  else:
   source=temp/'snapshot';source.mkdir(mode=0o700);summary=snapshot(source)
   archive=temp/'backup.tar.gz'
   with tarfile.open(archive,'w:gz') as tar:
    for p in sorted(source.rglob('*')):
     if p.is_file() and not p.name.endswith(('-wal','-shm')):tar.add(p,arcname=p.relative_to(source).as_posix(),recursive=False)
   encrypted=temp/'backup.age';args=['/usr/local/libexec/mcpshka-age','-o',str(encrypted)]
   for recipient in cfg['recipients']:args+=['-r',recipient]
   args.append(str(archive));subprocess.run(args,check=True,timeout=15,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
   raw=encrypted.read_bytes()
   if len(raw)>LIMIT:raise ValueError('encrypted backup budget exceeded')
   receipt.update(ciphertext_sha256=hashlib.sha256(raw).hexdigest(),archive_sha256=hashlib.sha256(archive.read_bytes()).hexdigest(),size_bytes=len(raw),records=summary['records'],state='upload_pending')
   save(identifier,receipt)
   boundary='mcpshka-'+identifier
   metadata=json.dumps({'name':'mcpshka-'+identifier+'.tar.gz.age','parents':[cfg['folder_id']]},separators=(',',':')).encode()
   body=b'--'+boundary.encode()+b'\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n'+metadata+b'\r\n--'+boundary.encode()+b'\r\nContent-Type: application/octet-stream\r\n\r\n'+raw+b'\r\n--'+boundary.encode()+b'--\r\n'
   # Exactly one upload attempt. Lost response is UNKNOWN, never retried.
   response=json.loads(api('https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id',token(cfg),body,'multipart/related; boundary='+boundary))
   file_id=response['id']
   if not re.fullmatch(r'[A-Za-z0-9_-]{10,128}',file_id):raise ValueError('invalid file id')
   receipt.update(file_id=file_id,state='uploaded');save(identifier,receipt)
   started=time.monotonic();result=verify(identifier,cfg,receipt,temp);measured(receipt,started,result)
   receipt.update(state='verified',restore_verified_at=time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),restored_records=result['records'])
  save(identifier,receipt)
 return receipt

def start(identifier,restore=False):
 try:receipt=get(identifier)
 except FileNotFoundError:
  if restore:raise
  receipt={'id':identifier,'state':'queued','created_at':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime())};save(identifier,receipt)
 else:
  if not restore:return receipt
  if receipt.get('state')!='verified':raise ValueError('verified backup required')
 action='restore-worker' if restore else 'worker'
 cmd=['/usr/bin/systemd-run','--unit=mcpshka-state-'+action+'-'+identifier,'--collect','--no-block','--property=Type=oneshot','--property=TimeoutStartSec=180s','--property=MemoryMax=512M','--property=CPUQuota=50%','--property=TasksMax=32','--property=UMask=0077','--property=NoNewPrivileges=yes','/usr/bin/python3',SELF,action,identifier]
 subprocess.run(cmd,check=True,timeout=5,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 return {'id':identifier,'state':'accepted','action':action}

def main():
 os.umask(0o077)
 if len(sys.argv)!=3 or sys.argv[1] not in ('start','probe','restore','worker','restore-worker') or not re.fullmatch('[0-9a-f]{32}',sys.argv[2]):raise ValueError('invalid operation')
 action,identifier=sys.argv[1:]
 if action=='start':out=start(identifier)
 elif action=='restore':out=start(identifier,True)
 elif action=='probe':out=get(identifier)
 else:
  try:out=worker(identifier,action=='restore-worker')
  except Exception as error:
   receipt=get(identifier)
   receipt["error_class"]=type(error).__name__
   if isinstance(error,urllib.error.HTTPError):
    receipt["http_status"]=error.code
    try:
     reason=json.loads(error.read(8192)).get("error",{}).get("errors",[{}])[0].get("reason","")
     if re.fullmatch("[A-Za-z0-9_]{1,64}",reason):receipt["error_reason"]=reason
    except Exception:pass
   if action=='restore-worker':receipt.update(restore_state='failed',restore_error='restore verification failed')
   else:receipt.update(state='unknown' if receipt.get('state')=='upload_pending' else 'failed',error='backup failed; probe before retry')
   save(identifier,receipt);raise
 print(json.dumps(out))
if __name__=='__main__':
 try:main()
 except Exception:print(json.dumps({'error':'bounded backup operation failed'}));sys.exit(1)
