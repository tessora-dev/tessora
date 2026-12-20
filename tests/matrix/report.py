"""Validate complete windows and compare only a pinned matched reference."""
import argparse
from hashlib import sha256
import itertools
import json
import math
import re
from pathlib import Path
import statistics


def require(value, reason):
    if not value:
        raise ValueError(reason)


def validate_window(w):
    cell = (w["Clients"], w["Workers"], w["Shared"])
    require(type(cell[2]) is bool, "root mode")
    require(w["Success"] == 4800 and w["Retries"] == 240, "demand")
    require(w["Failed"] == w["Timeouts"] == 0, "unsuccessful command")
    require(w["Effects"] == w["DistinctEffects"] == w["Reads"] == w["Decisions"] == 1200, "effect or mix")
    require(w["Cost"] == 114000 and w["MicroUSDPerSuccess"] == 23.75, "meter")
    require(w["ElapsedMS"] >= 300000 and w["DrainMS"] >= 0, "short window")
    require(0 < w["P50us"] <= w["P95us"] <= w["P99us"], "quantiles")
    require(w["QueueP95us"] >= 0 and w["LockP95us"] >= 0, "negative wait")
    require(math.isclose(w["PerSecond"], 4800000 / w["ElapsedMS"], rel_tol=0.00001), "rate")
    return cell


def series(rows):
    groups = {}
    for w in rows:
        cell = validate_window(w)
        items = groups.setdefault(cell, {})
        require(w["Rep"] not in items, "duplicate window")
        items[w["Rep"]] = w
    require(set(groups) == set(itertools.product([1, 16, 64], [1, 8], [False, True])), "cells")
    medians = []
    for (clients, workers, shared), group in sorted(groups.items()):
        require(set(group) == set(range(1, 6)), "missing window")
        result = {"Clients": clients, "Workers": workers, "Shared": shared}
        for key in ("PerSecond", "P50us", "P95us", "P99us", "QueueP95us", "LockP95us", "DrainMS"):
            result[key] = statistics.median(w[key] for w in group.values())
        medians.append(result)
    return medians


def compare(rows, reference):
    values = series(rows)
    if reference is None:
        return "NO_REFERENCE", values
    flagged = False
    for current, baseline in zip(values, series(reference)):
        current["review"] = (current["PerSecond"] < .9 * baseline["PerSecond"] or
                             current["P99us"] > 1.2 * baseline["P99us"])
        flagged |= current["review"]
    return "REVIEW" if flagged else "WITHIN_THRESHOLDS", values


def check_log(lines):
    require(len(lines) >= 9 and lines[-2] == "PASS"
            and lines[-1].startswith("ok") and "/tests/matrix" in lines[-1]
            and not any("FAIL" in line for line in lines), "incomplete run or wrapper error")
    require(re.fullmatch(r"[a-f0-9]{40}", lines[0]), "source pin")
    for line, name in zip(lines[1:3], ("tests/matrix.sh", "tests/matrix/matrix_test.go")):
        require(re.fullmatch(r"[a-f0-9]{64}  " + re.escape(name), line), "harness pin")
    require(re.fullmatch(r"sha256:[a-f0-9]{64}", lines[5]), "database image")


def check_source(setup, baseline):
    require(len(setup) >= 3 and baseline["source"][1:3] == setup[1:3], "harness mismatch")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("log", type=Path)
    parser.add_argument("--reference", type=Path)
    parser.add_argument("--sha256")
    args = parser.parse_args()
    raw = args.log.read_bytes()
    lines = raw.decode().splitlines()
    check_log(lines)
    rows = [json.loads(line.split("WINDOW ", 1)[1]) for line in lines if "WINDOW " in line]
    start = next(i for i, line in enumerate(lines) if line.endswith(" tests/matrix.sh"))
    setup = lines[start - 1:start + 6]
    db = next(line.split("PostgreSQL ", 1)[1] for line in lines if "PostgreSQL " in line)
    require("full {60 64 8 60 300 5 5}" in db, "mode")
    env = {"postgres": db, "tools": setup[3:], "seed": 60, "stream": "file/workqueue/1/16MiB",
           "clients": "80 jobs per 5 seconds per cell, concurrent cells, 5% duplicates"}
    ref = None
    if args.reference:
        data = args.reference.read_bytes()
        require(sha256(data).hexdigest() == args.sha256, "reference pin")
        baseline = json.loads(data)
        check_source(setup, baseline)
        require(baseline["environment"] == env, "environment mismatch")
        ref = baseline["windows"]
    else:
        require(not args.sha256, "missing reference")
    status, medians = compare(rows, ref)
    print(json.dumps({"source": setup[:3], "environment": env, "logSHA256": sha256(raw).hexdigest(),
                      "referenceSHA256": args.sha256, "comparison": status, "medians": medians,
                      "windows": sorted(rows, key=lambda w: (w["Clients"], w["Workers"], w["Shared"], w["Rep"]))},
                     sort_keys=True, indent=2, allow_nan=False))


if __name__ == "__main__":
    main()
