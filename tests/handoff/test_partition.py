"""Safety decisions are separately exercised without a Docker daemon."""

import json
import shlex
import unittest
from types import SimpleNamespace
from unittest.mock import patch

from host_fence import fence
from hosts import remote
from partition import eligible, position

TARGET = {"primary": "b" * 64, "nonce": "c" * 32, "network": "tessora-ha-" + "a" * 16}


class Partition(unittest.TestCase):
    def test_third_host_transport(self):
        args = SimpleNamespace(
            identity="key", hosts="hosts", host="primary", voter_host="witness"
        )
        cmd = remote(args, True)
        self.assertEqual(cmd[-3:-1], ["--", "witness"])
        self.assertIn("StrictHostKeyChecking=yes", cmd)
        self.assertIn("ForwardAgent=no", cmd)
        code = shlex.split(cmd[-1])[-1]
        compile(code, "voter.py", "exec")
        self.assertIn("voter_peer.main()", code)
        self.assertNotIn("partition_peer.py", code)
        self.assertNotIn("host_peer.main()", code)

    def test_no_implicit_promotion(self):
        proof = {**TARGET, "removed": True, "exit": 137}
        good = [proof, {"majority": True}, "0/FFFFFFF0", "1/0", "1/8"]
        self.assertTrue(eligible(TARGET, *good))
        for i, bad in [
            (0, {}),
            (0, {**proof, "nonce": "old"}),
            (0, {**proof, "primary": "a" * 64}),
            (0, {**proof, "removed": False}),
            (0, {**proof, "exit": 0}),
            (0, {**proof, "removed": 1}),
            (1, {"majority": 1}),
            (1, {}),
            (1, {"majority": False}),
            (3, "0/FF"),
            (4, "1/0"),
        ]:
            with self.subTest(i=i, bad=bad):
                args = good.copy()
                args[i] = bad
                self.assertFalse(eligible(TARGET, *args))
        for bad in ("1/100000000", "ZZ/00", "0/ff", "0/1\n"):
            with self.assertRaises(RuntimeError):
                position(bad)

    def test_wrong_object_never_killed(self):
        info = {
            "Id": TARGET["primary"],
            "RestartCount": 0,
            "Config": {
                "Labels": {
                    "tessora.partition": TARGET["nonce"],
                    "tessora.drill": TARGET["network"],
                }
            },
            "HostConfig": {
                "NetworkMode": TARGET["network"],
                "RestartPolicy": {"Name": "no"},
                "Tmpfs": {"/var/lib/postgresql/data": "rw"},
            },
            "State": {"Pid": 23, "Running": True},
        }
        for path, value in [
            (("Id",), "a" * 64),
            (("Config", "Labels", "tessora.partition"), "wrong"),
            (("HostConfig", "Tmpfs"), {}),
            (("HostConfig", "RestartPolicy", "Name"), "always"),
            (("HostConfig", "NetworkMode"), "default"),
            (("RestartCount",), 1),
            (("State", "Running"), False),
        ]:
            obj = json.loads(json.dumps(info))
            field = obj
            for name in path[:-1]:
                field = field[name]
            field[path[-1]] = value
            with (
                patch("host_fence.docker", return_value=json.dumps([obj])) as docker,
                self.assertRaises(RuntimeError),
            ):
                fence(TARGET)
            docker.assert_called_once_with(
                "inspect", "--type", "container", TARGET["primary"]
            )
        with (
            patch(
                "host_fence.docker",
                side_effect=[
                    json.dumps([info]),
                    "3",
                    TARGET["primary"],
                    json.dumps([info]),
                ],
            ) as docker,
            self.assertRaises(RuntimeError),
        ):
            fence(TARGET)
        self.assertEqual(docker.call_count, 4)
        with (
            patch("host_fence.docker", side_effect=[json.dumps([info]), "0"]) as docker,
            self.assertRaises(RuntimeError),
        ):
            fence(TARGET)
        self.assertEqual(docker.call_count, 2)


if __name__ == "__main__":
    unittest.main()
