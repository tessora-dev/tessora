"""Negative controls for on-disk publisher evidence."""

import unittest

from election import journal


class Attempts(unittest.TestCase):
    def test_outcomes(self):
        rows = []
        for i, outcome in enumerate(["unknown", "unrouted", "unknown"]):
            rows.extend([[f"x-{i}", "pending"], [f"x-{i}", outcome]])
        self.assertEqual(journal("x", rows), ["x-0", "x-2"])
        for invalid in [
            rows[:-1],
            rows + rows,
            rows[::-1],
            rows[:4] + rows[:2],
            rows[:-1] + [["x-2", "ack"]],
        ]:
            with self.assertRaises(RuntimeError):
                journal("x", invalid)
        with self.assertRaises(RuntimeError):
            journal("another", rows)
