"""Check the exact history-v1 delta and its independent strict control offline."""

import difflib
from hashlib import sha256
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / "profiles/history-v1"
RUN = ROOT / "design/release-gates/history-v1"
CASE = "examples/history-publish-lost.json"
MATRIX = "acceptance/golden-matrix.json"
SCHEDULE = "acceptance/schedules/history-publish-lost.json"


class HistoryProfile(unittest.TestCase):
    def test_only_schedule_and_commitment_changed(self):
        raw = (PROFILE / "profile.json").read_bytes()
        self.assertEqual(sha256(raw).hexdigest(), "08e48f377c3ec3edff3ea477e5faf61f99189f7dd82649987fb6850e01cbe6d1")
        metadata = json.loads(raw)
        self.assertEqual(set(metadata["replacements"]), {MATRIX, SCHEDULE})
        ruling = (ROOT / "internal/verify/corrections/confirm-before-claim-v1.json").read_bytes()
        self.assertEqual(sha256(ruling).hexdigest(), metadata["correctionSHA256"])
        decision = json.loads(ruling)
        self.assertEqual(metadata["decision"], decision["decision"])
        self.assertTrue((ROOT / metadata["decision"]).is_file())
        patch = []
        # These two JSON fixtures contain only ASCII keys and integral numbers.
        for name in (MATRIX, SCHEDULE):
            pins = metadata["replacements"][name]
            new = (PROFILE / name).read_bytes()
            self.assertEqual(sha256(new).hexdigest(), pins["replacementSHA256"])
            obj = json.loads(new)
            if name == MATRIX:
                row, = [r for r in obj if r["file"] == CASE]
                self.assertEqual(row["scheduleDigest"], decision["correctedSchedule"])
                self.assertEqual(row["digest"], decision["expectedReplay"])
                row["scheduleDigest"] = decision["originalSchedule"]
            else:
                steps = obj["steps"]
                self.assertEqual(steps[5:7], decision["steps"])
                steps[5], steps[6] = steps[6], steps[5]
                steps[5]["order"], steps[6]["order"] = 6, 7
            original = json.dumps(obj, ensure_ascii=False, indent=2) + "\n"
            self.assertEqual(sha256(original.encode()).hexdigest(), pins["originalSHA256"])
            patch.extend(difflib.unified_diff(original.splitlines(True), new.decode().splitlines(True),
                                              "a/" + name, "b/" + name))
        self.assertEqual("".join(patch), (RUN / "schedule.patch").read_text())

    def test_distinct_results(self):
        raw = (RUN / "report.json").read_bytes()
        report = json.loads(raw)
        self.assertEqual((report["profile"], report["outcome"], report["exit"]), ("history-v1", "MATCH", 0))
        self.assertIs(report["releaseEligible"], False)
        self.assertNotIn("status", report)
        observed = report["evidence"]
        self.assertNotIn("scheduleCorrection", observed)
        self.assertEqual(observed["profileSHA256"], sha256((PROFILE / "profile.json").read_bytes()).hexdigest())
        for suite, code, status, reason in [
            ("contracts", 0, "PASS", "verified"),
            ("schemas", 0, "PASS", "verified"),
            ("database", 0, "PASS", "verified"),
            ("authority", 0, "PASS", "verified"),
            ("integration", 0, "PASS", "verified"),
            ("signatures", 2, "BLOCKED", "independent_trust_required"),
            ("histories", 1, "FAIL", "intervention_mismatch"),
        ]:
            summary = json.loads((RUN / "strict" / (suite + ".json")).read_bytes())
            self.assertEqual(summary["suite"], suite)
            self.assertEqual((summary["exit"], summary["status"], summary["reason"]), (code, status, reason))
            ref, = summary["evidence"]
            self.assertRegex(ref, "^sha256:[a-f0-9]{64}$")
            content = (RUN / "strict" / (ref[7:] + ".json")).read_bytes()
            self.assertEqual(sha256(content).hexdigest(), ref[7:])
            data = json.loads(content)
            self.assertEqual(data["manifest"], observed["manifest"])
            self.assertEqual(data["reason"], reason)
            if suite == "signatures":
                self.assertNotIn("trust", data)
            elif suite == "histories":
                strict = data
        for result in (strict, observed):
            self.assertEqual((result["trials"], result["rows"], result["observedHistories"]), (68, 936, 5))
            self.assertEqual(result["driver"], "docker-local")
            self.assertEqual([run["status"] for run in result["runs"]], ["PASS"] * 3)
        for key in ("engineeringReplay", "profileSimulations", "reviewSimulations"):
            self.assertEqual(observed[key], strict[key])
        base = strict["frozenSimulations"]
        current = observed["profileInterventions"]
        self.assertEqual(len(current), 19)
        self.assertEqual(set(current), set(base))
        self.assertEqual([k for k in current if current[k] != base[k]], [CASE])
        self.assertEqual(observed["strictControl"], base[CASE])
        self.assertEqual(base[CASE]["firstSequence"], 11)
        self.assertFalse(base[CASE]["match"])
        self.assertTrue(all(r["match"] for r in current.values()))
        self.assertEqual(current[CASE]["digest"], base[CASE]["expectedDigest"])
        for item in (base[CASE], current[CASE]):
            self.assertEqual([item[k] for k in ("rows", "writes", "commits", "lookups", "human", "exits")],
                             [17, 1, 1, 1, 2, 1])
