import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

from report_file import check_paths, write_report


class ReportFileTest(unittest.TestCase):
    def test_rejects_same_file_and_hardlink(self):
        with tempfile.TemporaryDirectory() as tmp:
            source = Path(tmp) / "before.json"
            source.write_text("baseline", encoding="utf-8")
            alias = Path(tmp) / "alias.json"
            os.link(source, alias)
            for output in (source, alias):
                with self.assertRaises(ValueError):
                    check_paths(output, source)
            self.assertEqual(source.read_text(encoding="utf-8"), "baseline")

    def test_failure_keeps_existing_and_removes_temporary_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "report.json"
            output.write_text("previous", encoding="utf-8")
            code = write_report(output, "", [sys.executable, "-c", "import sys; print('partial'); sys.exit(3)"])
            self.assertEqual(code, 3)
            self.assertEqual(output.read_text(encoding="utf-8"), "previous")
            self.assertEqual(list(Path(tmp).glob(".dk1879-report-*")), [])

    def test_success_replaces_existing(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "report.json"
            output.write_text("previous", encoding="utf-8")
            self.assertEqual(write_report(output, "", [sys.executable, "-c", "print('new')"]), 0)
            self.assertEqual(output.read_text(encoding="utf-8"), "new\n")

    def test_run_all_checks_before_groups_and_preserves_output_on_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            here = Path(__file__).parent
            for name in ("run_all.sh", "report_file.py"):
                shutil.copy(here / name, root / name)
            runner = root / "run_set.sh"
            runner.write_text("#!/bin/sh\nexit 1\n", encoding="utf-8")
            runner.chmod(0o755)
            output = root / "report.json"
            output.write_text("previous", encoding="utf-8")
            for args in ((str(output), str(output)), (str(output),)):
                result = subprocess.run(["sh", str(root / "run_all.sh"), *args], capture_output=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(output.read_text(encoding="utf-8"), "previous")


if __name__ == "__main__":
    unittest.main()
