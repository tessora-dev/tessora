import itertools
import unittest
from report import check_source, compare


class Benchmark(unittest.TestCase):
    def setUp(self):
        self.rows = [dict(Clients=c, Workers=w, Shared=s, Rep=i, Success=4800, Retries=240,
                          Failed=0, Timeouts=0, Effects=1200, DistinctEffects=1200,
                          Reads=1200, Decisions=1200, Cost=114000, MicroUSDPerSuccess=23.75,
                          ElapsedMS=300000, DrainMS=0, P50us=50, P95us=80, P99us=100,
                          QueueP95us=20, LockP95us=2, PerSecond=16)
                     for c, w, s, i in itertools.product([1, 16, 64], [1, 8], [False, True], range(1, 6))]

    def test_harness_pin(self):
        baseline = {"source": ["old commit", "driver", "workload"]}
        check_source(["new commit", "driver", "workload"], baseline)
        for source in (["new", "changed", "workload"], ["new", "driver", "changed"]):
            with self.assertRaisesRegex(ValueError, "harness mismatch"):
                check_source(source, baseline)

    def test_no_baseline(self):
        self.assertEqual(compare(self.rows, None)[0], "NO_REFERENCE")

    def test_thresholds(self):
        changed = [dict(w, P99us=120) for w in self.rows]
        self.assertEqual(compare(changed, self.rows)[0], "WITHIN_THRESHOLDS")
        for w in changed[:3]:
            w["P99us"] = 121
        self.assertEqual(compare(changed, self.rows)[0], "REVIEW")
        slower = [dict(w, ElapsedMS=400000, DrainMS=100000, PerSecond=12) for w in self.rows]
        self.assertEqual(compare(slower, self.rows)[0], "REVIEW")

    def test_invariant(self):
        with self.assertRaises(ValueError):
            compare(self.rows[:-1], None)
        for column in ("Effects", "DistinctEffects", "Failed", "Timeouts", "Cost", "Retries"):
            with self.subTest(column=column), self.assertRaises(ValueError):
                compare([dict(self.rows[0], **{column: self.rows[0][column] + 1})] + self.rows[1:], None)
