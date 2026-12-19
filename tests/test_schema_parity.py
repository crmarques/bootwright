"""Compare authored and effective schemas with the CLI on offline fixtures."""

import copy
import json
from pathlib import Path
import subprocess
import tempfile

from jsonschema import Draft202012Validator
import yaml


# Proves: CLI-18, INPUT-26, INPUT-27, CEPH-13, ENGINE-23, TRUST-1
def check(binary):
    def cli(*args, check=True):
        return subprocess.run([binary, *args, "-o", "json"], check=check,
                              text=True, capture_output=True)

    schemas = {}
    for view in ("authored", "effective"):
        root = json.loads(cli("schema", "--view", view).stdout)
        Draft202012Validator.check_schema(root)
        schemas[view] = {s["properties"]["kind"]["const"]: Draft202012Validator(s)
                         for s in root["oneOf"]}
    for name in ("standalone", "blank-vm", "libvirt-lab", "cloud-platform"):
        folder = Path("examples") / name / "input-files"
        portable = json.loads(cli("validate", "--from-dir", folder, "--portable").stdout)["result"]["portable"]
        effective = json.loads(cli("validate", "--from-dir", folder, "--effective").stdout)["result"]["objects"]
        if name == "cloud-platform":
            rows = json.loads(cli("validate", "--from-dir", folder).stdout)["result"]["selections"]
            assert sum(len(r.get("destinations", {})) for r in rows) == 16
            assert any(r.get("activeHub") and len(r["targets"]) == 2 for r in rows)
        for view, objects in (("authored", portable), ("effective", effective)):
            for obj in objects:
                schemas[view][obj["kind"]].validate(obj)
        with tempfile.TemporaryDirectory() as tmp:
            for i, obj in enumerate(portable):
                (Path(tmp) / f"{i}.yaml").write_text(yaml.safe_dump(obj))
            result = json.loads(cli("validate", "--from-dir", tmp, "--effective").stdout)["result"]
            assert result["objects"] == effective
            for i, obj in enumerate(portable):
                key = obj["kind"], obj["metadata"]["name"]
                edits = {
                    ("Machine", "controller"): lambda s: s.pop("access", None),
                    ("Environment", "lab"): lambda s: s.update(buildTools={"helm": ""}),
                    ("OpenShiftCluster", "ocp-east"): lambda s: s["install"].update(platform={"none": {}, "vsphere": {}}),
                    ("GitOpsBinding", "platform"): lambda s: s["access"]["kinds"].append({"group": "storage.k8s.io", "kind": "StorageClass"}),
                    ("CephCluster", "ceph-stretch"): lambda s: s["orchestration"]["services"][0].update(initial_admin_password="synthetic-marker"),
                }
                if key not in edits:
                    continue
                for view, objects in (("authored", portable), ("effective", effective)):
                    bad = copy.deepcopy(objects[i])
                    assert (bad["kind"], bad["metadata"]["name"]) == key
                    edits[key](bad["spec"])
                    assert not schemas[view][key[0]].is_valid(bad), (view, key)
                    if view == "authored":
                        file = Path(tmp) / f"{i}.yaml"
                        file.write_text(yaml.safe_dump(bad))
                        rejected = cli("validate", "--from-dir", tmp, "--effective", check=False)
                        assert rejected.returncode == 3 and "synthetic-marker" not in rejected.stdout
                        file.write_text(yaml.safe_dump(obj))


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as build:
        binary = Path(build) / "bootwright"
        subprocess.run(["./scripts/go", "build", "-o", binary, "./cmd/bootwright"], check=True)
        check(binary)
