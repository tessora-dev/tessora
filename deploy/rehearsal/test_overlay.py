"""Offline staging checks. Rendering reads local resources only."""
from pathlib import Path
import subprocess
import unittest

import yaml

BASE = Path(__file__).resolve().parent


class Rehearsal(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        rendered = subprocess.check_output(["kubectl", "kustomize", str(BASE)])
        cls.items = {}
        for item in yaml.safe_load_all(rendered):
            key = (item["kind"], item["metadata"]["name"])
            if key in cls.items or item["metadata"]["namespace"] != "tessora":
                raise ValueError("duplicate or unscoped resource")
            cls.items[key] = item

    def test_workloads(self):
        config = yaml.safe_load((BASE / "kustomization.yaml").read_text())
        images = {i["name"].split("/")[-1]: i["name"] + "@" + i["digest"] for i in config["images"]}
        accounts = set()
        for (kind, name), obj in self.items.items():
            if kind not in ("Deployment", "Job"):
                continue
            spec = obj["spec"]
            pod = spec["template"]["spec"]
            account = pod["serviceAccountName"]
            self.assertIn(("ServiceAccount", account), self.items)
            self.assertNotIn(account, accounts)
            accounts.add(account)
            self.assertFalse(pod.get("initContainers"))
            container, = pod["containers"]
            image = images["worker" if name.startswith("worker-") else "control"]
            self.assertRegex(image, r"^registry\.invalid/tessora/\w+@sha256:[a-f0-9]{64}$")
            self.assertEqual(container["image"], image)
            for key in ("limits", "requests"):
                self.assertTrue({"cpu", "memory"} <= container["resources"][key].keys())
            if kind == "Job":
                self.assertIs(spec["suspend"], True)
                continue
            self.assertEqual(spec["replicas"], 0)
            self.assertIn("readinessProbe", container)
            self.assertTrue(0 < pod["terminationGracePeriodSeconds"] <= 60)
            if not name.startswith("worker-"):
                self.assertIn(("PodDisruptionBudget", name), self.items)
        self.assertEqual(accounts, {"worker-echo", "worker-length", "scheduler",
                                    "dispatcher", "api", "migration", "canary"})

    def test_network_and_scaling(self):
        policy = self.items["NetworkPolicy", "default-deny"]["spec"]
        self.assertEqual(policy["podSelector"], {})
        self.assertEqual(set(policy["policyTypes"]), {"Ingress", "Egress"})
        self.assertFalse(policy.get("ingress") or policy.get("egress"))
        for pool in ("echo", "length"):
            scaler = self.items["ScaledObject", "worker-" + pool]
            self.assertEqual(scaler["metadata"]["annotations"]["autoscaling.keda.sh/paused"], "true")
            queries = set()
            for trigger in scaler["spec"]["triggers"]:
                self.assertEqual(trigger["authenticationRef"]["name"], "scale-mtls")
                self.assertEqual(trigger["metadata"]["ignoreNullValues"], "false")
                queries.add(trigger["metadata"]["query"])
            self.assertEqual(queries, {
                'max(tessora_' + metric + '{namespace="tessora",pool="' + pool + '",class="interactive"})'
                for metric in ("pending", "oldest_seconds")})


if __name__ == "__main__":
    unittest.main()
