"""The engine of the primary of a group, and that of another member, each with its own cluster and its own Argo CD."""

import copy
import json
import pathlib
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

import test_runbook  # noqa: E402, I001  # first, because the tests of the runtime have a module with this name too
import test_engine  # noqa: E402
from fake_argocd import API, SPACE, TRACKING  # noqa: E402
from test_engine import OWNER, kube, main  # noqa: E402

from bootwright.call import Stopped  # noqa: E402
from lib import applications  # noqa: E402

GROUP = {"name": "pair", "mark": "0123456789abcdef/ClusterGroup/pair"}
ALONE, SHARED = {"velero.io/exclude-from-backup": "true"}, {"cluster.open-cluster-management.io/backup": "cluster-activation"}


def setUpModule():
    test_engine.setUpModule()


class Primary(test_engine.Case):
    """The add-on `storage` is a workload of the group. The other applications are only on this cluster."""

    GROUP = GROUP

    def setUp(self):
        super().setUp()
        one = self.applications[0]
        one.update(group="pair", path="storage/clusters/pair/operator")
        self.push("base", {one["path"]: self.content[one["name"]]})
        self.push("engines", {"clusters/pair": []})

    def of_argo(self):
        """Each object of Argo CD, by its kind and name."""
        return {one["kind"] + "/" + one["metadata"]["name"]: one for path, one in self.api.objects.items()
                if "/namespaces/%s/" % SPACE in path and one["kind"] in ("Application", "AppProject", "Secret")}

    def another(self):
        """The other member. It reads the same repositories, and has no application of its own."""
        other, folder = test_engine.Case(), tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.client.stop()
        with mock.patch.dict(test_engine.FILES, folder=folder.name):
            other.setUp()
        self.addCleanup(other.doCleanups)
        self.push("engines", {"clusters/east": []})
        other.CLUSTER, other.argo.repositories, other.commits, other.applications = "east", self.argo.repositories, self.commits, []
        for path in [path for path in other.api.objects if "/namespaces/%s/" % SPACE not in path]:
            del other.api.objects[path]
        return other


class Whole(Primary):
    # Proves: ARGOCD-7, ARGOCD-8, ARGOCD-11, ARGOCD-30, ARGOCD-34, ARGOCD-35, GROUPS-8, GROUPS-9
    def test_the_primary(self):
        self.assertEqual({"clusters/pair/storage-operator.yaml", "clusters/pair/README.md", "clusters/west/shop-web.yaml", "clusters/west/team.yaml",
                          "clusters/west/README.md"}, set(self.do("render")["files"]))
        self.assertEqual("absent", self.do("read").name)
        self.hand_over()
        found = self.do("read")
        self.assertEqual(("present", ["root-pair-west", "storage-operator"]), (found.name, found.outputs["group"]), found.reason)
        objects = self.of_argo()
        shared = {"Application/root-pair-west", "AppProject/root-pair"}
        for name, one in objects.items():
            labels = one["metadata"]["labels"]
            self.assertEqual(SHARED if name in shared else ALONE, {key: labels[key] for key in {**ALONE, **SHARED} if key in labels}, name)
            if OWNER in labels:
                self.assertEqual(kube.owner(GROUP["mark"] if name in shared else self.last.mark), labels[OWNER], name)
        self.assertLessEqual(shared | {"Application/root", "AppProject/root", "AppProject/content-base", "Secret/repository-engines"}, set(objects))
        for name, project, folder in ("root", "root", "clusters/west"), ("root-pair-west", "root-pair", "clusters/pair"):
            spec = objects["Application/" + name]["spec"]
            self.assertEqual((project, folder, {"selfHeal": True, "prune": False}), (spec["project"], spec["source"]["path"], spec["syncPolicy"]["automated"]))
            self.assertEqual(["https://git.example.test/platform/engines.git"], objects["AppProject/" + project]["spec"]["sourceRepos"])
        for name, root in ("storage-operator", "root-pair-west"), ("team", "root"):
            self.assertTrue(objects["Application/" + name]["metadata"]["annotations"][TRACKING].startswith(root + ":"))
        # Once more: what Argo CD keeps is not written again.
        before = copy.deepcopy({name: one["spec"] for name, one in self.of_argo().items() if "spec" in one})
        self.argo.syncs.clear()
        self.assertEqual([], self.hold())
        self.do("activate")
        self.assertEqual((before, []), ({name: one["spec"] for name, one in self.of_argo().items() if "spec" in one}, self.argo.syncs))

    # Proves: ARGOCD-30
    def test_it_waits_for_both_roots(self):
        self.assertEqual([], self.hold())
        self.push_engine_files()
        for name in "root", "root-pair-west":
            self.argo.health = {name: "Degraded"}
            self.assertIn(name + ": health is Degraded", self.refused("handover.not-ready", "activate", limit=1).detail)
            self.argo.health = {}
        self.do("activate")

    # Proves: GROUPS-9, GROUPS-11, ARGOCD-34, ARGOCD-35, ENGINE-77
    def test_a_member_takes_over(self):
        """The backup of a hub leaves out what has the first label, and brings the rest to the other member. There, the
        engine knows the root as ours, although its name is that of the first member, and finds everything that it needs."""
        self.hand_over()
        other = self.another()
        self.do_on(other, "create", "compare", "activate")
        self.assertEqual("present", self.do_on(other, "read").name)
        names = {one["metadata"]["name"] for one in other.api.objects.values() if one["kind"] in ("Application", "AppProject")}
        self.assertEqual({"root", "content-base", "content-apps"}, names)
        other.GROUP = GROUP
        found = self.do_on(other, "read")
        self.assertEqual(("partial", []), (found.name, found.outputs["group"]))
        for one in list(self.api.objects.values()):
            if one["metadata"].get("labels", {}).items() >= SHARED.items():
                other.api.put(copy.deepcopy({name: value for name, value in one.items() if name != "status"}))
                del self.api.objects[self.api.path(one)]
        self.do_on(other, "read")  # now it applies the content
        found = self.do_on(other, "read")
        self.assertEqual(("present", ["root-pair-west", "storage-operator"]), (found.name, found.outputs["group"]), found.reason)
        self.assertIsNotNone(other.one("ConfigMap", "settings", "v1", "storage"))
        self.client.start()
        found = self.do("read")
        self.assertEqual("partial", found.name)
        self.assertNotIn("root-pair-west", found.outputs["group"])
        # Now the root is not on the primary of the input. The engine of each member goes with what it has of the group.
        self.do("remove")
        self.client.stop()  # now `run` is the one of the other cluster
        self.do_on(other, "remove")
        self.client.start()
        for one in self, other:
            self.assertEqual([], [name for name, o in one.api.objects.items() if o["kind"] in ("Application", "AppProject")])

    def do_on(self, other, *operations):
        for operation in operations:
            found = other.do(operation)
        return found

    # Proves: GROUPS-11, ARGOCD-7, ENGINE-77
    def test_an_application_of_the_content(self):
        """A person syncs one of ours before the hand-over, and it brings an Application itself. That one is of the content: it is not
        ours, and says nothing about the group."""
        self.assertEqual([], self.hold())
        self.argo.stopped = True
        child = self.api.put({"apiVersion": API, "kind": "Application", "spec": {"project": "default", "source": {}},
                              "metadata": {"name": "child", "namespace": SPACE}})
        child["metadata"]["annotations"] = {TRACKING: applications.tracking("shop-web", child, SPACE)}
        self.assertEqual([], self.do("read").outputs["group"])
        self.do("remove")
        self.assertEqual(["child"], [one["metadata"]["name"] for one in self.api.objects.values() if one["kind"] == "Application"])

    # Proves: ARGOCD-34
    def test_what_installs_it_stays_too(self):
        """Else the other hub would get the instance of this one with the backup, and its limits for everybody."""
        templates = pathlib.Path(__file__).resolve().parents[3] / "addons/openshift-gitops/k8s/instance/templates"
        texts = {file.name: file.read_text() for file in templates.glob("*.yaml")}
        found = {name: text for name, text in texts.items() if text.startswith("apiVersion: argoproj.io/")}
        self.assertEqual({"argocd.yaml", "default-project.yaml"}, set(found))
        for name, text in found.items():
            self.assertIn('\n  labels:\n    velero.io/exclude-from-backup: "true"\n', text.split("\nspec:")[0], name)

    # Proves: ARGOCD-7, ARGOCD-35, SAFETY-2
    def test_a_root_of_others(self):
        """Another group, or the mark of the cluster alone, is not enough. The project says which root it is, whatever its name."""
        for kind, name, project in ("Application", "root-pair-west", "default"), ("Application", "root-pair-east", "root-pair"), ("AppProject", "root-pair", ""):
            for mark in "0123456789abcdef/ClusterGroup/other", self.call("create").mark:
                with self.subTest(kind, name=name, mark=mark):
                    foreign = self.api.put({"apiVersion": API, "kind": kind, "spec": {"project": project, "source": {}},
                                            "metadata": {"name": name, "namespace": SPACE, "labels": {OWNER: kube.owner(mark)}}})
                    before = json.dumps(foreign, sort_keys=True)
                    self.argo.stopped = True
                    self.refused("safety.foreign", "create")
                    if kind == "Application":
                        found = self.do("read")
                        self.assertEqual(("foreign", []), (found.name, found.outputs["group"]))
                    self.assertEqual(before, json.dumps(self.one(kind, name), sort_keys=True))
                    del self.api.objects[self.api.path(foreign)]
                    self.argo.stopped = False
        self.applications[0]["name"] = "root-pair-west"
        self.refused("argocd.invalid", "render")

    # Proves: ENGINE-77, ARGOCD-17
    def test_remove(self):
        self.hand_over()
        self.argo.stopped = True
        before, order, delete = self.platform(), [], kube.Cluster.delete

        def cut(cluster, found, **more):
            delete(cluster, found, **more)
            order.append(found["kind"] + "/" + found["metadata"]["name"])
            raise Stopped("the test")

        while True:
            try:
                with mock.patch.object(kube.Cluster, "delete", cut), mock.patch.object(main.run, "each", lambda f, items: [f(i) for i in items]):
                    self.do("remove")
                break
            except Stopped:
                continue
        self.assertEqual((["Application/root", "Application/root-pair-west"], ["Application"] * 5 + ["AppProject"] * 4 + ["Secret"] * 3),
                         (order[:2], [name.split("/")[0] for name in order]))
        found = self.do("read")
        self.assertEqual(("absent", []), (found.name, found.outputs["group"]))
        self.assertEqual(before, self.platform())


class ByHand(Primary, test_runbook.Follow):
    # Proves: RUNBOOK-7, GROUPS-9, ARGOCD-11, ARGOCD-34, ARGOCD-35
    def test_the_same_as_the_module(self):
        other, folder = ByHand(), tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        with mock.patch.dict(test_engine.FILES, folder=folder.name):
            other.setUp()
        self.addCleanup(other.doCleanups)
        other.applications.pop(1)
        later = self.applications.pop(1)
        other.hand_over()
        self.assertEqual([], self.follow("create", "compare", times=2, shells=True), self.said)
        self.push_engine_files()
        self.assertEqual([], self.follow("activate", "read", shells=True), self.said)
        self.assertEqual(other.state(), self.state())
        self.assertEqual("present", self.do("read").name)
        self.assertEqual([], self.follow("create", "compare", "read"), self.said)
        self.assertIn("Argo CD keeps storage-operator already.", self.said)
        # One more comes into the folder of the group. Its root has to look at Git again.
        self.applications.append(dict(later, group="pair"))
        self.assertEqual([], self.follow("create", "compare"), self.said)
        self.push_engine_files()
        self.assertEqual([], self.follow("activate", "read"), self.said)
        self.assertTrue(self.application("shop-web")["metadata"]["annotations"][TRACKING].startswith("root-pair-west:"))
        # A root with the mark of others counts for nothing, and neither does what it applied.
        self.application("root-pair-west")["metadata"]["labels"][OWNER] = "another"
        self.assertIn("belongs to somebody else: root-pair-west, storage-operator, shop-web\n", self.follow("read")[0][1])

    def test_shell(self):
        self.book("create", "compare", "activate", "read").check_shell(self, "SC2016")


if __name__ == "__main__":
    unittest.main()
