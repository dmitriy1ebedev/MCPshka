"""Host-only regression for the proposed init/reap fix; no Docker mutations."""
import subprocess
import sys
import unittest


class ReapingTest(unittest.TestCase):
    @unittest.skipUnless(sys.platform == "linux", "Linux subreaper semantics")
    def test_orphan_is_adopted_and_waited_by_init(self):
        # Isolate subreaper status and waitpid from the caller's other children.
        program = r'''
import ctypes, os
libc = ctypes.CDLL(None, use_errno=True)
assert libc.prctl(36, 1, 0, 0, 0) == 0, ctypes.get_errno()
read_fd, write_fd = os.pipe()
child = os.fork()
if child == 0:
    os.close(read_fd)
    grandchild = os.fork()
    if grandchild == 0:
        os.close(write_fd)
        os._exit(0)
    os.write(write_fd, str(grandchild).encode())
    os._exit(0)
os.close(write_fd)
grandchild = int(os.read(read_fd, 64))
os.close(read_fd)
pid, status = os.waitpid(child, 0)
assert pid == child and os.WIFEXITED(status) and os.WEXITSTATUS(status) == 0
pid, status = os.waitpid(grandchild, 0)
assert pid == grandchild and os.WIFEXITED(status) and os.WEXITSTATUS(status) == 0
try:
    os.waitpid(-1, os.WNOHANG)
except ChildProcessError:
    pass
else:
    raise AssertionError("unexpected unreaped child")
'''
        result = subprocess.run([sys.executable, "-c", program],
                                capture_output=True, text=True, timeout=5)
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
