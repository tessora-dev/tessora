"""Recheck archived Phase 6 evidence without starting any services."""
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import sys
import unittest

from report import check_log, validate_window

BASE = Path(__file__).resolve().parents[2] / "design/phase6"


class Evidence(unittest.TestCase):
    def test_wrapper_failure_is_not_a_clean_run(self):
        with self.assertRaisesRegex(ValueError, "wrapper error"):
            check_log((BASE / "rejected-wrapper.log").read_text().splitlines())

    def test_windows(self):
        report = subprocess.check_output([sys.executable, str(Path(__file__).with_name("report.py")),
                                          str(BASE / "full.log")])
        self.assertEqual(report, (BASE / "matrix.json").read_bytes())
        full = json.loads(report)
        self.assertEqual(full["comparison"], "NO_REFERENCE")
        for cut in ("database", "restart", "broker"):
            raw = (BASE / (cut + ".log")).read_text()
            check_log(raw.splitlines())
            self.assertNotIn("FAIL", raw)
            self.assertIn("cut=" + cut + " elapsed=150s resumed=", raw)
            window, = [json.loads(line.split("WINDOW ", 1)[1]) for line in raw.splitlines()
                       if "WINDOW " in line]
            self.assertEqual([window[k] for k in ("Clients", "Workers", "Shared", "Rep")],
                             [64, 8, True, 1])
            validate_window(window)

    def test_verifier(self):
        path = BASE / "evidence"
        expected = {"histories": (1, "FAIL", "intervention_mismatch"),
                    "signatures": (2, "BLOCKED", "independent_trust_required")}
        for suite in ("contracts", "schemas", "histories", "signatures", "database", "authority", "integration"):
            report = json.loads((path / (suite + ".json")).read_bytes())
            self.assertEqual(report["suite"], suite)
            self.assertEqual((report["exit"], report["status"], report["reason"]),
                             expected.get(suite, (0, "PASS", "verified")))
            digest, = report["evidence"]
            self.assertRegex(digest, r"^sha256:[a-f0-9]{64}$")
            raw = (path / (digest[7:] + ".json")).read_bytes()
            self.assertEqual(sha256(raw).hexdigest(), digest[7:])
            data = json.loads(raw)
            self.assertEqual(data["command"], "tessora verify " + suite)
            self.assertEqual(data["actual"], report["status"])
            self.assertEqual(data["reason"], report["reason"])
            self.assertEqual(data["manifest"], "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e")
            if suite == "schemas":
                self.assertEqual(len(data["diagnostics"]), 118)
                for diag in data["diagnostics"]:
                    self.assertEqual(diag["observed"], diag["expectedPhase"])
            if suite == "histories":
                self.assertEqual((data["trials"], data["rows"]), (68, 936))
                total = sum(len(data[group]) for group in ("engineeringReplay", "profileSimulations",
                                                           "reviewSimulations", "frozenSimulations"))
                self.assertEqual(total + data["observedHistories"], 68)
                failed = {k: v for k, v in data["frozenSimulations"].items() if not v["match"]}
                self.assertEqual(list(failed), ["examples/history-publish-lost.json"])
                mismatch = next(iter(failed.values()))
                self.assertEqual((mismatch["firstSequence"], mismatch["observedKind"],
                                  mismatch["expectedKind"]), (11, "IncidentClaimed", "EffectObserved"))
                self.assertNotEqual(mismatch["digest"], mismatch["expectedDigest"])
            if suite in ("database", "authority", "integration", "histories"):
                self.assertEqual(data["driver"], "docker-local")
                self.assertEqual(len(data["runs"]), {"database": 1, "authority": 2, "histories": 3, "integration": 5}[suite])
                for run in data["runs"]:
                    self.assertEqual(run["status"], "PASS")
                    self.assertTrue(run["required"])
