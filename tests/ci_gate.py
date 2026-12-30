"""Fail CI unless every Go test in the checkout passed in at least one job.

`shard I N DIR` prints a -run pattern for part I of N of one package.
`check LOGS` reads the `go test -v` logs of all jobs and compares them with
the tests declared in the source. A test that no job passed is an error, whether
it was skipped, filtered out or never selected. tests/ci-scope.json lists the
only exceptions, each with its reason.
"""
import argparse
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[1]
MODULE = "example.com/tessora"
DECLARED = re.compile(r"^func (Test[^a-z(]\w*|Test)\(\w+ \*testing\.T\)", re.M)
RESULT = re.compile(r"^( *)--- (PASS|FAIL|SKIP): (\S+) \(")
PACKAGE = re.compile(r"^(?:ok  |FAIL|---)\t(" + re.escape(MODULE) + r"\S*)\t")


def declared(root=ROOT):
    """Tests by source. Separate modules under spec/ or testdata are not ours."""
    found = set()
    for path in root.rglob("*_test.go"):
        rel = path.relative_to(root)
        if rel.parts[0] == "spec" or any(p.startswith((".", "_")) or p == "testdata" for p in rel.parts):
            continue
        source = path.read_text(encoding="utf-8")
        if source.startswith("//go:build !unix"):
            continue
        for name in DECLARED.findall(source):
            found.add((rel.parent.as_posix(), name))
    return found


def results(text):
    """Yield (package, test, status). go test prints a package after its tests."""
    pending = []
    for line in text.splitlines():
        if match := RESULT.match(line):
            pending.append((match[3], match[2]))
        elif match := PACKAGE.match(line):
            package = match[1].removeprefix(MODULE).lstrip("/")
            for name, status in pending:
                yield package, name, status
            pending = []
    if pending:
        raise ValueError(f"log ends inside a package after {pending[-1][0]}")


def problems(tests, logs, scope):
    seen = {}
    errors = []
    for source, text in logs.items():
        count = 0
        try:
            for package, name, status in results(text):
                count += 1
                seen.setdefault((package, name), set()).add(status)
        except ValueError as error:
            errors.append(f"{source}: {error}")
        if not count:
            errors.append(f"{source}: no test results")
    allowed = {}
    for group in scope["groups"]:
        for entry in group["tests"]:
            package, name = entry.split(":")
            allowed[(package, name)] = group
    for key in sorted(tests | set(seen)):
        package, name = key
        status = seen.get(key, set())
        label = f"{package}:{name}"
        if "FAIL" in status:
            errors.append(f"failed {label}")
        elif "PASS" in status:
            if key in allowed and not allowed[key].get("helper"):
                errors.append(f"listed in ci-scope.json but passed: {label}")
        elif key not in allowed:
            errors.append(f"{'skipped' if status else 'not run'} {label}")
    for package, name in sorted(set(allowed) - tests - set(seen)):
        errors.append(f"listed in ci-scope.json but does not exist: {package}:{name}")
    return errors


def shard(index, count, directory, tests):
    names = sorted(name for package, name in tests if package == directory)
    if not 1 <= index <= count or not names:
        raise ValueError("no such shard")
    return "^(" + "|".join(names[index - 1::count]) + ")$"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    part = modes.add_parser("shard")
    part.add_argument("index", type=int)
    part.add_argument("count", type=int)
    part.add_argument("directory")
    modes.add_parser("check").add_argument("logs", type=Path)
    args = parser.parse_args()
    tests = declared()
    if args.mode == "shard":
        print(shard(args.index, args.count, args.directory, tests))
        return
    logs = {str(p.relative_to(args.logs)): p.read_text(encoding="utf-8", errors="replace")
            for p in sorted(args.logs.rglob("*.log"))}
    scope = json.loads((ROOT / "tests/ci-scope.json").read_text(encoding="utf-8"))
    errors = problems(tests, logs, scope)
    for error in errors:
        print(error)
    if errors:
        sys.exit(f"FAIL: {len(errors)} of {len(tests)} tests are not covered")
    print(f"PASS: {len(tests)} tests, {sum(len(g['tests']) for g in scope['groups'])} listed exceptions")


if __name__ == "__main__":
    main()
