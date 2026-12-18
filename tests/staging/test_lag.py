"""Offline negative controls for the staging evidence checks."""

import unittest

from lag import reconcile


class Reconciliation(unittest.TestCase):
    def setUp(self):
        self.lines = [
            f"lag-{i:03d} {i * 1000} {i * 1000 + 15} 201 run{i}" for i in range(90)
        ]
        self.rows = ["baseline|base|1|1|1|2|2|0|digest"] + [
            f"lag-{i:03d}|run{i}|1|1|1|2|2|0|digest" for i in range(90)
        ]

    def check(self):
        reconcile(self.lines, "base", "\n".join(self.rows))

    def test_unconfirmed(self):
        self.lines[-1] = "lag-089 89000 89015 0 -"
        self.check()
        self.rows.pop()
        self.check()

    def test_lost_acknowledged_run(self):
        self.rows.pop()
        with self.assertRaises(AssertionError):
            self.check()

    def test_duplicate_business_key(self):
        self.rows.append(self.rows[-1].replace("run89", "another"))
        with self.assertRaises(AssertionError):
            self.check()

    def test_wrong_execution(self):
        self.rows[-1] = self.rows[-1].replace("run89", "another")
        with self.assertRaises(AssertionError):
            self.check()

    def test_missing_attempt(self):
        self.lines.pop()
        with self.assertRaises(AssertionError):
            self.check()
