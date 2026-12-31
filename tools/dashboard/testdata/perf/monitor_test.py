import unittest

from monitor import descendants


class MonitorTest(unittest.TestCase):
    def test_excludes_monitor_subtree(self):
        rows = [(1, 0, 10), (2, 1, 10), (3, 2, 10), (4, 1, 10), (5, 4, 10)]
        self.assertEqual(descendants(rows, 1, {4}), {1, 2, 3})


if __name__ == "__main__":
    unittest.main()
