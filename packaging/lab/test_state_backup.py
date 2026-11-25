"""Crypto round trip with mocked Drive; does not contact network/start workers."""
import hashlib,pathlib,tempfile,types,unittest,json,io,sys,urllib.error
SOURCE=pathlib.Path(__file__).parents[1]/'native/state-backup.py'
class BackupTests(unittest.TestCase):
 def test_drive_rate_limit_is_retried_with_backoff(self):
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  m=types.ModuleType('backup');exec(compile(source,str(SOURCE),'exec'),m.__dict__)
  calls=[];sleeps=[]
  class Resp(io.BytesIO):
   def __enter__(self):return self
   def __exit__(self,*a):pass
  def urlopen(req,timeout):
   calls.append(1)
   if len(calls)<3:raise urllib.error.HTTPError(req.full_url,403,'Forbidden',{},io.BytesIO(b'{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}'))
   return Resp(b'{"id":"x"}')
  m.urllib.request.urlopen=urlopen
  self.assertEqual(m.api('https://example.invalid','t',sleep=sleeps.append),b'{"id":"x"}')
  self.assertEqual(sleeps,[2,4])
  def denied(req,timeout):raise urllib.error.HTTPError(req.full_url,403,'Forbidden',{},io.BytesIO(b'{"error":"insufficientPermissions"}'))
  m.urllib.request.urlopen=denied;sleeps.clear()
  with self.assertRaises(urllib.error.HTTPError):m.api('https://example.invalid','t',sleep=sleeps.append)
  self.assertEqual(sleeps,[])
 def test_encrypted_snapshot_download_and_restore(self):
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  module=types.ModuleType('backup');exec(compile(source,str(SOURCE),'exec'),module.__dict__)
  with tempfile.TemporaryDirectory() as td:
   module.ROOT=pathlib.Path(td);state=module.state
   state.atomic(module.ROOT/'jobs/a/metadata.json',b'{"id":"a","state":"done"}')
   state.atomic(module.ROOT/'jobs/a/stdout.log',b'private fixture\n');state.activate(module.ROOT)
   identifier='a'*32;module.save(identifier,{'id':identifier,'state':'queued','created_at':'2026-11-02T10:00:00Z'})
   module.token=lambda cfg:'mock';uploaded=[]
   def api(url,token,data=None,content_type=None):
    if data is not None:
     start=data.index(b'Content-Type: application/octet-stream\r\n\r\n')+len(b'Content-Type: application/octet-stream\r\n\r\n')
     raw=data[start:data.rfind(b'\r\n--mcpshka-')];uploaded.append(raw)
     self.assertNotIn(b'private fixture',raw);return b'{"id":"fixture_id_12345"}'
    return uploaded[0]
   module.api=api
   result=module.worker(identifier)
   self.assertEqual(result['state'],'verified');self.assertEqual(len(uploaded),1)
   self.assertEqual(result['ciphertext_sha256'],hashlib.sha256(uploaded[0]).hexdigest())
   self.assertGreater(result['rpo_seconds'],0)
   result=module.worker(identifier,True);self.assertEqual(result['restored_records'],2)
   # MCP-071: measured RTO, RPO from created_at and the restored schema version.
   self.assertIsInstance(result['rto_seconds'],float);self.assertGreaterEqual(result['rto_seconds'],0)
   self.assertIn('schema_version',result);self.assertIsInstance(result['schema_version'],int)
   self.assertIn('rpo_seconds',result)
   self.assertEqual(list((module.ROOT/'backup-work').iterdir()),[])
 def test_job_logs_over_budget_are_skipped_not_fatal(self):
  # 25.11: 1.9 GB of job logs must not fail the backup; newest kept first.
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  module=types.ModuleType('backup');exec(compile(source,str(SOURCE),'exec'),module.__dict__)
  with tempfile.TemporaryDirectory() as td,tempfile.TemporaryDirectory() as out:
   import os
   module.ROOT=pathlib.Path(td);state=module.state;module.LOG_BUDGET=10
   for i,name in enumerate(('old','new')):
    state.atomic(module.ROOT/('jobs/'+name+'/metadata.json'),b'{"state":"done"}')
    state.atomic(module.ROOT/('jobs/'+name+'/stdout.log'),b'12345678')
    os.utime(module.ROOT/('jobs/'+name+'/stdout.log'),(1000+i,1000+i))
   state.activate(module.ROOT)
   summary=module.snapshot(pathlib.Path(out))
   self.assertEqual(summary['logs_skipped'],1)
   self.assertTrue((pathlib.Path(out)/'jobs/new/stdout.log').exists())
   self.assertFalse((pathlib.Path(out)/'jobs/old/stdout.log').exists())
 def test_restore_failure_reports_safe_status_without_credentials(self):
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  module=types.ModuleType('backup');exec(compile(source,str(SOURCE),'exec'),module.__dict__)
  with tempfile.TemporaryDirectory() as td:
   module.ROOT=pathlib.Path(td);state=module.state
   state.atomic(module.ROOT/'jobs/a/metadata.json',b'{"id":"a","state":"done"}');state.activate(module.ROOT)
   identifier='b'*32;module.save(identifier,{'id':identifier,'state':'verified'})
   def fail(identifier,restore=False):
    raise urllib.error.HTTPError('https://example.invalid/?token=private-secret',403,'private-secret',{},io.BytesIO(b'{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}'))
   module.worker=fail
   old=sys.argv;sys.argv=['helper','restore-worker',identifier]
   try:
    with self.assertRaises(urllib.error.HTTPError):module.main()
   finally:sys.argv=old
   receipt=module.get(identifier)
   self.assertEqual(receipt['state'],'verified');self.assertEqual(receipt['restore_state'],'failed')
   self.assertEqual(receipt['http_status'],403);self.assertEqual(receipt['error_reason'],'rateLimitExceeded')
   self.assertNotIn('private-secret',json.dumps(receipt))
if __name__=='__main__':unittest.main()
