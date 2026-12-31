from pathlib import Path
import unittest

from ci_local import ROOT, WORKFLOW, missing, plan


class Plan(unittest.TestCase):
    def test_follows_the_workflow(self):
        offline, names, env = plan()
        text = (ROOT / WORKFLOW).read_text(encoding="utf-8")
        for name in names:
            self.assertIn(f"- {name}\n", text)
        self.assertIn("services", names)
        self.assertIn("python tests/verify.py", offline)
        self.assertIn("go vet ./...", offline)
        self.assertFalse([line for line in offline if "pip install" in line])
        self.assertEqual(Path(env["TESSORA_VERIFY_ROOT"]), ROOT / "spec/tessora-0.6.1/spec")
        self.assertFalse([value for value in env.values() if "${{" in value])

    def test_missing_chrome_is_named(self):
        self.assertTrue([item for item in missing({"TESSORA_TEST_CHROME": "/no/such/chrome"}) if "Chrome" in item])


if __name__ == "__main__":
    unittest.main()
