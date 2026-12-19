import unittest
from parity import MISSING, compare


class Drift(unittest.TestCase):
    def test_drift(self):
        existing = ("GET", "/one", "one")
        declared = [existing, MISSING]
        compare(declared, [existing])
        for actual in (
            declared,
            [],
            [existing, existing],
            [existing, ("POST", "/new", "new")],
            [("GET", "/one", "changed")],
        ):
            with self.assertRaises(ValueError):
                compare(declared, actual)
