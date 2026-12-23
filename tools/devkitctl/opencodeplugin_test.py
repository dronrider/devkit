"""Project ownership and lifecycle of the native OpenCode plugin link."""

from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import opencodeplugin
import rules


class Registration(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        directory = Path(self.tmp.name)
        self.project = directory / "project"
        self.project.mkdir()
        subprocess.run(["git", "init", "-q", "--template=", str(self.project)], check=True)
        (self.project / "docs").mkdir()
        (self.project / "docs/TASKS.md").write_text("# Доска\n")
        self.devkit = directory / "devkit"
        (self.devkit / "kit/harness").mkdir(parents=True)
        current = Path(__file__).resolve().parents[2]
        for name in ("opencode", "opencode-go"):
            shutil.copyfile(current / f"kit/harness/{name}.toml", self.devkit / f"kit/harness/{name}.toml")
        self.source = self.devkit / "hooks/opencode-continuation.js"
        self.source.parent.mkdir()
        self.source.write_text("export const plugin = () => ({});\n")
        self.machine = directory / "harness.local"
        self.machine.write_text('enabled = ["opencode", "opencode-go"]\n')
        self.path = self.project / opencodeplugin.PLUGIN
        self.addCleanup(patch.stopall)
        patch.object(rules, "MACHINE_CONFIG", str(self.machine)).start()
        patch.object(opencodeplugin.shutil, "which", return_value="/fixture/tool").start()

    def check(self, fix=True):
        return opencodeplugin.check(self.project, self.devkit, fix)

    def test_connection_and_disable(self):
        findings, changes = self.check(False)
        self.assertIn("doctor --fix", findings[0])
        self.assertFalse(changes)
        self.assertFalse(self.path.exists())

        findings, changes = self.check()
        self.assertFalse(findings)
        self.assertTrue(changes)
        self.assertEqual(self.path.resolve(), self.source.resolve())
        subprocess.run(["git", "-C", str(self.project), "check-ignore", "-q", str(self.path)], check=True)
        self.assertEqual(self.check(), ([], []))

        config = self.project / ".devkit/harness.local"
        config.parent.mkdir()
        config.write_text('enabled = ["opencode-go"]\n')
        findings, changes = self.check()
        self.assertFalse(findings)
        self.assertTrue(changes)
        self.assertFalse(self.path.is_symlink())

    def test_preserves_user_plugin_and_go_profile(self):
        self.machine.write_text('enabled = ["opencode-go"]\n')
        self.assertEqual(self.check(), ([], []))
        self.assertFalse(self.path.parent.exists())
        self.path.parent.mkdir(parents=True)
        self.path.write_text("user plugin")
        self.machine.write_text('enabled = ["opencode", "opencode-go"]\n')
        findings, changes = self.check()
        self.assertIn("занят проектным плагином", findings[0])
        self.assertFalse(changes)
        self.assertEqual(self.path.read_text(), "user plugin")

    def test_respects_user_plugin_directory_link(self):
        external = self.project.parent / "outside"
        external.mkdir()
        (self.project / ".opencode").symlink_to(external, target_is_directory=True)
        findings, changes = self.check()
        self.assertIn("задан ссылкой", findings[0])
        self.assertFalse(changes)
        self.assertEqual(list(external.iterdir()), [])
