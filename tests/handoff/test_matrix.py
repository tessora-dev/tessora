"""Offline counterexamples for the guest loss admission checks."""

import unittest
from uuid import UUID

from matrix import CASES, guarded


class GuestProof(unittest.TestCase):
    def setUp(self):
        self.ids = [
            {
                "guest": slot,
                "nonce": str(i) * 32,
                "cid": str(i) * 64,
                "pid": "23",
                "boots": [str(UUID(int=i))],
            }
            for i, slot in enumerate("ABC", 1)
        ]
        self.receipt = dict(self.ids[0], exit=137)

    def test_cases(self):
        self.assertEqual(
            {order[v] for order, v in CASES.values() if v == 0}, set("ABC")
        )
        self.assertEqual(
            {v for order, v in CASES.values() if order == "ABC"}, {0, 1, 2}
        )
        self.assertTrue(guarded("ABC", self.ids, self.receipt, True, True))

    def test_wrong_exit_or_identity(self):
        for change in (
            {"pid": "22"},
            {"guest": "B"},
            {"nonce": "9" * 32},
            {"cid": "9" * 64},
            {"exit": 137.0},
            {"exit": 0},
            {"boots": self.ids[2]["boots"]},
        ):
            with self.subTest(change=change):
                self.assertFalse(
                    guarded("ABC", self.ids, self.receipt | change, True, True)
                )

    def test_duplicate_or_rebooted_guests(self):
        for field in ("guest", "nonce", "boots", "cid"):
            ids = self.ids.copy()
            ids[1] = ids[1] | {field: ids[2][field]}
            self.assertFalse(guarded("ABC", ids, self.receipt, True, True))
        for change in (
            {"boots": []},
            {"boots": ["junk"]},
            {"boots": ["A", "B"]},
            {"pid": "1"},
            {"nonce": ""},
            {"cid": ""},
        ):
            ids = self.ids.copy()
            ids[2] = ids[2] | change
            self.assertFalse(guarded("ABC", ids, self.receipt, True, True))

    def test_separate_fence_and_majority(self):
        self.assertFalse(guarded("ABC", self.ids, None, True, True))
        for bad in (False, 1, None, "true"):
            self.assertFalse(guarded("ABC", self.ids, self.receipt, bad, True))
            self.assertFalse(guarded("ABC", self.ids, self.receipt, True, bad))


if __name__ == "__main__":
    unittest.main()
