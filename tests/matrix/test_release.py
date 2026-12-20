"""Validate the release follow-up independently of the original Phase 6 reports."""
from hashlib import sha256
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / "design/release-gates/evidence"
CORRECTION = ROOT / "internal/verify/corrections/confirm-before-claim-v1.json"
CONFLICT = "examples/history-publish-lost.json"


class ReleaseEvidence(unittest.TestCase):
    def read_report(self, name, code=0, reason="verified"):
        report = json.loads((EVIDENCE / (name + ".json")).read_bytes())
        suite = name.removeprefix("strict-")
        self.assertEqual(report["suite"], suite)
        self.assertEqual(report["edition"], "0.6.0")
        self.assertEqual((report["exit"], report["status"], report["reason"]),
                         (code, ("PASS", "FAIL", "BLOCKED")[code], reason))
        ref, = report["evidence"]
        self.assertRegex(ref, r"^sha256:[a-f0-9]{64}$")
        raw = (EVIDENCE / (ref[7:] + ".json")).read_bytes()
        self.assertEqual("sha256:" + sha256(raw).hexdigest(), ref)
        data = json.loads(raw)
        self.assertEqual(data["manifest"], "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e")
        self.assertEqual(data["version"], "phase6.3")
        self.assertEqual(data["command"], "tessora verify " + suite)
        self.assertEqual((data["actual"], data["reason"]), (report["status"], reason))
        if suite in ("database", "authority", "integration", "histories"):
            self.assertEqual(data["driver"], "docker-local")
            self.assertEqual(len(data["runs"]), {"database": 1, "authority": 2, "integration": 5, "histories": 3}[suite])
            for run in data["runs"]:
                self.assertEqual(run["status"], "PASS")
                self.assertTrue(run["required"])
        return data

    def test_strict_and_corrected(self):
        strict = self.read_report("strict-histories", 1, "intervention_mismatch")
        self.assertNotIn("scheduleCorrection", strict)
        corrected = self.read_report("histories", 1, "strict_mismatch_correction_matched")
        self.assertEqual(corrected["replay"], "COMPLETE")
        groups = ("engineeringReplay", "profileSimulations", "reviewSimulations", "frozenSimulations")
        for key in groups:
            self.assertEqual(strict[key], corrected[key])
        self.assertEqual(sum(len(corrected[key]) for key in groups), 63)
        for data in (strict, corrected):
            self.assertEqual((data["trials"], data["rows"], data["observedHistories"]), (68, 936, 5))
        original = strict["frozenSimulations"]
        self.assertEqual([k for k, v in original.items() if not v["match"]], [CONFLICT])
        mismatch = original[CONFLICT]
        self.assertEqual((mismatch["firstSequence"], mismatch["observedKind"], mismatch["expectedKind"]),
                         (11, "IncidentClaimed", "EffectObserved"))
        overlay = corrected["scheduleCorrection"]
        raw = CORRECTION.read_bytes()
        self.assertEqual(overlay["sha256"], sha256(raw).hexdigest())
        ruling = json.loads(raw)
        self.assertEqual(ruling["decision"], "design/release-gates/ADR-001-confirm-before-claim.md")
        self.assertTrue((ROOT / ruling["decision"]).is_file())
        for field in ("id", "decision", "schedule", "originalSchedule", "correctedSchedule"):
            self.assertEqual(overlay[field], ruling[field])
        self.assertEqual(mismatch["digest"], ruling["originalReplay"])
        applied = overlay["observation"]
        self.assertEqual(applied["digest"], ruling["expectedReplay"])
        self.assertEqual(applied["digest"], mismatch["expectedDigest"])
        self.assertTrue(applied["match"])
        for observation in (applied, mismatch):
            self.assertTrue(observation["countersMatch"])
            self.assertEqual([observation[k] for k in ("rows", "writes", "commits", "lookups", "exits", "human")],
                             [17, 1, 1, 1, 1, 2])

    def test_trust_boundary(self):
        data = self.read_report("signatures", 2, "independent_trust_required")
        self.assertNotIn("trust", data)
        self.assertEqual(data["inheritedDocuments"], 8)
        self.assertEqual(data["parentArchive"], "230ddea700d2b0d3d59d62e014d551299d85312e9aa2b3ba97efa49cde8fb194")
        self.assertEqual(len(data["requiredBindings"]), 23)
        inherited = data["inheritedKeyIDs"]
        self.assertEqual(inherited, sorted(set(inherited)))
        self.assertEqual(len(inherited), 19)
        self.assertEqual(set(data["requiredBindings"]) - set(inherited),
                         {"bundle60", "host60", "release60", "research60"})
        for binding in data["requiredBindings"].values():
            self.assertEqual(set(binding), {"jwkDigest", "typ"})
            self.assertRegex(binding["jwkDigest"], r"^sha256:[a-f0-9]{64}$")
        self.assertEqual((data["signatures"], data["mutations"], data["wrongPurposeControls"]), (52, 156, 2))

    def test_remaining_suites(self):
        for name in ("contracts", "schemas", "database", "authority", "integration"):
            self.read_report(name)

    def test_full_load(self):
        lines = (EVIDENCE.parent / "t35.log").read_text().splitlines()
        self.assertTrue(any("=on/on/192MB/pglz" in line for line in lines))
        self.assertTrue(any("--- PASS: TestT35 " in line for line in lines))
        data, = [json.loads(line.split("T35 ", 1)[1]) for line in lines if "T35 {" in line]
        self.assertEqual((data["dispatchers"], data["concurrency"]), (2, 100))
        self.assertGreaterEqual(data["durationSeconds"], 1800)
        self.assertEqual(len(data["minuteCompletions"]), 30)
        self.assertEqual(len(data["minuteBacklog"]), 30)
        self.assertEqual(sum(data["minuteCompletions"]), data["completedInWindow"])
        self.assertAlmostEqual(data["tasksPerSecond"], data["completedInWindow"] / data["durationSeconds"])
        self.assertGreaterEqual(data["tasksPerSecond"], 50)
        self.assertLess(data["readyToDispatchMsP50P95P99"][1], 2000)
        self.assertEqual(data["acceptedIncludingDrain"], data["completedInWindow"] + data["concurrency"])
        self.assertEqual(data["attempts"], data["acceptedIncludingDrain"])
        for field in ("failed", "duplicateAccepted", "duplicateDeliveries", "pendingAfterDrain"):
            self.assertEqual(data[field], 0)
