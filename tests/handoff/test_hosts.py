"""Promotion requires positive evidence from the stopped peer."""

import unittest

from hosts import fence_ok


class Receipts(unittest.TestCase):
    def test_fence(self):
        info = {"nonce": "run", "nodes": {"primary": "p", "js3": "j"}, "system": "123"}
        proof = {**info, "stopped": True, "lsn": "0/FF"}
        self.assertTrue(fence_ok(info, proof, "123", True))
        self.assertFalse(fence_ok(info, proof, "123", False))
        self.assertFalse(fence_ok(info, proof, "456", True))
        self.assertFalse(fence_ok(info, {}, "123", True))
        for delta in [
            {"stopped": False},
            {"nonce": "old"},
            {"nodes": {"primary": "p"}},
            {"system": "999"},
            {"lsn": "0/1;"},
        ]:
            with self.subTest(delta=delta):
                self.assertFalse(fence_ok(info, proof | delta, "123", True))


if __name__ == "__main__":
    unittest.main()
