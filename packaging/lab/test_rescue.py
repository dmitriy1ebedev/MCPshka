"""Three isolated process-death cases, no production unit/network mutations."""
import contextlib,importlib.util,multiprocessing,pathlib,tempfile,types,unittest,time
SOURCE=pathlib.Path(__file__).parents[1]/'native/rescue.py'
class RescueTests(unittest.TestCase):
 def module(self):
  source=SOURCE.read_text().replace('/usr/local/libexec/mcpshka-state-store.py',str(SOURCE.with_name('state-store.py').resolve()))
  m=types.ModuleType('rescue');exec(compile(source,str(SOURCE),'exec'),m.__dict__)
  @contextlib.contextmanager
  def lock(path):yield
  m.lock=lock;m.active_jobs=lambda:0;m.main_start_safe=lambda:None
  return m
 def test_three_process_deaths_recover_without_other_units(self):
  for component in ('tunnel','main','tunnel'):
   with self.subTest(component=component):
    m=self.module();processes={};calls=[]
    def spawn(key):
     p=multiprocessing.Process(target=time.sleep,args=(20,));p.start();processes[key]=p
    spawn('main');spawn('tunnel')
    def snapshot():
     live={key:p.is_alive() for key,p in processes.items()}
     return {'main':'active' if live['main'] else 'failed','tunnel':'active' if live['tunnel'] else 'failed','health':live['main'],'ready':live['tunnel'],'verified_independent_oob':0}
    def run(args,timeout=8):
     calls.append(args);self.assertEqual(args[0],'/usr/bin/systemctl');self.assertIn(args[-1],(m.MAIN,m.TUNNEL))
     key='main' if args[-1]==m.MAIN else 'tunnel'
     if args[1]=='restart' and processes[key].is_alive():processes[key].terminate();processes[key].join(2)
     if not processes[key].is_alive():spawn(key)
     return 0,b''
    m.snapshot=snapshot;m.run=run
    try:
     processes[component].terminate();processes[component].join(2)
     result=m.recover('restart' if component=='main' else 'reconnect')
     self.assertEqual(result['state'],'verified');self.assertTrue(result['after']['ready'])
     self.assertEqual(result['after']['verified_independent_oob'],0)
    finally:
     for p in processes.values():p.terminate();p.join(2)
 def test_active_job_prevents_restart(self):
  m=self.module();m.snapshot=lambda:{'health':True,'ready':True,'tunnel':'active'};m.active_jobs=lambda:1
  m.run=lambda *args: self.fail('restart reached systemd with active jobs')
  with self.assertRaises(ValueError):m.recover('restart')
 def test_unknown_modes_do_not_execute(self):
  m=self.module();m.run=lambda *args:self.fail('unknown mode executed')
  for mode in ('restart; rm -rf /','service-other','worker'):
   with self.assertRaises(ValueError):m.recover(mode)
 def test_deployment_lock_prevents_reconnect(self):
  m=self.module();m.snapshot=lambda:{'health':True,'ready':False,'tunnel':'failed'}
  @contextlib.contextmanager
  def lock(path):raise BlockingIOError();yield
  m.lock=lock;m.run=lambda *args:self.fail('interfered with guarded deploy')
  self.assertEqual(m.watch()['state'],'guarded_operation_in_progress')
 def test_packaged_sandbox_keeps_empty_capabilities_and_netlink_reads(self):
  folder=SOURCE.parents[1]/'systemd'
  for name in ('mcpshka.service','mcpshka-broker.service'):
   text=(folder/name).read_text()
   self.assertIn('AF_NETLINK',text);self.assertIn('CapabilityBoundingSet=\n',text)
   self.assertIn('AmbientCapabilities=\n',text);self.assertIn('NoNewPrivileges=true',text)
   self.assertNotIn('CAP_NET_ADMIN',text);self.assertNotIn('CAP_NET_RAW',text)
if __name__=='__main__':unittest.main()
