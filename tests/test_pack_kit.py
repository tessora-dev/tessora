import copy
import unittest

from pack_kit import content

IMAGE = {
    "Id": "sha256:one", "RepoTags": ["a:latest"], "Created": "1970-01-01T00:00:00Z",
    "Architecture": "amd64", "Os": "linux",
    "Config": {"User": "65534:65534", "Entrypoint": ["/task"]},
    "RootFS": {"Type": "layers", "Layers": ["sha256:layer"]},
}


class Content(unittest.TestCase):
    def test_provenance_is_ignored(self):
        other = dict(copy.deepcopy(IMAGE), Id="sha256:two", RepoTags=["b:latest"])
        self.assertEqual(content(IMAGE), content(other))

    def test_drift(self):
        for change in (lambda i: i["RootFS"].update(Layers=["sha256:other"]),
                       lambda i: i["RootFS"].update(Layers=["sha256:layer", "sha256:extra"]),
                       lambda i: i["Config"].update(Entrypoint=["/other"]),
                       lambda i: i["Config"].update(User="0:0"),
                       lambda i: i.update(Architecture="arm64")):
            other = copy.deepcopy(IMAGE)
            change(other)
            self.assertNotEqual(content(IMAGE), content(other))

    def test_missing_layers(self):
        other = copy.deepcopy(IMAGE)
        other["RootFS"]["Layers"] = None
        with self.assertRaisesRegex(RuntimeError, "image content unavailable"):
            content(other)
