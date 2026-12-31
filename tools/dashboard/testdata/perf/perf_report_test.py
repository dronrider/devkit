import unittest

from perf_report import aggregate, compare, coverage, percentile


class ReportTest(unittest.TestCase):
    def test_nearest_rank(self):
        self.assertEqual(percentile(list(range(1, 31)), .5), 15)
        self.assertEqual(percentile(list(range(1, 31)), .95), 29)

    def test_errors_and_missing_stages_are_not_zero(self):
        base = {"scenario": "list", "temperature": "cold", "load": "idle"}
        result = aggregate([dict(base, useful_ms=12, lock_ms=3), dict(base, error=True)])
        self.assertEqual(result[0]["count"], 2)
        self.assertEqual(result[0]["errors"], 1)
        self.assertEqual(result[0]["metrics"]["lock_ms"]["count"], 1)
        self.assertNotIn("file_ms", result[0]["metrics"])

    def test_missing_samples_do_not_claim_completion(self):
        base = {"scenario": "list", "temperature": "cold", "load": "idle"}
        result = coverage(aggregate([dict(base, useful_ms=1)] * 30))
        self.assertEqual(result["present_groups"], 1)
        self.assertFalse(result["complete"])

    def test_compare_preserves_missing_metrics(self):
        base = {"scenario": "list", "temperature": "cold", "load": "idle"}
        old = aggregate([dict(base, useful_ms=12, file_ms=5)])
        new = aggregate([dict(base, useful_ms=10)])
        result = compare(old, new)[0]["metrics"]
        self.assertEqual(result["useful_ms"]["after"]["p50"], 10)
        self.assertIsNone(result["file_ms"]["after"])

    def test_rejects_text_in_comparison(self):
        base = {"scenario": "list", "temperature": "cold", "load": "idle"}
        old = aggregate([dict(base, useful_ms=12)])
        old[0]["metrics"]["useful_ms"]["p50"] = "/private/user"
        with self.assertRaises(ValueError):
            compare(old, aggregate([dict(base, useful_ms=10)]))

    def test_rejects_path_in_dimensions(self):
        with self.assertRaises(ValueError):
            aggregate([{"scenario": "/private/user", "temperature": "cold", "load": "idle"}])

    def test_failed_open_keeps_elapsed_and_network_metrics(self):
        record = {"scenario": "task", "temperature": "cold", "load": "writer", "error": True,
                  "elapsed_ms": 120, "api_errors": 1, "target_requests": 1}
        result = aggregate([record])[0]
        self.assertEqual(result["errors"], 1)
        self.assertEqual(result["metrics"]["elapsed_ms"]["p50"], 120)
        self.assertNotIn("useful_ms", result["metrics"])

    def test_rejects_invalid_values(self):
        with self.assertRaises(ValueError):
            aggregate([{"scenario": "list", "temperature": "cold", "load": "idle", "useful_ms": -1}])


if __name__ == "__main__":
    unittest.main()
