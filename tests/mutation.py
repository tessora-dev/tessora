"""Break one critical check at a time and require a test to turn red.

`list` prints the mutants in tests/mutants.json. `run [--shard I/N] [ID ...]`
copies the checkout, runs the named tests unchanged, then runs them again for
each mutant with that one check broken. A mutant that no named test notices
fails the run. So does a named test that is missing, skipped or red before any
change, and a mutant that does not build: neither counts as caught. The
checkout itself is never modified.

`run --tests REGEX ID` runs the tests that match REGEX in the mutant's
packages instead of the named ones. Use it to find which tests notice a new
mutant. It proves nothing by itself, because it does not run the unchanged
tree first.

Lane "lab" runs tests/integration.sh and needs Docker and nats-server. Lane
"go" runs go test alone. Lane "python" runs unittest files under tests/. Lane
"script" runs the mutant's own command, for a test that only its script starts.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
LANES = ("lab", "go", "python", "script")
GO_RESULT = re.compile(r"^--- (PASS|FAIL|SKIP): (\S+) \(", re.M)
PY_RESULT = re.compile(r"^(\w+) \(\S+\)(?: \.\.\.)? (ok|FAIL|ERROR|skipped)", re.M)
BROKEN = re.compile(r"\[(?:build|setup) failed\]")


def load(root=ROOT):
    return json.loads((root / "tests/mutants.json").read_text(encoding="utf-8"))


def names(mutant):
    return mutant["tests"].split("|")


def edited(source, edit):
    """Apply one edit. The old text must occur exactly once."""
    count = source.count(edit["old"])
    if count != 1 or edit["old"] == edit["new"]:
        raise ValueError(f"{edit['file']}: expected one match, found {count}: {edit['old'][:60]!r}")
    return source.replace(edit["old"], edit["new"])


def select(found, shard, ids):
    unknown = set(ids) - {m["id"] for m in found}
    if unknown:
        raise SystemExit(f"unknown mutant: {', '.join(sorted(unknown))}")
    found = [m for m in found if not ids or m["id"] in ids]
    if shard:
        index, count = map(int, shard.split("/"))
        if not 1 <= index <= count:
            raise SystemExit("no such shard")
        found = found[index - 1::count]
    if not found:
        raise SystemExit("no mutant selected")
    return found


def command(mutant, tests):
    lane = mutant["lane"]
    if lane == "script":
        return ["sh", "-c", mutant["command"]]
    if lane == "python":
        return [sys.executable, "-B", "-m", "unittest", "discover", "-s", "tests", "-v", "-p", tests[0]]
    args = ["-count=1", "-timeout", "20m", "-v", "-run", "^(" + "|".join(tests) + ")$"]
    if lane == "lab":
        return ["sh", "tests/integration.sh", *args]
    return ["go", "test", *args, *mutant["packages"].split()]


def execute(tree, mutant, tests):
    env = dict(os.environ, **mutant.get("env", {}))
    if mutant["lane"] == "lab":
        env["TESSORA_TEST_PACKAGES"] = mutant["packages"]
    done = subprocess.run(command(mutant, tests), cwd=tree, env=env, text=True, errors="replace",
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    return done.returncode, done.stdout


def results(lane, output):
    """Map each top-level test to pass, fail or skip."""
    if lane == "python":
        return {name: {"ok": "pass", "skipped": "skip"}.get(status, "fail")
                for name, status in PY_RESULT.findall(output)}
    return {name: status.lower() for status, name in GO_RESULT.findall(output)}


def verdict(lane, code, output, named=None):
    """Return (state, red tests). Only a named test that ran and failed counts as caught.

    A script can run other tests before the named one and stop at their
    failure, so a red test outside the names proves nothing about the mutant.
    The python lane names a file, and every test in that file is named.
    Without names, as in a search with --tests, any red test counts.
    """
    if BROKEN.search(output):
        return "invalid", []
    red = sorted(name for name, status in results(lane, output).items()
                 if status == "fail" and (named is None or lane == "python" or name in named))
    if red:
        return "caught", red
    return ("survived" if code == 0 else "invalid"), []


def baseline(tree, found):
    """Every named test must exist and pass before a mutant may blame it."""
    groups = {}
    for m in found:
        key = (m["lane"], m.get("packages", m.get("command", "")), json.dumps(m.get("env", {}), sort_keys=True),
               m["tests"] if m["lane"] == "python" else "")
        groups.setdefault(key, (m, set()))[1].update(names(m))
    for (lane, packages, _, _), (m, tests) in sorted(groups.items(), key=lambda item: item[0]):
        code, output = execute(tree, m, sorted(tests))
        seen = results(lane, output)
        wanted = seen if lane == "python" else tests
        bad = sorted(t for t in wanted if seen.get(t) != "pass")
        if code or bad or not seen or BROKEN.search(output):
            print(output[-6000:])
            raise SystemExit(f"FAIL: the unchanged tree is not green for {lane} {packages}: {' '.join(bad)}")
        print(f"unchanged\t{lane}\t{packages or m['tests']}\t{len(wanted)} tests pass", flush=True)


def copy(root, tree):
    """Copy tracked and new files, not ignored ones."""
    listed = subprocess.run(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                            cwd=root, check=True, stdout=subprocess.PIPE).stdout
    subprocess.run(["tar", "-c", "--null", "--ignore-failed-read", "-T", "-", "-f", "-"], cwd=root, input=listed,
                   check=True, stdout=(pipe := subprocess.Popen(["tar", "-x", "-C", tree], stdin=subprocess.PIPE)).stdin)
    pipe.stdin.close()
    if pipe.wait():
        raise SystemExit("copy failed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("list")
    run = modes.add_parser("run")
    run.add_argument("--shard")
    run.add_argument("--tests")
    run.add_argument("ids", nargs="*")
    args = parser.parse_args()
    found = load()
    if args.mode == "list":
        for m in found:
            print(f"{m['id']}\t{m['lane']}\t{m['breaks']}")
        return
    found = select(found, args.shard, args.ids)
    with tempfile.TemporaryDirectory() as temporary:
        tree = Path(temporary) / "tree"
        tree.mkdir()
        copy(ROOT, tree)
        if not args.tests:
            baseline(tree, found)
        missed = []
        for m in found:
            saved = {}
            for edit in m["edits"]:
                path = tree / edit["file"]
                source = path.read_text(encoding="utf-8")
                saved.setdefault(path, source)
                path.write_text(edited(source, edit), encoding="utf-8")
            began = time.monotonic()
            code, output = execute(tree, m, [args.tests] if args.tests and m["lane"] in ("lab", "go") else names(m))
            state, red = verdict(m["lane"], code, output, None if args.tests else names(m))
            for path, source in saved.items():
                path.write_text(source, encoding="utf-8")
            print(f"{state}\t{m['id']}\t{time.monotonic() - began:.0f}s\t{m['breaks']}\t{' '.join(red)}", flush=True)
            if state != "caught":
                missed.append(m["id"])
                print(output[-4000:], flush=True)
    if args.tests:
        return
    if missed:
        raise SystemExit(f"FAIL: {len(missed)} of {len(found)} mutants not caught: {', '.join(missed)}")
    print(f"PASS: {len(found)} mutants, each turned a test red")


if __name__ == "__main__":
    main()
