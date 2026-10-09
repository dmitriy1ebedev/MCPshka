"""New runtime namespaces survive validation, export and failed downgrade."""
import importlib.util
import pathlib
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("store", pathlib.Path(__file__).with_name("state-store.py"))
store = importlib.util.module_from_spec(spec)
spec.loader.exec_module(store)


class NamespaceTest(unittest.TestCase):
    def test_pipeline_records_survive_activation_and_export(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp) / "state"
            root.mkdir(mode=0o700)
            store.activate(root)
            key = "pipelines/v1/maintenance_cursor"
            store.write(root, key, b"canary")
            self.assertEqual(store.activate(root)["records"], 1)
            self.assertEqual(store.status(root)["records"], 1)
            destination = pathlib.Path(tmp) / "export"
            store.export(root, destination)
            self.assertEqual((destination / key).read_bytes(), b"canary")
            with self.assertRaises(ValueError):
                store.deactivate(root)
            self.assertTrue((root / "state.mode").exists())
            self.assertEqual(store.status(root)["records"], 1)

    def test_unsafe_keys_fail(self):
        for key in ("", ".", "../x", "/x", "x/../y", "x//y", "x\x00y"):
            self.assertFalse(store.key_ok(key), key)


if __name__ == "__main__":
    unittest.main()
