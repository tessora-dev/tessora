"""Build the unsigned 0.6.2 delta with python3 tests/build_candidate.py NEW.zip.

All other inputs inherit directly from the pinned 0.6.1 ZIP. ADR 001 makes
the history-v1 schedule and matrix normative for this edition. ADR 002
selects the legacy-supported-v2 document as its client contract.
"""
import argparse
import hashlib
import json
from pathlib import Path
import stat
import zipfile

ROOT = Path(__file__).resolve().parents[1] / "profiles" / "edition-0.6.2"
EDITION_SHA256 = "c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba"


def read_member(path, digest):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise ValueError(f"unsafe member: {path}")
    data = path.read_bytes()
    if hashlib.sha256(data).hexdigest() != digest:
        raise ValueError(f"digest mismatch: {path}")
    return data


def snapshot(root):
    if not stat.S_ISDIR(root.lstat().st_mode):
        raise ValueError(f"unsafe directory: {root}")
    edition = read_member(root / "edition.json", EDITION_SHA256)
    members = json.loads(edition)["members"]
    files = {"edition.json": edition}
    # Walk only directories named by the pinned manifest, checking each
    # level before reading descendants. Reject even empty extra directories.
    expected = {Path(name) for name in [*members, "edition.json"]}
    directories = {parent for path in expected for parent in path.parents}
    for directory in sorted(directories):
        path = root / directory
        if not stat.S_ISDIR(path.lstat().st_mode):
            raise ValueError(f"unsafe directory: {path}")
        children = {p.name for p in expected | directories if p.parent == directory and p.name}
        if {p.name for p in path.iterdir()} != children:
            raise ValueError(f"unexpected or missing entries in {path}")
    for name, digest in members.items():
        files[name] = read_member(root / name, digest)
    return files


def build(root, output):
    if output.resolve().is_relative_to(root.resolve()):
        raise ValueError("output must be outside the edition directory")
    files = snapshot(root)
    with output.open("xb") as stream, zipfile.ZipFile(stream, "w") as archive:
        for name, data in sorted(files.items()):
            entry = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = (stat.S_IFREG | 0o644) << 16
            archive.writestr(entry, data)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    try:
        build(ROOT, args.output)
    except (OSError, ValueError) as error:
        parser.error(str(error))
