"""Run the trusted sample pipeline against disposable local services."""
import argparse
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tarfile
import tempfile
import zipfile

NAMES = ("inspection", "classification")
VERSIONS = ("1.0.0", "1.1.0")
DOCKER = ("docker", "--host=unix:///var/run/docker.sock")


def run(*cmd, **kwargs):
    subprocess.run(cmd, check=True, **kwargs)


def need(condition, message):
    if not condition:
        raise RuntimeError(message)


def image(stack, directory, version):
    # Only the reviewed recipe and the target binary reach the daemon.
    context = directory / ("image-" + version + ".tar")
    with tarfile.open(context) as tar:
        need(tar.getnames() == ["Dockerfile", "task"] and all(m.isfile() for m in tar)
             and tar.extractfile("Dockerfile").read() == Path("examples/pack-kit/Dockerfile").read_bytes()
             and tar.extractfile("task").read() == (directory / ("task-" + version)).read_bytes(),
             "invalid image inputs")
    tag = "tessora-devkit-" + secrets.token_hex(12)
    run(*DOCKER, "build", "--no-cache", "--network=none", "--pull=false", "--build-arg",
        "SOURCE_DATE_EPOCH=0", "-q", "-t", tag, "-", input=context.read_bytes())
    stack.callback(run, *DOCKER, "image", "rm", tag)
    info, = json.loads(subprocess.check_output([*DOCKER, "image", "inspect", tag]))
    return info["Id"], content(info)


def content(info):
    """Digest what a container runs: platform, configuration and layer contents.

    The image ID is not comparable between builds. The containerd image store
    of Docker 29 covers provenance with it, and provenance records build times.
    """
    built = {key: info[key] for key in ("Architecture", "Os", "Config")}
    built["Layers"] = info["RootFS"]["Layers"]
    need(built["Architecture"] and built["Os"] and built["Config"] and built["Layers"],
         "image content unavailable")
    return hashlib.sha256(json.dumps(built, sort_keys=True).encode()).hexdigest()


def main(d, stack, candidate):
    os.environ.update(GOPROXY="off", GONOPROXY="none", GOTOOLCHAIN="local", GOWORK="off")
    kit = d / "kit.zip"
    run(sys.executable, "-B", "tests/export_pack_kit.py", kit)
    if candidate is not None:
        # Reject a foreign archive before extraction or execution. Continue
        # from our own snapshot to avoid a path swap after verification.
        expected = kit.read_bytes()
        with candidate.open("rb") as submitted:
            need(submitted.read(len(expected) + 1) == expected, "kit differs from local export")
    print("kit SHA256", hashlib.sha256(kit.read_bytes()).hexdigest(), flush=True)
    with zipfile.ZipFile(kit) as z:
        need(not any("internal/" in s or s.startswith("cmd/") for s in z.namelist()), "host leaked")
        z.extractall(d / "author")
    src = d / "author"
    offline = {"PATH": os.environ["PATH"], "HOME": str(d)}
    dep, = (src / "sdk/proxy").rglob("*.zip")
    dep.rename(d / "missing")
    result = subprocess.run([sys.executable, "-B", "check.py", "inspection", "partial"],
                            cwd=src, env=offline, capture_output=True)
    need(result.returncode and b"SDK or dependency changed" in result.stderr
         and not (src / "partial").exists(), "missing dependency accepted")
    (d / "missing").rename(dep)
    run("go", "build", "-o", d / "gateway", "./cmd/pack-worker")
    run("go", "build", "-o", d / "tessora", "./cmd/tessora")
    for name in NAMES:
        release = d / name
        run(sys.executable, "-B", "check.py", name, release, cwd=src, env=offline)
        # Rebuild solely from the submitted source, without the other domain.
        builder = d / ("builder-" + name)
        with zipfile.ZipFile(release / "source.zip") as z:
            z.extractall(builder)
        # For these reference samples the builder knows the entire trusted
        # input set. An arbitrary submission would need separate code review.
        allowed = {p.relative_to(src) for base in (src / "sdk", src / name)
                   for p in base.rglob("*") if p.is_file()}
        allowed.update(map(Path, ("Dockerfile", "check.py", "SDK.sha256")))
        need(allowed == {p.relative_to(builder) for p in builder.rglob("*") if p.is_file()}
             and all((builder / p).read_bytes() == (src / p).read_bytes() for p in allowed),
             "unexpected builder input")
        rebuilt = builder / "out"
        run(sys.executable, "-B", "check.py", name, rebuilt, cwd=builder, env=offline)
        for file in release.iterdir():
            need(file.read_bytes() == (rebuilt / file.name).read_bytes(), f"changed {file.name}")
        bundle = (release / "pack.json").read_bytes()
        env = offline | dict(TESSORA_PACK_FILE=str(release / "pack.json"),
                             TESSORA_DOMAIN_PACK=name+"@1.0.0",
                             TESSORA_PACK_SHA256=hashlib.sha256(bundle).hexdigest())
        run(d / "tessora", "validate", release / "workflow.yaml", env=env)
        ids, built = {}, {}
        for v in VERSIONS:
            ids[v], built[v] = image(stack, release, v)
            need(image(stack, rebuilt, v)[1] == built[v], "builder image drift")
        need(len(set(built.values())) == 2, "old task image reused")
        (release / "images.json").write_text(json.dumps(ids))
        print(name, "independent source rebuild matched", flush=True)
    run("sh", "tests/integration.sh", "-race", "-v", "-timeout", "6m",
        "-run", "^TestDeveloperKit$", env=os.environ | dict(
            TESSORA_TEST_CORE="1", TESSORA_TEST_TMPFS="1", TESSORA_LOAD="target",
            TESSORA_TEST_KIT=str(d), TESSORA_TEST_GATEWAY=str(d / "gateway")))
    need((d / "accepted").read_text() == "both\n", "missing lifecycle receipt")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kit", type=Path, help="require the exact local export before running")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup:
        main(Path(tmp).resolve(), cleanup, args.kit)
