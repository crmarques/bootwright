"""The program that approves the first install plan of an operator."""

import copy
import json
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import fake_api  # noqa: E402
from support import certificate  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, program  # noqa: E402

approve = program(HERE.parent / "programs/approve-install-plan.py")

API, SPACE = approve.API, "open-cluster-management"
KINDS = {API: [("subscriptions", "Subscription", True), ("installplans", "InstallPlan", True),
               ("clusterserviceversions", "ClusterServiceVersion", True)]}
FIRST, SECOND, LATER = "advanced-cluster-management.v2.17.1", "submariner.v0.24.1", "advanced-cluster-management.v2.17.2"
CONFIG = {"namespace": SPACE, "subscription": "acm", "csvInputs": ["csv", "second"], "catalogInput": "catalog"}


class Olm(fake_api.Api):
    """The operator lifecycle manager: it installs what a person or a program approves."""

    def __init__(self, folder, key, cert):
        super().__init__(folder, key, cert, copy.deepcopy(KINDS))
        self.before_patch = None
        self.subscription = self.put({"apiVersion": API, "kind": "Subscription",
                                      "metadata": {"name": "acm", "namespace": SPACE}, "spec": {
            "name": "advanced-cluster-management", "installPlanApproval": "Manual", "source": "redhat-operators",
            "sourceNamespace": "openshift-marketplace", "startingCSV": FIRST}, "status": {}})

    def plan(self, *csvs, name="install-abcde", owner=None, catalog="redhat-operators", approved=False,
             phase="RequiresApproval"):
        one = self.put({
            "apiVersion": API, "kind": "InstallPlan",
            "metadata": {"name": name, "namespace": SPACE,
                         "ownerReferences": [{"kind": "Subscription", "uid": owner
                                              or self.subscription["metadata"]["uid"]}]},
            "spec": {"approval": "Manual", "approved": approved, "clusterServiceVersionNames": list(csvs)},
            "status": {"phase": phase, "bundleLookups": [
                {"identifier": csv, "catalogSourceRef": {"name": catalog,
                                                         "namespace": "openshift-marketplace"}}
                                                         for csv in csvs]}})
        self.subscription["status"]["installPlanRef"] = {"name": name, "uid": one["metadata"]["uid"]}
        return one

    def _answer(self, method, path, query, body, content):
        if method == "PATCH" and self.before_patch:
            change, self.before_patch = self.before_patch, None
            change()
        found = super()._answer(method, path, query, body, content)
        if method == "PATCH" and isinstance(found,
                                            dict) and found["kind"] == "InstallPlan" and found["spec"]["approved"]:
            self.install(found)
        return found

    def install(self, plan):
        plan["status"]["phase"] = "Complete"
        for csv in plan["spec"]["clusterServiceVersionNames"]:
            self.put({"apiVersion": API, "kind": "ClusterServiceVersion",
                      "metadata": {"name": csv, "namespace": SPACE}, "status": {"phase": "Succeeded"}})
        self.subscription["status"]["installedCSV"] = self.subscription["spec"]["startingCSV"]


class Approval(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.folder = tempfile.TemporaryDirectory()
        cls.key, cls.cert = certificate(cls.folder.name)

    @classmethod
    def tearDownClass(cls):
        cls.folder.cleanup()

    def setUp(self):
        self.olm = Olm(self.folder.name, self.key, self.cert)
        self.addCleanup(self.olm.server.stop)
        for patch in (mock.patch.object(approve, "EVERY", 0.02), self.olm.client()):
            patch.start()
            self.addCleanup(patch.stop)

    def call(self, operation="program", limit=20, config=CONFIG, **values):
        values = dict({"csv": FIRST, "second": SECOND, "catalog": "redhat-operators"}, **values)
        return FakeCall(operation, "AddonBinding/acm", limit=limit, tools={"oc": fake_api.STAND_IN},
                        inputs={"config": config, "values": values,
                                "cluster": {"kubeconfig": self.olm.kubeconfig}})

    def refused(self, *texts, code="openshift.not-approved", **more):
        call = self.call(**more)
        with self.assertRaises(Failure) as caught:
            approve.program(call)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        for text in texts:
            self.assertIn(text, caught.exception.message)
        self.assertEqual([], [one for one in self.olm.objects.values()
                              if one["kind"] == "ClusterServiceVersion" and one["metadata"]["name"] != LATER])
        self.assertFalse([one for one in self.olm.objects.values() if one["kind"] == "InstallPlan"
                          and one["spec"]["approved"] and not one.get("theirs")])

    # Proves: OPENSHIFT-147, OPENSHIFT-151, OPENSHIFT-153
    def test_exactly_the_declared_versions(self):
        self.assertEqual("partial", approve.read(self.call("read")).name)
        self.olm.plan(SECOND, FIRST)
        approve.program(self.call())
        self.assertEqual("present", approve.read(self.call("read")).name)
        before = json.dumps(self.olm.objects)
        approve.program(self.call())
        approve.remove(self.call("remove"))
        self.assertEqual(before, json.dumps(self.olm.objects))
        self.olm.find(API, "ClusterServiceVersion", SECOND, SPACE)["status"]["phase"] = "Installing"
        self.assertEqual("partial", approve.read(self.call("read")).name)
        self.olm.drop(self.olm.subscription)
        self.assertEqual("absent", approve.read(self.call("read")).name)

    # Proves: OPENSHIFT-147, OPENSHIFT-149
    def test_never_another_plan(self):
        for csvs in ((FIRST,), (FIRST, SECOND, "other.v1.0.0"), (LATER, SECOND)):
            with self.subTest(csvs=csvs):
                self.olm.plan(*csvs)
                self.refused("clusterServiceVersionNames", ", ".join(sorted(csvs)),
                             ", ".join(sorted((FIRST, SECOND))))
        self.olm.plan(FIRST, SECOND, catalog="community-operators")
        self.refused("source of " + FIRST, "openshift-marketplace/community-operators")
        self.olm.plan(FIRST, SECOND)["status"]["bundleLookups"].pop()
        self.refused("source of " + SECOND)
        self.olm.plan(FIRST, SECOND, owner="uid-of-another")
        self.refused("ownerReferences")
        self.olm.plan(FIRST, SECOND)
        self.olm.subscription["status"]["installPlanRef"]["uid"] = "uid-of-another"
        self.refused("uid-of-another")
        self.olm.plan(FIRST, SECOND)
        for field, value in (("installPlanApproval", "Automatic"), ("source", "mine"),
                             ("sourceNamespace", "mine"), ("startingCSV", LATER)):
            with self.subTest(field=field), mock.patch.dict(self.olm.subscription["spec"], {field: value}):
                self.refused(field, value)

    # Proves: OPENSHIFT-154
    def test_operator_of_somebody_else(self):
        self.olm.plan(FIRST, SECOND)

        def theirs(kind, name, labels=None, **fields):
            return self.olm.put(dict({"apiVersion": API, "kind": kind, "metadata": {
                "name": name, "namespace": "openshift-operators", "labels": labels or {}}}, **fields))

        label = {"operators.coreos.com/advanced-cluster-management.openshift-operators": ""}
        for one in (("Subscription", "theirs", None), ("ClusterServiceVersion", LATER, None),
                    ("ClusterServiceVersion", "acm-operator.v2.17.1", label)):
            with self.subTest(one):
                found = theirs(*one, spec={"name": "advanced-cluster-management"})
                call = self.call()
                with self.assertRaises(Failure) as caught:
                    approve.program(call)
                self.assertEqual("safety.foreign", caught.exception.code)
                self.assertIn("%s/%s in openshift-operators" % one[:2], caught.exception.message)
                self.assertFalse(self.olm.find(API, "InstallPlan", "install-abcde", SPACE)["spec"]["approved"])
                self.olm.drop(found)
        # Another package, and what OLM copies into every namespace.
        theirs("Subscription", "other", spec={"name": "advanced-cluster-management-tools"})
        theirs("ClusterServiceVersion", LATER, dict(label, **{"olm.copiedFrom": "somewhere"}))
        theirs("ClusterServiceVersion", "other.v1.0.0",
               {"operators.coreos.com/advanced-cluster-management-tools.openshift-operators": ""})
        approve.program(self.call())
        self.assertEqual("present", approve.read(self.call("read")).name)

    # Proves: OPENSHIFT-148
    def test_plan_changes_after_the_check(self):
        plan = self.olm.plan(FIRST, SECOND)

        def change():
            self.olm.put(dict(plan, spec=dict(plan["spec"], clusterServiceVersionNames=[FIRST, SECOND,
                "other.v1.0.0"])))

        self.olm.before_patch = change
        self.refused("other.v1.0.0")

    # Proves: OPENSHIFT-150
    def test_catalog_needs_time(self):
        self.olm.subscription["status"]["conditions"] = [{"type": "ResolutionFailed", "status": "True",
                                                          "message": "no operators found in channel release-2.17"}]
        self.refused("no operators found in channel release-2.17", code="calls.time-limit", limit=0.3)
        with mock.patch.object(approve, "RESOLVE", 0.1):
            self.refused("no operators found in channel release-2.17")
            # The image of a catalog can still be on its way. The text of OLM names them in a new order each time.
            error = "error using catalogsource openshift-marketplace/%s: failed to list bundles: rpc error: code = Unavailable"
            condition = self.olm.subscription["status"]["conditions"][0]
            condition["message"] = "[%s, %s]" % (error % "redhat-operators", error % "certified-operators")
            self.refused("no answer yet from the catalogs certified-operators, redhat-operators. `oc get pods", code="calls.time-limit", limit=0.3)
            # The time begins with the first clear error, not with the program.
            clear, long_ago = {"since": 1}, copy.deepcopy(self.olm.subscription)
            wanted = approve.declared(self.call())
            long_ago["status"]["conditions"] = []
            self.assertEqual("no install plan yet", approve.unresolved(wanted, long_ago, clear))
            long_ago["status"]["conditions"] = [dict(condition, message="no operators found")]
            self.assertIn("no operators found", approve.unresolved(wanted, long_ago, clear))
        call = self.call()
        call._emit = lambda event: self.olm.subscription["status"].get("installPlanRef") or self.olm.plan(
            FIRST, SECOND)
        approve.program(call)
        self.assertEqual("present", approve.read(self.call("read")).name)

    # Proves: OPENSHIFT-152
    def test_another_version_is_installed(self):
        self.olm.subscription["status"]["installedCSV"] = LATER
        self.olm.plan(FIRST, SECOND)
        self.refused(FIRST, LATER)

    # Proves: OPENSHIFT-146
    def test_config(self):
        for config in (dict(CONFIG, catalog="x"), {name: value for name, value in CONFIG.items()
                                                   if name != "catalogInput"},
                       dict(CONFIG, csvInputs=[]), dict(CONFIG, csvInputs=["unknown"])):
            self.refused(code="input.invalid", config=config)


class AddOns(unittest.TestCase):
    """The operators that the add-ons of this repository install."""

    def test_each_first_version_is_approved(self):
        # Proves: OPENSHIFT-144
        seen = 0
        for file in sorted((HERE.parents[2] / "addons").glob("*/k8s/**/*.yaml")):
            text, folder = file.read_text(), file.relative_to(HERE.parents[2] / "addons").parts
            # Also the one that the operator of ACM makes from an annotation, but no comparison with `==`.
            if not re.search(r"^kind: Subscription$|installPlanApproval[^=\w]+\w", text, re.MULTILINE):
                continue
            with self.subTest("/".join(folder)):
                addon = yaml.safe_load((HERE.parents[2] / "addons" / folder[0] / "addon.yaml").read_text())["spec"]
                self.assertEqual({"Manual"}, set(re.findall(r"installPlanApproval\W+(\w+)", text)))
                source = file.parent / "kustomization.yaml"
                wanted = re.findall(r"startingCSV\W+Values\.(\w+)", text) or [
                    one["source"]["fieldPath"].partition(".")[2] for one in yaml.safe_load(source.read_text())["replacements"]
                    if one["targets"][0]["fieldPaths"] == ["spec.startingCSV"]]
                self.assertTrue(wanted, "no input gives startingCSV")
                inputs = {one["name"] for one in addon["inputs"]["values"]}
                self.assertLessEqual(set(wanted), inputs)
                after = [one["name"] for one in addon["flow"]].index(folder[2]) + 1
                steps = [one["program"] for one in addon["flow"][after:after + len(wanted)]]
                # The version of the Subscription is the first one. Others are operators that this one brings with it.
                self.assertEqual([("approve-install-plan.py", one) for one in wanted],
                                 [(step["path"], step["config"]["csvInputs"][0]) for step in steps])
                for step in steps:
                    self.assertLessEqual(set(step["config"]["csvInputs"]), inputs)
                seen += len(wanted)
        self.assertGreaterEqual(seen, 9)

    @unittest.skipUnless(shutil.which("rpm"), "no rpm, which has a Lua")
    def test_how_an_operator_is(self):
        # Proves: OPENSHIFT-157
        text = (HERE.parents[2] / "addons/openshift-gitops/k8s/instance/templates/argocd.yaml").read_text()
        check, = [one["check"] for one in yaml.safe_load(text)["spec"]["resourceHealthChecks"] if one["kind"] == "Subscription"]
        waits = {"type": "InstallPlanPending", "status": "True", "reason": "RequiresApproval"}
        fine = {"type": "CatalogSourcesUnhealthy", "status": "False", "reason": "AllCatalogSourcesHealthy"}

        def lua(value):
            if isinstance(value, dict):
                return "{%s}" % ", ".join("[%s] = %s" % (json.dumps(name), lua(one)) for name, one in value.items())
            return "{%s}" % ", ".join(map(lua, value)) if isinstance(value, list) else json.dumps(value)

        def upgrade(*conditions, state="UpgradePending", **more):
            return dict({"state": state, "installedCSV": "o.v1", "currentCSV": "o.v2", "conditions": list(conditions)}, **more)

        silent = [{"type": one, "status": "True"} for one in ("CatalogSourcesUnhealthy", "ResolutionFailed")]
        for name, status, approval, wanted, *starting in (
                ("new", None, "Manual", "Progressing"),
                ("the first plan waits", {"state": "UpgradePending", "currentCSV": "o.v1", "conditions": [waits]}, "Manual", "Progressing"),
                ("the newest", upgrade(fine, state="AtLatestKnown"), "Manual", "Healthy"),
                ("a newer one waits", upgrade(fine, waits), "Manual", "Healthy"),
                ("a newer one is approved and comes", upgrade({"type": "InstallPlanPending", "status": "True", "reason": "Installing"}), "Manual",
                 "Progressing"),
                ("somebody deleted the CSV", upgrade(fine, currentCSV="o.v1"), "Manual", "Progressing"),
                ("a newer one comes by itself", upgrade({"type": "InstallPlanPending", "status": "True", "reason": "Installing"}), "Automatic",
                 "Progressing"),
                # One Subscription with `Manual` makes the plans of all in its namespace wait.
                ("a neighbor makes it wait", upgrade(waits), "Automatic", "Healthy"),
                ("the upgrade failed", upgrade(state="UpgradeFailed"), "Manual", "Degraded"),
                ("no plan can be made", upgrade({"type": "ResolutionFailed", "status": "True"}, state="AtLatestKnown"), "Manual", "Degraded"),
                ("the plan failed", upgrade({"type": "InstallPlanFailed", "status": "True"}), "Manual", "Degraded"),
                ("no catalog", upgrade(waits, {"type": "CatalogSourcesUnhealthy", "status": "True"}), "Manual", "Degraded"),
                ("no catalog, and the first version is not there", {"conditions": silent}, "Manual", "Degraded", "o.v1"),
                ("no catalog, and the version is there", upgrade(*silent, state="AtLatestKnown"), "Manual", "Healthy", "o.v1"),
                ("no catalog, and only a newer one waits", upgrade(waits, *silent), "Manual", "Healthy", "o.v1"),
                ("no catalog, and another version is wanted", upgrade(*silent, state="AtLatestKnown"), "Manual", "Degraded", "o.v2"),
                ("the version is there, and a plan failed", upgrade({"type": "InstallPlanFailed", "status": "True"}), "Manual", "Degraded", "o.v1")):
            one = dict({"spec": dict({"installPlanApproval": approval}, **({"startingCSV": starting[0]} if starting else {}))}, **({"status": status} if status else {}))
            with self.subTest(name), tempfile.NamedTemporaryFile("w", suffix=".lua") as file:
                file.write("obj = %s\nlocal function check()\n%send\nprint(check().status)\n" % (lua(one), check))
                file.flush()
                said = subprocess.run(["rpm", "--eval", "%%{lua: dofile(%s)}" % json.dumps(file.name)], capture_output=True, text=True)
                self.assertEqual(wanted, said.stdout.strip(), said.stderr)

    def test_a_catalog_is_named_by_digest(self):
        # Proves: OPENSHIFT-145
        folder = HERE.parents[2] / "addons/fdf-external-ceph"
        replaced = yaml.safe_load((folder / "k8s/operator/kustomization.yaml").read_text())["replacements"]
        wanted = next(one["source"]["fieldPath"] for one in replaced if one["targets"][0]["select"]["kind"] == "CatalogSource")
        values = yaml.safe_load((folder / "addon.yaml").read_text())["spec"]["inputs"]["values"]
        form = next(one.get("schema", {}).get("pattern", "") for one in values if "data." + one["name"] == wanted)
        for image, right in (("registry.example.com/catalog@sha256:" + "0a" * 32, True), ("registry.example.com/catalog:v4", False)):
            self.assertEqual(right, bool(re.search(form, image)), image)
        self.assertEqual(["catalog-source.yaml"], [file.name for file in folder.parent.glob("*/k8s/**/*.yaml")
                                                   if re.search("^kind: CatalogSource$", file.read_text(), re.MULTILINE)])


if __name__ == "__main__":
    unittest.main()
