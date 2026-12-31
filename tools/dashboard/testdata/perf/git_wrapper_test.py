import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class GitWrapperTest(unittest.TestCase):
    def test_records_real_git_and_targeted_delay(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            program = root / "program"
            program.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            program.chmod(0o755)
            log = root / "log"
            env = dict(os.environ, DK1879_GIT_REAL=str(program), DK1879_GIT_LOG=str(log),
                       DEVKIT_PERF_TARGET="target", DEVKIT_PERF_TRACE=str(root / "trace"), DEVKIT_PERF_DELAY="git=200")
            wrapper = Path(__file__).with_name("git_wrapper.py")
            subprocess.run([sys.executable, str(wrapper), "target"], env=env, check=True)
            result = json.loads(log.read_text(encoding="utf-8"))
            self.assertTrue(result["target"])
            self.assertGreaterEqual(result["end_ns"] - result["start_ns"], 200_000_000)  # стенной порог: заданная задержка


if __name__ == "__main__":
    unittest.main()
