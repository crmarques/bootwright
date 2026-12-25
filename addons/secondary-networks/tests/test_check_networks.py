"""The check of the networks for virtual machines, with the real client and a fake API.

Proves: CLUSTER-ADDONS-23, ADDONS-39, ADDONS-44 (secondary-networks), RUNBOOK-7, RUNBOOK-14, RUNBOOK-38, RUNBOOK-40.
"""

import importlib.util
import io
import os
import pathlib
import shutil
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from fake_cluster import Cluster  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import kube  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

described = importlib.util.spec_from_file_location("main", str(HERE.parent / "programs" / "check-networks.py"))
main = importlib.util.module_from_spec(described)
described.loader.exec_module(main)

CLIENT = shutil.which("oc") or shutil.which("kubectl")
LABELS = {"example.com/zone": "machines", "example.com/tier": "one"}


@unittest.skipUnless(CLIENT, "neither `oc` nor `kubectl` is installed")
class Networks(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        for patch in (mock.patch.dict(os.environ, HOME=folder.name), mock.patch.object(sys, "stderr", io.StringIO()),
                      mock.patch.multiple(kube, EVERY=0.1, pause=lambda _: None)):
            patch.start()
            self.addCleanup(patch.stop)
        self.api = Cluster(folder.name, *certificate(folder.name))
        self.addCleanup(self.api.server.stop)
        self.api.kinds["k8s.ovn.org/v1"] = [("clusteruserdefinednetworks", "ClusterUserDefinedNetwork", False)]
        self.api.kinds["k8s.cni.cncf.io/v1"] = [("network-attachment-definitions", "NetworkAttachmentDefinition", True)]
        self.network()
        self.space("vm-1", LABELS)
        self.space("vm-2", dict(LABELS, other="x"))
        self.space("half", {"example.com/zone": "machines"}, attached=False)
        self.space("leaving", LABELS, attached=False, deletionTimestamp="2026-12-24T00:00:00Z")

    def network(self, **condition):
        self.api.put({"apiVersion": "k8s.ovn.org/v1", "kind": "ClusterUserDefinedNetwork", "metadata": {"name": "machine", "generation": 2},
                      "status": {"conditions": [dict({"type": "NetworkCreated", "status": "True", "observedGeneration": 2}, **condition)]}})

    def space(self, name, labels, attached=True, **metadata):
        self.api.put({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": name, "labels": labels}}, **metadata)
        if attached:
            self.api.put({"apiVersion": "k8s.cni.cncf.io/v1", "kind": "NetworkAttachmentDefinition",
                          "metadata": {"name": "machine", "namespace": name}})

    def check(self):
        main.program(FakeCall("program", "AddonBinding/networks on KubernetesCluster/west", limit=0.5, tools={"oc": CLIENT}, inputs={
            "values": {"networks": [{"name": "machine", "physicalNetworkName": "machine", "mtu": 1500, "namespaceLabels": LABELS}]},
            "cluster": {"kubeconfig": self.api.kubeconfig}}))

    def late(self):
        with self.assertRaises(Failure) as raised:
            self.check()
        self.assertEqual("calls.time-limit", raised.exception.code)
        return raised.exception.message

    def test_every_namespace_has_it(self):
        self.check()
        main.remove(FakeCall())

    def test_a_namespace_without_it(self):
        self.space("vm-3", LABELS, attached=False)
        self.assertIn("`machine` is not in the namespace vm-3", self.late())

    def test_the_network_is_not_created(self):
        self.network(status="False", reason="SyncError", message="foreign NetworkAttachmentDefinition with the desired name already exist")
        self.assertIn("foreign NetworkAttachmentDefinition", self.late())
        self.network(observedGeneration=1)
        self.assertIn("did not report on it yet", self.late())

    def test_unknown_kinds_are_no_success(self):
        self.api.kinds["k8s.cni.cncf.io/v1"].clear()
        self.assertIn("is not in the namespace vm-1", self.late())
        self.api.kinds["k8s.ovn.org/v1"].clear()
        self.assertIn("did not report on it yet", self.late())

    def book(self, zone="machines", limit="900"):
        """What a person does instead, with a shorter time limit."""
        book = Runbook()
        book.ask(main.runbook, "program", "AddonBinding/networks on KubernetesCluster/west",
                 secrets={"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}},
                 inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}, "values": {"networks": [
                     {"name": "machine", "physicalNetworkName": "machine", "mtu": 1500, "namespaceLabels": dict(LABELS, **{"example.com/zone": zone})}]}})
        book.blocks = [(title, run.replace("retry 900", "retry " + limit), *rest) for title, run, *rest in book.blocks]
        return book

    @unittest.skipUnless(shutil.which("kubectl"), "`kubectl` is not installed")
    def test_by_hand(self):
        for path in [path for path in self.api.objects if path.endswith("/leaving")]:
            del self.api.objects[path]
        book = self.book()
        self.assertEqual([], book.follow(times=2, shells=True), book.printed)
        self.assertEqual(book.blocks, self.book("other").blocks)
        self.network(status="False")
        self.assertIn("timed out waiting for the condition", self.book(limit="1").follow()[0][1])
        self.network()
        self.space("vm-3", LABELS, attached=False)
        self.assertIn("NotFound", self.book(limit="1").follow()[0][1])

    def test_no_answer_is_no_success(self):
        self.api.server.stop()
        self.assertIn("gives no answer", self.late())


if __name__ == "__main__":
    unittest.main()
