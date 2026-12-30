import copy
import unittest

from check_architecture import problems

FOUND = {
    "cmd/server": (True, {"internal/a", "examples/x"}, {"internal/a", "examples/x"}),
    "cmd/lab": (True, {"internal/lab"}, {"internal/lab"}),
    "examples/demo": (True, {"internal/lab"}, {"internal/lab"}),
    "examples/x": (False, set(), set()),
    "internal/a": (False, set(), set()),
    "internal/lab": (False, set(), set()),
}
RULES = {
    "fixture_binaries": {"cmd/lab": ""}, "unlinked": {"internal/lab": ""},
    "example_imports": {"cmd/server": {"imports": ["examples/x"]}},
    "worker_http": {"enforced": False},
}


class Architecture(unittest.TestCase):
    def check(self, found=FOUND, calls=(), **change):
        return problems(found, calls, {**copy.deepcopy(RULES), **change})

    def test_listed_exceptions(self):
        self.assertEqual(self.check(), [])

    def test_new_unlinked_package(self):
        found = dict(FOUND, **{"internal/new": (False, set(), set())})
        self.assertEqual(self.check(found), ["internal package linked into no binary: internal/new"])

    def test_new_example_import(self):
        found = dict(FOUND, **{"internal/a": (False, {"examples/x"}, {"examples/x"})})
        self.assertEqual(self.check(found), ["platform imports an example: internal/a -> examples/x"])

    def test_stale_exceptions(self):
        self.assertEqual(len(self.check(unlinked={"internal/lab": "", "internal/a": ""})), 1)
        self.assertEqual(len(self.check(example_imports={
            "cmd/server": {"imports": ["examples/x", "examples/y"]}})), 1)

    def test_worker_http(self):
        self.assertEqual(self.check(calls=["sdk/go/worker.go:1"]), [])
        self.assertEqual(self.check(calls=["sdk/go/worker.go:1"], worker_http={"enforced": True}),
                         ["worker calls the control API over HTTP: sdk/go/worker.go:1"])
