"""Reproducible API partitions. Never rewrite the two historical contracts."""
import argparse
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    # Version 2 and its partitions are history since ADR 007. They are still
    # reproduced, so that they cannot change. Version 4 is the supported one.
    for supported, major, core, total in (("legacy-supported-v2", "3", 36, 43), ("legacy-supported-v4", "4", 32, 39)):
        partition(supported, major, core, total, args.write)


def partition(supported, major, core, total, write):
    source = json.loads(Path("profiles", supported + ".openapi.json").read_bytes())
    groups = {
        "procurement": {"getPurchase", "changePurchase", "getBid"},
        "newchat": {"getChatCard", "openChatSession", "claimChatTask", "decideChatTask"},
    }
    paths = source.pop("paths")
    all_ops = {op["operationId"] for item in paths.values() for verb, op in item.items() if verb != "parameters"}
    groups["core"] = all_ops.difference(*groups.values())
    if len(groups["core"]) != core or sum(map(len, groups.values())) != total:
        raise ValueError("unexpected operation inventory")
    for profile, ids in groups.items():
        part = {}
        found = set()
        for path, item in paths.items():
            for method, op in item.items():
                if method == "parameters":
                    continue
                name = op["operationId"]
                if name in ids:
                    if name in found:
                        raise ValueError(name)
                    found.add(name)
                    if profile == "core" and "parameters" in op:
                        params = []
                        for param in op["parameters"]:
                            if param.get("name") == "NewChat-Session":
                                if param["in"] != "header" or param["required"]:
                                    raise ValueError("required channel binding")
                            else:
                                params.append(param)
                        op = dict(op, parameters=params)
                    part.setdefault(path, {})[method] = op
                    if "parameters" in item:
                        part[path]["parameters"] = item["parameters"]
        if found != ids:
            raise ValueError(profile)
        contract = dict(source, paths=part, info={"version": major + ".0.0", "title": "Tessora " + profile})
        contract["x-tessora-profile"] = profile + "-v" + major
        file = Path("profiles", profile + "-v" + major + ".openapi.json")
        data = (json.dumps(contract, indent=2, sort_keys=True) + "\n").encode()
        if profile == "core" and any(term in data.lower() for term in
                                     (b"procurement", b"newchat", b"/rfqs/", b"vendor")):
            raise ValueError("domain dependency in core")
        if major == "3":
            # Never rewrite history, even with --write.
            write = False
        if write:
            file.write_bytes(data)
        if file.read_bytes() != data:
            raise ValueError(str(file))
        print(profile + "-v" + major, len(found))

if __name__ == "__main__":
    main()
