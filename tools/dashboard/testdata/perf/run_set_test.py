from pathlib import Path
import subprocess
import tempfile
import unittest


class RunSetTest(unittest.TestCase):
    def test_unknown_load_names_allowed_modes_before_creating_output(self):
        script = Path(__file__).with_name("run_set.sh")
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "groups"
            result = subprocess.run(["sh", str(script), "invalid", str(output)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2)
            self.assertIn("idle, writer, slow", result.stderr)
            self.assertFalse(output.exists())


if __name__ == "__main__":
    unittest.main()
