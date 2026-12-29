"""Build one trusted, reviewed pure task. No parent checkout is required."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parent
VERSIONS = ("1.0.0", "1.1.0")


def files(folder):
    for path in sorted(folder.rglob("*")):
        if path.is_symlink():
            raise ValueError("links are not source files")
        if path.is_file():
            yield path


def archive(target, root, paths):
    with zipfile.ZipFile(target, "x", compression=zipfile.ZIP_DEFLATED) as out:
        for path in sorted(paths):
            if path.is_symlink() or not path.is_file():
                raise ValueError(f"bad source {path.name}")
            info = zipfile.ZipInfo(path.relative_to(root).as_posix())
            info.external_attr = 0o100644 << 16
            out.writestr(info, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)


def sums(folder):
    return "".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.relative_to(folder).as_posix()}\n"
                   for p in files(folder))


def context(out, version):
    # Stable, minimal Docker context. No local SDK, source or sessions.
    with tarfile.open(out / ("image-" + version + ".tar"), "x") as tar:
        for path, name in (("Dockerfile", "Dockerfile"), ("task-" + version, "task")):
            file = out / path
            info = tarfile.TarInfo(name)
            info.size = file.stat().st_size
            info.mode = 0o555 if name == "task" else 0o444
            with file.open("rb") as f:
                tar.addfile(info, f)


def build(name, destination):
    if not re.fullmatch("[a-z][a-z0-9_]{0,30}", name) or name == "sdk":
        raise ValueError("expected a pack ID")
    project = ROOT / name
    if project.is_symlink() or (ROOT / "sdk").is_symlink():
        raise ValueError("expected real directories")
    if sums(ROOT / "sdk") != (ROOT / "SDK.sha256").read_text():
        raise ValueError("SDK or dependency changed")
    if destination.exists() or destination.is_symlink():
        raise ValueError("choose a new output directory")
    # Snapshot only declared sources. Compile that same snapshot, never an
    # ambient workspace, extra Go file or local credentials.
    sources = [project / x for x in ("go.mod", "go.sum", "main.go", "vectors.json", "workflow.yaml")]
    sources += [ROOT / x for x in ("SDK.sha256", "check.py", "Dockerfile")]
    with tempfile.TemporaryDirectory(dir=destination.parent) as scratch:
        work = Path(scratch)
        out, src = work / "result", work / "src"
        out.mkdir()
        archive(out / "source.zip", ROOT, sources + list(files(ROOT / "sdk")))
        with zipfile.ZipFile(out / "source.zip") as z:
            z.extractall(src)
        sdk = src / "sdk"
        if sums(sdk) != (src / "SDK.sha256").read_text():
            raise ValueError("inconsistent source snapshot")
        cwd = src / name
        env = dict(PATH=os.environ["PATH"], HOME=str(work), GOENV="off", GOWORK="off",
                   GOPROXY=(sdk / "proxy").as_uri(), GONOPROXY="none", GOSUMDB="off",
                   GOMODCACHE=str(work / "modules"), GOCACHE=str(work / "cache"),
                   CGO_ENABLED="0", GOTOOLCHAIN="local", GOFLAGS="-modcacherw -mod=readonly -buildvcs=false")

        def run(*cmd, folder=cwd, target=None, data=None, reject=False):
            proc = subprocess.run(cmd, cwd=folder, env=env | (target or {}), input=data,
                                  stdout=subprocess.PIPE, timeout=180)
            if reject:
                if not proc.returncode or proc.stdout:
                    raise ValueError("bad request accepted or partially delivered")
            else:
                proc.check_returncode()
            return proc.stdout

        run("go", "test", "-count=1", "./sdk/go/pack/...", "./contract", folder=sdk)
        validator = str(work / "contract")
        run("go", "build", "-o", validator, "./contract", folder=sdk)
        run("go", "mod", "verify")
        vectors = json.loads((cwd / "vectors.json").read_bytes())
        payload = json.dumps(vectors["input"]).encode()
        for version in VERSIONS:
            host = str(work / "probe")
            args = ["go", "build", "-trimpath", "-ldflags", "-X=main.version=" + version, "-o"]
            run(*args, host, ".")
            manifest = run(host, "manifest")
            run(validator, name, data=manifest)
            pin = out / "pack.json"
            if pin.exists() and pin.read_bytes() != manifest:
                raise ValueError("edition-dependent declaration")
            pin.write_bytes(manifest)
            expected = json.dumps(vectors[version], sort_keys=True, separators=(",", ":"), ensure_ascii=False)
            # Compare JSON types as well as values (Python equates 1 and True).
            actual = json.dumps(json.loads(run(host, data=payload)), sort_keys=True, separators=(",", ":"), ensure_ascii=False)
            if actual != expected:
                raise ValueError("vector mismatch")
            for invalid in (b"{}", payload + payload, payload + b" "*65536):
                run(host, data=invalid, reject=True)
            run(*args, str(out / ("task-" + version)), ".", target={"GOOS": "linux"})
        for path in (cwd / "workflow.yaml", cwd / "vectors.json", src / "Dockerfile"):
            shutil.copyfile(path, out / path.name)
        for version in VERSIONS:
            context(out, version)
        (out / "SHA256SUMS").write_text(sums(out))
        out.rename(destination)
        print(name, "contract and Linux build passed", hashlib.sha256(manifest).hexdigest())


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: python3 check.py PACK_ID NEW_OUTPUT")
    build(sys.argv[1], Path(sys.argv[2]).absolute())
