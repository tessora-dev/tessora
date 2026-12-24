"""Offline tests using temporary editions and synthetic public inputs."""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import zipfile

from build_063 import ROOT, build


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class ReissueTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
        profiles = self.base / "profiles"
        self.old = shutil.copytree(ROOT.with_name("edition-0.6.2"), profiles / "edition-0.6.2")
        self.root = shutil.copytree(self.old, profiles / "edition-0.6.3")
        self.output = self.base / "new.zip"
        self.path = self.root / "edition.json"
        self.manifest = json.loads(self.path.read_bytes())
        self.manifest["edition"] = "0.6.3"
        self.manifest["predecessorManifestSHA256"] = sha(self.old / "edition.json")
        for name, data in [("registry.json", b'[{"kid":"test"}]\n'),
                           ("envelopes.json", b'{"fixtures":[]}\n')]:
            self.replace(name, data)

    def save(self):
        self.path.write_text(json.dumps(self.manifest, indent=2) + "\n")

    def replace(self, name, data):
        path = self.root / name
        path.write_bytes(data)
        self.manifest["members"][name] = sha(path)
        self.save()

    def rejected(self):
        with self.assertRaises((ValueError, OSError)):
            build(self.root, self.output)
        self.assertFalse(self.output.exists())

    def test_cli_and_rebuild(self):
        scripts = self.base / "tests"
        scripts.mkdir()
        shutil.copy(Path(__file__).with_name("build_063.py"), scripts)
        subprocess.run([sys.executable, "-B", "tests/build_063.py", "new.zip"],
                       cwd=self.base, check=True)
        other = self.base / "second.zip"
        self.path.touch()
        build(self.root, other)
        self.assertEqual(self.output.read_bytes(), other.read_bytes())
        with zipfile.ZipFile(other) as archive:
            names = sorted([*self.manifest["members"], "edition.json"])
            self.assertEqual(len(names), 6)
            self.assertEqual(archive.namelist(), names)
            for entry in archive.infolist():
                self.assertEqual(entry.date_time, (1980, 1, 1, 0, 0, 0))
                self.assertEqual(entry.compress_type, zipfile.ZIP_STORED)
                self.assertEqual(archive.read(entry), (self.root / entry.filename).read_bytes())

    def test_descriptor_scope(self):
        for key in ("edition", "parentSha256", "parentManifestSHA256",
                    "predecessorManifestSHA256", "members"):
            with self.subTest(key=key):
                saved = self.manifest.pop(key)
                self.save()
                self.rejected()
                self.manifest[key] = "0" * 64
                self.save()
                self.rejected()
                self.manifest[key] = saved
        self.manifest["attestation"] = "outside"
        self.save()
        self.rejected()
        del self.manifest["attestation"]
        self.manifest["members"]["../extra"] = "0" * 64
        self.save()
        self.rejected()

    def test_predecessor_pin_and_inherited_bytes(self):
        old = self.old / "edition.json"
        original = old.read_bytes()
        old.write_bytes(original + b" ")
        self.manifest["predecessorManifestSHA256"] = sha(old)
        self.save()
        self.rejected()
        old.write_bytes(original)
        self.manifest["predecessorManifestSHA256"] = sha(old)
        self.save()
        client = self.old / "client.openapi.json"
        client.write_bytes(b"{}")
        self.rejected()
        self.replace(client.name, b"{}")
        self.rejected()
        shutil.copyfile(ROOT.with_name("edition-0.6.2") / client.name, client)
        self.rejected()

    def test_new_member_drift_and_invalid_json(self):
        for name in ("registry.json", "envelopes.json"):
            path = self.root / name
            original = path.read_bytes()
            path.write_bytes(original + b" ")
            self.rejected()
            for data in (b'[{"k":1,"\\u006b":1}]', b'NaN', b'{}{}', b'\xff'):
                with self.subTest(name=name, data=data):
                    self.replace(name, data)
                    self.rejected()
            self.replace(name, original)
        self.path.write_bytes(b'{"edition":"0.6.3",' + self.path.read_bytes()[1:])
        self.rejected()

    def test_exact_trees(self):
        for root in (self.old, self.root):
            extra = root / "acceptance" / "extra"
            extra.mkdir()
            self.rejected()
            extra.rmdir()
            signature = root / "attestation.hex"
            signature.touch()
            self.rejected()
            signature.unlink()
        (self.root / "registry.json").unlink()
        self.rejected()

    def test_links(self):
        for path in (self.root.parent, self.old, self.root, self.old / "edition.json",
                     self.path, self.root / "acceptance/schedules", self.root / "registry.json"):
            with self.subTest(path=path):
                saved = path.rename(self.base / "saved")
                path.symlink_to(saved, target_is_directory=saved.is_dir())
                self.rejected()
                path.unlink()
                saved.rename(path)
        (self.base / "alias").hardlink_to(self.root / "envelopes.json")
        self.rejected()

    def test_output_protection(self):
        for root in (self.old, self.root):
            with self.assertRaises(ValueError):
                build(self.root, root / "acceptance" / "new.zip")
        alias = self.base / "alias"
        alias.symlink_to(self.old / "acceptance", target_is_directory=True)
        with self.assertRaises(ValueError):
            build(self.root, alias / "new.zip")
        self.assertFalse((alias / "new.zip").exists())
        self.output.write_bytes(b"keep")
        with self.assertRaises(FileExistsError):
            build(self.root, self.output)
        self.assertEqual(self.output.read_bytes(), b"keep")
        self.output.unlink()
        target = self.base / "absent"
        self.output.symlink_to(target)
        with self.assertRaises(FileExistsError):
            build(self.root, self.output)
        self.assertFalse(target.exists())


if __name__ == "__main__":
    unittest.main()
