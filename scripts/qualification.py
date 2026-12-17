"""Rebuild the public compatibility inventory from the shipped reference."""
import argparse
import hashlib
import json
from pathlib import Path
import re

import yaml


ROOT = Path(__file__).resolve().parents[1]
EXAMPLE = ROOT / "examples/cloud-platform"
INPUT = EXAMPLE / "input-files"
OUTPUT = ROOT / "qualification.json"


def read(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def image(path, product):
    found = re.findall(r'^\s*image:\s*"?([^"\s]+)"?\s*$', path.read_text(), re.M)
    result, = [item for item in found if product + ":" in item]
    return result


CLUSTER_KINDS = {"OpenShiftCluster", "CephCluster"}


def openshift_documents(input_dir):
    """Yield each OpenShiftCluster and refuse a cluster kind this report does not know."""
    for path in sorted(input_dir.glob("clusters/*/cluster.yaml")):
        doc = read(path)
        if doc["kind"] not in CLUSTER_KINDS:
            raise SystemExit(f"{path}: unknown cluster kind {doc['kind']}; add it to CLUSTER_KINDS "
                             "and to the inventory, or remove the document")
        if doc["kind"] == "OpenShiftCluster":
            yield doc


def manifest():
    clusters = {}
    for doc in openshift_documents(INPUT):
        name = doc["metadata"]["name"]
        spec = doc["spec"]
        version = spec["release"]["version"]
        release = EXAMPLE / "gitops-repos/cluster-base/openshift-release/clusters"
        desired = read(release / name / "release/inputs.yaml")["data"]
        installer = "openshift-install"
        if spec.get("security", {}).get("fips", {}).get("enabled"):
            installer += "-fips"
        clusters[name] = {"install": version, installer: version, "openshift-clients": version,
                          "git": desired["releaseVersion"], "channel": desired["releaseChannel"]}
    def package_pins(path):
        spec = read(path)["spec"]
        addon = spec["addon"]
        values = spec.get("inputs", {}).get("values", {})
        keys = ("channel", "startingCSV", "catalogImage", "engineChannel", "engineStartingCSV",
                "chartVersion", "databaseImage", "redisImage", "from", "to")
        return {**addon, **{k: values[k] for k in keys if k in values}}

    addons = {path.stem: package_pins(path) for path in sorted(INPUT.glob("addon-bindings/*.yaml"))}
    metro = {path.stem.removeprefix("addonbinding-"): package_pins(path)
             for path in sorted((ROOT / "examples/metro-dr").glob("*/addonbinding-*.yaml"))}
    gitlab = ROOT / "addons/gitlab/k8s/operator/release.yaml"
    addons["git-server"]["operator"] = image(gitlab, "gitlab-operator")
    addons["git-server"]["manifestSHA256"] = digest(gitlab)
    gitea = ROOT / "addons/gitea/k8s/instance/templates/instance.yaml"
    alternate = read(ROOT / "examples/git-servers/gitea/git-server.yaml")["spec"]["addon"]
    storage = read(INPUT / "clusters/ceph-stretch/cluster.yaml")["spec"]
    runtime = ROOT / "internal/controller/runtimelock/lock.json"
    lock = json.loads(runtime.read_text())
    return {
        "format": 1,
        "offline-tested": {
            "metro-dr": {"base": "cloud-platform", "bindings": metro,
                         "evidence": "offline admission and rendering only"},
            "cloud-platform": {
                "openshift": clusters,
                "rhel": read(INPUT / "infra/os/rhel-boot.yaml")["spec"]["artifact"],
                "ceph": storage["release"],
                "cephPreflight": storage["orchestration"]["preflightPackageVersion"],
                "addons": addons,
            },
            "gitea-alternative": {**alternate, "image": image(gitea, "gitea")},
            "controller": {
                "ansibleCore": lock["ansibleCore"], "pythonABIs": lock["pythonABIs"],
                "lockSHA256": digest(runtime),
                "helm": "4.3.3", "kustomize": "5.8.3", "virtctl": "1.10.0",
            },
        },
        "implemented": {
            "gitlabProbes": ["psql", "redis-cli with TLS", "openssl", "curl with AWS SigV4"],
            "runningClients": "same minor with independent digest approval",
        },
        "live-qualified": [],
        "unsupported": ["cross-minor running clients", "installer differing from installation release",
                        "GitLab chart outside the package schema", "revoked tool digests"],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    expected = json.dumps(manifest(), sort_keys=True, indent=2) + "\n"
    if args.write:
        OUTPUT.write_text(expected, encoding="utf-8")
    elif OUTPUT.read_text(encoding="utf-8") != expected:
        parser.error("qualification.json differs from the reference. Review pins before regenerating.")


if __name__ == "__main__":
    main()
