import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import codexhooks


class TestCodexHooks(unittest.TestCase):
    def test_preserves_custom_hooks_and_disables_only_devkit(self):
        custom = {"type": "command", "command": "check-local"}
        original = {
            "description": "project settings",
            "hooks": {
                "Stop": [{"hooks": [custom], "matcher": "preserved"}],
                "SessionEnd": [{"hooks": [custom]}],
            },
        }
        installed = codexhooks.registrations(original, True)
        self.assertEqual(original["hooks"]["Stop"][0], installed["hooks"]["Stop"][0])
        self.assertEqual(installed, codexhooks.registrations(installed, True))
        self.assertEqual(original, codexhooks.registrations(installed, False))

    def test_config_errors_do_not_overwrite_file(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            hooks = root / ".codex" / "hooks.json"
            hooks.parent.mkdir()
            original = json.dumps({"hooks": {"Stop": "invalid"}})
            hooks.write_text(original, encoding="utf-8")
            findings, fixed = codexhooks.check(root, Path(__file__).parents[2], True)
            self.assertTrue(findings)
            self.assertEqual([], fixed)
            self.assertEqual(original, hooks.read_text(encoding="utf-8"))

    def test_partial_profile_read_preserves_registered_hooks(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            hooks = root / ".codex" / "hooks.json"
            hooks.parent.mkdir()
            original = json.dumps(codexhooks.registrations({}, True))
            hooks.write_text(original, encoding="utf-8")
            with mock.patch("codexhooks.rules.enabled_harnesses",
                            return_value=([("claude-code", object())], ["Codex profile unreadable"])):
                self.assertEqual(([], []), codexhooks.check(root, root, True))
            self.assertEqual(original, hooks.read_text(encoding="utf-8"))
