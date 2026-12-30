"""Rebuild the v0.6.1 archive from spec/tessora-0.6.1 for the edition verifier tests.

Usage: python3 -B tests/spec_archive.py NEW.zip. The original ZIP is not kept in the
repository. It holds the same files with fixed metadata, so the result is byte for
byte the pinned archive, and anything else is an error. This shows the tree matches
the pin. It does not authenticate where the original came from.
"""
import hashlib
import io
from pathlib import Path
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PIN = "a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a"


def build(tree):
    raw = io.BytesIO()
    with zipfile.ZipFile(raw, "w") as archive:
        for path in sorted((p for p in tree.rglob("*") if p.is_file()),
                           key=lambda p: p.relative_to(tree).as_posix()):
            entry = zipfile.ZipInfo(f"{tree.name}/{path.relative_to(tree).as_posix()}", (2026, 12, 20, 0, 0, 0))
            entry.external_attr = 0o100644 << 16
            entry.create_system = 3
            archive.writestr(entry, path.read_bytes(), zipfile.ZIP_DEFLATED, 6)
    return raw.getvalue()


if __name__ == "__main__":
    data = build(ROOT / "spec/tessora-0.6.1")
    if hashlib.sha256(data).hexdigest() != PIN:
        sys.exit("FAIL: the rebuilt archive differs from the pinned v0.6.1 ZIP")
    with open(sys.argv[1], "xb") as output:
        output.write(data)
    print("PASS: v0.6.1 archive", PIN)
