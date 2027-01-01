"""Run everything the CI workflow runs, on one machine and without GitHub Actions.

    python3 -B tests/ci_local.py [--jobs N] [--logs DIR] [SUITE ...]

Start it anywhere inside the checkout to test.

The offline commands, the suite names and their environment come from
.github/workflows/verify.yml, so this cannot drift from CI. It exits 0 only
when every offline command and every suite passed and tests/ci_gate.py found
no test that was skipped, filtered out or selected by no suite. The last line
is the result, and DIR/summary.txt records it with the commit.

Naming suites runs only those ("offline" is one). That is for finding a
failure, and it is reported as a partial run, never as a pass of the whole.

Needs Go, Python with tests/requirements.txt, Docker, nats-server and Chrome.
A missing one stops the run before any test starts.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time

import yaml

# The checkout under test is the one this is started in, so a copy of this
# file kept outside a checkout tests whichever one it is run from.
ROOT = Path(subprocess.run(["git", "rev-parse", "--show-toplevel"], text=True, capture_output=True).stdout.strip()
            or Path(__file__).resolve().parents[1])
WORKFLOW = ".github/workflows/verify.yml"
SETUP = re.compile(r"^(python -m pip install|go install) ")


def plan(root=ROOT):
    """Return (offline commands, suite names, suite environment) as CI has them."""
    jobs = yaml.safe_load((root / WORKFLOW).read_text(encoding="utf-8"))["jobs"]
    offline = [s["run"] for s in jobs["offline"]["steps"] if "run" in s and not SETUP.match(s["run"])]
    step, = (s for s in jobs["suite"]["steps"] if s.get("name") == "Run the suite")
    env = {k: v.replace("${{ github.workspace }}", str(root)) for k, v in step["env"].items()}
    return offline, list(jobs["suite"]["strategy"]["matrix"]["name"]), env


def missing(env):
    """Name what this machine lacks. The suites would skip or fail late without it."""
    lacking = [tool for tool in ("go", "docker", "nats-server", "openssl", "git") if not shutil.which(tool)]
    if "docker" not in lacking and subprocess.run(["docker", "info"], capture_output=True).returncode:
        lacking.append("a running Docker daemon")
    if not shutil.which(env["TESSORA_TEST_CHROME"]):
        lacking.append(f"Chrome at {env['TESSORA_TEST_CHROME']} (or set TESSORA_TEST_CHROME)")
    # Tests start python3 by name with an empty environment and compare its output.
    probe = shutil.which("python3")
    if not probe or subprocess.run(["python3", "-I", "-c", "pass"], executable=probe, env={}, capture_output=True).stderr:
        lacking.append(f"a python3 that prints nothing when started without an environment ({probe} does, "
                       "put another one first on PATH)")
    return lacking


def run(name, commands, env, logs):
    began = time.monotonic()
    code = 0
    with (logs / name).open("w", encoding="utf-8") as out:
        for line in commands:
            out.write(f"$ {line}\n")
            out.flush()
            code = subprocess.run(["bash", "-e", "-o", "pipefail", "-c", line], cwd=ROOT, env=env,
                                  stdout=out, stderr=subprocess.STDOUT).returncode
            if code:
                break
    print(f"{'ok  ' if code == 0 else 'FAIL'} {name.split('.')[0]} {time.monotonic() - began:.0f}s", flush=True)
    return code == 0


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--jobs", type=int, default=max(1, (os.cpu_count() or 2) // 2),
                        help="suites to run at once, default half the CPUs as CI gives each suite two")
    parser.add_argument("--logs", type=Path)
    parser.add_argument("suites", nargs="*")
    args = parser.parse_args()
    offline, names, suite_env = plan()
    unknown = set(args.suites) - set(names) - {"offline"}
    if unknown:
        sys.exit(f"unknown suite: {', '.join(sorted(unknown))}. Known: offline {' '.join(names)}")
    env = dict(suite_env, **os.environ)
    # CI installs nats-server with `go install`, which puts it here.
    gopath = subprocess.run(["go", "env", "GOPATH"], text=True, capture_output=True).stdout.strip()
    env["PATH"] = os.pathsep.join(filter(None, [env.get("PATH"), gopath and f"{gopath}/bin"]))
    os.environ["PATH"] = env["PATH"]
    lacking = missing(env)
    if lacking:
        sys.exit("FAIL: cannot run here, missing " + "; ".join(lacking))
    # The gate runs from the checkout root, wherever this was started.
    logs = (args.logs or Path(tempfile.mkdtemp(prefix="tessora-ci-"))).resolve()
    logs.mkdir(parents=True, exist_ok=True)
    chosen = args.suites or ["offline", *names]
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    dirty = subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT, text=True).strip()
    print(f"commit {commit}{' with uncommitted changes' if dirty else ''}, {args.jobs} at once, logs in {logs}", flush=True)
    failed = []
    # The offline log has no `go test -v` results, so it is not a .log for the gate.
    if "offline" in chosen and not run("offline.txt", offline, env, logs):
        failed.append("offline")
    suites = [n for n in names if n in chosen]
    with ThreadPoolExecutor(max_workers=args.jobs) as pool:
        results = pool.map(lambda n: run(f"{n}.log", [f'sh tests/ci_suite.sh "{n}"'], env, logs), suites)
        failed += [n for n, passed in zip(suites, results) if not passed]
    lines = [f"commit {commit}{' with uncommitted changes' if dirty else ''}",
             f"command python3 -B tests/ci_local.py {' '.join(args.suites)}".rstrip()]
    if args.suites:
        lines.append(f"PARTIAL: {len(chosen) - len(failed)} of {len(chosen)} named parts passed. Not a result for the whole.")
    else:
        gate = subprocess.run([sys.executable, "-B", "tests/ci_gate.py", "check", str(logs)], cwd=ROOT,
                              text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        lines += gate.stdout.strip().splitlines()
        if gate.returncode:
            failed.append("gate")
        rate = re.findall(r'"(?:tasksPerSecond|refusedPublications)":[0-9.]+',
                          (logs / "load.log").read_text(encoding="utf-8", errors="replace"))
        lines.append("T35 smoke, fails under 40 tasks/s: " + (" ".join(rate) or "no report"))
    if failed:
        lines.append(f"FAIL: {' '.join(failed)}")
    elif not args.suites:
        lines.append(f"PASS: offline checks and {len(suites)} suites, nothing skipped")
    if dirty and not failed:
        lines.append("The tree had uncommitted changes, so this is not a result for the commit.")
    (logs / "summary.txt").write_text("\n".join(lines) + "\n", encoding="utf-8")
    print("\n".join(lines[2:]))
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
