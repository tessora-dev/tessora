from copy import deepcopy
import json
from pathlib import Path
import re
import unittest
from tempfile import TemporaryDirectory
from unittest.mock import Mock, patch

import parity
from parity import MISSING, PROFILE, compare, inventory, mount_sources, route_calls, sha, supported_api


class Drift(unittest.TestCase):
    def test_new_registration_files_require_review(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            for package in ("cmd/server", "cmd/control", "internal/transport"):
                folder = root / package
                folder.mkdir(parents=True)
                (folder / "extra_test.go").touch()
                extra = folder / "extra.go"
                extra.write_text('package fixture\nimport "net/http"\n'
                                 'func add(m *http.ServeMux) { m.Handle("GET /new", nil) }\n')
                self.assertIn(f"{package}/extra.go", mount_sources(root))
                self.assertNotIn(f"{package}/extra_test.go", mount_sources(root))

    def test_computed_registration_fails_before_pin_refresh(self):
        literal = 'route("GET", "human-tasks", "listHumanTasks")'
        self.assertEqual(len(route_calls(literal)), 1)
        for extra in ('add := route\nadd("GET", "debug-"+"tasks", "listHumanTasks")',
                      'var add = (route)',
                      'route("GET", hidden, "listHumanTasks")',
                      'route("GET", "debug-" + "tasks", "listHumanTasks")'):
            with self.assertRaisesRegex(ValueError, "nonliteral"):
                route_calls(literal + "\n" + extra)

    def test_drift(self):
        existing = ("GET", "/one", "one")
        declared = [existing, MISSING]
        compare(declared, [existing])
        for actual in (
            declared,
            [],
            [existing, existing],
            [existing, ("POST", "/new", "new")],
            [("GET", "/one", "changed")],
        ):
            with self.assertRaises(ValueError):
                compare(declared, actual)


class SupportedAPI(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.source = Path("contracts/openapi.json").read_bytes()
        cls.profile = json.loads(PROFILE.read_bytes())
        cls.rows = inventory()["operations"]

    def test_client_document(self):
        profile = self.profile
        document = supported_api(self.source, profile, self.rows)
        self.assertEqual(sha(document.encode()), "6001c83d12d32caaa4139bc81aa9d4bb16828f7c1412e3568fa471a6fc36f5de")
        self.assertEqual(parity.CLIENT.read_bytes(), document.encode())
        client = json.loads(document)
        legacy = json.loads(self.source)
        self.assertEqual(client["info"]["version"], "2.0.0")
        self.assertEqual(legacy["info"]["version"], "1.0.0")
        self.assertEqual(client["security"], legacy["security"])
        self.assertEqual(client["components"], legacy["components"])
        self.assertEqual(set(legacy["paths"]) - set(client["paths"]), {MISSING[1]})
        self.assertEqual(legacy["paths"][MISSING[1]]["post"]["operationId"], MISSING[2])
        self.assertTrue(Path(profile["decision"]).is_file())
        for path, item in client["paths"].items():
            common = item.pop("parameters")
            self.assertEqual(item, legacy["paths"][path])
            for op in item.values():
                params = [p["name"] for p in common + op["parameters"]
                          if p["in"] == "path" and p["required"]]
                self.assertCountEqual(params, re.findall(r"{([^}]+)}", path))

    def test_missing_or_changed_client(self):
        document = supported_api(self.source, self.profile, self.rows).encode()
        with patch.object(parity, "CLIENT", Mock()) as client:
            client.read_bytes.side_effect = FileNotFoundError()
            with self.assertRaisesRegex(ValueError, "missing"):
                parity.verified_client(self.rows)
            client.read_bytes.side_effect = None
            for changed in (document.rstrip(), self.source, b"{"):
                client.read_bytes.return_value = changed
                with self.assertRaisesRegex(ValueError, "drift"):
                    parity.verified_client(self.rows)

    def test_second_missing_or_renamed_route(self):
        for change in (dict(group="absent"), dict(operation="otherExecution")):
            rows = [dict(row, **change) if row["operation"] == "getExecution" else row
                    for row in self.rows]
            with self.assertRaisesRegex(ValueError, "supported route"):
                parity.verified_client(rows)

    def test_registration_drift(self):
        mounted = [r for r in self.rows if r["group"] != "absent"]
        for changed in (mounted[:-1], mounted + mounted[:1],
                        [dict(mounted[0], group="execution")] + mounted[1:],
                        [dict(mounted[0], path=MISSING[1])] + mounted[1:],
                        mounted + [dict(zip(("method", "path", "operation"), MISSING), group="identity")]):
            with self.assertRaises(ValueError):
                supported_api(self.source, self.profile, changed)

    def test_deprecation_drift(self):
        changed = deepcopy(self.profile)
        changed["deprecated"][0]["operation"] = "changePurchase"
        with self.assertRaises(ValueError):
            supported_api(self.source, changed, self.rows)
        with self.assertRaises(ValueError):
            supported_api(self.source + b" ", self.profile, self.rows)
