"""Run the shipped add-on instance apply through ansible-core, replay it, then observe it in check mode.

`playbooks/addons/instance_apply.yml` runs the add-on instance role and the
shared cluster object program it includes over the real runner protocol,
against a stub `oc` holding the cluster's objects under a temporary root; the
shared harness asserts the changed first run, unchanged replay and observation.
"""

import json
from pathlib import Path
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "setup_entry_point"))
import cluster_objects  # noqa: E402  pylint: disable=wrong-import-position
import entry_point  # noqa: E402  pylint: disable=wrong-import-position

DIGEST = "a" * 64


def created(kind, name, namespace=""):
    body = {"apiVersion": "v1", "kind": kind, "metadata": {"name": name}}
    if namespace:
        body["metadata"]["namespace"] = namespace
        body["data"] = {"mode": "example"}
    return {
        "kind": "create",
        "create": {
            "apiVersion": "v1",
            "kind": kind,
            "name": name,
            "namespace": namespace,
            "namespaced": bool(namespace),
            "body": body,
            "desiredDigest": "d" * 64,
        },
    }


def variables(kubeconfig, oc, evidence):
    return {
        "bootwright_addon_instance_request": {
            "version": "addon-instance-request-v1",
            "binding": "example",
            "budgetSeconds": 300,
            "overheadSeconds": 600,
            "cluster": "example",
            "descriptor": "example",
            "package": "example",
            "placement": {"machine": "target", "connection": "local"},
            "placementNamespaces": ["example"],
            "producedInputs": [],
            "program": {
                "version": "cluster-objects-v1",
                "steps": [created("Namespace", "example"), created("ConfigMap", "example", "example")],
                "checks": [],
            },
            "secrets": [],
            "tool": {},
        },
        "bootwright_addon_instance_material": {"kubeconfig": kubeconfig},
        "bootwright_addon_instance_values": {
            "operation": "operation",
            "block": "block",
            "registered": "2026-01-01T00:00:00Z",
            "oc": oc,
            "evidence": json.dumps(evidence),
        },
        "bootwright_addon_instance_digest": DIGEST,
    }


with tempfile.TemporaryDirectory(prefix="bootwright-addon-instance-") as work:
    replay = cluster_objects.run(work, "addons/instance_apply.yml", variables, DIGEST, "addon-instance-evidence-v1", 2)
    target = Path(work, "observe")
    target.mkdir(mode=0o700)
    observe = entry_point.EntryPoint(target, "addons/instance_observe.yml")
    state = {"receipts": replay["evidence"]["receipts"]}
    calls = Path(work, "cluster", "calls.json")
    before = json.loads(calls.read_text(encoding="utf-8"))
    records, changes = observe.run(variables(str(Path(work, "kubeconfig")), str(Path(work, "stubs", "oc")), state), check=True)
    observed = entry_point.completed(records, "unchanged")
    after = json.loads(calls.read_text(encoding="utf-8"))
    verbs = {call["verb"] for call in after[len(before):]}
    if changes != 0 or verbs != {"get"} or observed["evidence"]["request"] != DIGEST:
        raise entry_point.Failure("the check-mode observation did not read the expected add-on")
print("PASS add-on instance applied, replayed unchanged, and observed in check mode")
