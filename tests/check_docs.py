"""Check the vendored specification and the links in maintained documents.

Offline and read-only. The specification check compares this checkout with pins
recorded here. It cannot establish where the archive came from.
"""
from hashlib import sha256
from pathlib import Path
from urllib.parse import unquote
import re
import sys

ROOT = Path(__file__).resolve().parents[1]
EDITION = ROOT / "spec/tessora-0.6.1"
# Manifest directory, SHA-256 of its SHA256SUMS, number of entries.
MANIFESTS = (
    ("", "46e2bb28e57c4351850ceceb1b94e89e72b81864d555da5eaa2f5cd04e3e80a4", 1314),
    ("spec", "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e", 1296),
    ("spec/frozen/tessora-0.4.7-errata-2",
     "e64188031d186505f4bd39aaa223f7d62803e66f41ea119effa2255fd0b8a930", 570),
)
# Documents kept current. Evidence records pin old commits and are excluded.
MAINTAINED = ("README.md", "AGENTS.md", "CHANGELOG.md", "internal/AGENTS.md",
              "spec/README.md", "design/README.md", "design/protocol.md",
              "design/extensions.md", "design/stabilization/README.md",
              "design/release-gates/ADR-005-worker-runtime-modes.md",
              "design/release-gates/ADR-006-multi-site-deployment.md",
              "design/release-gates/ADR-009-diagnostic-list.md",
              "design/runtime-contract.md", "docs/*.md")
LINK = re.compile(r"(?<!\!)\[[^\]]*\]\(([^)\s]+)\)|!\[[^\]]*\]\(([^)\s]+)\)")


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def spec_errors():
    errors = []
    listed = set()
    for sub, pin, count in MANIFESTS:
        base = EDITION / sub
        manifest = base / "SHA256SUMS"
        if not manifest.is_file():
            return [f"missing {manifest.relative_to(ROOT)}"]
        if digest(manifest) != pin:
            errors.append(f"{manifest.relative_to(ROOT)} does not match its pin")
        lines = manifest.read_text(encoding="utf-8").splitlines()
        if len(lines) != count:
            errors.append(f"{manifest.relative_to(ROOT)} has {len(lines)} entries, want {count}")
        for line in lines:
            want, name = line.split(None, 1)
            member = base / name.lstrip("*")
            listed.add(member)
            if not member.is_file() or digest(member) != want:
                errors.append(f"changed or missing {member.relative_to(ROOT)}")
    listed.add(EDITION / "SHA256SUMS")
    for path in EDITION.rglob("*"):
        if path.is_file() and path not in listed:
            errors.append(f"unlisted file {path.relative_to(ROOT)}")
    return errors


def anchors(path):
    found = set()
    for line in path.read_text(encoding="utf-8").splitlines():
        if line.startswith("#"):
            text = re.sub(r"[`*]|\[([^\]]*)\]\([^)]*\)", r"\1", line.lstrip("#").strip()).lower()
            found.add(re.sub(r"[^\w\- ]", "", text).replace(" ", "-"))
    return found


def link_errors():
    errors = []
    for pattern in MAINTAINED:
        for doc in sorted(ROOT.glob(pattern)):
            for match in LINK.finditer(doc.read_text(encoding="utf-8")):
                target = match.group(1) or match.group(2)
                if re.match(r"[a-z][a-z0-9+.-]*:", target):
                    continue
                name, _, fragment = target.partition("#")
                dest = (doc.parent / unquote(name)).resolve() if name else doc
                where = f"{doc.relative_to(ROOT)}: {target}"
                if not dest.exists():
                    errors.append(f"broken link in {where}")
                elif fragment and dest.suffix == ".md" and fragment not in anchors(dest):
                    errors.append(f"missing anchor in {where}")
    return errors


if __name__ == "__main__":
    problems = spec_errors() + link_errors()
    for problem in problems:
        print(problem)
    if problems:
        sys.exit(1)
    print("PASS: 3 specification manifests and maintained document links")
