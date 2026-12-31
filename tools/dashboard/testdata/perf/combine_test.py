import json
from pathlib import Path
import tempfile
import unittest

from combine import read_groups


class CombineTest(unittest.TestCase):
    def test_removes_unapproved_fields_and_rejects_duplicate_group(self):
        data = {"version": "a" * 40, "stand_hash": "b" * 64, "scenario": "list", "temperature": "cold", "load": "idle",
                "count": 30, "errors": 0, "incomplete": 0, "setup_errors": 0, "prefill_messages": 0, "machine_load_1m_start": 1, "machine_load_1m_end": 2,
                "private": "/secret", "metrics": {"useful_ms": {"count": 30, "p50": 1, "p95": 2, "max": 3}}}
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "group.json"
            path.write_text(json.dumps(data), encoding="utf-8")
            result = read_groups([path])
            self.assertNotIn("/secret", json.dumps(result))
            self.assertEqual(result["groups"][0]["incomplete"], 0)
            self.assertFalse(result["coverage"]["complete"])
            with self.assertRaises(ValueError):
                read_groups([path, path])


if __name__ == "__main__":
    unittest.main()
