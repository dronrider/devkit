import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock
from datetime import datetime

import taskstate


def require_handoff_return(home, root, work, expected):
    if taskstate.return_handoff(home, root, "DK-1", work) is not expected:
        raise AssertionError(f"Неожиданный результат возврата работы {work}, ожидалось {expected}")


class TaskStateTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name) / "home"
        self.root = Path(self.temp.name) / "root"
        self.root.mkdir()
        self.name = taskstate.path(self.home, self.root, "DK-1")
        self.name.parent.mkdir(parents=True)
        self.name.with_suffix(".json.lock").touch()
        self.attempt = "RV-" + "1" * 32
        self.data = {"version":1,"root":str(self.root.resolve()),"task":"DK-1", "stopped":False,
                     "run":{"id":"run-one", "harness":"glm-code-2", "model":"glm-5.3", "pid":0, "attempt":self.attempt}}
        self.name.write_text(json.dumps(self.data))

    def test_legacy_app_run_requires_matching_persisted_identity(self):
        self.data["run"]["pid"] = 999999
        self.name.write_text(json.dumps(self.data))
        directory = self.home / ".devkit" / "chats"
        directory.mkdir()
        sid = "as-original"
        stored = directory / (sid + ".json")
        chat = {"task": "DK-1", "thread": "thread-one", "protocol": "codex",
                "taskRunSession": sid, "taskRunID": "run-one", "taskRunPID": 999999,
                "taskRun": True,
                "taskRunRoot": str(self.root.resolve()), "harness": "glm-code-2",
                "model": "glm-5.3"}
        stored.write_text(json.dumps(chat))
        with mock.patch.object(taskstate, "legacy_app_pass", wraps=taskstate.legacy_app_pass) as journal:
            taskstate.app_runs(self.home, self.root, ["DK-1"])
            journal.assert_not_called()
        runs = taskstate.app_runs(self.home, self.root, ["DK-1"])
        self.assertEqual(runs["DK-1"]["appChat"], sid)
        self.assertTrue(taskstate.app_handles_recovery(runs["DK-1"]))
        stored.write_text(json.dumps(dict(chat, taskRun=False)))
        finished = taskstate.app_runs(self.home, self.root, ["DK-1"])["DK-1"]
        self.assertFalse(taskstate.app_handles_recovery(finished))
        for field, value in (("taskRunRoot", "/other"), ("taskRunID", "other"),
                             ("taskRunSession", "other"), ("taskRunPID", 1)):
            with self.subTest(field=field):
                stored.write_text(json.dumps(dict(chat, **{field: value})))
                self.assertEqual(taskstate.app_runs(self.home, self.root, ["DK-1"]), {})

    def test_legacy_app_run_keeps_ownership_after_interrupted_daemon_shutdown(self):
        self.data["run"].update(pid=999999, started="2026-11-20T10:00:00+03:00")
        self.name.write_text(json.dumps(self.data))
        directory = self.home / ".devkit" / "chats"
        directory.mkdir()
        sid = "as-original"
        chat = {"task": "DK-1", "thread": "thread-one", "protocol": "codex",
                "taskRunSession": sid, "taskRunID": "run-one", "taskRunPID": 999999,
                "taskRunRoot": str(self.root.resolve()), "harness": "glm-code-2",
                "model": "glm-5.3"}
        stored = directory / (sid + ".json")
        stored.write_text(json.dumps(chat))

        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.parent.mkdir()
        old = datetime.fromisoformat("2026-11-20T09:59:59+03:00").astimezone().strftime("%Y-%m-%dT%H:%M:%S")
        new = datetime.fromisoformat("2026-11-20T10:00:01+03:00").astimezone().strftime("%Y-%m-%dT%H:%M:%S")
        launch = " task-run DK-1: проход поднят: python3 task-run.py --app-turn-client"
        def write_log(*lines):
            log.write_text("\n".join(lines) + "\n")
            modified = datetime.fromisoformat("2026-11-20T10:00:02+03:00").timestamp()
            os.utime(log, (modified, modified))

        def recovery_owned():
            run = taskstate.app_runs(self.home, self.root, ["DK-1"]).get("DK-1")
            return run is not None and taskstate.app_handles_recovery(run)

        same = datetime.fromisoformat("2026-11-20T10:00:00+03:00").astimezone().strftime("%Y-%m-%dT%H:%M:%S")
        write_log(same + launch)
        with mock.patch.object(taskstate, "legacy_app_pass", wraps=taskstate.legacy_app_pass) as journal:
            taskstate.app_runs(self.home, self.root, ["DK-1"])
            self.assertEqual(journal.call_count, 1)
        self.assertTrue(recovery_owned())
        self.assertTrue(taskstate.app_runs(self.home, self.root, ["DK-1"])["DK-1"]["appRecoveryAmbiguous"])
        write_log(same + launch, new + " task-run DK-1: стоп: старый проход")
        self.assertTrue(recovery_owned())
        write_log(old + launch)
        self.assertFalse(recovery_owned())
        write_log(old + launch, new + launch)
        self.assertTrue(recovery_owned())
        # В раздельном HOME адрес сохранён в конфиге дашборда. Тик в
        # машинном HOME всё равно видит незавершённый проход оболочки.
        stored.unlink()
        self.assertTrue(recovery_owned())
        write_log(old + launch, new + launch, new + " task-run DK-1: стоп: штатное завершение")
        self.assertFalse(recovery_owned())

    def test_legacy_app_pass_uses_nanosecond_mtime(self):
        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.parent.mkdir(parents=True)
        started = "2026-11-20T10:00:00.123456789+00:00"
        line = datetime.fromisoformat("2026-11-20T10:00:00+00:00").astimezone().strftime("%Y-%m-%dT%H:%M:%S")
        log.write_text(line + " task-run DK-1: проход поднят: task-run.py --app-turn-client\n")
        second = int(datetime.fromisoformat("2026-11-20T10:00:00+00:00").timestamp()) * 1_000_000_000
        for fraction, expected in ((123456100, False), (123456788, False), (123456789, "ambiguous"), (123456790, "ambiguous")):
            with self.subTest(fraction=fraction):
                os.utime(log, ns=(second + fraction, second + fraction))
                self.assertEqual(taskstate.legacy_app_pass(self.home, "DK-1", started), expected)

    def test_legacy_app_pass_reads_utc_start_on_python39(self):
        class Python39Datetime(datetime):
            @classmethod
            def fromisoformat(cls, date_string):
                # До Python 3.11 fromisoformat принимает +00:00 вместо Z.
                if date_string.endswith("Z"):
                    raise ValueError(date_string)
                return super().fromisoformat(date_string)

        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.parent.mkdir(parents=True)
        started = "2026-11-18T11:48:49.648082Z"
        after = datetime.fromisoformat("2026-11-18T11:48:50+00:00").astimezone()
        prefix = after.strftime("%Y-%m-%dT%H:%M:%S") + " task-run DK-1: "
        launch = prefix + "проход поднят: task-run.py --app-turn-client\n"
        exit_line = prefix + "голова вышла кодом 0 за 1 с, задача в check\n"
        with mock.patch.object(taskstate, "datetime", Python39Datetime):
            for content, expected in ((launch, "active"), (launch + exit_line, "")):
                with self.subTest(expected=expected):
                    log.write_text(content)
                    os.utime(log, (after.timestamp(), after.timestamp()))
                    self.assertEqual(taskstate.legacy_app_pass(self.home, "DK-1", started), expected)

    def test_legacy_app_pass_distinguishes_missing_and_unreadable(self):
        started = "2026-11-20T10:00:00Z"
        self.assertFalse(taskstate.legacy_app_pass(self.home, "DK-1", started))
        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.mkdir(parents=True)
        with self.assertRaises(IsADirectoryError):
            taskstate.legacy_app_pass(self.home, "DK-1", started)

    def test_unreadable_legacy_journal_blocks_only_its_task(self):
        self.data["run"].update(pid=999999, started="2026-11-20T10:00:00Z")
        self.name.write_text(json.dumps(self.data))
        other = taskstate.path(self.home, self.root, "DK-2")
        other.write_text(json.dumps(dict(self.data, task="DK-2", run=dict(self.data["run"], appChat="as-other", appRecovery=True))))
        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.mkdir(parents=True)
        runs = taskstate.app_runs(self.home, self.root, ["DK-1", "DK-2"])
        self.assertIn("Is a directory", runs["DK-1"]["appRecoveryError"])
        self.assertTrue(taskstate.app_handles_recovery(runs["DK-1"]))
        self.assertEqual(runs["DK-2"]["appChat"], "as-other")
        self.assertTrue(taskstate.app_handles_recovery(runs["DK-2"]))

    def test_invalid_legacy_start_requires_evidence_of_a_codex_pass(self):
        self.data["run"].update(pid=999999, started="bad")
        self.name.write_text(json.dumps(self.data))
        tasks = ["DK-1"]
        self.assertEqual(taskstate.app_runs(self.home, self.root, tasks), {})
        log = self.home / ".devkit" / "heads" / "DK-1.log"
        log.parent.mkdir(parents=True)
        log.write_text("2026-11-20T10:00:00 task-run DK-1: проход поднят: claude\n")
        self.assertEqual(taskstate.app_runs(self.home, self.root, tasks), {})
        log.write_text("2026-11-20T10:00:00 task-run DK-1: проход поднят: task-run.py --app-turn-client\n")
        run = taskstate.app_runs(self.home, self.root, tasks)["DK-1"]
        self.assertIn("неверное время старта", run["appRecoveryError"])
        self.assertTrue(taskstate.app_handles_recovery(run))

    def test_return_handoff_records_only_the_first_matching_return(self):
        work = "work-one"
        self.assertTrue(taskstate.register_handoff(self.home, self.root, "DK-1", work, "разработка", 1, "codex"))
        pending = taskstate.read(self.home, self.root, "DK-1")
        require_handoff_return(self.home, self.root, "other-work", False)
        self.assertEqual(taskstate.read(self.home, self.root, "DK-1"), pending)

        require_handoff_return(self.home, self.root, work, True)
        returned = taskstate.read(self.home, self.root, "DK-1")
        self.assertEqual(returned, {**pending, "handoff": {**pending["handoff"], "returned": {}}})
        require_handoff_return(self.home, self.root, work, False)
        self.assertEqual(taskstate.read(self.home, self.root, "DK-1"), returned)

    def test_owner_acknowledgment_preserves_identity(self):
        taskstate.acknowledge(self.home, self.root, "DK-1", "run-one", os.getpid())
        got = taskstate.identity(self.home, self.root, "DK-1", os.getpid())
        self.assertEqual(got["id"], "run-one")
        self.assertIsNone(taskstate.identity(self.home, self.root, "DK-1", 999999999))

    def test_stop_and_wrong_run_forbid_acknowledgment(self):
        with self.assertRaises(ValueError):
            taskstate.acknowledge(self.home, self.root, "DK-1", "other", os.getpid())
        self.data["stopped"] = True
        self.name.write_text(json.dumps(self.data))
        with self.assertRaises(ValueError):
            taskstate.acknowledge(self.home, self.root, "DK-1", "run-one", os.getpid())

    def test_progress_requires_owner_and_attempt(self):
        taskstate.acknowledge(self.home, self.root, "DK-1", "run-one", os.getpid())
        proof = self.home / ".devkit" / "recovery.jsonl.proofs" / (self.attempt + ".json")
        for run, attempt, pid in (("other", self.attempt, os.getpid()),
                                  ("run-one", "RV-"+"2"*32, os.getpid()),
                                  ("run-one", self.attempt, 999999999)):
            with self.assertRaises(ValueError):
                taskstate.progress(self.home, self.root, "DK-1", run, attempt, pid, "session")
            self.assertFalse(proof.exists())
        taskstate.progress(self.home, self.root, "DK-1", "run-one", self.attempt, os.getpid(), "session")
        got = json.loads(proof.read_text())
        self.assertEqual(got["run_id"], "run-one")
        self.assertEqual(got["stage"], "turn")
        self.data["stopped"] = True
        self.name.write_text(json.dumps(self.data))
        with self.assertRaises(ValueError):
            taskstate.progress(self.home, self.root, "DK-1", "run-one", self.attempt, os.getpid(), "session")

    def test_missing_corrupt_and_symlink_state_fail_closed(self):
        for text in ("{", "{}", json.dumps({**self.data, "version":2})):
            self.name.write_text(text)
            with self.assertRaises(ValueError):
                taskstate.read(self.home, self.root, "DK-1")
        self.name.unlink()
        with self.assertRaises(OSError):
            taskstate.read(self.home, self.root, "DK-1")
        self.name.symlink_to(self.root / "missing")
        with self.assertRaises(OSError):
            taskstate.read(self.home, self.root, "DK-1")
