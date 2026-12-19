"""The independent checkpoint must identify this election and database."""

import json
import unittest
from dataclasses import asdict

from receipt import Barrier
from supervisor import MissingEvidence, evidence


class Witness(unittest.TestCase):
    def setUp(self):
        self.barrier = Barrier("42|1", "1/AA", "history")
        self.data = {
            "run": "x",
            "required": asdict(self.barrier),
            "received": "1/BB",
            "entries": [
                [f"x-{i}", s] for i in range(3) for s in ("pending", "unknown")
            ],
            "ack": {"IDs": ["x-open", "x-0", "x-1", "x-2", "x-cut"], "Sequence": 4},
        }

    def record(self):
        return {
            "metadata": {"uid": "a", "name": "cut-x"},
            "immutable": True,
            "data": {"checkpoint": json.dumps(self.data)},
        }

    def review(self, items):
        return evidence(items, "a", "x", self.barrier, "1/BB")

    def test_original_only(self):
        obj = self.record()
        self.assertEqual(self.review([obj])[1], self.data["ack"]["IDs"])
        for records in (
            [],
            [obj, obj],
            [dict(obj, immutable=False)],
            [dict(obj, metadata={"uid": "b", "name": "cut-x"})],
        ):
            with self.assertRaises(MissingEvidence):
                self.review(records)

    def test_mismatched_evidence(self):
        for key, value in (
            ("run", "y"),
            ("received", "1/AA"),
            ("required", {}),
            ("entries", self.data["entries"][:-1]),
            ("ack", {"IDs": [], "Sequence": 4}),
            ("ack", {"IDs": self.data["ack"]["IDs"], "Sequence": 6}),
        ):
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                original = self.data
                self.data = {**original, key: value}
                try:
                    self.review([self.record()])
                finally:
                    self.data = original
