import unittest

from ci_gate import declared, problems, results, shard

LOG = """=== RUN   TestA
--- PASS: TestA (0.01s)
--- PASS: TestB (0.01s)
    --- PASS: TestB/one (0.00s)
    --- SKIP: TestB/two (0.00s)
--- SKIP: TestC (0.00s)
PASS
ok  \texample.com/tessora/internal/a\t0.1s
"""
TESTS = {("internal/a", name) for name in ("TestA", "TestB", "TestC")}
NONE = {"groups": []}


def scope(*tests, helper=False):
    return {"groups": [{"reason": "r", "helper": helper, "tests": list(tests)}]}


class Gate(unittest.TestCase):
    def test_skips_fail(self):
        self.assertEqual(problems(TESTS, {"a": LOG}, NONE),
                         ["skipped internal/a:TestB/two", "skipped internal/a:TestC"])

    def test_another_suite_covers_a_skip(self):
        other = LOG.replace("SKIP", "PASS")
        self.assertEqual(problems(TESTS, {"a": LOG, "b": other}, NONE), [])

    def test_same_name_in_another_package_does_not(self):
        other = LOG.replace("SKIP", "PASS").replace("internal/a", "internal/b")
        self.assertIn("skipped internal/a:TestC", problems(TESTS, {"a": LOG, "b": other}, NONE))

    def test_unselected_and_failed(self):
        errors = problems(TESTS | {("internal/a", "TestD")}, {"a": LOG.replace("PASS: TestA", "FAIL: TestA")}, NONE)
        self.assertIn("not run internal/a:TestD", errors)
        self.assertIn("failed internal/a:TestA", errors)

    def test_empty_or_truncated_log(self):
        self.assertEqual(problems(set(), {"a": "ok"}, NONE), ["a: no test results"])
        self.assertIn("ends inside a package", problems(set(), {"a": LOG[:60]}, NONE)[0])

    def test_scope(self):
        listed = scope("internal/a:TestB/two", "internal/a:TestC")
        self.assertEqual(problems(TESTS, {"a": LOG}, listed), [])
        self.assertEqual(len(problems(TESTS, {"a": LOG.replace("SKIP", "PASS")}, listed)), 2)
        self.assertEqual(problems(TESTS, {"a": LOG.replace("SKIP", "PASS")},
                                  scope("internal/a:TestC", helper=True)), [])
        self.assertIn("does not exist", problems(set(), {"a": LOG.replace("SKIP", "PASS")},
                                                 scope("internal/a:TestGone"))[0])

    def test_shards_partition_the_package(self):
        tests = {name for package, name in declared() if package == "internal/transport"}
        parts = [shard(i, 2, "internal/transport", declared())[2:-2].split("|") for i in (1, 2)]
        self.assertEqual(sorted(parts[0] + parts[1]), sorted(tests))

    def test_text_between_results(self):
        self.assertEqual(list(results(LOG))[0], ("internal/a", "TestA", "PASS"))
