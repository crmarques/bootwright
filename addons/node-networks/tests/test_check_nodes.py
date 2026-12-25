"""The check of the node policies, with the real client and a fake API.

Proves: CLUSTER-ADDONS-22, ADDONS-39, ADDONS-44 (node-networks), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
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
from bootwright.call import Failure, NoAnswer  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

described = importlib.util.spec_from_file_location("main", str(HERE.parent / "programs" / "check-nodes.py"))
main = importlib.util.module_from_spec(described)
described.loader.exec_module(main)

CLIENT = shutil.which("oc") or shutil.which("kubectl")
POLICY, RESULT = "NodeNetworkConfigurationPolicy", "NodeNetworkConfigurationEnactment"


@unittest.skipUnless(CLIENT, "neither `oc` nor `kubectl` is installed")
class Nodes(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        for patch in (mock.patch.dict(os.environ, HOME=folder.name), mock.patch.object(sys, "stderr", io.StringIO()),
                      mock.patch.multiple(kube, EVERY=0.1, pause=lambda _: None)):
            patch.start()
            self.addCleanup(patch.stop)
        self.api = Cluster(folder.name, *certificate(folder.name))
        self.addCleanup(self.api.server.stop)
        self.api.kinds["v1"].append(("nodes", "Node", False))
        self.api.kinds["nmstate.io/v1"] = [("nodenetworkconfigurationpolicies", POLICY, False)]
        self.api.kinds["nmstate.io/v1beta1"] = [("nodenetworkconfigurationenactments", RESULT, False)]
        for node in ("node-1", "node-2"):
            self.api.put({"apiVersion": "v1", "kind": "Node", "metadata": {"name": node}})
            self.result(node)
        self.policy = self.api.put({"apiVersion": "nmstate.io/v1", "kind": POLICY, "metadata": {"name": "machine", "generation": 2},
                                    "status": {"conditions": [{"type": "Available", "status": "True"}]}})

    def result(self, node, condition="Available", generation=2, **more):
        return self.api.put({"apiVersion": "nmstate.io/v1beta1", "kind": RESULT, "metadata": {"name": node + ".machine"},
                             "status": {"policyGeneration": generation, "conditions": [
                                 {"type": "Available", "status": "False"}, dict({"type": condition, "status": "True"}, **more)][condition == "Available":]}})

    def check(self, limit=0.5):
        main.program(FakeCall("program", "AddonBinding/bridges on KubernetesCluster/west", limit=limit, tools={"oc": CLIENT}, inputs={
            "values": {"bridges": [{"name": "machine", "bridge": "br-ex"}]}, "cluster": {"kubeconfig": self.api.kubeconfig}}))

    def refused(self, kind=Failure, limit=0.5):
        with self.assertRaises(kind) as raised:
            self.check(limit)
        return raised.exception

    def test_every_node_has_it(self):
        self.check()
        main.remove(FakeCall())

    def test_a_node_without_a_result(self):
        self.api.put({"apiVersion": "v1", "kind": "Node", "metadata": {"name": "node-3"}})
        self.assertIn("node-3 has no result of `machine`", self.refused().message)

    def test_a_result_of_an_older_policy_does_not_count(self):
        self.result("node-2", generation=1)
        self.assertIn("node-2 has no result of `machine`", self.refused().message)
        self.result("node-2", condition="Failing", generation=1, reason="FailedToConfigure")
        self.assertEqual("calls.time-limit", self.refused().code)

    def test_a_node_that_takes_it_back_ends_the_step(self):
        self.result("node-2", condition="Failing", reason="FailedToConfigure", message="rolled back: no route to the gateway")
        failure = self.refused(limit=60)
        self.assertEqual("addons.not-ready", failure.code)
        self.assertIn("node-2 did not take over the policy `machine`: FailedToConfigure: rolled back", failure.message)

    def test_a_node_that_works_on_it(self):
        self.result("node-1", condition="Progressing")
        self.assertIn("node-1 still works on `machine`", self.refused().message)

    def test_the_policy_itself(self):
        self.policy["status"]["conditions"][0]["status"] = "False"
        self.assertIn("the policy `machine` is not `Available`", self.refused().message)
        self.api.kinds["nmstate.io/v1"].clear()
        self.assertIn("the policy `machine` does not exist", self.refused().message)

    def test_unknown_kinds_and_no_nodes_are_no_success(self):
        self.api.kinds["nmstate.io/v1beta1"].clear()
        self.assertIn("node-1 has no result", self.refused().message)
        for path in [path for path in self.api.objects if "/nodes/" in path]:
            del self.api.objects[path]
        self.assertIn("the cluster names no node", self.refused().message)

    def follow(self, limit="2700", **how):
        book = Runbook()
        book.ask(main.runbook, "program", "AddonBinding/bridges on KubernetesCluster/west",
                 secrets={"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}},
                 inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}, "values": {"bridges": [{"name": "machine", "bridge": "br-ex"}]}})
        book.blocks = [(title, run.replace("retry 2700", "retry " + limit), *rest) for title, run, *rest in book.blocks]
        return "".join(text for _, text in book.follow(**how))

    @unittest.skipUnless(shutil.which("kubectl"), "`kubectl` is not installed")
    def test_by_hand(self):
        self.assertEqual("", self.follow(times=2, shells=True))
        self.result("node-2", condition="Failing", message="rolled back")
        self.assertIn("The node node-2 did not take over the policy machine: rolled back", self.follow())
        for generation, condition in ((1, "Available"), (1, "Failing"), (2, "Progressing")):
            self.result("node-2", generation=generation, condition=condition)
            self.assertIn("The node node-2 still works on the policy machine.", self.follow("1"))
        self.api.objects = {path: one for path, one in self.api.objects.items() if "/nodes/" not in path}
        self.assertIn("The cluster names no node.", self.follow("1"))

    def test_no_answer(self):
        self.api.broken = [("GET", Cluster.status(503, "ServiceUnavailable"))] * 2
        self.check()
        self.api.broken = [("GET", Cluster.status(401, "Unauthorized"))]
        self.refused(NoAnswer, limit=60)


if __name__ == "__main__":
    unittest.main()
