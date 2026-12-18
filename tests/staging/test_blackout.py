"""Synthetic rejection cases for the staging gate. No VM operations."""

import unittest

from blackout import verify_receipt


class ReceiptTest(unittest.TestCase):
    def check(self, changes, delay=1, outage=23):
        receipt = {
            "cid": "guest",
            "nonce": "current",
            "pid": 42,
            "failures": 11,
            "seconds": 16.6,
            "since_armed": 18,
        }
        verify_receipt(receipt | changes, "guest", 42, "current", delay, outage)

    def test_bound_exit(self):
        self.check({})

    def test_wrong_identity_or_insufficient_evidence(self):
        for change in [
            {"cid": "other"},
            {"nonce": "stale"},
            {"pid": 43},
            {"failures": 2},
            {"seconds": 15.9},
            {"since_armed": 16},
            {"since_armed": 23},
        ]:
            with self.subTest(change=change), self.assertRaises(RuntimeError):
                self.check(change)

    def test_disconnect_too_late(self):
        with self.assertRaises(RuntimeError):
            self.check({}, delay=16)
