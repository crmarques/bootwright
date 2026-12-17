#!/usr/bin/python
"""Mark, observe and revert the NMState policies of node-networks (PACKAGES-57)."""

import json
import os
import subprocess
import time

MARK = "bootwright.io/owner"
MARK_PATH = "/metadata/annotations/" + MARK.replace("~", "~0").replace("/", "~1")
PART_OF = "app.kubernetes.io/part-of"
POLICY = "nodenetworkconfigurationpolicies.nmstate.io"
ENACTMENT = "nodenetworkconfigurationenactments.nmstate.io"
NODE_STATE = "nodenetworkstates.nmstate.io"
CUDN = "clusteruserdefinednetworks.k8s.ovn.org"
NAD = "network-attachment-definitions.k8s.cni.cncf.io"
POLICY_PATH = "/apis/nmstate.io/v1/nodenetworkconfigurationpolicies/"
NETWORK_STATUS = "k8s.v1.cni.cncf.io/network-status"
COMMAND_TIMEOUT = 120
POLL = 10


class Refusal(Exception):
    """A safe diagnostic that names objects but never carries command output."""

    def __init__(self, message, check="policy"):
        super().__init__(message)
        self.check = check


def require(condition, message, check="policy"):
    if not condition:
        raise Refusal(message, check)


class Cluster:
    """The cluster API through the verified client; a test replaces run."""

    def __init__(self, oc, kubeconfig):
        self.oc = oc
        self.env = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C", "KUBECONFIG": kubeconfig}

    def run(self, argv, data=None):
        try:
            result = subprocess.run([self.oc] + argv, input=data, capture_output=True, timeout=COMMAND_TIMEOUT,
                                    env=dict(self.env), cwd="/", check=False)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise Refusal("The cluster client did not run", "command") from exc
        return result.returncode, result.stdout.decode("utf-8", "replace")

    def read(self, argv, what):
        code, out = self.run(argv)
        require(code == 0, "Cannot read " + what, "read")
        try:
            return json.loads(out) if out.strip() else None
        except ValueError as exc:
            raise Refusal("Cannot parse " + what, "read") from exc

    def get(self, resource, name):
        return self.read(["get", resource, name, "--ignore-not-found", "--output=json"], resource + " " + name)

    def list(self, resource, selector=None):
        argv = ["get", resource, "--all-namespaces", "--output=json"]
        if selector:
            argv.append("--selector=" + selector)
        found = self.read(argv, resource)
        require(isinstance(found, dict) and isinstance(found.get("items"), list), "Cannot list " + resource, "read")
        return found["items"]

    def patch(self, name, ops):
        code, _ = self.run(["patch", POLICY, name, "--type=json", "--patch=" + json.dumps(ops)])
        require(code == 0, "The patch of policy " + name + " was refused", "write")

    def delete(self, name, uid):
        body = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": uid}}
        return self.run(["delete", "--raw", POLICY_PATH + name, "-f", "-"], json.dumps(body).encode())[0] == 0


def meta(obj):
    return obj.get("metadata") or {}


def uid(obj):
    return meta(obj).get("uid", "")


def owner(obj):
    return (meta(obj).get("annotations") or {}).get(MARK)


def desired(policy):
    return (policy.get("spec") or {}).get("desiredState") or {}


def conditions(obj):
    return {c.get("type"): c for c in (obj.get("status") or {}).get("conditions") or []}


def frozen(policy):
    """The record of one marked policy: what it adds and the state that removes it."""
    state = desired(policy)
    interfaces = state.get("interfaces") or []
    mappings = (state.get("ovn") or {}).get("bridge-mappings") or []
    require(all(isinstance(i, dict) and i.get("name") and i.get("type") for i in interfaces), "Policy " + meta(policy).get("name", "") + " has an interface without a name or type")
    require(all(isinstance(m, dict) and m.get("localnet") for m in mappings), "Policy " + meta(policy).get("name", "") + " has a bridge mapping without a localnet")
    revert = {}
    if interfaces:
        revert["interfaces"] = [{"name": i["name"], "type": i["type"], "state": "absent"} for i in reversed(interfaces)]
    if mappings:
        revert["ovn"] = {"bridge-mappings": [{"localnet": m["localnet"], "state": "absent"} for m in mappings]}
    require(revert, "Policy " + meta(policy).get("name", "") + " adds nothing to revert")
    bridges = {}
    for i in interfaces:
        if i["type"] == "ovs-bridge":
            bridges[i["name"]] = sorted(p["name"] for p in (i.get("bridge") or {}).get("port") or [] if p.get("name"))
    return {
        "name": meta(policy)["name"],
        "uid": uid(policy),
        "localnets": sorted({m["localnet"] for m in mappings}),
        "bridges": bridges,
        "revert": revert,
    }


def enacted_nodes(cluster, name):
    return sorted({(meta(e).get("labels") or {}).get("nmstate.io/node", "") for e in cluster.list(ENACTMENT, "nmstate.io/policy=" + name)} - {""})


def record(cluster, run_id, names):
    """Mark each policy of the input and freeze its revert from the live object."""
    require(names and len(set(names)) == len(names), "Expected distinct policy names", "input")
    records = []
    for name in names:
        policy = cluster.get(POLICY, name)
        require(policy is not None, "Policy " + name + " is missing")
        require((meta(policy).get("labels") or {}).get(PART_OF) == "node-networks", "Policy " + name + " is not part of node-networks", "owner")
        require(owner(policy) in (None, run_id), "Policy " + name + " belongs to another run", "owner")
        if owner(policy) is None:
            ops = [{"op": "test", "path": "/metadata/uid", "value": uid(policy)},
                   {"op": "test", "path": "/metadata/resourceVersion", "value": meta(policy).get("resourceVersion")}]
            if meta(policy).get("annotations") is None:
                ops.append({"op": "add", "path": "/metadata/annotations", "value": {MARK: run_id}})
            else:
                ops.append({"op": "add", "path": MARK_PATH, "value": run_id})
            cluster.patch(name, ops)
            marked = cluster.get(POLICY, name)
            require(marked is not None and uid(marked) == uid(policy) and owner(marked) == run_id, "Policy " + name + " changed while it was marked", "owner")
            policy = marked
        entry = frozen(policy)
        entry["nodes"] = enacted_nodes(cluster, name)
        records.append(entry)
    return records


def observe(cluster, run_id, names, recorded):
    """present, absent or partial for the recorded policies; marks alone before any output."""
    if recorded is None:
        marked = [n for n in names if (p := cluster.get(POLICY, n)) is not None and owner(p) == run_id]
        return "partial" if marked else "absent"
    live = []
    for r in recorded:
        policy = cluster.get(POLICY, r["name"])
        if policy is None or uid(policy) != r["uid"]:
            live.append(False)
            continue
        require(owner(policy) == run_id, "Policy " + r["name"] + " lost its owner annotation", "owner")
        live.append(True)
    if live and all(live):
        return "present"
    return "partial" if any(live) else "absent"


def attachment_networks(config):
    plugins = config.get("plugins") if isinstance(config.get("plugins"), list) else [config]
    for p in plugins:
        if isinstance(p, dict) and p.get("type") == "ovn-k8s-cni-overlay" and str(p.get("topology", "")).lower() == "localnet":
            yield p.get("physicalNetworkName") or p.get("name") or config.get("name")


def consumers(cluster, recorded):
    """Every live user of a recorded localnet or bridge, by kind and name; a read failure refuses."""
    localnets = {n for r in recorded for n in r["localnets"]}
    bridges = {}
    for r in recorded:
        for bridge, ports in r["bridges"].items():
            bridges.setdefault(bridge, set()).update(ports)
    found = []
    for n in cluster.list(CUDN):
        network = (n.get("spec") or {}).get("network") or {}
        if str(network.get("topology", "")).lower() == "localnet" and (network.get("localnet") or {}).get("physicalNetworkName") in localnets:
            found.append("ClusterUserDefinedNetwork " + meta(n).get("name", ""))
    attachments = set()
    for nad in cluster.list(NAD):
        key = meta(nad).get("namespace", "") + "/" + meta(nad).get("name", "")
        try:
            config = json.loads((nad.get("spec") or {}).get("config") or "{}")
        except ValueError as exc:
            raise Refusal("Cannot read the configuration of NetworkAttachmentDefinition " + key, "consumers") from exc
        require(isinstance(config, dict), "Cannot read the configuration of NetworkAttachmentDefinition " + key, "consumers")
        if localnets.intersection(attachment_networks(config)):
            attachments.add(key)
            found.append("NetworkAttachmentDefinition " + key)
    for pod in cluster.list("pods"):
        if (pod.get("status") or {}).get("phase") in ("Succeeded", "Failed"):
            continue
        status = (meta(pod).get("annotations") or {}).get(NETWORK_STATUS)
        if not status:
            continue
        key = meta(pod).get("namespace", "") + "/" + meta(pod).get("name", "")
        try:
            entries = json.loads(status)
        except ValueError as exc:
            raise Refusal("Cannot read the network status of Pod " + key, "consumers") from exc
        require(isinstance(entries, list), "Cannot read the network status of Pod " + key, "consumers")
        if any(isinstance(e, dict) and e.get("name") in attachments for e in entries):
            found.append("Pod " + key)
    for state in cluster.list(NODE_STATE):
        node = meta(state).get("name", "")
        for i in ((state.get("status") or {}).get("currentState") or {}).get("interfaces") or []:
            if i.get("type") == "ovs-bridge" and i.get("name") in bridges:
                ports = {p.get("name") for p in (i.get("bridge") or {}).get("port") or []}
                for extra in sorted(ports - bridges[i["name"]] - {None}):
                    found.append("NodeNetworkState " + node + " port " + extra + " on " + i["name"])
    return found


def enactment(enactments, generation, nodes, live_nodes):
    """done, waiting, or the refusal of a failed enactment at this generation."""
    available = set()
    for e in enactments:
        status = e.get("status") or {}
        if status.get("policyGeneration") != generation:
            return "waiting"
        node = (meta(e).get("labels") or {}).get("nmstate.io/node", "")
        c = conditions(e)
        for bad in ("Failing", "Aborted"):
            if (c.get(bad) or {}).get("status") == "True":
                raise Refusal("The revert " + bad.lower() + " on node " + node + " (" + str((c[bad] or {}).get("reason", "")) + ")", "enactment")
        if (c.get("Available") or {}).get("status") != "True":
            return "waiting"
        available.add(node)
    if any(n not in available and n in live_nodes for n in nodes):
        return "waiting"
    return "done"


def revert(cluster, run_id, record_entry, wait, sleep, now):
    name = record_entry["name"]
    policy = cluster.get(POLICY, name)
    require(policy is not None and uid(policy) == record_entry["uid"], "Policy " + name + " changed during the undo", "owner")
    if desired(policy) != record_entry["revert"]:
        cluster.patch(name, [
            {"op": "test", "path": "/metadata/uid", "value": record_entry["uid"]},
            {"op": "test", "path": MARK_PATH, "value": run_id},
            {"op": "add", "path": "/spec/desiredState", "value": record_entry["revert"]},
        ])
        policy = cluster.get(POLICY, name)
        require(policy is not None and uid(policy) == record_entry["uid"] and desired(policy) == record_entry["revert"], "Policy " + name + " does not hold the revert", "write")
    generation = meta(policy).get("generation")
    deadline = now() + wait
    while True:
        live_nodes = {meta(n).get("name") for n in cluster.list("nodes")}
        if enactment(cluster.list(ENACTMENT, "nmstate.io/policy=" + name), generation, record_entry["nodes"], live_nodes) == "done":
            return
        require(now() < deadline, "The revert of policy " + name + " is not enacted on every node in time", "enactment")
        sleep(POLL)


def undo(cluster, run_id, recorded, wait=2700, sleep=time.sleep, now=time.monotonic):
    """Drain check, revert, enactment wait, then the uid-preconditioned delete."""
    users = consumers(cluster, recorded)
    require(not users, "Consumers still use the node networks: " + ", ".join(users), "consumers")
    owned = []
    for r in recorded:
        policy = cluster.get(POLICY, r["name"])
        if policy is None or uid(policy) != r["uid"]:
            continue
        require(owner(policy) == run_id, "Policy " + r["name"] + " lost its owner annotation", "owner")
        owned.append(r)
    for r in owned:
        revert(cluster, run_id, r, wait, sleep, now)
    for r in owned:
        if not cluster.delete(r["name"], r["uid"]):
            policy = cluster.get(POLICY, r["name"])
            require(policy is None or uid(policy) != r["uid"], "The delete of policy " + r["name"] + " was refused", "write")
    deadline = now() + wait
    while observe(cluster, run_id, [], recorded) != "absent":
        require(now() < deadline, "A reverted policy is still present", "unproved")
        sleep(POLL)
    return bool(owned)


def load_recorded(path):
    if not path:
        return None
    with open(path, encoding="utf-8") as f:
        recorded = json.load(f)
    require(isinstance(recorded, list) and all(isinstance(r, dict) and r.get("name") and r.get("uid") and isinstance(r.get("revert"), dict) for r in recorded), "The recorded policies are malformed", "recorded")
    for r in recorded:
        r.setdefault("localnets", [])
        r.setdefault("bridges", {})
        r.setdefault("nodes", [])
    return recorded


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["record", "observe", "undo"]},
        "oc": {"required": True, "type": "str"},
        "kubeconfig": {"required": True, "type": "path"},
        "run_id": {"required": True, "type": "str"},
        "names": {"type": "list", "elements": "str", "default": []},
        "recorded": {"type": "path"},
        "wait": {"type": "int", "default": 2700},
    })
    operation = module.params["operation"]
    try:
        require(os.path.isfile(module.params["kubeconfig"]), "The target kubeconfig is missing", "access")
        cluster = Cluster(module.params["oc"], module.params["kubeconfig"])
        run_id = module.params["run_id"]
        require(run_id, "Expected the add-on run id", "input")
        if operation == "observe":
            module.exit_json(changed=False, observation=observe(cluster, run_id, module.params["names"], load_recorded(module.params["recorded"])))
        if operation == "record":
            module.exit_json(changed=True, policies=record(cluster, run_id, module.params["names"]))
        recorded = load_recorded(module.params["recorded"])
        require(recorded is not None, "The undo needs the recorded policies", "recorded")
        module.exit_json(changed=undo(cluster, run_id, recorded, module.params["wait"]))
    except Refusal as error:
        if operation == "observe":
            module.exit_json(changed=False, observation="unknown:" + error.check)
        module.fail_json(msg=str(error))
    except Exception:
        if operation == "observe":
            module.exit_json(changed=False, observation="unknown:policy")
        module.fail_json(msg="Cannot verify the node network policies. Inspect the policies and their enactments.")


if __name__ == "__main__":
    main()
