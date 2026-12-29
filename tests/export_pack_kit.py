"""Assemble a portable source kit from an explicit public SDK allowlist."""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
root = Path(__file__).resolve().parents[1]
examples = root / "examples/pack-kit"
sys.path.insert(0, str(examples))
from check import archive, files, sums

dependency = "filippo.io/edwards25519"
version = "v1.2.0"


def export(target):
    with tempfile.TemporaryDirectory() as work:
        kit = Path(work)
        sdk = kit / "sdk"
        src = Path("sdk/go/pack")
        (sdk / src / "author").mkdir(parents=True)
        for path in ("pack.go", "release.go", "build.go", "shape.go", "pack_test.go",
                     "build_test.go", "release_test.go", "author/author.go", "author/author_test.go"):
            shutil.copyfile(root / src / path, sdk / src / path)
        (sdk / "contract").mkdir()
        for path in ("main.go", "main_test.go"):
            shutil.copyfile(examples / "contract" / path, sdk / "contract" / path)
        pins = [s for s in (root / "go.sum").read_text().splitlines()
                if s.split()[:2] in ([dependency, version], [dependency, version + "/go.mod"])]
        if len(pins) != 2:
            raise ValueError("missing dependency pins")
        (sdk / "go.mod").write_text(f"module example.com/tessora\n\ngo 1.24.0\n\nrequire {dependency} {version}\n")
        (sdk / "go.sum").write_text("\n".join(pins) + "\n")
        cache = Path(subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip())
        rel = Path(dependency) / "@v"
        proxy = sdk / "proxy" / rel
        proxy.mkdir(parents=True)
        for suffix in (".info", ".mod", ".zip"):
            name = version + suffix
            shutil.copyfile(cache / "cache/download" / rel / name, proxy / name)
        (kit / "SDK.sha256").write_text(sums(sdk))
        for name in ("inspection", "classification"):
            dst = kit / name
            dst.mkdir()
            for path in ("main.go", "workflow.yaml", "vectors.json"):
                shutil.copyfile(examples / name / path, dst / path)
            (dst / "go.mod").write_text(
                f"module developer.invalid/{name}\n\ngo 1.24.0\n\nrequire example.com/tessora v0.0.0\n\n"
                f"require {dependency} {version} // indirect\n\nreplace example.com/tessora => ../sdk\n")
            shutil.copyfile(sdk / "go.sum", dst / "go.sum")
        for path in ("check.py", "README.md", "Dockerfile"):
            shutil.copyfile(examples / path, kit / path)
        archive(target, kit, files(kit))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: python3 tests/export_pack_kit.py NEW_ZIP")
    export(Path(sys.argv[1]))
