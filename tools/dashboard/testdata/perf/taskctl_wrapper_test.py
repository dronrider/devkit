import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class WrapperTest(unittest.TestCase):
    def test_records_wait4_without_arguments(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            program = root / "program"
            program.write_text("#!/bin/sh\nprintf ok\n", encoding="utf-8")
            program.chmod(0o755)
            log = root / "log"
            env = dict(os.environ, DK1879_TASKCTL_REAL=str(program), DK1879_RESOURCE_LOG=str(log), DEVKIT_PERF_TARGET="private-target")
            wrapper = Path(__file__).with_name("taskctl_wrapper.py")
            result = subprocess.run([sys.executable, str(wrapper), "private-target"], env=env, capture_output=True, text=True, check=True)
            record = json.loads(log.read_text(encoding="utf-8"))
            self.assertEqual(result.stdout, "ok")
            self.assertTrue(record["target"])
            self.assertGreater(record["max_rss_bytes"], 0)
            self.assertNotIn("private-target", log.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
