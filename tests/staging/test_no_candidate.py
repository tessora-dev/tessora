"""Offline negative controls for the double-loss drill."""

import unittest

from no_candidate import assert_closed
from receipt import receipt_position


class NoCandidate(unittest.TestCase):
    def test_explicit_refusal(self):
        assert_closed((503, {"code": "UNAVAILABLE"}))
        for status, body in [
            (202, {"id": "run"}),
            (403, {}),
            (503, {}),
            (503, {"code": "UNAVAILABLE", "id": "run"}),
        ]:
            with (
                self.subTest(status=status, body=body),
                self.assertRaises(AssertionError),
            ):
                assert_closed((status, body))

    def test_same_disk_restart(self):
        self.assertEqual(receipt_position("", "1/FF"), "1/FF")
        self.assertEqual(receipt_position("1/FE", "1/FF"), "1/FF")
        self.assertEqual(receipt_position("1/100", "1/FF"), "1/100")
        self.assertEqual(receipt_position("", None), "")

    def test_malformed_live_receipt_is_not_absence(self):
        with self.assertRaises(ValueError):
            receipt_position("invalid", "1/FF")
