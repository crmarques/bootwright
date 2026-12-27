"""The check of the bridges, with the real client and a fake API.

Proves: CLUSTER-ADDONS-28, ADDONS-44 (guest-bridge), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import pathlib
import shutil
import sys
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from fake_cluster import CLIENT, Case  # noqa: E402

from bootwright.call import Failure, NoAnswer  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/check-bridges.py")

BRIDGE = "bridge.network.kubevirt.io/"
VALUES = {"namespace": "shop", "attachments": [{"name": "storage", "bridge": "br-storage", "macSpoofCheck": True},
                                               {"name": "guests", "bridge": "br-guests", "macSpoofCheck": True}]}


class Bridges(Case):
    def setUp(self):
        super().setUp()
        self.api.kinds["v1"].append(("nodes", "Node", False))
        for name in ("node-1", "node-2"):
            self.node(name)

    def node(self, name, *bridges, taints=(), **more):
        offered = {BRIDGE + one: "1k" for one in bridges or ("br-storage", "br-guests")}
        self.api.put({"apiVersion": "v1", "kind": "Node", "metadata": {"name": name},
                      "spec": {"taints": [{"key": key, "effect": effect} for key, effect in taints]} if taints else {},
                      "status": {"allocatable": dict({"cpu": "8"}, **offered, **more)}})

    def check(self, limit=0.5):
        main.program(FakeCall("program", "AddonBinding/bridge on KubernetesCluster/west", limit=limit, tools={"oc": CLIENT},
                              inputs={"values": VALUES, "cluster": {"kubeconfig": self.api.kubeconfig}}))

    def refused(self, kind=Failure, limit=0.5):
        with self.assertRaises(kind) as raised:
            self.check(limit)
        return raised.exception

    def test_every_node_offers_them(self):
        self.check()
        main.remove(FakeCall())

    def test_a_node_without_the_bridge(self):
        self.node("node-2", "br-storage", "br-gests")
        message = self.refused().message
        self.assertIn("node-2 does not offer `br-guests` (it shows `br-gests`, `br-storage`)", message)
        self.assertNotIn("node-1", message)

    def test_a_bridge_without_a_place(self):
        self.node("node-2", "br-storage", **{BRIDGE + "br-guests": "0"})
        self.assertIn("node-2 does not offer `br-guests`", self.refused().message)

    def test_a_cluster_that_shows_no_bridge(self):
        for name in ("node-1", "node-2"):
            self.api.put({"apiVersion": "v1", "kind": "Node", "metadata": {"name": name}, "status": {}})
        self.assertIn("node-1 does not offer `br-storage`, `br-guests` (it shows no bridge at all)", self.refused().message)

    def test_only_nodes_for_ordinary_pods_count(self):
        self.node("node-3", "br-other", taints=[("node-role.kubernetes.io/control-plane", "NoSchedule")])
        self.node("node-4", "br-other", taints=[("example.com/storage", "NoExecute")])
        self.check()
        # These pass by themselves, or they only are a wish.
        for taint in (("node.kubernetes.io/unschedulable", "NoSchedule"), ("example.com/storage", "PreferNoSchedule")):
            self.node("node-4", "br-other", taints=[taint])
            self.assertIn("node-4 does not offer", self.refused().message)

    def test_no_node_is_no_success(self):
        for name in ("node-1", "node-2"):
            self.node(name, taints=[("node-role.kubernetes.io/infra", "NoSchedule")])
        self.assertIn("the cluster names no node that takes ordinary pods", self.refused().message)

    def follow(self, limit="600", **how):
        book = Runbook()
        book.ask(main.runbook, "program", "AddonBinding/bridge on KubernetesCluster/west",
                 secrets={"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}},
                 inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}, "values": VALUES})
        book.check_shell(self)
        book.blocks = [(title, run.replace("retry 600", "retry " + limit), *rest) for title, run, *rest in book.blocks]
        return "".join(text for _, text in book.follow(**how))

    @unittest.skipUnless(shutil.which("kubectl"), "`kubectl` is not installed")
    def test_by_hand(self):
        self.node("node-3", "br-other", taints=[("node-role.kubernetes.io/control-plane", "NoSchedule")])
        self.assertEqual("", self.follow(times=2, shells=True))
        self.node("node-2", "br-storage", **{BRIDGE + "br-guests": "0"})
        self.assertIn("These nodes do not offer the bridge br-guests: node-2", self.follow("1"))
        self.node("node-2", "br-other", taints=[("node.kubernetes.io/not-ready", "NoExecute")])
        self.assertIn("These nodes do not offer the bridge br-storage: node-2", self.follow("1"))
        for name in ("node-1", "node-2"):
            self.node(name, taints=[("node-role.kubernetes.io/infra", "NoSchedule")])
        self.assertIn("The cluster names no node that takes ordinary pods.", self.follow("1"))
        self.api.broken = [("GET", self.api.status(403, "Forbidden"))] * 100
        self.assertNotEqual("", self.follow("1"))

    def test_no_answer(self):
        self.api.broken = [("GET", self.api.status(503, "ServiceUnavailable"))] * 2
        self.check()
        self.api.broken = [("GET", self.api.status(401, "Unauthorized"))]
        self.refused(NoAnswer, limit=60)


if __name__ == "__main__":
    unittest.main()
