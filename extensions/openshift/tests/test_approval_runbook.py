"""A person who approves the first version of an operator by hand checks the same as the program, with the real `kubectl`."""

import copy
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import fake_api  # noqa: E402
from support import certificate  # noqa: E402
from test_approval import API, CONFIG, FIRST, LATER, SECOND, SPACE, Olm, approve  # noqa: E402

from bootwright import testing  # noqa: E402


@unittest.skipUnless(fake_api.REAL and fake_api.REAL.endswith("kubectl"), "`kubectl` is not on this host")
class Approve(unittest.TestCase):
    TITLE = "Approve the first version of the operator"

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.olm = Olm(folder.name, *certificate(folder.name))
        self.addCleanup(self.olm.server.stop)

    def book(self, *operations, **values):
        book, login = testing.Runbook(), pathlib.Path(self.olm.kubeconfig).read_text()
        for operation in operations or ("program", "read"):
            book.ask(approve.runbook, operation, "AddonBinding/acm", secrets={"kubeconfig": {"kubeconfig": login}}, inputs={
                "config": CONFIG, "cluster": {"kubeconfig": "${KUBECONFIG_FILE}"},
                "values": dict({"csv": FIRST, "second": SECOND, "catalog": "redhat-operators"}, **values)})
        return book

    def refused(self, *texts):
        """Nothing is approved. The second block would wait, so it is left out."""
        book = self.book("program")
        book.blocks = book.blocks[:1]
        failed = dict(book.follow())
        for text in texts:
            self.assertIn(text, failed[self.TITLE])
        self.assertFalse([one for one in self.olm.objects.values() if one["kind"] == "InstallPlan" and one["spec"]["approved"]])

    # Proves: RUNBOOK-7, RUNBOOK-14, OPENSHIFT-147, OPENSHIFT-148, OPENSHIFT-151
    def test_the_same_as_the_program(self):
        self.olm.plan(SECOND, FIRST)
        book = self.book()
        self.assertEqual([], book.follow(times=2, shells=True), book.printed)
        self.assertEqual({FIRST: "Succeeded", SECOND: "Succeeded"}, {
            one["metadata"]["name"]: one["status"]["phase"] for one in self.olm.objects.values() if one["kind"] == "ClusterServiceVersion"})
        self.olm.find(API, "ClusterServiceVersion", SECOND, SPACE)["status"]["phase"] = "Installing"
        self.assertIn("%s is Installing" % SECOND, dict(self.book("read").follow())["Check the operator"])
        self.assertEqual(self.book().blocks, self.book(csv="other.v9.9.9", second="more.v1.2.3", catalog="mine-operators").blocks)

    # Proves: OPENSHIFT-147, OPENSHIFT-149, OPENSHIFT-152
    def test_never_another_plan(self):
        self.olm.plan(FIRST, SECOND, "other.v1.0.0")
        self.refused("clusterServiceVersionNames is", "other.v1.0.0")
        self.olm.plan(FIRST)
        self.refused("clusterServiceVersionNames is")
        self.olm.plan(FIRST, SECOND, catalog="community-operators")
        self.refused("source of %s is openshift-marketplace/community-operators" % FIRST)
        self.olm.plan(FIRST, SECOND)["status"]["bundleLookups"].pop()
        self.refused("source of %s is null" % SECOND)
        self.olm.plan(FIRST, SECOND, owner="uid-of-another")
        self.refused("ownerReferences is false")
        self.olm.plan(FIRST, SECOND)
        self.olm.subscription["status"]["installPlanRef"]["uid"] = "uid-of-another"
        self.refused("uid is")
        self.olm.plan(FIRST, SECOND)
        self.olm.subscription["spec"].update(installPlanApproval="Automatic", source="mine", sourceNamespace="mine", startingCSV=LATER)
        self.refused("installPlanApproval is Automatic", "source is mine", "sourceNamespace is mine", "startingCSV is " + LATER)
        self.olm.subscription["status"]["installedCSV"] = LATER
        self.refused("Another version of the operator is there: " + LATER)

    # Proves: OPENSHIFT-154
    def test_operator_of_somebody_else(self):
        self.olm.plan(FIRST, SECOND)

        def theirs(kind, name, labels=None, package="advanced-cluster-management"):
            return self.olm.put({"apiVersion": API, "kind": kind, "spec": {"name": package}, "metadata": {
                "name": name, "namespace": "openshift-operators", "labels": labels or {}}})

        label = {"operators.coreos.com/advanced-cluster-management.openshift-operators": ""}
        for one in (("Subscription", "theirs"), ("ClusterServiceVersion", LATER), ("ClusterServiceVersion", "acm-operator.v2.17.1", label)):
            found = theirs(*one)
            self.refused("%s/%s in openshift-operators" % one[:2])
            self.olm.drop(found)
        theirs("Subscription", "other", package="advanced-cluster-management-tools")
        theirs("ClusterServiceVersion", LATER, dict(label, **{"olm.copiedFrom": "somewhere"}))
        self.assertEqual([], self.book("program").follow())

    # Proves: OPENSHIFT-148
    def test_plan_changes_after_the_check(self):
        plan = self.olm.plan(FIRST, SECOND)
        self.olm.before_patch = lambda: self.olm.put(dict(plan, spec=dict(
            plan["spec"], clusterServiceVersionNames=[FIRST, SECOND, "other.v1.0.0"])))
        self.refused("the server rejected our request")

    # Proves: OPENSHIFT-150
    def test_catalog_needs_time(self):
        self.olm.subscription["status"]["conditions"] = [{"type": "ResolutionFailed", "status": "True", "message": "no operators found"}]
        real = self.olm._answer

        def answer(method, path, *more):
            """The plan comes right after the first look at the subscription."""
            found = copy.deepcopy(real(method, path, *more))
            if method == "GET" and "/subscriptions" in path and "installPlanRef" not in self.olm.subscription["status"]:
                self.olm.plan(FIRST, SECOND)
            return found
        self.olm._answer = answer
        book = self.book("program")
        self.assertEqual([], book.follow(), book.printed)
        self.assertIn("not yet: ", book.printed[1][1])


if __name__ == "__main__":
    unittest.main()
