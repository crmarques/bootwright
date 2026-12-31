"""Something else places the root of the group, such as a hub. The engine of the primary waits for it and never writes it."""

import copy
import pathlib
import re
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

import test_group  # noqa: E402, I001  # first, because the tests of the runtime have a module with this name too
import test_engine  # noqa: E402
import test_runbook  # noqa: E402
from fake_argocd import SPACE, TRACKING  # noqa: E402
from test_engine import OWNER, kube  # noqa: E402
from lib import applications  # noqa: E402

ROOT = "root-pair-west"


def setUpModule():
    test_engine.setUpModule()


class Placed(test_group.Primary):
    GROUP = dict(test_group.GROUP, placed=True)

    def hub(self, **source):
        """What the hub brings to this member: the root, and its limits. Neither has a mark of ours."""
        engine = self.repositories[2]
        root, limits = applications.root(ROOT, "pair", engine, SPACE), applications.limits_of_root(ROOT, "pair", engine, SPACE)
        limits["metadata"]["labels"] = {}
        root["metadata"].update(labels=dict(test_group.ALONE), finalizers=[applications.CASCADE])
        root["spec"]["source"].update(source)
        # The controllers of a real hub read it into their own types, and write it like this.
        root["spec"]["source"]["directory"]["jsonnet"] = {}
        del root["spec"]["syncPolicy"]["automated"]["prune"]
        self.api.put(limits)
        return self.api.put(root)

    def works(self):
        """Argo CD looks at Git and syncs as soon as it can. Nothing here asked it to."""
        for _ in range(3):
            for one in self.api.objects.values():
                if one["kind"] == "Application":
                    one["metadata"].setdefault("annotations", {})["argocd.argoproj.io/refresh"] = "normal"
            self.argo.work()

    def uids(self):
        return {path: one["metadata"]["uid"] for path, one in self.api.objects.items()}

    def is_kept(self, root):
        """The hub has its root as it brought it. The application of the group goes with it, and no other one does."""
        found = self.do("read")
        self.assertEqual(("present", [ROOT, "storage-operator"], []), (found.name, found.outputs["group"], found.outputs["leaving"]), found.reason)
        now, limits = self.application(ROOT), self.one("AppProject", "root-pair")
        self.assertEqual((root["spec"], root["metadata"]["uid"]), (now["spec"], now["metadata"]["uid"]))
        for one in now, limits:
            self.assertNotIn(OWNER, one["metadata"]["labels"])
        self.assertTrue(self.application("storage-operator")["metadata"]["annotations"][TRACKING].startswith(ROOT + ":"))
        for name in "storage-operator", "shop-web", "team":
            self.assertEqual([applications.CASCADE] if name == "storage-operator" else None, self.application(name)["metadata"].get("finalizers"), name)


class Built(Placed):
    # Proves: GROUPS-11, GROUPS-13, ARGOCD-7, ARGOCD-22, ARGOCD-25, ARGOCD-30, ARGOCD-34, ARGOCD-35, ENGINE-24
    def test_the_hub_was_faster(self):
        """Its root is there before the first commit. It can read nothing, so it changes nothing until the hand-over. The core
        waits for this root before it goes on, so `read` has to name it at once."""
        root, before = copy.deepcopy(self.hub()), self.platform()
        self.assertEqual([ROOT], self.do("read").outputs["group"])
        files = self.do("render")["files"]
        self.assertIn("  finalizers:\n    - resources-finalizer.argocd.argoproj.io\n", files["clusters/pair/storage-operator.yaml"])
        self.assertNotIn("finalizers", files["clusters/west/shop-web.yaml"])
        self.works()
        self.assertIn("authentication required", str(self.application(ROOT)["status"]["conditions"]))
        self.assertEqual([], self.hold())
        self.assertNotIn("finalizers", self.application("storage-operator")["metadata"])
        self.push_engine_files()
        self.works()
        self.assertEqual((before, []), (self.platform(), self.argo.syncs))
        uids = self.uids()
        self.do("activate")
        self.is_kept(root)
        self.assertEqual({}, {path: uid for path, uid in uids.items() if self.uids()[path] != uid})
        # Once more: what Argo CD keeps is not written again.
        self.argo.syncs.clear()
        self.assertEqual([], self.hold())
        self.do("activate")
        self.is_kept(root)
        self.assertEqual([], self.argo.syncs)

    # Proves: GROUPS-13, ARGOCD-30, ARGOCD-31
    def test_the_hub_is_slow(self):
        self.assertEqual([], self.hold())
        self.assertIsNone(self.one("AppProject", "root-pair"))
        self.push_engine_files()
        self.assertIn(ROOT + ": it does not exist", self.refused("handover.not-ready", "activate", limit=1).detail)
        self.assertIsNone(self.application(ROOT))
        root = copy.deepcopy(self.hub())
        self.do("activate")
        self.is_kept(root)

    # Proves: ENGINE-24, HANDOVER-3
    def test_git_is_full_already(self):
        """The primary was built again. Somebody changed the content in Git since, and nobody may apply this unseen."""
        root = copy.deepcopy(self.hub())
        self.push_engine_files()
        good, changed = self.content["storage-operator"], copy.deepcopy(self.content["storage-operator"])
        changed[2]["data"]["level"] = "debug"
        self.push("base", {self.applications[0]["path"]: changed})
        before = self.platform()
        self.works()
        self.assertEqual([("storage-operator", "ConfigMap storage/settings")], [(one["application"], one["object"]) for one in self.hold()])
        self.refused("handover.differs", "activate")
        self.works()
        self.assertEqual((before, []), (self.platform(), self.argo.syncs))
        self.push("base", {self.applications[0]["path"]: good})
        self.assertEqual([], self.hold())
        self.do("activate")
        self.is_kept(root)

    # Proves: ARGOCD-30
    def test_the_hub_has_another_value(self):
        """Two templates for one root: that of the hub wins, so a difference must not stay unseen."""
        self.hub(path="clusters/other")
        self.push("engines", {"clusters/other": []})
        self.assertEqual([], self.hold())
        self.push_engine_files()
        said = self.refused("handover.not-ready", "activate", limit=1).detail
        self.assertIn('%s: it has "clusters/other" as `spec.source.path`, not "clusters/pair"' % ROOT, said)

    # Proves: ARGOCD-33, ARGOCD-22
    def test_a_file_without_the_finalizer(self):
        """The group was there before the hub. Without it, the application and its content would stay on the old member."""
        self.applications[0]["file"] = self.file(self.applications[0])
        del self.applications[0]["file"]["metadata"]["finalizers"]
        self.assertEqual(["Its engine file in Git lacks the field `metadata.finalizers`."], [one["message"] for one in self.hold()])

    # Proves: ARGOCD-22
    def test_the_commands_of_the_readme(self):
        """They put the finalizer into the files that lack it, and take it out again. Nothing else changes, also at once more."""
        text = (pathlib.Path(__file__).resolve().parents[1] / "README.md").read_text()
        into, out = re.findall("```shell\n(.*?)```", text.partition("## A group that a hub places")[2].partition("\n## ")[0], re.DOTALL)
        name, folder = "clusters/pair/storage-operator.yaml", pathlib.Path(self.enterContext(tempfile.TemporaryDirectory()))
        with_it = self.do("render")["files"][name]
        self.GROUP = test_group.GROUP
        without = self.do("render")["files"][name]
        (folder / name).parent.mkdir(parents=True)
        (folder / name).write_text(without)
        (folder / "clusters/pair/has-it.yaml").write_text(with_it)
        for command, wanted in (into, with_it), (into, with_it), (out, without), (out, without):
            subprocess.run(["bash", "-eu", "-c", command.replace("<group>", "pair")], cwd=folder, check=True)
            for file in (folder / "clusters/pair").iterdir():  # an empty line more or less has no meaning
                self.assertEqual([line for line in wanted.splitlines() if line], [line for line in file.read_text().splitlines() if line])


class Moves(Placed):
    def setUp(self):
        super().setUp()
        self.hub()
        self.hand_over()
        self.argo.stopped = True

    # Proves: GROUPS-11
    def test_what_is_being_deleted(self):
        found = []
        for name in ROOT, "storage-operator", "team":  # the last one is not of the group
            self.application(name)["metadata"]["deletionTimestamp"] = "2026-01-01T00:00:00Z"
            found.append(self.do("read").outputs["leaving"])
        self.assertEqual([[ROOT], [ROOT, "storage-operator"], [ROOT, "storage-operator"]], found)
        del self.api.objects[self.api.path(self.application(ROOT))]
        self.assertEqual(["storage-operator"], self.do("read").outputs["group"])

    # Proves: ENGINE-77, GROUPS-13
    def test_the_engine_goes_without_the_group(self):
        """A new try cleans up after the last one. What the hub brought, and what that applied, stays."""
        self.applications, before = self.applications[1:], self.platform()
        with mock.patch.object(self, "GROUP", None):
            self.do("remove")
        self.assertEqual({ROOT, "storage-operator"}, {one["metadata"]["name"] for one in self.api.objects.values() if one["kind"] == "Application"})
        self.assertIsNotNone(self.one("AppProject", "root-pair"))
        self.assertEqual(before, self.platform())

    # Proves: ARGOCD-17, ARGOCD-35, GROUPS-14
    def test_the_hub_lets_go(self):
        """The root stays where it is and gets the mark of the group. Then it is one of ours, but nothing goes as long as one
        would take its content with it."""
        self.GROUP, before = test_group.GROUP, self.platform()
        self.assertEqual("foreign", self.do("read").name)
        for one in self.application(ROOT), self.one("AppProject", "root-pair"):
            one["metadata"].setdefault("labels", {})[OWNER] = kube.owner(self.GROUP["mark"])
        del self.application(ROOT)["metadata"]["finalizers"]
        self.assertIn("The Application `storage-operator`", self.refused("argocd.cascade", "remove").message)
        self.assertEqual("present", self.do("read").name)
        self.argo.stopped = False
        self.push_engine_files()
        self.works()
        self.do("remove")
        self.assertEqual([], [path for path, one in self.api.objects.items() if one["kind"] in ("Application", "AppProject")])
        self.assertEqual(before, self.platform())


class ByHand(Placed, test_runbook.Follow):
    # Proves: RUNBOOK-7, GROUPS-13, ARGOCD-22
    def test_the_same_as_the_module(self):
        other, folder = ByHand(), tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        with mock.patch.dict(test_engine.FILES, folder=folder.name):
            other.setUp()
        self.addCleanup(other.doCleanups)
        other.hub()
        other.hand_over()
        self.assertEqual([], self.follow("create", "compare"), self.said)
        self.push_engine_files()
        self.assertIn("This did not succeed in 20 seconds: Error from server (NotFound)", self.follow("activate")[0][1])
        self.assertIsNone(self.one("AppProject", "root-pair"))
        root = copy.deepcopy(self.hub())
        self.assertEqual([], self.follow("activate", "read"), self.said)
        self.assertEqual(other.state(), self.state())
        self.is_kept(root)

    def test_shell(self):
        self.book("create", "compare", "activate", "read").check_shell(self, "SC2016")


if __name__ == "__main__":
    unittest.main()
