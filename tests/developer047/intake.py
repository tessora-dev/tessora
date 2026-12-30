"""Inspect a pure-task submission as data. Never extract or execute archive paths."""
import hashlib
import io
import json
import stat
import zipfile

from new_pack import validate_pack_id

MAX_ARCHIVE = 1 << 20
MAX_FILE = 256 << 10
TASK_FILES = ("main.go", "vectors.json", "workflow.yaml")


def fixed_inputs(kit, name):
    validate_pack_id(name)
    ref = {p.relative_to(kit).as_posix(): p.read_bytes()
           for p in (kit / "sdk").rglob("*") if p.is_file()}
    for file in ("check.py", "Dockerfile", "SDK.sha256"):
        ref[file] = (kit / file).read_bytes()
    ref[name + "/go.mod"] = (kit / "inspection/go.mod").read_bytes().replace(
        b"developer.invalid/inspection", b"developer.invalid/" + name.encode(), 1)
    ref[name + "/go.sum"] = (kit / "inspection/go.sum").read_bytes()
    return ref


def unique(items):
    obj = dict(items)
    if len(obj) != len(items):
        raise ValueError("duplicate JSON key")
    return obj


def validate_vectors(raw):
    # The offline checker accepts a UTF-8 BOM. Go's JSON reader rejects it.
    if raw.startswith(b"\xef\xbb\xbf"):
        raise ValueError("save vectors.json as UTF-8 without a BOM")
    vectors = json.loads(raw.decode(), object_pairs_hook=unique)
    if not isinstance(vectors, dict) or set(vectors) != {"input", "1.0.0", "1.1.0"}:
        raise ValueError("expected input and two result vectors")
    for row in vectors.values():
        if not isinstance(row, dict) or not 1 <= len(row) <= 32:
            raise ValueError("expected a flat vector")
        for value in row.values():
            if type(value) is not bool and not (isinstance(value, str) and value and "\0" not in value):
                raise ValueError("invalid vector value")
    if vectors["1.0.0"] == vectors["1.1.0"]:
        raise ValueError("preview needs a vector distinguishing the two editions")


def inspect_source(kit, name, source, pin=None):
    trusted = fixed_inputs(kit, name)
    if source.is_symlink() or not source.is_file():
        raise ValueError("expected a regular source archive")
    with source.open("rb") as f:
        raw = f.read(MAX_ARCHIVE + 1)
    if len(raw) > MAX_ARCHIVE:
        raise ValueError("oversized source archive")
    digest = hashlib.sha256(raw).hexdigest()
    if pin is not None and digest != pin:
        raise ValueError("source differs from reviewed digest")
    expected = set(trusted) | {name + "/" + file for file in TASK_FILES}
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        if len(z.infolist()) != len(expected) or set(z.namelist()) != expected:
            raise ValueError("unexpected, duplicate or missing source entries")
        content = {}
        for entry in z.infolist():
            if (entry.orig_filename != entry.filename or entry.flag_bits & 1
                    or not stat.S_ISREG(entry.external_attr >> 16)
                    or entry.compress_type != zipfile.ZIP_DEFLATED
                    or entry.file_size > MAX_FILE):
                raise ValueError("invalid source entry")
            with z.open(entry) as f:
                value = f.read(MAX_FILE + 1)
            if len(value) != entry.file_size or not value:
                raise ValueError("invalid source size")
            if entry.filename in trusted and value != trusted[entry.filename]:
                raise ValueError("untrusted SDK, module or recipe")
            content[entry.filename] = value
    validate_vectors(content[name + "/vectors.json"])
    return digest, content


def materialize(content, destination):
    # Only names enumerated by fixed_inputs and TASK_FILES reach this step.
    destination.mkdir(mode=0o700)
    for rel, data in content.items():
        target = destination / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        with target.open("xb") as f:
            f.write(data)
