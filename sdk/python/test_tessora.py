import unittest

from tessora import LOCK, Worker, catalog, simulate, validate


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

    def test_lost_completion_reply(self):
        # The sidecar answers 503 when the Controller's reply did not reach
        # it. The worker sends the same completion again under its lease.
        key = "procurement.review@1.0.0"
        job = {"id": "turn-1", "lease": "lease-1", "manifest": LOCK, "capability": key, "stage": "model",
               "input": {"warranty": True, "request": "none"}}

        def worker(answers):
            w, calls = Worker("http://127.0.0.1:7410", "lab", "/var/run/tessora/token"), []

            def post(action, body, idempotency):
                calls.append((action, idempotency))
                answer = answers[action].pop(0)
                if isinstance(answer, Exception):
                    raise answer
                return answer
            w.post = post
            return w, calls

        lost = RuntimeError("AGENT_HTTP_503")
        w, calls = worker({"claim": [job], "complete": [lost, lost, {"state": "COMPLETED"}]})
        self.assertEqual(w.step(simulate), "COMPLETED")
        self.assertEqual([c for c in calls if c[0] == "complete"], [("complete", "lease-1")] * 3)
        # Three tries, and no more.
        w, calls = worker({"claim": [job], "complete": [lost, lost, lost]})
        with self.assertRaisesRegex(RuntimeError, "AGENT_HTTP_503"):
            w.step(simulate)
        self.assertEqual(len(calls), 4)
        # A refusal is final.
        w, calls = worker({"claim": [job], "complete": [RuntimeError("AGENT_HTTP_409")]})
        with self.assertRaisesRegex(RuntimeError, "AGENT_HTTP_409"):
            w.step(simulate)
        self.assertEqual(len(calls), 2)
        # A claim is not sent again: its key is new each time.
        w, calls = worker({"claim": [lost]})
        with self.assertRaisesRegex(RuntimeError, "AGENT_HTTP_503"):
            w.step(simulate)
        self.assertEqual(len(calls), 1)
