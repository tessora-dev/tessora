"""Offline checks isolate each promotion precondition from VM timing."""

import unittest
from dataclasses import replace

from receipt import Barrier, refusal


class Promotion(unittest.TestCase):
    required = Barrier("123|1", "1/10", "completed")

    def test_fully_applied_but_missing_wal(self):
        stale = replace(self.required, flush="0/FFFFFFFF")
        self.assertEqual(refusal(self.required, stale, stale.flush), "missing WAL")

    def test_history_alone_cannot_authorize_promotion(self):
        candidate = replace(self.required, lineage="123|2")
        self.assertEqual(refusal(self.required, candidate, "1/10"), "wrong lineage")
        candidate = replace(self.required, lineage="456|1")
        self.assertEqual(refusal(self.required, candidate, "1/10"), "wrong lineage")

    def test_received_but_unapplied_tail(self):
        ahead = replace(self.required, flush="1/11")
        self.assertEqual(refusal(self.required, ahead, "1/10"), "replay behind")

    def test_missing_history(self):
        incomplete = replace(self.required, history="")
        self.assertEqual(refusal(self.required, incomplete, "1/10"), "history mismatch")
        self.assertEqual(refusal(incomplete, incomplete, "1/10"), "missing evidence")

    def test_bad_position(self):
        for value in ("", "1", "0/100000000", "0/Z"):
            with self.subTest(value=value), self.assertRaises(ValueError):
                refusal(self.required, replace(self.required, flush=value), "1/10")

    def test_exact_and_later(self):
        self.assertIsNone(refusal(self.required, self.required, "1/10"))
        ahead = replace(self.required, flush="1/11")
        self.assertIsNone(refusal(self.required, ahead, "1/11"))
