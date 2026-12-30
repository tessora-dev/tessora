"""Unit and CLI tests for reconcile044.py using synthetic datasets only."""

from __future__ import annotations

import contextlib
import io
import json
import pathlib
import subprocess
import sys
import tempfile
import unittest

from reconcile044 import ReconciliationError, main, parse_json, reconcile

SCRIPT = pathlib.Path(__file__).resolve().with_name("reconcile044.py")


def make_record(
    root: str,
    *,
    current: str | None = None,
    kind: str = "map",
    status: str = "COMPLETED",
    attempts: int = 1,
    results: int = 1,
    receipts: int = 1,
    latency_ms: int | float = 12.5,
    migrated: bool = False,
) -> dict:
    return {
        "root": root,
        "current": root if current is None else current,
        "kind": kind,
        "status": status,
        "attempts": attempts,
        "results": results,
        "receipts": receipts,
        "latency_ms": latency_ms,
        "migrated": migrated,
    }


def make_valid_payload() -> dict[str, list[dict]]:
    return {
        "acme": [
            make_record("a-m1", kind="map", latency_ms=10, migrated=False),
            make_record(
                "a-m2",
                current="a-m2-v2",
                kind="map",
                attempts=3,
                results=3,
                latency_ms=30,
                migrated=True,
            ),
            make_record("a-r1", kind="review", latency_ms=0, migrated=False),
            make_record(
                "a-r2",
                current="a-r2-v2",
                kind="review",
                latency_ms=40.5,
                migrated=True,
            ),
        ],
        "beta": [
            make_record(
                "b-m1",
                current="b-m1-v2",
                kind="map",
                latency_ms=20,
                migrated=True,
            ),
            make_record("b-r1", kind="review", latency_ms=25, migrated=False),
        ],
    }


class Reconcile044PositiveTests(unittest.TestCase):
    def test_valid_multi_tenant_summary_and_percentiles(self) -> None:
        payload = {
            "acme": [
                *[
                    make_record(
                        f"a-map-{i}",
                        current=f"a-map-{i}-v2" if i % 2 == 0 else f"a-map-{i}",
                        kind="map",
                        attempts=2,
                        results=2,
                        latency_ms=i,
                        migrated=(i % 2 == 0),
                    )
                    for i in range(1, 101)
                ],
                make_record("a-rev-1", kind="review", latency_ms=5.0, migrated=False),
                make_record(
                    "a-rev-2",
                    current="a-rev-2-v2",
                    kind="review",
                    latency_ms=15.0,
                    migrated=True,
                ),
            ],
            "beta": [
                make_record("b-map-1", kind="map", latency_ms=0, migrated=False),
                make_record(
                    "b-rev-1",
                    current="b-rev-1-v2",
                    kind="review",
                    latency_ms=100.0,
                    migrated=True,
                ),
            ],
        }
        report = reconcile(payload)
        self.assertTrue(report["ok"])

        acme_map = report["tenants"]["acme"]["kinds"]["map"]
        self.assertEqual(acme_map["count"], 100)
        self.assertEqual(acme_map["migrated"], 50)
        self.assertEqual(acme_map["p50_ms"], 50.0)
        self.assertEqual(acme_map["p95_ms"], 95.0)
        self.assertEqual(acme_map["p99_ms"], 99.0)

        acme_rev = report["tenants"]["acme"]["kinds"]["review"]
        self.assertEqual(acme_rev["count"], 2)
        self.assertEqual(acme_rev["migrated"], 1)
        self.assertEqual(acme_rev["p50_ms"], 5.0)
        self.assertEqual(acme_rev["p95_ms"], 15.0)
        self.assertEqual(acme_rev["p99_ms"], 15.0)

        self.assertEqual(report["tenants"]["beta"]["total"], 2)
        self.assertEqual(report["tenants"]["beta"]["migrated"], 1)
        self.assertEqual(report["overall"]["total"], 104)
        self.assertEqual(report["overall"]["migrated"], 52)
        self.assertEqual(report["overall"]["kinds"]["map"]["count"], 101)
        self.assertEqual(report["overall"]["kinds"]["review"]["count"], 3)

    def test_cli_succeeds_with_single_json_argument(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = pathlib.Path(tmp) / "valid.json"
            path.write_text(json.dumps(make_valid_payload()), encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, str(SCRIPT), str(path)],
                capture_output=True,
                text=True,
                check=False,
            )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(proc.stderr, "")
        parsed = json.loads(proc.stdout)
        self.assertTrue(parsed["ok"])
        self.assertEqual(parsed["overall"]["total"], 6)
        self.assertEqual(parsed["overall"]["migrated"], 3)


class Reconcile044NegativeTests(unittest.TestCase):
    def test_rejects_duplicate_json_keys(self) -> None:
        dup_top = (
            '{"acme": ['
            + json.dumps(make_record("m1", kind="map"))
            + ","
            + json.dumps(make_record("r1", kind="review"))
            + '], "acme": [], "beta": []}'
        )
        with self.assertRaisesRegex(ReconciliationError, "duplicate JSON key"):
            parse_json(dup_top)

        dup_field = (
            '{"acme": [{"root":"m1","current":"m1","kind":"map","status":"COMPLETED",'
            '"attempts":1,"results":1,"receipts":1,"receipts":1,"latency_ms":1,"migrated":false}],'
            '"beta": []}'
        )
        with self.assertRaisesRegex(ReconciliationError, "duplicate JSON key"):
            parse_json(dup_field)

    def test_rejects_non_finite_json_constants(self) -> None:
        for token in ("NaN", "Infinity", "-Infinity"):
            raw = (
                '{"acme": [{"root":"m1","current":"m1","kind":"map","status":"COMPLETED",'
                f'"attempts":1,"results":1,"receipts":1,"latency_ms":{token},"migrated":false}}],'
                '"beta": []}'
            )
            with self.subTest(token=token), self.assertRaisesRegex(
                ReconciliationError, "invalid JSON constant"
            ):
                parse_json(raw)

    def test_rejects_bad_top_level_shapes_and_tenants(self) -> None:
        cases = [
            [],
            {},
            {"acme": make_valid_payload()["acme"]},
            {**make_valid_payload(), "gamma": make_valid_payload()["beta"]},
            {"acme": "not-a-list", "beta": make_valid_payload()["beta"]},
            {"acme": [], "beta": make_valid_payload()["beta"]},
        ]
        for bad in cases:
            with self.subTest(bad=type(bad).__name__), self.assertRaises(
                ReconciliationError
            ):
                reconcile(bad)

    def test_rejects_missing_kind_in_any_tenant(self) -> None:
        only_map = make_valid_payload()
        only_map["acme"] = [r for r in only_map["acme"] if r["kind"] == "map"]
        with self.assertRaisesRegex(ReconciliationError, "missing required kind 'review'"):
            reconcile(only_map)

        only_review = make_valid_payload()
        only_review["beta"] = [r for r in only_review["beta"] if r["kind"] == "review"]
        with self.assertRaisesRegex(ReconciliationError, "missing required kind 'map'"):
            reconcile(only_review)

    def test_rejects_duplicate_root_current_or_chained_collision(self) -> None:
        dup_root = make_valid_payload()
        dup_root["acme"].append(
            make_record("a-m1", current="a-m1-dup", kind="map", migrated=True)
        )
        with self.assertRaisesRegex(ReconciliationError, "duplicate root"):
            reconcile(dup_root)

        dup_current = make_valid_payload()
        dup_current["acme"].append(
            make_record("a-m3", current="a-m2-v2", kind="map", migrated=True)
        )
        with self.assertRaisesRegex(ReconciliationError, "duplicate current"):
            reconcile(dup_current)

        chained = make_valid_payload()
        chained["acme"].append(
            make_record("a-chain", current="a-m2", kind="map", migrated=True)
        )
        with self.assertRaisesRegex(ReconciliationError, "collides with another root"):
            reconcile(chained)

    def test_rejects_migrated_id_mismatch(self) -> None:
        claimed_true = make_valid_payload()
        claimed_true["acme"][0]["migrated"] = True
        with self.assertRaisesRegex(ReconciliationError, "inconsistent"):
            reconcile(claimed_true)

        claimed_false = make_valid_payload()
        claimed_false["acme"][1]["migrated"] = False
        with self.assertRaisesRegex(ReconciliationError, "inconsistent"):
            reconcile(claimed_false)

    def test_rejects_incomplete_or_invalid_status(self) -> None:
        for status in ("INCIDENT", "WAITING", "RUNNING", "FAILED", ""):
            payload = make_valid_payload()
            payload["beta"][0]["status"] = status
            with self.subTest(status=status), self.assertRaises(ReconciliationError):
                reconcile(payload)

    def test_rejects_attempts_results_receipts_invariants(self) -> None:
        mutations = [
            {"attempts": 0, "results": 0},
            {"attempts": -1, "results": -1},
            {"attempts": 2, "results": 1},
            {"attempts": 1, "results": 2},
            {"receipts": 0},
            {"receipts": 2},
            {"receipts": -1},
            {"attempts": True, "results": True},
            {"receipts": True},
            {"attempts": 1.0, "results": 1.0},
            {"receipts": 1.0},
        ]
        for patch in mutations:
            payload = make_valid_payload()
            payload["acme"][0].update(patch)
            with self.subTest(patch=patch), self.assertRaises(ReconciliationError):
                reconcile(payload)

    def test_rejects_invalid_fields_and_values(self) -> None:
        mutations = [
            {"kind": "call"},
            {"root": ""},
            {"root": "   "},
            {"current": ""},
            {"latency_ms": -0.01},
            {"latency_ms": float("nan")},
            {"latency_ms": float("inf")},
            {"latency_ms": True},
            {"latency_ms": "12.5"},
            {"migrated": 0},
            {"migrated": "false"},
            {"extra": 1},
        ]
        for patch in mutations:
            payload = make_valid_payload()
            payload["acme"][0].update(patch)
            with self.subTest(patch=patch), self.assertRaises(ReconciliationError):
                reconcile(payload)

        missing_field = make_valid_payload()
        del missing_field["acme"][0]["receipts"]
        with self.assertRaisesRegex(ReconciliationError, "missing fields"):
            reconcile(missing_field)

    def test_cli_argument_and_failure_exit_codes(self) -> None:
        buf = io.StringIO()
        with contextlib.redirect_stderr(buf):
            self.assertEqual(main([]), 2)
            self.assertEqual(main(["one.json", "two.json"]), 2)
        self.assertIn("usage:", buf.getvalue())

        with tempfile.TemporaryDirectory() as tmp:
            missing = pathlib.Path(tmp) / "missing.json"
            err_buf = io.StringIO()
            with contextlib.redirect_stderr(err_buf):
                self.assertEqual(main([str(missing)]), 1)
            self.assertIn("FAIL:", err_buf.getvalue())

            bad = pathlib.Path(tmp) / "bad.json"
            payload = make_valid_payload()
            payload["beta"][1]["status"] = "WAITING"
            bad.write_text(json.dumps(payload), encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, str(SCRIPT), str(bad)],
                capture_output=True,
                text=True,
                check=False,
            )
        self.assertEqual(proc.returncode, 1)
        self.assertEqual(proc.stdout, "")
        self.assertIn("FAIL:", proc.stderr)


if __name__ == "__main__":
    unittest.main()
