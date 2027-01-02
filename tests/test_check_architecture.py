import copy
from pathlib import Path
import tempfile
import unittest

from check_architecture import alone, layering, named_tables, problems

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
LAYERS = {
    "modules": {"bpm": {"packages": ["internal/bpm"], "tables": ["human_task", "decision"]},
                "ai": {"packages": ["internal/ai"], "tables": ["agent_turn"]}},
    "tables_named_outside": {"internal/store/timers.go": ["human_task"]},
}
NAMED = {"internal/store/timers.go": {"human_task"}, "internal/bpm/task.go": {"human_task", "decision"}}
PARTS = {
    "cmd/control": (True, {"internal/store", "internal/bpm", "internal/ai"}, set()),
    "internal/store": (False, {"internal/kernel"}, set()),
    "internal/kernel": (False, set(), set()),
    "internal/bpm": (False, {"internal/store", "internal/bpm/inbox"}, set()),
    "internal/bpm/inbox": (False, set(), set()),
    "internal/ai": (False, {"internal/store"}, set()),
}


class Layering(unittest.TestCase):
    def check(self, found=PARTS, named=NAMED, created=None, **change):
        return layering(found, named, {**copy.deepcopy(LAYERS), **change}, created)

    def test_composition(self):
        self.assertEqual(self.check(created={"human_task", "decision", "agent_turn", "runs"}), [])

    def test_core_imports_module(self):
        found = dict(PARTS, **{"internal/store": (False, {"internal/bpm/inbox"}, set())})
        self.assertEqual(self.check(found), ["the core imports a module: internal/store -> internal/bpm/inbox"])

    def test_module_imports_the_other(self):
        found = dict(PARTS, **{"internal/ai": (False, {"internal/bpm"}, set())})
        self.assertEqual(self.check(found), ["a module imports the other: internal/ai -> internal/bpm"])

    def test_command_inside_a_module(self):
        found = dict(PARTS, **{"internal/bpm/tool": (True, {"internal/ai"}, set())})
        self.assertEqual(self.check(found), ["a module imports the other: internal/bpm/tool -> internal/ai"])

    def test_table_named_outside(self):
        named = {"internal/store/chain.go": {"decision"}, "internal/bpm/task.go": {"agent_turn", "decision"}}
        self.assertEqual(self.check(named=named), [
            "file names a table of a module it is not part of: internal/bpm/task.go: wf.agent_turn",
            "file names a table of a module it is not part of: internal/store/chain.go: wf.decision",
            "remove the exception, no longer true: file names a table of a module it is not part of: "
            "internal/store/timers.go: wf.human_task"])

    def test_unknown_table(self):
        self.assertEqual(self.check(created={"human_task", "agent_turn"}),
                         ["no migration creates the module table: decision"])

    def test_named_tables(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "internal/store").mkdir(parents=True)
            (root / "internal/store/a.go").write_text(
                'q := "SELECT FROM wf.human_task JOIN wf.human_tasks"\nkind := "decision"\n', encoding="utf-8")
            (root / "internal/store/b.go").write_text(
                'for _, t := range []string{"runs", "decision"} { q := "FROM wf." + t }\n', encoding="utf-8")
            (root / "internal/store/a_test.go").write_text('"wf.agent_turn"', encoding="utf-8")
            self.assertEqual(named_tables(LAYERS, root), {
                "internal/store/a.go": {"human_task"}, "internal/store/b.go": {"decision"}})


class Alone(unittest.TestCase):
    LAYERS = {**LAYERS, "alone": ["tests/layers/core"]}

    TAGGED = {**LAYERS, "alone": [{"package": "cmd/control", "tags": "core"}]}

    def test_links_no_module(self):
        self.assertEqual(alone(self.LAYERS, lambda p, tags: {p, "internal/store", "examples/pack"}), [])

    def test_links_a_module(self):
        self.assertEqual(alone(self.LAYERS, lambda p, tags: {p, "internal/store", "internal/bpm"}),
                         ["a package that must link no module links one: tests/layers/core -> internal/bpm"])

    def test_missing_package(self):
        self.assertEqual(alone(self.LAYERS, lambda p, tags: None),
                         ["a package that must link no module cannot be listed: tests/layers/core"])

    def test_nothing_listed(self):
        self.assertEqual(alone(LAYERS, lambda p, tags: self.fail("asked")), [])

    def test_a_build(self):
        # The build with the tag links no module, and the build without it does.
        builds = {"core": {"cmd/control", "internal/store"}, "": {"cmd/control", "internal/store", "internal/bpm"}}
        self.assertEqual(alone(self.TAGGED, lambda p, tags: builds[tags]), [])

    def test_a_build_that_links_a_module(self):
        linked = {"cmd/control", "internal/store", "internal/bpm"}
        self.assertEqual(alone(self.TAGGED, lambda p, tags: linked),
                         ["a package that must link no module links one: cmd/control with -tags core -> internal/bpm"])

    def test_a_tag_that_changes_nothing(self):
        self.assertEqual(alone(self.TAGGED, lambda p, tags: {"cmd/control", "internal/store"}),
                         ["the build tags of an entry change nothing: cmd/control with -tags core"])

    def test_a_build_that_cannot_be_listed(self):
        self.assertEqual(alone(self.TAGGED, lambda p, tags: None),
                         ["a package that must link no module cannot be listed: cmd/control with -tags core"])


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
