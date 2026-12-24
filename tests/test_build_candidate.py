"""Offline byte and rejection checks for the unsigned edition delta."""
import hashlib
import json
from pathlib import Path
import shutil
import tempfile
import unittest
import zipfile

from build_candidate import ROOT, build

SCHEDULE = "acceptance/schedules/history-publish-lost.json"
MATRIX = "acceptance/golden-matrix.json"
CLIENT = "client.openapi.json"


class CandidateTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = shutil.copytree(ROOT, Path(tmp.name) / "edition")
        self.output = Path(tmp.name) / "candidate.zip"

    def test_rebuild_and_sources(self):
        build(ROOT, self.output)
        other = self.output.with_name("second.zip")
        build(self.root, other)
        self.assertEqual(self.output.read_bytes(), other.read_bytes())
        profiles = ROOT.parent
        sources = {
            SCHEDULE: profiles / "history-v1" / SCHEDULE,
            MATRIX: profiles / "history-v1" / MATRIX,
            CLIENT: profiles / "legacy-supported-v2.openapi.json",
        }
        with zipfile.ZipFile(other) as archive:
            self.assertEqual(archive.namelist(), sorted([*sources, "edition.json"]))
            self.assertEqual(archive.read("edition.json"), (ROOT / "edition.json").read_bytes())
            manifest = json.loads(archive.read("edition.json"))
            self.assertEqual(manifest["edition"], "0.6.2")
            self.assertEqual(manifest["parentSha256"],
                             "a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a")
            self.assertEqual(manifest["parentManifestSHA256"],
                             "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e")
            self.assertEqual(set(manifest["members"]), set(sources))
            for name, source in sources.items():
                data = source.read_bytes()
                self.assertEqual(archive.read(name), data)
                self.assertEqual(manifest["members"][name], hashlib.sha256(data).hexdigest())

    def rejected(self):
        with self.assertRaises((ValueError, OSError)):
            build(self.root, self.output)
        self.assertFalse(self.output.exists())

    def test_drift_even_with_updated_manifest(self):
        (self.root / CLIENT).write_bytes(b"{}")
        self.rejected()
        path = self.root / "edition.json"
        manifest = json.loads(path.read_bytes())
        manifest["members"][CLIENT] = hashlib.sha256(b"{}").hexdigest()
        path.write_text(json.dumps(manifest, indent=2) + "\n")
        self.rejected()

    def test_extra_and_missing(self):
        (self.root / "acceptance/extra").mkdir()
        self.rejected()
        (self.root / "acceptance/extra").rmdir()
        (self.root / ".extra").touch()
        self.rejected()
        (self.root / ".extra").unlink()
        (self.root / SCHEDULE).unlink()
        self.rejected()

    def test_links_even_with_identical_bytes(self):
        for name in [CLIENT, "edition.json", "acceptance/schedules", "."]:
            with self.subTest(name=name):
                path = self.root / name
                saved = path.rename(self.output.with_name("saved"))
                path.symlink_to(saved, target_is_directory=saved.is_dir())
                self.rejected()
                path.unlink()
                saved.rename(path)
        self.output.with_name("alias").hardlink_to(self.root / MATRIX)
        self.rejected()

    def test_output_protection(self):
        self.output.write_bytes(b"keep")
        with self.assertRaises(FileExistsError):
            build(self.root, self.output)
        self.assertEqual(self.output.read_bytes(), b"keep")
        with self.assertRaises(ValueError):
            build(self.root, self.root / "extra.zip")
        self.output.unlink()
        self.output.symlink_to(self.root.parent / "missing")
        with self.assertRaises(FileExistsError):
            build(self.root, self.output)
        self.assertFalse(self.output.exists())


if __name__ == "__main__":
    unittest.main()
