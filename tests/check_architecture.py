"""Block new architecture drift. tests/architecture.json lists today's exceptions.

1. Every internal package is linked into at least one binary under cmd/.
2. Platform code (cmd, internal, sdk, contracts) does not import examples/.
3. The worker, its SDK and the Runtime do not call the control API over HTTP.
   Reported only, until phase 2 ends.

An exception that no longer applies is an error too, so the list only shrinks.
Test files are not checked: they may use the example fixtures.
"""
import json
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
MODULE = "example.com/tessora/"
PLATFORM = ("cmd/", "internal/", "sdk/", "contracts")
WORKER = ("cmd/worker", "cmd/runtime", "internal/runtime", "sdk/go")
CONTROL_API = re.compile(r"\bAPI\s*\+")


def packages():
    """Map each package to (is a command, direct imports, all dependencies)."""
    raw = subprocess.check_output(["go", "list", "-json=ImportPath,Name,Imports,Deps", "./..."],
                                  cwd=ROOT, text=True)
    decoder, found, at = json.JSONDecoder(), {}, 0
    while at < len(raw.rstrip()):
        entry, at = decoder.raw_decode(raw, at)
        at += len(raw[at:]) - len(raw[at:].lstrip())
        local = [{p.removeprefix(MODULE) for p in entry.get(key) or [] if p.startswith(MODULE)}
                 for key in ("Imports", "Deps")]
        found[entry["ImportPath"].removeprefix(MODULE)] = (entry["Name"] == "main", *local)
    return found


def compare(kind, actual, listed):
    return ([f"{kind}: {item}" for item in sorted(actual - listed)]
            + [f"remove the exception, no longer true: {kind}: {item}" for item in sorted(listed - actual)])


def problems(found, http_calls, rules):
    linked = set()
    for name, (command, _, deps) in found.items():
        if command and name.startswith("cmd/") and name not in rules["fixture_binaries"]:
            linked |= deps
    unlinked = {n for n in found if n.startswith("internal/")} - linked
    errors = compare("internal package linked into no binary", unlinked, set(rules["unlinked"]))
    imports = {f"{name} -> {used}" for name, (_, direct, _) in found.items()
               if name.startswith(PLATFORM) for used in direct if used.split("/")[0] == "examples"}
    listed = {f"{name} -> {used}" for name, entry in rules["example_imports"].items()
              for used in entry["imports"]}
    errors += compare("platform imports an example", imports, listed)
    if rules["worker_http"]["enforced"]:
        errors += [f"worker calls the control API over HTTP: {call}" for call in http_calls]
    return errors


def worker_calls():
    return [f"{path.relative_to(ROOT)}:{number}" for directory in WORKER
            for path in sorted((ROOT / directory).glob("*.go")) if not path.name.endswith("_test.go")
            for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1)
            if CONTROL_API.search(line)]


def main():
    rules = json.loads((ROOT / "tests/architecture.json").read_text(encoding="utf-8"))
    calls = worker_calls()
    errors = problems(packages(), calls, rules)
    for error in errors:
        print(error)
    if errors:
        sys.exit(1)
    print(f"PASS: architecture, {len(rules['unlinked'])} unlinked packages and "
          f"{sum(len(e['imports']) for e in rules['example_imports'].values())} example imports listed")
    if not rules["worker_http"]["enforced"]:
        print("Not enforced until phase 2 ends: worker HTTP calls at " + ", ".join(calls))


if __name__ == "__main__":
    main()
