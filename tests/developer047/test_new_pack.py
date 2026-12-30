"""Unit and offline build tests for tests/developer047/new_pack.py."""

from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import zipfile

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
SCRIPT = HERE / "new_pack.py"

sys.path.insert(0, str(HERE))
import new_pack
import intake

SAMPLE_GO_MOD = (
    "module developer.invalid/inspection\n"
    "\n"
    "go 1.24.0\n"
    "\n"
    "require example.com/tessora v0.0.0\n"
    "\n"
    "require filippo.io/edwards25519 v1.2.0 // indirect\n"
    "\n"
    "replace example.com/tessora => ../sdk\n"
)
SAMPLE_GO_SUM = (
    "filippo.io/edwards25519 v1.2.0 h1:examplehash1=\n"
    "filippo.io/edwards25519 v1.2.0/go.mod h1:examplehash2=\n"
)


def make_standalone_kit(root: Path) -> Path:
    kit = root / "kit"
    (kit / "inspection").mkdir(parents=True)
    (kit / "sdk").mkdir()
    for name in ("check.py", "Dockerfile", "SDK.sha256"):
        (kit / name).write_bytes(b"fixture")
    (kit / "inspection/go.mod").write_text(SAMPLE_GO_MOD, encoding="utf-8")
    (kit / "inspection/go.sum").write_text(SAMPLE_GO_SUM, encoding="utf-8")
    shutil.copyfile(SCRIPT, kit / "new_pack.py")
    return kit


class NewPackUnitTests(unittest.TestCase):
    def test_cli_creates_exact_five_files_without_repo(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            kit = make_standalone_kit(Path(tmp))
            proc = subprocess.run(
                [sys.executable, "-B", "new_pack.py", "sample_pack_1"],
                cwd=kit,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "created sample_pack_1")

            out = kit / "sample_pack_1"
            self.assertTrue(out.is_dir() and not out.is_symlink())
            names = sorted(p.name for p in out.iterdir())
            self.assertEqual(
                names,
                ["go.mod", "go.sum", "main.go", "vectors.json", "workflow.yaml"],
            )
            for p in out.iterdir():
                self.assertTrue(p.is_file() and not p.is_symlink())

            expected_mod = SAMPLE_GO_MOD.replace(
                "module developer.invalid/inspection",
                "module developer.invalid/sample_pack_1",
                1,
            ).encode("utf-8")
            self.assertEqual((out / "go.mod").read_bytes(), expected_mod)
            self.assertEqual((out / "go.sum").read_bytes(), SAMPLE_GO_SUM.encode("utf-8"))

            vectors = json.loads((out / "vectors.json").read_text(encoding="utf-8"))
            self.assertEqual(set(vectors.keys()), {"input", "1.0.0", "1.1.0"})
            self.assertNotEqual(vectors["1.0.0"], vectors["1.1.0"])
            self.assertIsInstance(vectors["input"]["item"], str)
            self.assertIsInstance(vectors["input"]["flagged"], bool)
            self.assertIsInstance(vectors["input"]["strict"], bool)
            self.assertIsInstance(vectors["1.0.0"]["accepted"], bool)
            self.assertIsInstance(vectors["1.1.0"]["accepted"], bool)

            workflow = (out / "workflow.yaml").read_text(encoding="utf-8")
            self.assertIn('name: "sample_pack_1"\n', workflow)
            self.assertIn("uses: sample_pack_1.evaluate@1.0.0\n", workflow)

            gofmt = subprocess.run(
                ["gofmt", "-d", str(out / "main.go")],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertEqual(gofmt.stdout, "")

    def test_rejects_reserved_and_invalid_pack_ids(self) -> None:
        bad_ids = [
            "sdk",
            "text",
            "lab",
            "agent",
            "effect",
            "inspection",
            "classification", "gateway", "accepted", "procurement", "maintenance",
            "",
            "Upper",
            "1digit",
            "_lead",
            "has-dash",
            "has.dot",
            "../escape",
            "sub/dir",
            "sub\\dir",
            "space ",
            "a" * 32,
        ]
        with tempfile.TemporaryDirectory() as tmp:
            kit = make_standalone_kit(Path(tmp))
            for bad in bad_ids:
                with self.subTest(pack_id=bad):
                    with self.assertRaises(ValueError):
                        new_pack.create_pack(bad, kit)
            self.assertEqual(
                sorted(p.name for p in kit.iterdir()),
                ["Dockerfile", "SDK.sha256", "check.py", "inspection", "new_pack.py", "sdk"],
            )

    def test_accepts_boundary_length_pack_id(self) -> None:
        pack_id = "a" + "0" * 30  # length 31 (maximum allowed)
        with tempfile.TemporaryDirectory() as tmp:
            kit = make_standalone_kit(Path(tmp))
            out = new_pack.create_pack(pack_id, kit)
            self.assertEqual(out, kit / pack_id)
            self.assertTrue((out / "main.go").is_file())

    def test_rejects_overwrite_and_symlinks(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            kit = make_standalone_kit(root)
            outside = root / "outside"
            outside.mkdir()

            # Existing directory cannot be overwritten.
            existing = kit / "taken"
            existing.mkdir()
            marker = existing / "keep.txt"
            marker.write_text("keep", encoding="utf-8")
            with self.assertRaises(ValueError):
                new_pack.create_pack("taken", kit)
            self.assertEqual(marker.read_text(encoding="utf-8"), "keep")

            # Existing regular file cannot be overwritten.
            (kit / "asfile").write_text("stay", encoding="utf-8")
            with self.assertRaises(ValueError):
                new_pack.create_pack("asfile", kit)
            self.assertEqual((kit / "asfile").read_text(encoding="utf-8"), "stay")

            # Symlink to existing dir and dangling symlink both rejected.
            (kit / "linkdir").symlink_to(outside)
            with self.assertRaises(ValueError):
                new_pack.create_pack("linkdir", kit)
            self.assertEqual(list(outside.iterdir()), [])

            (kit / "dangling").symlink_to(root / "missing_target")
            with self.assertRaises(ValueError):
                new_pack.create_pack("dangling", kit)
            self.assertFalse((root / "missing_target").exists())

            # Symlinked kit root rejected.
            kit_link = root / "kit_link"
            kit_link.symlink_to(kit)
            with self.assertRaises(ValueError):
                new_pack.create_pack("valid_one", kit_link)

            # Symlinked sdk rejected.
            (kit / "sdk").rmdir()
            with self.assertRaises(ValueError):
                new_pack.create_pack("missing_sdk", kit)
            (kit / "sdk").symlink_to(outside)
            with self.assertRaises(ValueError):
                new_pack.create_pack("valid_two", kit)
            (kit / "sdk").unlink()
            (kit / "sdk").mkdir()

            # Symlinked inspection/go.mod rejected.
            real_mod = root / "real.mod"
            real_mod.write_text(SAMPLE_GO_MOD, encoding="utf-8")
            (kit / "inspection/go.mod").unlink()
            (kit / "inspection/go.mod").symlink_to(real_mod)
            with self.assertRaises(ValueError):
                new_pack.create_pack("valid_three", kit)

            # Symlinked inspection/go.sum rejected.
            (kit / "inspection/go.mod").unlink()
            (kit / "inspection/go.mod").write_text(SAMPLE_GO_MOD, encoding="utf-8")
            real_sum = root / "real.sum"
            real_sum.write_text(SAMPLE_GO_SUM, encoding="utf-8")
            (kit / "inspection/go.sum").unlink()
            (kit / "inspection/go.sum").symlink_to(real_sum)
            with self.assertRaises(ValueError):
                new_pack.create_pack("valid_four", kit)

            # Symlinked inspection dir rejected.
            real_insp = root / "real_inspection"
            shutil.copytree(kit / "inspection", real_insp, symlinks=False)
            shutil.rmtree(kit / "inspection")
            (kit / "inspection").symlink_to(real_insp)
            with self.assertRaises(ValueError):
                new_pack.create_pack("valid_five", kit)

    def test_incomplete_kit(self):
        for missing in ("check.py", "Dockerfile", "SDK.sha256", "sdk"):
            with self.subTest(missing=missing), tempfile.TemporaryDirectory() as tmp:
                kit = make_standalone_kit(Path(tmp))
                if missing == "sdk":
                    (kit / missing).rmdir()
                    (kit / missing).touch()
                else:
                    (kit / missing).unlink()
                with self.assertRaises(ValueError):
                    new_pack.create_pack("incomplete", kit)
                self.assertFalse((kit / "incomplete").exists())

    def test_rejects_broken_template_files(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            kit = make_standalone_kit(Path(tmp))
            (kit / "inspection/go.mod").write_text(
                "module developer.invalid/other\n\ngo 1.24.0\n",
                encoding="utf-8",
            )
            with self.assertRaises(ValueError):
                new_pack.create_pack("broken_mod", kit)
            self.assertFalse((kit / "broken_mod").exists())

            (kit / "inspection/go.mod").write_text(SAMPLE_GO_MOD, encoding="utf-8")
            (kit / "inspection/go.sum").unlink()
            with self.assertRaises(ValueError):
                new_pack.create_pack("missing_sum", kit)
            self.assertFalse((kit / "missing_sum").exists())

    def test_cli_usage_and_error_exit_codes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            kit = make_standalone_kit(Path(tmp))
            for args, want_rc in (([], 2), (["a", "b"], 2), (["sdk"], 1)):
                proc = subprocess.run(
                    [sys.executable, "-B", "new_pack.py", *args],
                    cwd=kit,
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(proc.returncode, want_rc)
                self.assertEqual(proc.stdout, "")
                self.assertNotEqual(proc.stderr.strip(), "")

    def test_exported_kit_offline_check_builds_generated_pack(self) -> None:
        exporter = HERE / "preview.py"
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            kit_zip = work / "kit.zip"
            offline_env = os.environ | {
                "GOPROXY": "off",
                "GONOPROXY": "none",
                "GOTOOLCHAIN": "local",
                "GOWORK": "off",
            }
            subprocess.run(
                [sys.executable, "-B", str(exporter), "export", str(kit_zip)],
                cwd=REPO,
                env=offline_env,
                check=True,
                capture_output=True,
                text=True,
            )
            author = work / "author"
            with zipfile.ZipFile(kit_zip) as zf:
                zf.extractall(author)
            self.assertTrue((author / "START.md").is_file())
            self.assertEqual((author / "new_pack.py").read_bytes(), SCRIPT.read_bytes())

            init = subprocess.run(
                [sys.executable, "-B", "new_pack.py", "custom_check"],
                cwd=author,
                env={"PATH": os.environ["PATH"], "HOME": str(work)},
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(init.returncode, 0, init.stderr)

            built = work / "custom_out"
            check_proc = subprocess.run(
                [sys.executable, "-B", "check.py", "custom_check", str(built)],
                cwd=author,
                env={"PATH": os.environ["PATH"], "HOME": str(work)},
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(check_proc.returncode, 0, check_proc.stderr)
            _, reviewed = intake.inspect_source(author, "custom_check", built / "source.zip")
            for file in intake.TASK_FILES:
                self.assertEqual(reviewed["custom_check/" + file], (author / "custom_check" / file).read_bytes())
            self.assertIn("custom_check contract and Linux build passed", check_proc.stdout)
            self.assertNotEqual(
                (built / "task-1.0.0").read_bytes(),
                (built / "task-1.1.0").read_bytes(),
            )


if __name__ == "__main__":
    unittest.main()
