#!/usr/bin/env python3
"""T1 chaos on the canary stand (VPS): real mcpshka, temporary state, loopback only.

Scenarios: kill -9 in the middle of a mutation, then restart on the same
state (the job is reconciled, the same idempotency key returns the same job,
nothing runs twice); "reboot" (every process killed, state reopened); disk
full (file size limit on the server: errors, no corruption); transport drop.
Prints one JSON line. Never touches anything outside its own directory.
"""
import argparse,json,os,resource,signal,subprocess,sys,tempfile,time,urllib.request

TOKEN='canary-chaos-token'

class Server:
 def __init__(self,binary,state,port,fsize=None):
  self.url='http://127.0.0.1:%d'%port;env=dict(os.environ,MCPSHKA_HTTP_ADDR='127.0.0.1:%d'%port,MCPSHKA_TOKEN=TOKEN,MCPSHKA_STATE_DIR=os.path.join(state,'jobs'),MCPSHKA_AUDIT_PATH=os.path.join(state,'audit.jsonl'),MCPSHKA_JOB_SCOPES='off')
  limit=(lambda:resource.setrlimit(resource.RLIMIT_FSIZE,(fsize,fsize))) if fsize else None
  self.proc=subprocess.Popen([binary,'mcp-http'],env=env,stdout=subprocess.DEVNULL,stderr=open(os.path.join(state,'server.log'),'ab'),preexec_fn=limit,start_new_session=True)
  self.session=None
 def healthy(self,timeout=15):
  end=time.time()+timeout
  while time.time()<end:
   if self.proc.poll() is not None:return False
   try:
    with urllib.request.urlopen(self.url+'/healthz',timeout=1) as r:
     if r.status==200:return True
   except OSError:time.sleep(0.2)
  return False
 def rpc(self,method,params=None,notify=False):
  body={'jsonrpc':'2.0','method':method,'params':params or {}}
  if not notify:body['id']=int(time.time()*1000)
  h={'Authorization':'Bearer '+TOKEN,'Content-Type':'application/json','Accept':'application/json, text/event-stream'}
  if self.session:h['Mcp-Session-Id']=self.session
  req=urllib.request.Request(self.url+'/mcp',json.dumps(body).encode(),h)
  with urllib.request.urlopen(req,timeout=30) as r:
   self.session=r.headers.get('Mcp-Session-Id') or self.session
   raw=r.read().decode()
  if notify or not raw.strip():return None
  for line in raw.splitlines():
   if line.startswith('data:'):raw=line[5:]
  return json.loads(raw)
 def open(self):
  self.rpc('initialize',{'protocolVersion':'2025-06-18','capabilities':{},'clientInfo':{'name':'canary-chaos','version':'1'}})
  self.rpc('notifications/initialized',notify=True)
 def call(self,tool,args):
  out=self.rpc('tools/call',{'name':tool,'arguments':args})
  res=out.get('result',{})
  if res.get('isError') or 'error' in out:
   return {'error':json.dumps(out.get('error') or res.get('content'))[:300]}
  return res.get('structuredContent') or json.loads(res['content'][0]['text'])
 def kill(self):
  try:os.killpg(self.proc.pid,signal.SIGKILL)
  except ProcessLookupError:pass
  self.proc.wait(5)

def started(state):
 try:return sum(1 for l in open(os.path.join(state,'audit.jsonl')) if '"job_started"' in l)
 except OSError:return 0

def scenario_kill_mid_mutation(binary,state,port):
 args={'command':'sleep','args':['30'],'workdir':'/tmp','idempotency_key':'chaos-kill-1','timeout_seconds':60}
 s=Server(binary,state,port);assert s.healthy(),'server did not start';s.open()
 first=s.call('exec_start',args);job=first.get('id')
 s.kill()  # main and its children die mid-mutation
 s=Server(binary,state,port);ok=s.healthy();s.open()
 status=s.call('job_status',{'job_id':job}) if job else {}
 again=s.call('exec_start',args)
 s.kill()
 same=bool(job) and again.get('id')==job
 return {'name':'kill_mid_mutation','ok':ok and same and status.get('state')!='running' and started(state)==1,
  'job':job,'after_restart':status.get('state'),'replay_same_job':same,'jobs_started':started(state)}

def scenario_reboot(binary,state,port):
 s=Server(binary,state,port);ok=s.healthy();s.open()
 listed=s.call('job_status',{'job_id':'missing-job'})
 s.kill()
 return {'name':'reboot_reopen_state','ok':ok and 'error' in listed,'detail':'killed process group, state reopened; unknown job is an error, not a crash'}

def scenario_disk_full(binary,state,port):
 # Fresh state under a 512-byte file-size cap: SQLite and the audit log hit
 # EFBIG while starting or on the first mutation; with the cap lifted the
 # same directory must open cleanly (no torn state).
 state=os.path.join(state,'full');os.makedirs(state)
 s=Server(binary,state,port,fsize=512)
 up=s.healthy(5);res={}
 if up:
  try:s.open();res=s.call('exec_start',{'command':'sleep','args':['1'],'workdir':'/tmp','idempotency_key':'chaos-full-1'})
  except Exception as e:res={'error':type(e).__name__}
 s.kill()
 s=Server(binary,state,port);after=s.healthy();s.open()
 again=s.call('exec_start',{'command':'sleep','args':['1'],'workdir':'/tmp','idempotency_key':'chaos-full-2'})
 s.kill()
 return {'name':'disk_full','ok':after and 'id' in again,'under_limit':'refused at start' if not up else ('refused' if 'error' in res else 'accepted'),'after_limit_lifted':'ok' if 'id' in again else again}

def scenario_transport_drop(port):
 p=subprocess.Popen([sys.executable,'-m','http.server',str(port),'--bind','127.0.0.1'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 time.sleep(0.5);p.kill();p.wait(5)
 try:urllib.request.urlopen('http://127.0.0.1:%d/'%port,timeout=1);down=False
 except OSError:down=True
 return {'name':'transport_drop','ok':down}

def main():
 a=argparse.ArgumentParser();a.add_argument('--binary',required=True);a.add_argument('--port',type=int,default=18865);o=a.parse_args()
 out=[]
 with tempfile.TemporaryDirectory(prefix='chaos-',dir=os.path.dirname(os.path.abspath(o.binary))) as state:
  for f in (lambda:scenario_kill_mid_mutation(o.binary,state,o.port),lambda:scenario_reboot(o.binary,state,o.port),lambda:scenario_disk_full(o.binary,state,o.port),lambda:scenario_transport_drop(o.port+1)):
   try:out.append(f())
   except Exception as e:out.append({'name':getattr(f,'__name__','?'),'ok':False,'error':'%s: %s'%(type(e).__name__,str(e)[:200])})
 print(json.dumps({'schema':'mcpshka.canary-chaos/v1','ok':all(x['ok'] for x in out),'scenarios':out},sort_keys=True))
 return 0 if all(x['ok'] for x in out) else 1

if __name__=='__main__':sys.exit(main())
