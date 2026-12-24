"""Build the unsigned delta with python3 -B tests/build_063.py NEW.zip.

The predecessor is pinned. The two new member digests establish consistency
with the supplied descriptor only. Independent approval and attestation of
that descriptor remain external to the archive.
"""
import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import stat
import zipfile

ROOT = Path(__file__).resolve().parents[1] / "profiles" / "edition-0.6.3"
PREDECESSOR_SHA256 = "c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba"
NEW_MEMBERS = ("registry.json", "envelopes.json")
DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW


@contextmanager
def open_directory(path, parent=None):
    fd = os.open(path, DIRECTORY, dir_fd=parent)
    try:
        yield fd
    finally:
        os.close(fd)


def unique_object(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate JSON key")
    return obj


def invalid_constant(value):
    raise ValueError("non-finite JSON constant")


def parse(data):
    return json.loads(data.decode("utf-8"), object_pairs_hook=unique_object,
                      parse_constant=invalid_constant)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read_file(directory, name):
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError(f"unsafe member: {name}")
        return stream.read()


def read_tree(directory, names):
    # Only descend through names from the pinned predecessor or fixed additions.
    children = {name.partition("/")[0] for name in names}
    if set(os.listdir(directory)) != children:
        raise ValueError("unexpected or missing edition entries")
    files = {}
    for child in sorted(children):
        if child in names:
            files[child] = read_file(directory, child)
            continue
        prefix = child + "/"
        nested = {name[len(prefix):] for name in names if name.startswith(prefix)}
        with open_directory(child, directory) as fd:
            for name, data in read_tree(fd, nested).items():
                files[prefix + name] = data
    return files


def snapshot(root):
    with open_directory(root.parent) as profiles:
        with open_directory("edition-0.6.2", profiles) as old:
            descriptor = read_file(old, "edition.json")
            if digest(descriptor) != PREDECESSOR_SHA256:
                raise ValueError("predecessor manifest drift")
            previous = parse(descriptor)
            names = set(previous["members"]) | {"edition.json"}
            originals = read_tree(old, names)
        with open_directory(root.name, profiles) as current:
            files = read_tree(current, names.union(NEW_MEMBERS))

    if originals["edition.json"] != descriptor:
        raise ValueError("predecessor manifest changed during read")
    for name, pin in previous["members"].items():
        if digest(originals[name]) != pin or files[name] != originals[name]:
            raise ValueError(f"inherited member drift: {name}")
    members = previous["members"].copy()
    for name in NEW_MEMBERS:
        parse(files[name])
        members[name] = digest(files[name])
    expected = dict(previous, edition="0.6.3", predecessorManifestSHA256=PREDECESSOR_SHA256,
                    members=members)
    if parse(files["edition.json"]) != expected:
        raise ValueError("edition manifest mismatch")
    return files


def build(root, output):
    parent = output.parent.resolve(strict=True)
    # Compare directory identities even on case-insensitive filesystems.
    for source in (root, root.with_name("edition-0.6.2")):
        if any(source.samefile(path) for path in (parent, *parent.parents)):
            raise ValueError("output must be outside both editions")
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
    except (OSError, ValueError, RecursionError) as error:
        parser.error(str(error))
