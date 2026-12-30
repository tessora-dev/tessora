#!/usr/bin/env python3
"""Validate the shape and consistency of Tessora 0.44 pilot observations."""

from __future__ import annotations

import json
import math
import pathlib
import sys
from typing import Any

REQUIRED_TENANTS = frozenset({"acme", "beta"})
VALID_KINDS = frozenset({"map", "review"})
VALID_STATUSES = frozenset({"COMPLETED", "INCIDENT", "WAITING", "RUNNING"})
REQUIRED_FIELDS = frozenset(
    {
        "root",
        "current",
        "kind",
        "status",
        "attempts",
        "results",
        "receipts",
        "latency_ms",
        "migrated",
    }
)


class ReconciliationError(ValueError):
    """Raised when input JSON violates schema, uniqueness, or run invariants."""


def _no_duplicate_keys(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    out: dict[str, Any] = {}
    for key, value in pairs:
        if key in out:
            raise ReconciliationError(f"duplicate JSON key: {key!r}")
        out[key] = value
    return out


def _reject_constant(token: str) -> Any:
    raise ReconciliationError(f"invalid JSON constant: {token}")


def parse_json(raw: str) -> Any:
    """Parse JSON strictly, rejecting duplicate keys and non-finite constants."""
    try:
        return json.loads(
            raw,
            object_pairs_hook=_no_duplicate_keys,
            parse_constant=_reject_constant,
        )
    except ReconciliationError:
        raise
    except json.JSONDecodeError as exc:
        raise ReconciliationError(f"invalid JSON: {exc.msg} (line {exc.lineno})") from exc


def _is_strict_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _is_strict_number(value: Any) -> bool:
    return (
        isinstance(value, (int, float))
        and not isinstance(value, bool)
        and math.isfinite(value)
    )


def _require_nonempty_str(value: Any, label: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise ReconciliationError(f"{label} must be a non-empty string")
    return value


def percentile_nearest_rank(values: list[float], pct: int) -> float:
    """Compute nearest-rank percentile (1..100) matching ceil(pct/100 * n) - 1."""
    if not values:
        raise ReconciliationError("cannot compute percentile of empty series")
    if pct < 1 or pct > 100:
        raise ReconciliationError(f"invalid percentile: {pct}")
    ordered = sorted(values)
    index = (pct * len(ordered) + 99) // 100 - 1
    return float(ordered[index])


def _summarize_kind(latencies: list[float], migrated_count: int) -> dict[str, Any]:
    return {
        "count": len(latencies),
        "migrated": migrated_count,
        "p50_ms": percentile_nearest_rank(latencies, 50),
        "p95_ms": percentile_nearest_rank(latencies, 95),
        "p99_ms": percentile_nearest_rank(latencies, 99),
    }


def _validate_record(tenant: str, idx: int, rec: Any) -> dict[str, Any]:
    prefix = f"{tenant}[{idx}]"
    if not isinstance(rec, dict):
        raise ReconciliationError(f"{prefix}: record must be an object")

    keys = set(rec.keys())
    missing = sorted(REQUIRED_FIELDS - keys)
    if missing:
        raise ReconciliationError(f"{prefix}: missing fields {missing}")
    extra = sorted(keys - REQUIRED_FIELDS)
    if extra:
        raise ReconciliationError(f"{prefix}: unexpected fields {extra}")

    root = _require_nonempty_str(rec["root"], f"{prefix}.root")
    current = _require_nonempty_str(rec["current"], f"{prefix}.current")

    kind = rec["kind"]
    if not isinstance(kind, str) or kind not in VALID_KINDS:
        raise ReconciliationError(f"{prefix}.kind: invalid value {kind!r}")

    status = rec["status"]
    if not isinstance(status, str) or status not in VALID_STATUSES:
        raise ReconciliationError(f"{prefix}.status: invalid value {status!r}")
    if status != "COMPLETED":
        raise ReconciliationError(f"{prefix}.status: expected COMPLETED, got {status!r}")

    attempts = rec["attempts"]
    results = rec["results"]
    receipts = rec["receipts"]
    if not _is_strict_int(attempts):
        raise ReconciliationError(f"{prefix}.attempts: must be an integer")
    if not _is_strict_int(results):
        raise ReconciliationError(f"{prefix}.results: must be an integer")
    if not _is_strict_int(receipts):
        raise ReconciliationError(f"{prefix}.receipts: must be an integer")
    if attempts <= 0:
        raise ReconciliationError(f"{prefix}.attempts: must be > 0, got {attempts}")
    if results != attempts:
        raise ReconciliationError(
            f"{prefix}: attempts ({attempts}) must equal results ({results})"
        )
    if receipts != 1:
        raise ReconciliationError(f"{prefix}.receipts: must equal 1, got {receipts}")

    latency_ms = rec["latency_ms"]
    if not _is_strict_number(latency_ms) or latency_ms < 0:
        raise ReconciliationError(
            f"{prefix}.latency_ms: must be a finite number >= 0, got {latency_ms!r}"
        )

    migrated = rec["migrated"]
    if not isinstance(migrated, bool):
        raise ReconciliationError(f"{prefix}.migrated: must be a boolean")
    id_changed = current != root
    if migrated != id_changed:
        raise ReconciliationError(
            f"{prefix}: migrated={migrated} inconsistent with root={root!r} current={current!r}"
        )

    return {
        "root": root,
        "current": current,
        "kind": kind,
        "latency_ms": float(latency_ms),
        "migrated": migrated,
    }


def reconcile(data: Any) -> dict[str, Any]:
    """Validate all tenants and compute per-kind counts and p50/p95/p99 latency."""
    if not isinstance(data, dict):
        raise ReconciliationError("top-level JSON must be an object")

    tenants = set(data.keys())
    if tenants != REQUIRED_TENANTS:
        missing = sorted(REQUIRED_TENANTS - tenants)
        extra = sorted(tenants - REQUIRED_TENANTS)
        raise ReconciliationError(
            f"tenants must be {sorted(REQUIRED_TENANTS)} (missing={missing}, extra={extra})"
        )

    overall_latencies: dict[str, list[float]] = {k: [] for k in sorted(VALID_KINDS)}
    overall_migrated: dict[str, int] = {k: 0 for k in sorted(VALID_KINDS)}
    tenant_summaries: dict[str, Any] = {}

    for tenant in sorted(REQUIRED_TENANTS):
        records = data[tenant]
        if not isinstance(records, list):
            raise ReconciliationError(f"{tenant}: value must be a list")
        if not records:
            raise ReconciliationError(f"{tenant}: record list must not be empty")

        seen_roots: set[str] = set()
        seen_currents: set[str] = set()
        migrated_currents: list[str] = []
        latencies: dict[str, list[float]] = {k: [] for k in sorted(VALID_KINDS)}
        migrated_counts: dict[str, int] = {k: 0 for k in sorted(VALID_KINDS)}

        for idx, raw_rec in enumerate(records):
            rec = _validate_record(tenant, idx, raw_rec)
            root = rec["root"]
            current = rec["current"]
            if root in seen_roots:
                raise ReconciliationError(f"{tenant}: duplicate root {root!r}")
            if current in seen_currents:
                raise ReconciliationError(f"{tenant}: duplicate current {current!r}")
            seen_roots.add(root)
            seen_currents.add(current)
            if rec["migrated"]:
                migrated_currents.append(current)

            kind = rec["kind"]
            latencies[kind].append(rec["latency_ms"])
            overall_latencies[kind].append(rec["latency_ms"])
            if rec["migrated"]:
                migrated_counts[kind] += 1
                overall_migrated[kind] += 1

        for current in migrated_currents:
            if current in seen_roots:
                raise ReconciliationError(
                    f"{tenant}: migrated current {current!r} collides with another root"
                )

        for kind in sorted(VALID_KINDS):
            if not latencies[kind]:
                raise ReconciliationError(f"{tenant}: missing required kind {kind!r}")

        tenant_summaries[tenant] = {
            "total": len(records),
            "migrated": sum(migrated_counts.values()),
            "kinds": {
                kind: _summarize_kind(latencies[kind], migrated_counts[kind])
                for kind in sorted(VALID_KINDS)
            },
        }

    return {
        "ok": True,
        "tenants": tenant_summaries,
        "overall": {
            "total": sum(len(v) for v in overall_latencies.values()),
            "migrated": sum(overall_migrated.values()),
            "kinds": {
                kind: _summarize_kind(overall_latencies[kind], overall_migrated[kind])
                for kind in sorted(VALID_KINDS)
            },
        },
    }


def reconcile_file(path: str | pathlib.Path) -> dict[str, Any]:
    file_path = pathlib.Path(path)
    if not file_path.is_file():
        raise ReconciliationError(f"input file not found: {path}")
    try:
        raw = file_path.read_text(encoding="utf-8")
    except OSError as exc:
        raise ReconciliationError(f"cannot read {path}: {exc}") from exc
    return reconcile(parse_json(raw))


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    if len(args) != 1:
        print("usage: reconcile044.py <json-path>", file=sys.stderr)
        return 2
    try:
        report = reconcile_file(args[0])
    except ReconciliationError as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(report, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
