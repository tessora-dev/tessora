"""Protocol probes only. These stand-ins cannot produce candidate evidence."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("verify-internal.sh")
NAMES = "ISSUER_POLICY ISSUER_POLICY_SHA256 VERIFY_ROOT ARCHIVE TRUST TRUST_SHA256 ISSUER_KEY ATTESTATION".split()


class InternalGate(unittest.TestCase):
    def run_gate(self, newer=False, **extra):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "tests").mkdir()
            (root / "tests/verify-edition.sh").write_text("""set -eu
[ "$1" = "$EXPECTED" ] && [ "$2" = "out dir" ] || exit 3
echo candidate
exit "${SUITE:-0}"
""")
            compiler = root / "go"
            compiler.write_text("""#!/bin/sh
set -eu
[ "$1" = build ] && [ "$2" = -o ] && [ "$4" = ./cmd/tessora-issuer ] || exit 3
cp "$TMPDIR/probe" "$3"
chmod +x "$3"
""")
            compiler.chmod(0o700)
            (root / "probe").write_text("""#!/bin/sh
set -eu
[ -z "${SSH_AUTH_SOCK:-}" ] || exit 3
[ "$GOPROXY" = off ] && [ "$GOTOOLCHAIN" = local ] || exit 3
[ "$GOWORK" = off ] && [ "$GOENV" = off ] || exit 3
[ -z "${GOPRIVATE:-}${GONOPROXY:-}" ] || exit 3
if [ "$EXPECTED" = --edition-063 ]; then [ "$1" = "$EXPECTED" ] || exit 3; shift; fi
[ "$1" = verify ] || exit 3
shift
while [ "$#" -gt 0 ]; do
  echo "$1=$2"
  shift 2
done
if [ -e checked ]; then exit "${AFTER:-0}"; fi
touch checked
exit "${BEFORE:-0}"
""")
            env = dict(PATH=tmp + os.pathsep + os.defpath, TMPDIR=tmp, SSH_AUTH_SOCK="unused",
                       GOPRIVATE="*", GONOPROXY="*", GOENV="ambient", GOWORK="ambient")
            env.update({"TESSORA_" + k: "test " + k for k in NAMES})
            env.update(extra)
            env["EXPECTED"] = "--edition-063" if newer else "--candidate"
            return subprocess.run(["sh", str(SCRIPT), *(["--edition-063"] if newer else []), "out dir"], cwd=root,
                                  env=env, capture_output=True, text=True, timeout=10)

    def test_required(self):
        for field in NAMES:
            r = self.run_gate(**{"TESSORA_" + field: ""})
            self.assertEqual((r.returncode, r.stdout), (2, ""))
        self.assertEqual(self.run_gate(TESSORA_PARENT="old").returncode, 3)

    def test_binding_and_recheck(self):
        r = self.run_gate()
        self.assertEqual(r.returncode, 0, r.stderr)
        expected = ["--root=test VERIFY_ROOT", "--archive=test ARCHIVE",
                    "--candidate=profiles/edition-0.6.2", "--trust=test TRUST",
                    "--trust-sha256=test TRUST_SHA256", "--policy=test ISSUER_POLICY",
                    "--policy-sha256=test ISSUER_POLICY_SHA256",
                    "--issuer-key=test ISSUER_KEY", "--attestation=test ATTESTATION"]
        self.assertEqual(r.stdout.splitlines(), expected + ["candidate"] + expected)
        for step in ["BEFORE", "SUITE", "AFTER"]:
            for code in ("1", "2", "3"):
                r = self.run_gate(**{step: code})
                self.assertEqual(r.returncode, int(code), r.stderr)
                self.assertEqual("candidate\n" in r.stdout, step != "BEFORE")
                self.assertNotIn("checks passed", r.stderr)

    def test_reissue_policy_both_sides(self):
        r = self.run_gate(newer=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.count("--candidate=profiles/edition-0.6.3\n"), 2)
        self.assertNotIn("0.6.2", r.stdout)
        for stage in ("BEFORE", "AFTER"):
            r = self.run_gate(newer=True, **{stage: "1"})
            self.assertEqual(r.returncode, 1)
            self.assertEqual("candidate\n" in r.stdout, stage == "AFTER")
            self.assertNotIn("checks passed", r.stderr)
        self.assertEqual(self.run_gate(newer=True, TESSORA_ATTESTATION="").returncode, 2)
