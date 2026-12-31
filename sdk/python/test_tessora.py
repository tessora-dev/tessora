import unittest

from tessora import Worker, catalog, simulate, validate


class ContractTest(unittest.TestCase):
    def test_closed_ports(self):
        key = "procurement.review@1.0.0"
        spec = catalog()[key]
        request = {"warranty": True, "request": "none"}
        validate(spec["inputs"], request)
        output = simulate(key, request, "lab")
        validate(spec["outputs"], output)
        for bad in ({"warranty": "yes", "request": "none"}, {}, dict(request, token="ignored")):
            with self.assertRaises(ValueError):
                validate(spec["inputs"], bad)
        with self.assertRaises(ValueError):
            validate(spec["outputs"], dict(output, reasoning="private"))

    def test_sealed_comparison(self):
        key = "procurement.compare@1.0.0"
        data = {"bids": [
            {"vendor": "A", "amount": "100", "compliant": True},
            {"vendor": "B", "amount": "1", "compliant": False},
            {"vendor": "C", "amount": "80", "compliant": True},
        ]}
        validate(catalog()[key]["inputs"], data)
        self.assertEqual(simulate(key, data, "lab")["result"], "C")
        data["bids"][0]["amount"] = "01"
        with self.assertRaises(ValueError):
            validate(catalog()[key]["inputs"], data)

    def test_only_the_local_sidecar(self):
        # The worker calls nothing outside its pod.
        for bad in ("https://127.0.0.1:7410", "http://controller:8443", "http://localhost:7410", "http://127.0.0.1:7410/v1"):
            with self.assertRaises(ValueError):
                Worker(bad, "lab", "/var/run/tessora/token")
        Worker("http://127.0.0.1:7410", "lab", "/var/run/tessora/token")
