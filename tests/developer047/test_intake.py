import hashlib
from pathlib import Path
import stat
import tempfile
import unittest
import warnings
import zipfile

import intake


class Intake(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.kit = root / "trusted"
        for directory in ("sdk", "inspection"):
            (self.kit / directory).mkdir(parents=True)
        self.entries = {
            "sdk/lib.go": b"trusted SDK", "check.py": b"checker", "Dockerfile": b"recipe",
            "SDK.sha256": b"pins", "demo/go.mod": b"module developer.invalid/demo\n",
            "demo/go.sum": b"checksums", "demo/main.go": b"review this source",
            "demo/workflow.yaml": b"review the workflow",
            "demo/vectors.json": b'{"input":{"x":"a"},"1.0.0":{"y":true},"1.1.0":{"y":false}}',
        }
        for entry, value in self.entries.items():
            if entry.startswith("demo/") and not entry.startswith("demo/go."):
                continue
            (self.kit / entry.replace("demo/", "inspection/")).write_bytes(
                value.replace(b"invalid/demo", b"invalid/inspection"))
        self.zip = root / "source.zip"
        self.out = root / "review"
        self.pack()

    def pack(self, extra=None, link=None):
        rows = list(self.entries.items())
        if extra:
            rows.append((extra, b"unexpected"))
        with zipfile.ZipFile(self.zip, "w") as z:
            for key, value in rows:
                entry = zipfile.ZipInfo(key)
                entry.external_attr = ((stat.S_IFLNK if link == key else stat.S_IFREG) | 0o644) << 16
                z.writestr(entry, value, compress_type=zipfile.ZIP_DEFLATED)

    def inspect(self, pin=None):
        return intake.inspect_source(self.kit, "demo", self.zip, pin)

    def test_reviewed_bytes_only(self):
        digest = hashlib.sha256(self.zip.read_bytes()).hexdigest()
        actual, content = self.inspect(digest)
        self.assertEqual((digest, self.entries), (actual, content))
        self.entries["demo/main.go"] = b"changed source"
        self.pack()
        self.assertRaisesRegex(ValueError, "digest", self.inspect, digest)
        intake.materialize(content, self.out)
        self.assertEqual((self.out / "demo/main.go").read_bytes(), b"review this source")
        self.assertRaises(FileExistsError, intake.materialize, content, self.out)

    def test_replaced_builder_inputs(self):
        for key in self.entries:
            if key.split("/")[-1] in intake.TASK_FILES:
                continue
            with self.subTest(key=key):
                original = self.entries[key]
                self.entries[key] += b"changed"
                self.pack()
                self.assertRaisesRegex(ValueError, "untrusted", self.inspect)
                self.entries[key] = original

    def test_unexpected_entries(self):
        for path in ("../escape", "/absolute", "demo/extra.go", "demo/main.go"):
            with self.subTest(path=path), warnings.catch_warnings():
                warnings.simplefilter("ignore", UserWarning)
                self.pack(extra=path)
                self.assertRaisesRegex(ValueError, "duplicate", self.inspect)
        del self.entries["demo/workflow.yaml"]
        self.pack()
        self.assertRaisesRegex(ValueError, "missing", self.inspect)

    def test_size_and_links(self):
        self.pack(link="demo/main.go")
        self.assertRaisesRegex(ValueError, "entry", self.inspect)
        self.entries["demo/main.go"] = b"a" * (intake.MAX_FILE + 1)
        self.pack()
        self.assertRaisesRegex(ValueError, "entry", self.inspect)
        self.zip.write_bytes(b"x" * (intake.MAX_ARCHIVE + 1))
        self.assertRaisesRegex(ValueError, "oversized", self.inspect)
        self.zip.unlink()
        self.zip.symlink_to(self.kit / "Dockerfile")
        self.assertRaisesRegex(ValueError, "regular", self.inspect)

    def test_vectors(self):
        base = self.entries["demo/vectors.json"]
        for bad in [b"\xef\xbb\xbf" + base, base.replace(b'true', b'false'), base.replace(b'true', b'1'),
                    base.replace(b'"x":"a"', b'"x":"a","x":"b"'), b'{}']:
            self.entries["demo/vectors.json"] = bad
            self.pack()
            self.assertRaises(ValueError, self.inspect)

    def test_invalid_name(self):
        for name in ("../user", "/abs", "sdk", "lab", "effect", "inspection", "a"*32):
            self.assertRaises(ValueError, intake.inspect_source, self.kit, name, self.zip)
