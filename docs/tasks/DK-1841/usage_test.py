"""Verify the per-response accounting used by the DK-1841 control."""

from copy import deepcopy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class UsageTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.log = Path(self.temp.name) / "rollout.jsonl"
        self.record = {
            "type": "token_usage_record",
            "payload": {
                "response_id": "r1",
                "model": "gpt-6.2-sol",
                "thread_id": "t1",
                "usage": {
                    "input_tokens": 100,
                    "cached_input_tokens": 60,
                    "output_tokens": 10,
                    "reasoning_output_tokens": 7,
                    "total_tokens": 110,
                },
            },
        }

    def run_usage(self, *records, threads=("t1",)):
        self.log.write_text(
            "".join(json.dumps(record) + "\n" for record in records),
            encoding="utf-8",
        )
        command = [sys.executable, str(Path(__file__).with_name("usage.py"))]
        for thread in threads:
            command.extend(("--thread", thread))
        return subprocess.run(
            [*command, str(self.log)],
            capture_output=True, text=True, check=False,
        )

    def test_counts_a_repeated_response_once(self):
        result = self.run_usage(self.record, self.record)
        self.assertEqual(result.returncode, 0, result.stderr)
        summary = json.loads(result.stdout)
        self.assertEqual(summary["responses"], 1)
        self.assertEqual(summary["full_input"], 100)
        self.assertEqual(summary["fresh_input"], 40)
        self.assertEqual(summary["cached_input"], 60)
        self.assertEqual(summary["output_including_reasoning"], 10)
        self.assertEqual(summary["input_plus_output"], 110)
        self.assertEqual(summary["cost_times_ten"], 960)

    def test_rejects_a_conflicting_copy_of_a_response(self):
        conflict = deepcopy(self.record)
        conflict["payload"]["usage"]["cached_input_tokens"] = 59
        result = self.run_usage(self.record, conflict)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("r1", result.stderr)

    def test_rejects_the_same_response_in_another_expected_thread(self):
        conflict = deepcopy(self.record)
        conflict["payload"]["thread_id"] = "t2"
        result = self.run_usage(self.record, conflict, threads=("t1", "t2"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("r1", result.stderr)

    def test_checks_both_expected_threads(self):
        second = deepcopy(self.record)
        second["payload"].update(response_id="r2", thread_id="t2")
        result = self.run_usage(self.record, second, threads=("t1", "t2"))
        self.assertEqual(result.returncode, 0, result.stderr)
        summary = json.loads(result.stdout)
        self.assertEqual(summary["responses_by_thread"], {"t1": 1, "t2": 1})

        result = self.run_usage(self.record, threads=("t1", "t2"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("отсутствуют t2", result.stderr)

        result = self.run_usage(self.record, second)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("лишние t2", result.stderr)

    def test_refuses_a_rollout_without_response_ids(self):
        result = self.run_usage({"type": "turn.completed", "usage": {"input_tokens": 110}})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("token_usage_record", result.stderr)


if __name__ == "__main__":
    unittest.main()
