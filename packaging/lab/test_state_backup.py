"""Crypto round trip with mocked Drive; does not contact network/start workers."""
import hashlib,pathlib,tempfile,types,unittest,json
SOURCE=pathlib.Path(__file__).parents[1]/'native/state-backup.py'
class BackupTests(unittest.TestCase):
 def test_encrypted_snapshot_download_and_restore(self):
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  module=types.ModuleType('backup');exec(compile(source,str(SOURCE),'exec'),module.__dict__)
  with tempfile.TemporaryDirectory() as td:
   module.ROOT=pathlib.Path(td);state=module.state
   state.atomic(module.ROOT/'jobs/a/metadata.json',b'{"id":"a","state":"done"}')
   state.atomic(module.ROOT/'jobs/a/stdout.log',b'private fixture\n');state.activate(module.ROOT)
   identifier='a'*32;module.save(identifier,{'id':identifier,'state':'queued'})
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
   result=module.worker(identifier,True);self.assertEqual(result['restored_records'],2)
   self.assertEqual(list((module.ROOT/'backup-work').iterdir()),[])
if __name__=='__main__':unittest.main()
