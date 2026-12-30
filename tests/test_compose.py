"""The lab Compose file can turn on every feature the deployed cell can."""
import re
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]


def settings(*paths):
    names = set()
    for path in paths:
        for source in sorted((ROOT / path).glob("*.go")):
            if not source.name.endswith("_test.go"):
                names |= set(re.findall(r'(?:[gG]etenv|LookupEnv)\("(TESSORA_[A-Z0-9_]+)"\)', source.read_text()))
    return names


class Compose(unittest.TestCase):
    def test_shared_settings(self):
        deployed = settings("cmd/control", "internal/workload")
        lab = settings("cmd/server", "examples/packs")
        shared = deployed & lab
        # Guard the extraction itself: these are the features of phase 1.
        self.assertLessEqual(
            {"TESSORA_TENANT", "TESSORA_NAMESPACE", "TESSORA_DOMAIN_PACK", "TESSORA_PACK_RELEASE",
             "TESSORA_OIDC_SECRET_FILE", "TESSORA_WORKFLOW_RECOVERY", "TESSORA_RECONCILIATION_KEY"},
            shared,
        )
        services = yaml.safe_load((ROOT / "compose.yaml").read_text())["services"]
        first, second = (dict(services[name]["environment"]) for name in ["scheduler", "scheduler2"])
        self.assertEqual(shared - set(first), set(), "settings the lab scheduler never receives")
        self.assertEqual(second.pop("PORT"), "8081")
        self.assertEqual(first, second, "the two lab schedulers must be configured alike")
        self.assertEqual(services["scheduler"]["volumes"], services["scheduler2"]["volumes"])
        # A file setting is useless without a place to mount the file.
        mounts = {v.rsplit(":", 2)[-2] for v in services["scheduler"]["volumes"]}
        self.assertLessEqual({"/pack", "/oidc"}, mounts)
        # The lab treats a present but empty key as a configuration error.
        self.assertIsNone(first["TESSORA_RECONCILIATION_KEY"])


if __name__ == "__main__":
    unittest.main()
