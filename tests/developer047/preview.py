"""Offline SDK export, data-only intake and a disposable reviewed Pack drill."""
import argparse
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import zipfile

from intake import TASK_FILES, fixed_inputs, inspect_source, materialize

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT / "tests"))
import export_pack_kit as kit036
from pack_kit import VERSIONS, image, need, run


def prepare(work):
    # Only extract our own local export. The submitted ZIP is always treated as data.
    base = work / "base.zip"
    kit036.export(base)
    kit = work / "kit"
    with zipfile.ZipFile(base) as z:
        z.extractall(kit)
    return kit


def export(kit, target):
    for file in ("new_pack.py", "START.md"):
        shutil.copyfile(HERE / file, kit / file)
    kit036.archive(target, kit, kit036.files(kit))
    print("SDK SHA256", hashlib.sha256(target.read_bytes()).hexdigest())


def build(work, name, src, output):
    run(sys.executable, "-B", "check.py", name, str(output), cwd=src,
        env={"PATH": os.environ["PATH"], "HOME": str(work)}, timeout=240)


def sample(work, kit, name):
    fixed = fixed_inputs(kit, name)
    folder = kit / name
    folder.mkdir()
    for file in ("go.mod", "go.sum"):
        (folder / file).write_bytes(fixed[name + "/" + file])
    for file in TASK_FILES:
        shutil.copyfile(ROOT / "examples/developer047" / name / file, folder / file)
    build(work, name, kit, work / "sample")
    return work / "sample/source.zip"


def drill(work, stack, name, digest, content):
    os.environ.update(DOCKER_HOST="unix:///var/run/docker.sock", TESSORA_TEST_TMPFS="1")
    os.environ.pop("DOCKER_CONTEXT", None)
    cell = work / "cell"
    cell.mkdir()
    release = cell / name
    rebuilt = work / "rebuild"
    for who, output in (("publisher", release), ("builder", rebuilt)):
        src = work / who
        materialize(content, src)
        if who == "publisher":
            # Refuse noncanonical ZIP metadata and trailing data before native builds.
            canonical = work / "canonical.zip"
            kit036.archive(canonical, src, kit036.files(src))
            need(hashlib.sha256(canonical.read_bytes()).hexdigest() == digest,
                 "source archive differs from canonical export")
        build(work, name, src, output)
        need(hashlib.sha256((output / "source.zip").read_bytes()).hexdigest() == digest,
             "non-reproducible source archive")
    for other in [rebuilt] + ([work / "sample"] if (work / "sample").exists() else []):
        need(sorted(x.name for x in release.iterdir()) == sorted(x.name for x in other.iterdir())
             and all(f.read_bytes() == (other / f.name).read_bytes() for f in release.iterdir()),
             "independent artifact drift")
    run("go", "build", "-o", cell / "gateway", "./cmd/pack-worker")
    run("go", "build", "-o", work / "tessora", "./cmd/tessora")
    bundle = release / "pack.json"
    pin = hashlib.sha256(bundle.read_bytes()).hexdigest()
    run(work / "tessora", "validate", release / "workflow.yaml",
        env={"PATH": os.environ["PATH"], "HOME": str(work), "TESSORA_PACK_FILE": str(bundle),
             "TESSORA_DOMAIN_PACK": name + "@1.0.0", "TESSORA_PACK_SHA256": pin})
    ids, built = {}, {}
    for version in VERSIONS:
        ids[version], built[version] = image(stack, release, version)
        need(built[version] == image(stack, rebuilt, version)[1], "independent image drift")
    need(len(set(built.values())) == 2, "images must differ")
    (release / "images.json").write_text(json.dumps(ids))
    print("MATCH source", digest, "manifest", pin, "images", json.dumps(ids), flush=True)
    run("docker", "image", "inspect", "postgres:16-alpine", "chrislusf/seaweedfs:3.96",
        stdout=subprocess.DEVNULL)
    run("sh", "tests/integration.sh", "-race", "-v", "-timeout", "6m",
        "-run", "^TestDeveloperPreview047$", env=os.environ | dict(
            TESSORA_TEST_CORE="1", TESSORA_LOAD="target", TESSORA_PREVIEW_ID=name,
            TESSORA_TEST_KIT=str(cell), TESSORA_TEST_GATEWAY=str(cell / "gateway")))
    need((cell / "accepted").read_bytes() == (name + "\n").encode(), "missing operator receipt")


def main():
    os.umask(0o077)
    cli = argparse.ArgumentParser(description=__doc__)
    modes = cli.add_subparsers(dest="action", required=True)
    modes.add_parser("export").add_argument("target", type=Path)
    modes.add_parser("sample", help="exercise the reviewed repository example")
    for mode in ("review", "run"):
        cmd = modes.add_parser(mode)
        cmd.add_argument("name")
        cmd.add_argument("source", type=Path)
        if mode == "review":
            cmd.add_argument("destination", type=Path)
        else:
            cmd.add_argument("--reviewed-sha256", required=True)
    args = cli.parse_args()
    for key in list(os.environ):
        if key.startswith(("TESSORA_", "TEST_")):
            del os.environ[key]
    os.environ.update(GOPROXY="off", GONOPROXY="none", GOTOOLCHAIN="local", GOWORK="off")
    with tempfile.TemporaryDirectory() as d, ExitStack() as stack:
        work = Path(d).resolve()
        kit = prepare(work)
        if args.action == "export":
            return export(kit, args.target)
        if args.action == "sample":
            name = "stargazing"
            source = sample(work, kit, name)
        else:
            name, source = args.name, args.source
        digest, content = inspect_source(kit, name, source, getattr(args, "reviewed_sha256", None))
        if args.action == "review":
            materialize(content, args.destination)
            print("REVIEW REQUIRED source SHA256", digest)
            return
        os.chdir(ROOT)
        drill(work, stack, name, digest, content)
    print("PASS developer047", name, digest)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError, OSError, subprocess.SubprocessError, zipfile.BadZipFile) as exc:
        sys.exit("FAIL developer047: " + str(exc))
