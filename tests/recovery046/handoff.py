"""Run disposable recovery drills and verify a bounded, portable evidence directory."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tests/pilot044"))
from audit044 import audit
from reconcile044 import parse_json, ReconciliationError

TESTS = ("Effect046Reconcile", "EffectCommitLoss", "ReliabilityReplay", "UnknownOrderNoResend")
SUBTESTS = ("handoff", "withdrawn_record", "wrong_evidence_over_HTTP")
PROBE = "RECOVERY046 worker_exit=86 peer_outputs=1 work_deliveries=2 result_deliveries=2 attempts=1 outputs=1 work_wait=1m30s result_wait=1m30s"
RESTORE = [
    "PASS NOLOGIN alone leaves original session alive, preflight rejects until drain",
    "PASS revoked live writer denied with 42501, terminated login stays blocked",
    "PASS 014-038 migration login, upgrade isolation policies, scoped reads and writes, old workload excluded, app takeover",
    "PASS same image and database, Pack 1.0 to 1.1 to 1.0, stale claims denied",
    "PASS sealed dump, two restores, one witnessed writer, three completions, three outputs",
    "PASS post-handoff source and loser offline, histories unchanged, unique witness",
]
FILES = ("roots.json", "roots.json.acme.json", "roots.json.beta.json",
         "summary.json", "mixed.txt", "effects.txt", "restore.txt")


def require(ok, what):
    if not ok:
        raise ValueError(what)


def encode(value):
    return (json.dumps(value, sort_keys=True, indent=2, allow_nan=False) + "\n").encode()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def check_log(text, tests):
    for name in tests:
        pattern = rf"^--- PASS: Test{name} \([0-9.]+s\)$"
        require(len(re.findall(pattern, text, re.M)) == 1, "missing or repeated Test" + name)
    if "Effect046Reconcile" in tests:
        for name in SUBTESTS:
            marker = "    --- PASS: TestEffect046Reconcile/" + name + " ("
            require(text.count(marker) == 1, "missing effect exercise " + name)
        require(text.count("consumer exit=76, sequence=1, deliveries=2, blocked writers=2, ack floor=1") == 1,
                "missing consumer crash proof")
    require("FAIL" not in text and "SKIP" not in text, "failed or skipped test")


def check_stage(data, revision, *, pilot):
    """Validate the complete reduced log, including nested tests and probes."""
    lines = data.decode().splitlines()
    require(lines and lines[0] == f"revision {revision}", "wrong stage revision")
    if pilot:
        tests = {"Pilot044", "Pilot044/concurrent", "Pilot044/concurrent/acme", "Pilot044/concurrent/beta"}
        probes = [r"pilot binary sha256=[0-9a-f]{64}", re.escape(PROBE)]
    else:
        tests = set(TESTS) | {"Effect046Reconcile/" + case for case in SUBTESTS}
        probes = ["consumer exit=76, sequence=1, deliveries=2, blocked writers=2, ack floor=1"]
    for line in lines[1:]:
        match = re.fullmatch(r"( *)--- PASS: Test([A-Za-z0-9_/]+) \([0-9]+(?:\.[0-9]+)?s\)", line)
        if match:
            name = match[2]
            require(name in tests and len(match[1]) == 4 * name.count("/"), "unexpected test result")
            tests.remove(name)
            continue
        message = re.sub(r"^    [a-z0-9_]+_test\.go:[0-9]+: ", "", line)
        probe = next((pattern for pattern in probes if re.fullmatch(pattern, message)), None)
        require(probe is not None, "unexpected or repeated stage evidence")
        probes.remove(probe)
    require(not tests and not probes, "incomplete stage evidence")


def check_restore(text, revision):
    lines = text.splitlines()
    require(lines and re.fullmatch(r"baseline 7cf9a75d153b442e966b1527d56c63ed12d8ea64 candidate "
                                  + revision + r" postgres sha256:[0-9a-f]{64}", lines[0]), "wrong restore build")
    for i, role in enumerate(("oldreader", "newreader", "recovery"), 1):
        require(len(lines) > i and re.fullmatch("image " + role + r" sha256:[0-9a-f]{64} binary [0-9a-f]{64}", lines[i]),
                "missing build evidence")
    require(lines[4:] == ["fresh cell 1", *RESTORE, "fresh cell 2", *RESTORE,
                         "PASS two clean pilot runs and cleanup"], "incomplete restore or cleanup")


def verify(path, revision, pin):
    require(re.fullmatch("[0-9a-f]{40}", revision), "invalid revision")
    require(path.is_dir() and not path.is_symlink(), "invalid evidence directory")
    require({p.name for p in path.iterdir()} == {*FILES, "manifest.json"}, "incomplete or unexpected files")

    def read(name):
        p = path / name
        require(not p.is_symlink() and p.is_file(), "invalid evidence file")
        with p.open("rb") as stream:
            data = stream.read(1_000_001)
        require(0 < len(data) <= 1_000_000, "invalid evidence size")
        return data

    raw = read("manifest.json")
    require(digest(raw) == pin, "manifest differs from handoff")
    data = {name: read(name) for name in FILES}
    require(raw == manifest(revision, data), "revision, file set or content mismatch")
    check_restore(data["restore.txt"].decode(), revision)
    check_stage(data["mixed.txt"], revision, pilot=True)
    check_stage(data["effects.txt"], revision, pilot=False)
    roots = parse_json(data["roots.json"].decode())
    snapshots = {t: parse_json(data[f"roots.json.{t}.json"].decode()) for t in ("acme", "beta")}
    summary = audit(roots, snapshots, 4, 5)
    require(data["summary.json"] == encode(summary), "independent census mismatch")
    for lane in summary["tenants"].values():
        require([lane[k] for k in ("completed","receipts","attempts","outputs","in_flight","incidents","unmatched")]
                == [27,27,71,71,0,0,0], "unexpected tenant totals")
    print("PASS recovery046", revision, "roots=54 outputs=142 unmatched=0 restore_rounds=2")


def manifest(revision, data):
    return encode({"revision": revision, "format": "tessora.recovery.046",
                   "files": {k: digest(v) for k, v in data.items()}})


def run():
    os.umask(0o077)
    env = {k: v for k, v in os.environ.items() if not k.startswith(("TESSORA_", "TEST_", "DOCKER_"))}
    env.update(DOCKER_HOST="unix:///var/run/docker.sock", GOPROXY="off", GOWORK="off",
               GOTOOLCHAIN="local", TESSORA_TEST_TMPFS="1")

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=ROOT, text=True, env=env).strip()

    def clean():
        require(not git("status", "--porcelain", "--untracked-files=all"), "clean checkout required")
        return git("rev-parse", "HEAD")

    revision = clean()
    subprocess.run(["docker", "image", "inspect", "postgres:16-alpine", "chrislusf/seaweedfs:3.96"],
                   cwd=ROOT, env=env, check=True, stdout=subprocess.DEVNULL)
    base = Path(tempfile.mkdtemp(prefix="tessora-046-")).resolve()
    print("Private diagnostics", base, flush=True)

    def stage(name, cmd, **options):
        print("Running", name, flush=True)
        log = base / name
        with log.open("xb") as out:
            subprocess.run(cmd, env=env | options, stdout=out, stderr=subprocess.STDOUT, cwd=ROOT, check=True)
        require(clean() == revision, "checkout changed")
        return log.read_text()

    data = {}
    report = base / "roots.json"
    mixed = stage("mixed.log", ["sh", "tests/integration.sh", "-race", "-parallel", "2",
                  "-v", "-timeout", "6m", "-run", "^TestPilot044$"], TESSORA_LOAD="pilot044",
                  TESSORA_PILOT_REPORT=str(report), TESSORA_PILOT_FAIR="1",
                  TESSORA_RECOVERY_046="1", TESSORA_PILOT_BATCH="4", TESSORA_PILOT_ROUNDS="5")
    check_log(mixed, ["Pilot044"])
    require(mixed.count(PROBE) == 1, "missing fault injection")
    snapshots = {t: parse_json(Path(f"{report}.{t}.json").read_text()) for t in ("acme","beta")}
    data["summary.json"] = encode(audit(parse_json(report.read_text()), snapshots, 4, 5))
    for name in FILES[:3]:
        data[name] = (base / name).read_bytes()
    effects = stage("effects.log", ["sh", "tests/integration.sh", "-race", "-v", "-timeout", "4m",
                    "-run", "^Test(" + "|".join(TESTS) + ")$"], TESSORA_LOAD="segments")
    check_log(effects, TESTS)
    for name, log in (("mixed", mixed), ("effects", effects)):
        # Preserve all Go test statuses, including the nested cases.
        selected = (line for line in log.splitlines(True)
                    if line.lstrip().startswith("--- ") or "pilot binary sha256=" in line
                    or PROBE in line or "consumer exit=76," in line)
        data[name + ".txt"] = (f"revision {revision}\n" + "".join(selected)).encode()
    restore = stage("restore.log", [sys.executable, "-B", "tests/pilot/run.py"])
    check_restore(restore, revision)
    data["restore.txt"] = restore.encode()
    path = base / "handoff"
    path.mkdir()
    for name, value in data.items():
        (path / name).write_bytes(value)
    raw = manifest(revision, data)
    (path / "manifest.json").write_bytes(raw)
    verify(path, revision, digest(raw))
    print("Evidence", path)
    print("Manifest SHA-256", digest(raw))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="action", required=True)
    modes.add_parser("run")
    reader = modes.add_parser("verify")
    reader.add_argument("directory", type=Path)
    reader.add_argument("revision")
    reader.add_argument("sha256")
    args = parser.parse_args()
    try:
        if args.action == "run":
            run()
        else:
            verify(args.directory, args.revision, args.sha256)
    except (OSError, ValueError, ReconciliationError, subprocess.CalledProcessError) as error:
        sys.exit("FAIL recovery046: " + str(error))
