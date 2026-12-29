"""Replay or summarize the disposable workflow capacity comparison."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
from statistics import median
import subprocess
import time

BASE = "aa1c14b15babef95e6535c75bef3e810e20a2746"
MIX = "base1 new1 new2 base2 base3 new3".split()
LARGE = "new1 base1 base2 new2 new3 base3".split()
PHASES = {
    "large": set("chain-seek chain-keep-0 chain-keep-10001 dense-convert dense-page "
                 "wide-convert wide-append wide-page wide-cut wide-pack wide-restore".split()),
    "mix": {"mixed-page", "mixed"},
}
FIELDS = "pg_hwm_kib heap_bytes temp_bytes lock_samples samples elapsed_us backends".split()


def replay(directory):
    # The baseline and candidate share the harness and the disposable schema.
    # Only replace the five runtime sources. Do not reset a developer checkout.
    directory.mkdir(mode=0o700)
    paths = {}
    for stem in ("chain", "continuity", "frame", "live", "batches"):
        source = Path(f"internal/store/{stem}.go")
        old = subprocess.check_output(["git", "show", f"{BASE}:{source}"])
        saved = directory / source.name
        saved.write_bytes(old)
        paths[str(source.resolve())] = str(saved)
    overlay = directory / "base.json"
    overlay.write_text(json.dumps({"Replace": paths}))
    env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local", TESSORA_CAPACITY="1")
    for key in ("TESSORA_TEST_TMPFS", "TESSORA_TEST_CORE", "TESSORA_TEST_PREBUILT"):
        env.pop(key, None)

    def start(label, mode):
        flags = ["-overlay", str(overlay)] if label.startswith("base") else []
        if mode == "mix":
            settings = dict(TESSORA_LOAD="mixed", TESSORA_GOVERNANCE="1",
                            TESSORA_DENSE_MIX="1", TESSORA_MIXED_DURATION="30m")
            flags += ["-race", "-timeout", "40m", "-v", "-run", "^TestMixedSoak$"]
        else:
            settings = dict(TESSORA_LOAD="capacity", TESSORA_LIVE_SCALE="1",
                            TESSORA_LIVE_LARGE="1", TESSORA_CHAIN_SCALE="1")
            flags += ["-v", "-timeout", "15m", "-run", "^Test(LiveFollow|WideHistory|ChainScale)$"]
        stem = directory / f"{label}-{mode}"
        with stem.with_suffix(".log").open("xb") as out:
            proc = subprocess.Popen(["sh", "tests/integration.sh", *flags],
                                    env=env | settings, stdout=out, stderr=subprocess.STDOUT)
        return proc, stem

    def collect(job):
        proc, stem = job
        stem.with_suffix(".exit").write_text(f"{proc.wait()}\n")

    jobs = []
    for label in MIX:
        jobs.append(start(label, "mix"))
        time.sleep(7)
    for label in LARGE:
        collect(start(label, "large"))
    for job in jobs:
        collect(job)


def parse(data, mode):
    def expect(pattern):
        match = re.search(pattern, data, re.M)
        if not match:
            raise ValueError(f"missing {pattern}")
        return match

    expect(r"^PASS$")
    if re.search(r"--- (?:SKIP|FAIL):|^FAIL", data, re.M):
        raise ValueError("failed or skipped check")
    phases = {}
    for line in re.findall(r"capacity phase=(.*)$", data, re.M):
        name, *values = line.split()
        row = {k: int(v) for k, v in (pair.split("=") for pair in values)}
        if (name in phases or set(row) != set(FIELDS) or min(row.values()) < 0
                or row["lock_samples"] > row["samples"] or not row["pg_hwm_kib"]
                or not row["backends"] or not row["elapsed_us"]):
            raise ValueError(f"invalid phase {name}")
        phases[name] = row
    if set(phases) != PHASES[mode]:
        raise ValueError(f"unexpected phase set {sorted(phases)}")
    if mode == "large":
        for name in ("ChainScale", "LiveFollow", "WideHistory"):
            expect(rf"^--- PASS: Test{name} ")
        expect(r"segments read 10001 ")
        expect(r"events read 20002 ")
        for k in (0, 10001):
            expect(rf"keep {k} changed 10000 ")
        expect(r"inline bytes 68158184\b")
        expect(r"events=100000 inline=")
        writer = expect(r"writes=6000 p50=(\S+) p99=(\S+) latest bytes=\d+ events=106001 "
                        r"pages=(\d+) retries=0 frames=1 ")
        return {"phases": phases, "writer_p50": writer[1], "writer_p99": writer[2],
                "pages": int(writer[3])}
    expect(r"^--- PASS: TestMixedSoak ")
    expect(r"mixed dense ordered=100000\b")
    n, light = map(int, expect(r"lighter tenant cycles=(\d+) p99_us=(\d+)").groups())
    cycle = expect(r"cycle p99=(\S+), broker backlog=0, receiver kills=2")[1]
    expect(rf"elapsed=\S+ cycles={n} roots={n*10} results={n*10} redeliveries={n*10} ")
    if n < 540 or phases["mixed"]["elapsed_us"] < 1_800_000_000 or light <= 0:
        raise ValueError("short or invalid mixed run")
    return {"phases": phases, "cycles": n, "light_p99_us": light, "cycle_p99": cycle}


def report(directory):
    records = {}
    for mode in PHASES:
        for label in MIX:
            stem = directory / f"{label}-{mode}"
            if stem.with_suffix(".exit").read_text().strip() != "0":
                raise ValueError(f"nonzero exit in {stem}")
            raw = stem.with_suffix(".log").read_bytes()
            records[stem.name] = dict(parse(raw.decode(), mode), sha256=hashlib.sha256(raw).hexdigest())
    groups = {}
    for version in ("base", "new"):
        group = groups[version] = {}
        for mode, phases in PHASES.items():
            rows = [records[f"{version}{i}-{mode}"] for i in range(1, 4)]
            for phase in phases:
                group[phase] = {k: median(row["phases"][phase][k] for row in rows) for k in FIELDS}
            if mode == "mix":
                group["light_p99_us"] = median(row["light_p99_us"] for row in rows)

    base, new = groups["base"], groups["new"]
    return {
        "baseline": BASE, "runs": records, "medians": groups,
        "goals": {
            "dense_pg_hwm_down_25pct": 4*new["dense-convert"]["pg_hwm_kib"] <= 3*base["dense-convert"]["pg_hwm_kib"],
            "light_p99_within_10pct": 10*new["light_p99_us"] <= 11*base["light_p99_us"],
        },
    }


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("action", choices=("run", "report"))
    cli.add_argument("directory", type=Path)
    args = cli.parse_args()
    folder = args.directory.resolve()
    if args.action == "run":
        replay(folder)
    result = report(folder)
    print(json.dumps(result, indent=2, sort_keys=True))
    if not all(result["goals"].values()):
        raise SystemExit(1)
