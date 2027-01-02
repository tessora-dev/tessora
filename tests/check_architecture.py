"""Block new architecture drift. tests/architecture.json lists today's exceptions.

1. Every internal package is linked into at least one binary under cmd/.
2. Platform code (cmd, internal, sdk, contracts) does not import examples/.
3. The worker, its SDK and the Runtime do not call the control API over HTTP.
   Reported only, until phase 2 ends.
4. Layers of ADR 008. A core package does not import a module (BPM, AI), and a
   module does not import the other. A command composes the parts, so it may
   import both. An import rule does not see SQL, so every platform file that
   names a table of a module it is not part of is listed, with the tables.

5. The gate of phase 3a runs on a composition that links neither module. Each
   package listed under layers.alone links none, with its test files. An entry
   with build tags is that build of the package: cmd/control with the tag
   "core" is the control plane of the core alone.

An exception that no longer applies is an error too, so the list only shrinks.
Outside rule 5, test files are not checked: they may use the example fixtures.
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
SOURCES = ("cmd", "internal", "sdk", "contracts")
# A table name built at run time, as in "FROM wf."+table.
BUILT = re.compile(r'\bwf\."\s*\+')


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


def owner(path, layers):
    """The module that a package or a file belongs to, or None for the core."""
    for module, entry in layers["modules"].items():
        if any(path == package or path.startswith(package + "/") for package in entry["packages"]):
            return module
    return None


def layering(found, named, layers, created=None):
    """Problems under rule 4. `named` maps a file to the module tables it names."""
    crossing = set()
    for name, (command, direct, _) in found.items():
        mine = owner(name, layers)
        if not name.startswith(PLATFORM) or (command and mine is None):
            continue
        crossing |= {f"{name} -> {used}" for used in direct if owner(used, layers) not in (None, mine)}
    errors = [f"{'a module imports the other' if owner(c.split(' -> ')[0], layers) else 'the core imports a module'}: {c}"
              for c in sorted(crossing)]
    tables = {table: module for module, entry in layers["modules"].items() for table in entry["tables"]}
    if created is not None:
        errors += [f"no migration creates the module table: {table}" for table in sorted(set(tables) - created)]
    actual = {f"{path}: wf.{table}" for path, used in named.items()
              for table in used if tables[table] != owner(path, layers)}
    listed = {f"{path}: wf.{table}" for path, used in layers["tables_named_outside"].items() for table in used}
    return errors + compare("file names a table of a module it is not part of", actual, listed)


def test_deps(package, tags=""):
    """Every package of this repository that the test binary of a package
    links, or None if the package cannot be listed or has no Go file in
    that build."""
    out = subprocess.run(["go", "list", "-test", "-deps", "-tags", tags, "./" + package], cwd=ROOT, text=True,
                         capture_output=True)
    linked = {line.split(" ")[0].removeprefix(MODULE) for line in out.stdout.splitlines() if line.startswith(MODULE)}
    if out.returncode or package not in linked:
        return None
    return linked


def alone(layers, deps=test_deps):
    """Problems under rule 5. An entry is a package, or a package with the
    build tags of the build that is meant."""
    errors = []
    for entry in layers.get("alone", []):
        package, tags = (entry, "") if isinstance(entry, str) else (entry["package"], entry["tags"])
        name = package + (f" with -tags {tags}" if tags else "")
        linked = deps(package, tags)
        if linked is None:
            errors.append(f"a package that must link no module cannot be listed: {name}")
            continue
        errors += [f"a package that must link no module links one: {name} -> {used}"
                   for used in sorted(linked) if owner(used, layers)]
        if tags:
            # The tag must be what keeps the module out. If the build without
            # it links none either, the entry no longer says anything.
            plain = deps(package, "")
            if plain is not None and not any(owner(used, layers) for used in plain):
                errors.append(f"the build tags of an entry change nothing: {name}")
    return errors


def named_tables(layers, root=ROOT):
    """Map each platform Go file to the module tables its source names."""
    tables = sorted({t for entry in layers["modules"].values() for t in entry["tables"]}, key=len, reverse=True)
    names = "|".join(map(re.escape, tables))
    direct, literal, found = re.compile(rf"\bwf\.({names})\b"), re.compile(rf'"({names})"'), {}
    for directory in SOURCES:
        for path in sorted((root / directory).rglob("*.go")):
            if path.name.endswith("_test.go"):
                continue
            text = path.read_text(encoding="utf-8")
            used = set(direct.findall(text)) | (set(literal.findall(text)) if BUILT.search(text) else set())
            if used:
                found[path.relative_to(root).as_posix()] = used
    return found


def created_tables():
    statement = re.compile(r"(?i)\bcreate\s+table\s+(?:if\s+not\s+exists\s+)?(?:wf\.)?(\w+)")
    return {name for path in (ROOT / "migrations").glob("*.sql")
            for name in statement.findall(path.read_text(encoding="utf-8"))}


def worker_calls():
    return [f"{path.relative_to(ROOT)}:{number}" for directory in WORKER
            for path in sorted((ROOT / directory).glob("*.go")) if not path.name.endswith("_test.go")
            for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1)
            if CONTROL_API.search(line)]


def main():
    rules = json.loads((ROOT / "tests/architecture.json").read_text(encoding="utf-8"))
    calls = worker_calls()
    found, layers = packages(), rules["layers"]
    errors = problems(found, calls, rules) + layering(found, named_tables(layers), layers, created_tables())
    errors += alone(layers)
    for error in errors:
        print(error)
    if errors:
        sys.exit(1)
    print(f"PASS: architecture, {len(rules['unlinked'])} unlinked packages and "
          f"{sum(len(e['imports']) for e in rules['example_imports'].values())} example imports listed, "
          f"{len(layers['tables_named_outside'])} files that name a module's table")
    if not rules["worker_http"]["enforced"]:
        print("Not enforced until phase 2 ends: worker HTTP calls at " + ", ".join(calls))


if __name__ == "__main__":
    main()
