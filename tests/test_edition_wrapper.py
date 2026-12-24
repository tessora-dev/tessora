"""Exercise wrapper argument handling and exit aggregation without live drivers."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("verify-edition.sh")
SUITES = "contracts schemas signatures histories database authority integration".split()


class EditionWrapper(unittest.TestCase):
    def invoke(self, *args, complete=False, **codes):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            # Stand in only for the process exit protocol. This creates no
            # suite evidence and cannot serve as a release verification run.
            compiler = root / "go"
            compiler.write_text("""#!/bin/sh
set -eu
[ "$1" = build ] && [ "$2" = -o ] || exit 3
cp "$TMPDIR/probe" "$3"
chmod +x "$3"
""")
            compiler.chmod(0o700)
            (root / "probe").write_text("""#!/bin/sh
set -eu
[ "$1" = verify ] || exit 3
echo "$2"
suite=$2
shift 2
while [ "$#" -gt 0 ]; do
  [ "$#" -ge 2 ] || exit 3
  if [ "$1" = --schedule-correction ]; then
    echo "correction for $suite = $2" >&2
  fi
  case "$1" in
    --trust|--trust-sha256) echo "input for $suite $1=[$2]" >&2 ;;
  esac
  shift 2
done
case "$suite" in
  contracts) exit "$CONTRACTS" ;;
  signatures) exit "$SIGNATURES" ;;
  histories) exit "$HISTORIES" ;;
esac
exit 0
""")
            env = dict(PATH=tmp + os.pathsep + os.defpath, TMPDIR=tmp,
                       TESSORA_VERIFY_ROOT="fixture", CONTRACTS="0",
                       SIGNATURES="0", HISTORIES="0")
            if complete:
                env.update(TESSORA_PARENT="parent", TESSORA_BASELINE="baseline",
                           TESSORA_ARCHIVE="archive")
            env.update(codes)
            return subprocess.run(["sh", str(SCRIPT), *args, "new reports"],
                                  cwd=root, env=env, capture_output=True,
                                  text=True, timeout=10)

    def test_missing_inputs_never_start_normal_run(self):
        result = self.invoke()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, "")

    def test_diagnostic_runs_all_without_authorizing_release(self):
        for codes, expected in (({}, 2), ({"CONTRACTS": "2"}, 2),
                                ({"CONTRACTS": "2", "HISTORIES": "1"}, 1),
                                ({"SIGNATURES": "3", "HISTORIES": "1"}, 3)):
            with self.subTest(codes=codes):
                result = self.invoke("--diagnose", **codes)
                self.assertEqual(result.stdout.splitlines(), SUITES)
                self.assertEqual(result.returncode, expected, result.stderr)

    def test_correction_is_exclusive_to_history_and_cannot_pass(self):
        correction = "confirm-before-claim-v1"
        for args in ((), ("--diagnose",)):
            for code, expected in ((1, 1), (0, 3)):
                result = self.invoke(*args, complete=True, HISTORIES=str(code),
                                     TESSORA_SCHEDULE_CORRECTION=correction)
                self.assertEqual(result.stdout.splitlines(), SUITES)
                self.assertEqual([s for s in result.stderr.splitlines()
                                  if s.startswith("correction for ")],
                                 ["correction for histories = " + correction])
                self.assertEqual(result.returncode, expected, result.stderr)

    def test_only_signatures_receive_trust_arguments(self):
        for args in ((), ("--diagnose",)):
            for path, pin in (("", ""), ("input with spaces", ""),
                              ("", "fixture-pin"), ("input with spaces", "fixture-pin")):
                with self.subTest(args=args, path=path, pin=pin):
                    result = self.invoke(*args, complete=True, SIGNATURES="2",
                                         TESSORA_TRUST=path, TESSORA_TRUST_SHA256=pin)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertEqual(result.stdout.splitlines(), SUITES)
                    expected = [f"input for signatures --trust=[{path}]",
                                f"input for signatures --trust-sha256=[{pin}]"]
                    self.assertCountEqual([s for s in result.stderr.splitlines()
                                           if s.startswith("input for ")],
                                          expected if path or pin else [])

    def test_complete_inputs_still_propagate_results(self):
        for code in range(4):
            result = self.invoke(complete=True, SIGNATURES=str(code))
            self.assertEqual(result.stdout.splitlines(), SUITES)
            self.assertEqual(result.returncode, code, result.stderr)
