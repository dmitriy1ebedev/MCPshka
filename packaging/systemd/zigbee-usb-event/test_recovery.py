import os
import tempfile
import unittest
from pathlib import Path
import recovery

DEVICE = "/dev/serial/by-id/usb-SONOFF_fixture-if00-port0"
ID = "a" * 64
DEVICE_ID = (188, 0, 1000)
def snapshot(**changes):
    state = dict(Status="exited", Running=False, Restarting=False, Paused=False, Dead=False, ExitCode=1, FinishedAt="2026-12-12T05:14:28.595Z", Error=f'error gathering device information while adding custom device "{DEVICE}": no such file or directory')
    state.update(changes)
    return dict(Id=ID, Name="/zigbee2mqtt", State=state, HostConfig={"RestartPolicy":{"Name":"unless-stopped"},"Devices":[{"PathOnHost":DEVICE,"PathInContainer":"/dev/ttyUSB0","CgroupPermissions":"rwm"}]})

class RecoveryTests(unittest.TestCase):
    def run_case(self, states=None, devices=None, pauses=None, ledger=None, fail=False):
        states=iter(states or [snapshot(),snapshot()])
        devices=iter(devices or [DEVICE_ID,DEVICE_ID,DEVICE_ID])
        pauses=iter(pauses or [False,False])
        calls=[]
        claimed=set() if ledger is None else ledger
        def claim(key):
            if key in claimed:return False
            claimed.add(key)
            return True
        def start(cid):
            calls.append(cid)
            if fail: raise recovery.Unknown()
        result=recovery.recover(DEVICE, lambda:next(devices), lambda:next(states), lambda:next(pauses), claim, start, lambda:None)
        return result,calls

    def test_exact_early_failure_after_same_device_returns(self):
        self.assertEqual(self.run_case(), ("START_SUBMITTED",[ID]))
    def test_healthy_running_left_alone(self):
        self.assertEqual(self.run_case(states=[snapshot(Status="running",Running=True)]),("NO_ACTION",[]))
    def test_ordinary_exit_is_not_a_missing_device_failure(self):
        self.assertEqual(self.run_case(states=[snapshot(Error="")]),("NO_ACTION",[]))
    def test_unknown_exit_is_not_a_missing_device_failure(self):
        self.assertEqual(self.run_case(states=[snapshot(Error="permission denied")]),("NO_ACTION",[]))
    def test_missing_device(self):
        self.assertEqual(self.run_case(devices=[None]),("WAIT_ADAPTER",[]))
    def test_changed_device_generation(self):
        self.assertEqual(self.run_case(devices=[DEVICE_ID,(188,0,1001)]),("WAIT_ADAPTER",[]))
    def test_unplug_just_before_start(self):
        self.assertEqual(self.run_case(devices=[DEVICE_ID,DEVICE_ID,None]),("WAIT_ADAPTER",[]))
    def test_late_manual_pause(self):
        self.assertEqual(self.run_case(pauses=[False,True]),("MAINTENANCE",[]))
    def test_manual_pause(self):
        self.assertEqual(self.run_case(pauses=[True]),("MAINTENANCE",[]))
    def test_replaced_container(self):
        new=snapshot(); new["Id"]="b"*64
        self.assertEqual(self.run_case(states=[snapshot(),new]),("CHANGED",[]))
    def test_mapping_must_match(self):
        wrong=snapshot(); wrong["HostConfig"]["Devices"][0]["PathOnHost"]="/dev/ttyUSB1"
        self.assertEqual(self.run_case(states=[wrong]),("NO_ACTION",[]))
    def test_manual_policy_off(self):
        off=snapshot(); off["HostConfig"]["RestartPolicy"]["Name"]="no"
        self.assertEqual(self.run_case(states=[off]),("NO_ACTION",[]))
    def test_unknown_start_never_replayed(self):
        ledger=set()
        self.assertEqual(self.run_case(ledger=ledger,fail=True),("START_UNKNOWN",[ID]))
        self.assertEqual(self.run_case(ledger=ledger),("ALREADY_CLAIMED",[]))
    def test_nonstarted_observation_gap_is_not_replayed(self):
        self.assertEqual(self.run_case(states=[snapshot(),None]),("CHANGED",[]))

class LedgerTests(unittest.TestCase):
    def test_persistent_episode_and_cooldown(self):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            first, second = "a"*64, "b"*64
            self.assertTrue(recovery.claim_episode(first, root))
            self.assertFalse(recovery.claim_episode(second, root))
            os.utime(root / ("attempt-" + first), (1, 1))
            self.assertFalse(recovery.claim_episode(first, root))
            self.assertTrue(recovery.claim_episode(second, root))

    def test_dangling_maintenance_marker_still_pauses(self):
        with tempfile.TemporaryDirectory() as d:
            hold=Path(d)/"maintenance"
            self.assertFalse(recovery.marker_present(hold))
            hold.symlink_to("missing")
            self.assertTrue(recovery.marker_present(hold))

class WiringTests(unittest.TestCase):
    def test_hotplug_before_docker_has_a_boot_fallback(self):
        import configparser
        unit = configparser.ConfigParser(strict=False)
        unit.read(Path(__file__).with_name("mcpshka-zigbee-usb-event-recover.service"))
        self.assertEqual(unit.get("Install", "WantedBy", fallback=""), "docker.service")
        self.assertEqual(unit.get("Unit", "After"), "docker.service")
        self.assertEqual(unit.get("Unit", "Requisite"), "docker.service")
        self.assertFalse(unit.has_option("Unit", "Wants"))
        self.assertEqual(unit.get("Service", "Type"), "oneshot")
        self.assertFalse(unit.has_option("Service", "Restart"))

    def test_udev_remains_only_an_exact_device_trigger(self):
        rule = Path(__file__).with_name("99-mcpshka-zigbee-usb-event.rules.in").read_text()
        self.assertIn('ACTION=="add"', rule)
        self.assertIn('ENV{ID_SERIAL_SHORT}=="@SONOFF_SERIAL@"', rule)
        self.assertIn('ENV{SYSTEMD_WANTS}+="mcpshka-zigbee-usb-event-recover.service"', rule)
        self.assertNotIn("RUN+=", rule)

if __name__=="__main__": unittest.main()
