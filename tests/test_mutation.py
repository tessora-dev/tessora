import unittest

from ci_gate import ROOT, declared
from mutation import LANES, edited, load, names, results, select, verdict

GO_RED = """=== RUN   TestA
--- FAIL: TestA (0.01s)
    --- FAIL: TestA/one (0.00s)
--- PASS: TestB (0.01s)
FAIL
FAIL\texample.com/tessora/internal/a\t0.1s
"""
PY_RED = """test_one (test_x.Case.test_one) ... ok
test_two (test_x.Case.test_two) ... FAIL
test_three (test_x.Case.test_three) ... ERROR
"""


class Mutants(unittest.TestCase):
    def test_every_edit_still_applies(self):
        """A refactor that moves a critical check must move its mutant too."""
        for mutant in load():
            for edit in mutant["edits"]:
                with self.subTest(mutant["id"]):
                    edited((ROOT / edit["file"]).read_text(encoding="utf-8"), edit)

    def test_named_tests_exist(self):
        tests = declared()
        for mutant in load():
            with self.subTest(mutant["id"]):
                self.assertIn(mutant["lane"], LANES)
                self.assertTrue(mutant["breaks"] and mutant["edits"])
                if mutant["lane"] == "python":
                    self.assertTrue((ROOT / "tests" / mutant["tests"]).is_file())
                    continue
                if mutant["lane"] == "script":
                    self.assertTrue((ROOT / mutant["command"].split()[-1]).is_file())
                    packages = sorted({package for package, _ in tests})
                else:
                    packages = [p.removeprefix("./") for p in mutant["packages"].split()]
                for name in names(mutant):
                    self.assertRegex(name, r"^Test\w*$")
                    self.assertTrue(any((p, name) in tests for p in packages), name)

    def test_ids(self):
        ids = [m["id"] for m in load()]
        self.assertEqual(len(ids), len(set(ids)))
        for value in ids:
            self.assertRegex(value, r"^[a-z0-9-]+$")


class Run(unittest.TestCase):
    def test_edit_must_match_once(self):
        self.assertEqual(edited("a b", {"file": "f", "old": "a", "new": "c"}), "c b")
        for source, old, new in (("b", "a", "c"), ("a a", "a", "c"), ("a", "a", "a")):
            with self.assertRaises(ValueError):
                edited(source, {"file": "f", "old": old, "new": new})

    def test_only_a_red_test_counts(self):
        self.assertEqual(verdict("lab", 1, GO_RED, ["TestA"]), ("caught", ["TestA"]))
        # A script stopped by a test that the mutant does not name.
        self.assertEqual(verdict("script", 1, GO_RED, ["TestB"]), ("invalid", []))
        self.assertEqual(verdict("python", 1, PY_RED), ("caught", ["test_three", "test_two"]))
        self.assertEqual(verdict("lab", 0, GO_RED.replace("FAIL", "PASS")), ("survived", []))
        # A broken build, a setup error or a crash names no failing test.
        self.assertEqual(verdict("go", 1, "FAIL\texample.com/tessora/internal/a [build failed]\n"), ("invalid", []))
        self.assertEqual(verdict("go", 1, GO_RED + "[setup failed]\n"), ("invalid", []))
        self.assertEqual(verdict("lab", 1, "psql: error\n"), ("invalid", []))

    def test_results(self):
        self.assertEqual(results("go", GO_RED), {"TestA": "fail", "TestB": "pass"})
        self.assertEqual(results("python", PY_RED + "test_four (test_x.Case.test_four) ... skipped 'x'\n"),
                         {"test_one": "pass", "test_two": "fail", "test_three": "fail", "test_four": "skip"})

    def test_shards_partition(self):
        found = [{"id": str(i)} for i in range(7)]
        parts = [select(found, f"{i}/3", []) for i in (1, 2, 3)]
        self.assertEqual(sorted(m["id"] for part in parts for m in part), sorted(m["id"] for m in found))
        self.assertEqual(select(found, None, ["3"]), [{"id": "3"}])
        for shard, ids in (("4/3", []), (None, ["9"])):
            with self.assertRaises(SystemExit):
                select(found, shard, ids)


if __name__ == "__main__":
    unittest.main()
