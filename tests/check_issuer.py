"""Offline v0.6.1 content comparison only (Python 3.11+, POSIX).

Run python3 -B tests/check_issuer.py with TESSORA_TRUST pointing to the
independent public array in a reviewer-controlled directory and
TESSORA_TRUST_SHA256 from the separate authenticated channel. Set
TESSORA_VERIFY_ROOT when an expanded edition is present to exclude it.
No arguments, output files, key generation or fallback trust sources.
"""

import base64
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

CHECKOUT = Path(__file__).resolve().parents[1]
REQUEST = CHECKOUT / "design/release-gates/Signing-request.md"
# Only the public checklist rows at 45f4203. Never a delivery pin.
ROWS_SHA256 = "d883b2c0af5d16323fa0a4e9cc9cc2a01831c152949be53735e6e0321f8812b0"
LIMIT = 1 << 20


def require(condition):
    if not condition:
        raise ValueError


def snapshot(info):
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_size <= LIMIT)
    return info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns


def read_stable(path, excluded, before):
    expected = snapshot(before)
    resolved = path.parent.resolve(strict=True) / path.name
    for root in excluded:
        require(root.is_dir() and not any(root.samefile(p) for p in resolved.parents))

    def check(stream):
        require(snapshot(os.fstat(stream.fileno())) == expected)
        require(path.resolve(strict=True) == resolved and snapshot(path.lstat()) == expected)

    # Refuse unsupported platforms instead of falling back to a following open.
    require(hasattr(os, "O_NOFOLLOW") and hasattr(os, "O_NONBLOCK"))
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with open(resolved, "rb", buffering=0, opener=lambda name, _: os.open(name, flags)) as stream:
        check(stream)
        raw = stream.read(LIMIT + 1)
        check(stream)
        require(len(raw) == before.st_size)
        return raw


def checklist():
    raw = read_stable(REQUEST, (), REQUEST.lstat())
    _, rows = raw.replace(b"\r\n", b"\n").split(b"|---|---|---|---|---|\n")
    require(hashlib.sha256(rows).hexdigest() == ROWS_SHA256)
    result = {}
    for row in rows.decode("ascii").splitlines():
        kid, purpose, use, _, digest = row[2:-2].split(" | ")
        result[kid] = purpose, use, digest
    require(len(result) == 23)
    return result


def unique_object(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs))
    return obj


def compare(raw, expected):
    entries = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_object)
    require(isinstance(entries, list) and len(entries) == len(expected))
    remaining = expected.copy()
    for key in entries:
        require(isinstance(key, dict) and all(isinstance(v, str) for v in key.values()))
        kid = key.get("kid")
        require(kid in remaining)
        purpose, use, digest = remaining.pop(kid)
        fields = {"kid": kid, "typ": purpose, "alg": "EdDSA", "kty": "OKP", "crv": "Ed25519"}
        if use != "-":
            fields["use"] = use
        x = key.get("x", "")
        require(key == {**fields, "x": x} and re.fullmatch(r"[A-Za-z0-9_-]{43}", x))
        public = base64.urlsafe_b64decode(x + "=")
        require(base64.urlsafe_b64encode(public).decode("ascii") == x + "=")
        # JCS for this closed vocabulary of ASCII names and string values.
        canonical = json.dumps(key, sort_keys=True, separators=(",", ":")).encode("ascii")
        require(hashlib.sha256(canonical).hexdigest() == digest)


def main():
    path = os.getenv("TESSORA_TRUST")
    pin = os.getenv("TESSORA_TRUST_SHA256")
    edition = os.getenv("TESSORA_VERIFY_ROOT")
    try:
        if not path or not pin:
            raise FileNotFoundError
        require(re.fullmatch("[0-9a-f]{64}", pin))
        require(os.name == "posix" and not path.endswith(("/", "/.")))
        path = Path(path)
        before = path.lstat()
    except FileNotFoundError:
        print("BLOCKED independent file and separate pin required")
        return 2
    except (OSError, ValueError):
        print("FAIL invalid input")
        return 1

    try:
        excluded = [CHECKOUT]
        if edition:
            root = Path(edition).resolve(strict=True)
            excluded.append(root.parent if (root.parent / "START-HERE.md").exists() else root)
        raw = read_stable(path, excluded, before)
        require(hashlib.sha256(raw).hexdigest() == pin)
        compare(raw, checklist())
    except (OSError, ValueError, RuntimeError):
        # Never echo parser errors, filenames, pins or supplied fields.
        print("FAIL unsafe input, pin, checklist or binding mismatch")
        return 1
    print("MATCH content only. Authenticate both channels manually and run "
          "Go verify signatures. No release approval.")
    return 0


if __name__ == "__main__":
    if len(sys.argv) != 1:
        sys.exit("FAIL use TESSORA_TRUST and TESSORA_TRUST_SHA256 only")
    sys.exit(main())
