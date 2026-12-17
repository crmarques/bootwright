"""The node-networks policy module: mark and freeze, observe, and the undo of PACKAGES-57.

Each case runs the module against a fake cluster that answers reads and applies writes to a small state, with an
NMState controller that enacts each new policy generation. Nothing touches a real cluster.
"""

import copy
import json
import runpy
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = ROOT / "addons/node-networks"
code = runpy.run_path(str(PACKAGE / "ansible/library/node_networks.py"))
Refusal = code["Refusal"]
POLICY, ENACTMENT, NODE_STATE = code["POLICY"], code["ENACTMENT"], code["NODE_STATE"]
CUDN, NAD = code["CUDN"], code["NAD"]
MARK = code["MARK"]
RUN = "run-1"


def policy(name, uid, interfaces=None, localnet=None):
    state = {}
    if interfaces:
        state["interfaces"] = interfaces
    state["ovn"] = {"bridge-mappings": [{"localnet": localnet or name, "bridge": "br-" + name, "state": "present"}]}
    return {"metadata": {"name": name, "uid": uid, "resourceVersion": "1", "generation": 1,
                         "labels": {"app.kubernetes.io/part-of": "node-networks"}},
            "spec": {"maxUnavailable": 1, "desiredState": state}}


def storage_policy(uid="u-storage"):
    return policy("storage", uid, interfaces=[
        {"name": "bond0.20", "type": "vlan", "state": "up", "vlan": {"base-iface": "bond0", "id": 20}},
        {"name": "br-storage", "type": "ovs-bridge", "state": "up", "bridge": {"port": [{"name": "bond0.20"}]}},
    ])


class FakeCluster:
    """Policies, enactments, node states and consumers of one cluster."""

    def __init__(self, policies, nodes=("worker-0", "worker-1")):
        self.policies = {p["metadata"]["name"]: p for p in policies}
        self.nodes = list(nodes)
        self.enactments = {}
        self.fail_on = None
        self.lists = {CUDN: [], NAD: [], "pods": [], NODE_STATE: []}
        self.writes = []
        for p in policies:
            self.enact(p)

    def enact(self, p):
        name = p["metadata"]["name"]
        failing = self.fail_on == name and p["spec"]["desiredState"] != storage_policy()["spec"]["desiredState"]
        self.enactments[name] = [{
            "metadata": {"name": node + "." + name, "labels": {"nmstate.io/node": node, "nmstate.io/policy": name}},
            "status": {"policyGeneration": p["metadata"]["generation"], "conditions": [
                {"type": "Failing", "status": "True" if failing else "False", "reason": "FailedToConfigure" if failing else ""},
                {"type": "Available", "status": "False" if failing else "True"},
            ]},
        } for node in self.nodes]

    def get(self, resource, name):
        assert resource == POLICY
        p = self.policies.get(name)
        return copy.deepcopy(p) if p else None

    def list(self, resource, selector=None):
        if resource == ENACTMENT:
            return copy.deepcopy(self.enactments.get(selector.split("=", 1)[1], []))
        if resource == "nodes":
            return [{"metadata": {"name": n}} for n in self.nodes]
        return copy.deepcopy(self.lists[resource])

    def patch(self, name, ops):
        p = self.policies[name]
        for op in ops:
            path = op["path"]
            if op["op"] == "test":
                value = {"/metadata/uid": p["metadata"]["uid"], "/metadata/resourceVersion": p["metadata"]["resourceVersion"],
                         code["MARK_PATH"]: (p["metadata"].get("annotations") or {}).get(MARK)}[path]
                if value != op["value"]:
                    raise Refusal("test failed", "write")
            elif path == "/metadata/annotations":
                p["metadata"]["annotations"] = dict(op["value"])
            elif path == code["MARK_PATH"]:
                p["metadata"]["annotations"][MARK] = op["value"]
            elif path == "/spec/desiredState":
                p["spec"]["desiredState"] = copy.deepcopy(op["value"])
                p["metadata"]["generation"] += 1
                self.enact(p)
            else:
                raise AssertionError(path)
        self.writes.append(("patch", name))

    def delete(self, name, uid):
        self.writes.append(("delete", name, uid))
        p = self.policies.get(name)
        if p is None or p["metadata"]["uid"] != uid:
            return False
        del self.policies[name]
        self.enactments.pop(name, None)
        return True


def recorded_for(cluster, names=("storage",)):
    return code["record"](cluster, RUN, list(names))


def undo(cluster, recorded):
    clock = [0]

    def sleep(seconds):
        clock[0] += seconds

    return code["undo"](cluster, RUN, recorded, wait=60, sleep=sleep, now=lambda: clock[0])


class Record(unittest.TestCase):
    # Proves: PACKAGES-57
    def test_marks_and_freezes_the_revert_of_what_it_added(self):
        cluster = FakeCluster([storage_policy()])
        [entry] = recorded_for(cluster)
        self.assertEqual(cluster.policies["storage"]["metadata"]["annotations"][MARK], RUN)
        self.assertEqual(entry["uid"], "u-storage")
        self.assertEqual(entry["localnets"], ["storage"])
        self.assertEqual(entry["bridges"], {"br-storage": ["bond0.20"]})
        self.assertEqual(entry["nodes"], ["worker-0", "worker-1"])
        self.assertEqual(entry["revert"], {
            "interfaces": [{"name": "br-storage", "type": "ovs-bridge", "state": "absent"},
                           {"name": "bond0.20", "type": "vlan", "state": "absent"}],
            "ovn": {"bridge-mappings": [{"localnet": "storage", "state": "absent"}]},
        })
        self.assertEqual(recorded_for(cluster), [entry], "a replay keeps the mark and the freeze")

    def test_an_existing_bridge_reverts_only_its_mapping(self):
        cluster = FakeCluster([policy("physnet", "u-physnet")])
        [entry] = recorded_for(cluster, ["physnet"])
        self.assertEqual(entry["revert"], {"ovn": {"bridge-mappings": [{"localnet": "physnet", "state": "absent"}]}})
        self.assertEqual(entry["bridges"], {})

    def test_refuses_a_missing_foreign_or_unlabelled_policy(self):
        cluster = FakeCluster([storage_policy()])
        with self.assertRaises(Refusal):
            recorded_for(cluster, ["other"])
        cluster.policies["storage"]["metadata"]["annotations"] = {MARK: "run-2"}
        with self.assertRaises(Refusal) as refused:
            recorded_for(cluster)
        self.assertEqual(refused.exception.check, "owner")
        cluster.policies["storage"]["metadata"]["annotations"] = {}
        cluster.policies["storage"]["metadata"]["labels"] = {}
        with self.assertRaises(Refusal):
            recorded_for(cluster)
        self.assertEqual(cluster.writes, [])


class Observe(unittest.TestCase):
    # Proves: PACKAGES-57, PACKAGES-19
    def test_states(self):
        cluster = FakeCluster([storage_policy()])
        self.assertEqual(code["observe"](cluster, RUN, ["storage"], None), "absent")
        recorded = recorded_for(cluster)
        self.assertEqual(code["observe"](cluster, RUN, ["storage"], None), "partial")
        self.assertEqual(code["observe"](cluster, RUN, ["storage"], recorded), "present")
        cluster.policies["storage"] = storage_policy("u-recreated")
        self.assertEqual(code["observe"](cluster, RUN, ["storage"], recorded), "absent")
        cluster.policies["storage"] = storage_policy()
        with self.assertRaises(Refusal) as refused:
            code["observe"](cluster, RUN, ["storage"], recorded)
        self.assertEqual(refused.exception.check, "owner")


class Undo(unittest.TestCase):
    def setUp(self):
        self.cluster = FakeCluster([storage_policy()])
        self.recorded = recorded_for(self.cluster)
        self.cluster.writes.clear()

    # Proves: PACKAGES-57
    def test_reverts_waits_and_deletes_by_uid(self):
        self.assertTrue(undo(self.cluster, self.recorded))
        self.assertEqual(self.cluster.writes, [("patch", "storage"), ("delete", "storage", "u-storage")])
        self.assertNotIn("storage", self.cluster.policies)

    # Proves: PACKAGES-57
    def test_drain_refuses_every_consumer_and_names_it(self):
        lnet = json.dumps({"cniVersion": "0.4.0", "name": "storage", "type": "ovn-k8s-cni-overlay", "topology": "localnet", "netAttachDefName": "vms/storage"})
        cases = {
            CUDN: [{"metadata": {"name": "storage"}, "spec": {"network": {"topology": "Localnet", "localnet": {"physicalNetworkName": "storage"}}}}],
            NAD: [{"metadata": {"namespace": "vms", "name": "storage"}, "spec": {"config": lnet}}],
            NODE_STATE: [{"metadata": {"name": "worker-0"}, "status": {"currentState": {"interfaces": [
                {"name": "br-storage", "type": "ovs-bridge", "bridge": {"port": [{"name": "bond0.20"}, {"name": "patch-storage-to-br-int"}]}}]}}}],
        }
        for resource, items in cases.items():
            with self.subTest(resource=resource):
                self.cluster.lists[resource] = items
                with self.assertRaises(Refusal) as refused:
                    undo(self.cluster, self.recorded)
                self.assertEqual(refused.exception.check, "consumers")
                self.assertIn(items[0]["metadata"]["name"], str(refused.exception))
                self.cluster.lists[resource] = []
        self.cluster.lists[NAD] = cases[NAD]
        self.cluster.lists["pods"] = [{"metadata": {"namespace": "vms", "name": "virt-launcher-a", "annotations": {
            "k8s.v1.cni.cncf.io/network-status": json.dumps([{"name": "ovn-kubernetes", "default": True}, {"name": "vms/storage", "interface": "net1"}])}},
            "status": {"phase": "Running"}}]
        with self.assertRaises(Refusal) as refused:
            undo(self.cluster, self.recorded)
        self.assertIn("Pod vms/virt-launcher-a", str(refused.exception))
        self.assertEqual(self.cluster.writes, [], "a refusal writes nothing")

    def test_an_unreadable_consumer_refuses(self):
        self.cluster.lists[NAD] = [{"metadata": {"namespace": "vms", "name": "broken"}, "spec": {"config": "{"}}]
        with self.assertRaises(Refusal) as refused:
            undo(self.cluster, self.recorded)
        self.assertEqual(refused.exception.check, "consumers")
        self.assertEqual(self.cluster.writes, [])

    def test_an_unrelated_attachment_is_no_consumer(self):
        other = json.dumps({"name": "tenant", "type": "ovn-k8s-cni-overlay", "topology": "layer2"})
        self.cluster.lists[NAD] = [{"metadata": {"namespace": "apps", "name": "tenant"}, "spec": {"config": other}}]
        self.assertTrue(undo(self.cluster, self.recorded))

    # Proves: PACKAGES-57
    def test_an_unmarked_or_recreated_policy_is_never_touched(self):
        del self.cluster.policies["storage"]["metadata"]["annotations"][MARK]
        with self.assertRaises(Refusal) as refused:
            undo(self.cluster, self.recorded)
        self.assertEqual(refused.exception.check, "owner")
        self.cluster.policies["storage"] = storage_policy("u-recreated")
        self.cluster.policies["storage"]["metadata"]["annotations"] = {MARK: RUN}
        self.assertFalse(undo(self.cluster, self.recorded))
        self.assertIn("storage", self.cluster.policies)
        self.assertEqual(self.cluster.writes, [])

    # Proves: PACKAGES-57
    def test_the_delete_carries_the_recorded_uid(self):
        sent = []
        cluster = code["Cluster"]("/usr/bin/oc", "/dev/shm/access")
        cluster.run = lambda argv, data=None: sent.append((argv, data)) or (0, "")
        self.assertTrue(cluster.delete("storage", "u-storage"))
        argv, data = sent[0]
        self.assertEqual(argv, ["delete", "--raw", "/apis/nmstate.io/v1/nodenetworkconfigurationpolicies/storage", "-f", "-"])
        self.assertEqual(json.loads(data)["preconditions"], {"uid": "u-storage"})

    # Proves: PACKAGES-57
    def test_a_failed_enactment_stops_before_the_delete(self):
        self.cluster.fail_on = "storage"
        with self.assertRaises(Refusal) as refused:
            undo(self.cluster, self.recorded)
        self.assertEqual(refused.exception.check, "enactment")
        self.assertIn("worker-0", str(refused.exception))
        self.assertEqual(self.cluster.writes, [("patch", "storage")])
        self.assertIn("storage", self.cluster.policies)

    def test_an_unenacted_revert_times_out_without_a_delete(self):
        self.cluster.enact = lambda p: None
        with self.assertRaises(Refusal) as refused:
            undo(self.cluster, self.recorded)
        self.assertEqual(refused.exception.check, "enactment")
        self.assertNotIn("delete", [w[0] for w in self.cluster.writes])

    def test_a_removed_node_needs_no_enactment(self):
        self.cluster.nodes = ["worker-0"]
        self.assertTrue(undo(self.cluster, self.recorded))

    def test_a_resumed_undo_does_not_patch_again(self):
        self.cluster.patch("storage", [{"op": "add", "path": "/spec/desiredState", "value": self.recorded[0]["revert"]}])
        self.cluster.writes.clear()
        self.assertTrue(undo(self.cluster, self.recorded))
        self.assertEqual(self.cluster.writes, [("delete", "storage", "u-storage")])


class Package(unittest.TestCase):
    # Proves: PACKAGES-56, PACKAGES-24
    def test_the_descriptor_reverts_bridges_with_a_read_only_observer(self):
        spec = yaml.safe_load((PACKAGE / "addon.yaml").read_text())["spec"]
        names = [s["name"] for s in spec["flow"]]
        self.assertEqual(names, ["bridges", "policies"])
        step = spec["flow"][1]["ansible"]
        self.assertEqual(step["reverts"], "bridges")
        self.assertTrue(step["target"]["access"])
        self.assertEqual([o["name"] for o in step["outputs"]], ["policies"])
        for book in (step["playbook"], step["observe"], step["undo"]):
            plays = yaml.safe_load((PACKAGE / book).read_text())
            tasks = [t for play in plays for t in play["tasks"]]
            self.assertTrue(all(play["hosts"] == "localhost" for play in plays))
            operations = [t["node_networks"]["operation"] for t in tasks if "node_networks" in t]
            self.assertEqual(len(operations), 1)
            self.assertEqual(operations[0], {step["playbook"]: "record", step["observe"]: "observe", step["undo"]: "undo"}[book])
        observer = yaml.safe_load((PACKAGE / step["observe"]).read_text())
        writes = [t for play in observer for t in play["tasks"] if "ansible.builtin.copy" in t]
        self.assertEqual([t["ansible.builtin.copy"]["dest"] for t in writes], ["{{ bw.outputs }}/observation"])


if __name__ == "__main__":
    unittest.main()
