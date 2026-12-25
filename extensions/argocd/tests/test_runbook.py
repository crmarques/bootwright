"""A person who follows the runbook gets the same hand-over as the module, with the real client and the fake Argo CD."""

import copy
import json
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

import test_engine  # noqa: E402
from fake_argocd import MANAGER, REFRESH, SPACE, TRACKING  # noqa: E402
from test_engine import CRD, CRDS, OWNER, UNIT, applications, main, thing  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import Runbook  # noqa: E402
from lib import byhand  # noqa: E402

RIGHTS, LIMITS = "Check the rights of Argo CD", "Place the logins and the limits of Argo CD"
HOLD, COMPARE = "Create the applications without a sync", "See that Argo CD would change nothing"
ACTIVATE, CHECK = "Let Argo CD take over", "Check that Argo CD keeps everything"


def setUpModule():
    test_engine.setUpModule()


def listed(objects):
    """What the page of an add-on makes of its objects."""
    return json.dumps([dict(apiVersion=one["apiVersion"], kind=one["kind"], **{
        name: one["metadata"][name] for name in ("namespace", "name", "uid") if name in one["metadata"]}) for one in objects])


class Follow(test_engine.Case):
    def setUp(self):
        super().setUp()
        # The pages that install the add-ons gave each object the mark of this context.
        for one in self.api.objects.values():
            if OWNER in one["metadata"].get("labels", {}):
                self.assertTrue(one["metadata"]["labels"][OWNER].startswith("0123456789abcdef-"))

    def book(self, *operations):
        # The words of an engine file are also words of the pages, and the helper would take them for values that they show.
        book = Runbook(visible=("group", "apiVersion", "project", "server", "syncOptions", "argocd.argoproj.io/compare-options"))
        for operation in operations:
            inputs = copy.deepcopy(self.call(operation).inputs)
            for one in inputs["applications"]:
                if "objects" in one:
                    one["objects"] = listed(one["objects"])
            for one in inputs.get("repositories", []):
                for kind in one.get("access", {}).get("kinds", []):
                    if kind["group"] == "core":  # The core gives a variable also for this word.
                        book.values["A_GROUP"], kind["group"] = "core", "${A_GROUP}"
            made = book.ask(main.runbook, operation, UNIT, inputs=inputs)
            self.assertEqual({"programs", "instructions"}, set(made))
        return book

    def follow(self, *operations, only=None, **how):
        book = self.book(*operations)
        # What does not come soon here never comes.
        book.blocks = [(title, run.replace("retry 900 ", "retry 20 ").replace("retry 1800 ", "retry 20 "), *more)
                       for title, run, *more in book.blocks if only in (None, title)]
        failed = book.follow(**how)
        self.said = "".join(text for _, text in book.printed)
        for name in "base", "apps", "engines":
            self.assertNotIn("fixture-token-" + name, self.said)
        return failed

    def state(self):
        """Everything on the cluster, without what is new each time."""
        found = {}
        for path, one in self.api.objects.items():
            one = copy.deepcopy(one)
            for name in "uid", "resourceVersion", "managedFields", "creationTimestamp":
                one["metadata"].pop(name, None)
            one["metadata"] = {name: value for name, value in one["metadata"].items() if value}
            found[path] = one
        return found


class Good(Follow):
    # Proves: RUNBOOK-7, RUNBOOK-14, ENGINE-24, ENGINE-64, ENGINE-66, ARGOCD-10, ARGOCD-11, ARGOCD-12, ARGOCD-25, ARGOCD-30
    def test_the_same_as_the_module(self):
        other, folder = Good(), tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        with mock.patch.dict(test_engine.FILES, folder=folder.name):
            other.setUp()
        self.addCleanup(other.doCleanups)
        self.assertEqual([], other.hold())
        self.assertEqual([], self.follow("create", "compare", times=2, shells=True), self.said)
        self.assertEqual(([], other.state()), (self.argo.syncs, self.state()))
        other.push_engine_files()
        other.do("activate")
        self.push_engine_files()
        self.assertEqual([], self.follow("activate", "read", shells=True), self.said)
        self.assertEqual(other.state(), self.state())
        self.assertEqual("present", self.do("read").name)
        for one in other.api.reviews:
            self.assertEqual(2, self.api.reviews.count(one))
        self.assertEqual(2 * len(other.api.reviews), len(self.api.reviews))

    # Proves: ENGINE-71, ARGOCD-26
    def test_what_argo_cd_keeps_stays(self):
        self.hand_over()
        before = self.state()
        self.assertEqual([], self.follow("create", "compare", "read"), self.said)
        self.assertIn("Argo CD keeps shop-web already.", self.said)
        self.assertEqual(before, self.state())

    # Proves: ENGINE-71, ARGOCD-26
    def test_one_that_syncs_without_a_root(self):
        self.assertEqual([], self.hold())
        for enabled in True, False:
            self.application("team")["spec"]["syncPolicy"]["automated"] = {"enabled": enabled}
            self.assertEqual([], self.follow("create", only=HOLD), self.said)
            self.assertEqual(enabled, "Argo CD keeps team already." in self.said)

    # Proves: ENGINE-67, ENGINE-70
    def test_an_object_of_an_earlier_engine(self):
        """It has a new UID, but it shows that Argo CD applied it for this application."""
        self.hand_over()
        self.do("remove")
        self.applications[1]["objects"][0]["metadata"]["uid"] = "earlier"
        self.assertEqual([], self.hold())
        self.assertEqual([], self.follow("compare"), self.said)

    # Proves: ENGINE-78, ARGOCD-33, RUNBOOK-6
    def test_an_application_only_in_git(self):
        self.add()
        del self.applications[-1]["file"]["spec"]["syncPolicy"]["automated"]
        self.assertEqual([], self.hold())
        held = self.application("added")["spec"]
        del self.api.objects[self.api.path(self.application("added"))]
        self.assertEqual([], self.follow("create", "compare"), self.said)
        self.assertEqual(held, self.application("added")["spec"])
        self.push_engine_files()
        self.argo.health = {"added": "Degraded"}
        self.assertEqual([], self.follow("activate", "read"), self.said)
        self.assertEqual("present", self.do("read").name)

        self.applications[-1]["file"]["operation"] = {}
        with self.assertRaises(Failure) as caught:
            self.book("create")
        self.assertEqual("runbook.unsupported", caught.exception.code)
        self.assertIn("`added`. Its engine file in Git has the field `operation`", caught.exception.message)

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_other_values_give_the_same_blocks(self):
        operations = "create", "compare", "activate", "read"
        one = self.book(*operations).blocks
        for repository in self.repositories:
            repository.update(url="https://other.example.net/%s.git" % repository["name"], branch="release")
        for application in self.applications[:2]:
            application["path"] = "another/folder"
            for found in application["objects"]:
                found["metadata"]["uid"] = "another"
        self.commits = dict.fromkeys(self.commits, "1" * 40)
        with mock.patch.object(test_engine, "SPACE", "argo-cd"):
            self.assertEqual(one, self.book(*operations).blocks)

    @unittest.skipUnless(shutil.which("shellcheck"), "shellcheck is not here")
    def test_shell(self):
        book = self.book("create", "compare", "activate", "read")
        texts = {title: run for title, run, *_ in book.blocks}
        texts["argocd.sh"] = book.blocks[0][2]["argocd.sh"]
        for name in "argocd.sh", "argocd.jq":
            self.assertLess(max(map(len, book.blocks[0][2][name].splitlines())), 110, name)
        for title, run in texts.items():
            with self.subTest(title):
                text = "#!/bin/bash\n# shellcheck disable=SC1091,SC2016,SC2034,SC2043,SC2066,SC2153,SC2154\n{\n%s\n}\n" % run
                self.assertEqual("", subprocess.run(["shellcheck", "-"], input=text, capture_output=True, text=True).stdout)
                self.assertLess(max(map(len, run.splitlines())), 110)


class Refused(Follow):
    def stops(self, operation, title, *words):
        """One page stops at this block, says these words, and nothing on the cluster changed since."""
        before = self.state()
        failed = self.follow(operation)
        self.assertEqual(title, failed[0][0] if failed else None, self.said)
        for text in words:
            self.assertIn(text, failed[0][1])
        self.assertEqual((before, []), (self.state(), self.argo.syncs))

    # Proves: ENGINE-64, ARGOCD-24, RUNBOOK-40
    def test_rights(self):
        for rights, words in (
                (lambda one: one["resource"] != "*", "lacks rights that a repository needs: * * in every namespace\n"),
                (lambda one: (one["verb"], one["resource"]) != ("patch", "configmaps"), "needs: patch configmaps in demo\n")):
            self.api.rights = rights
            self.assertIn(words, self.follow("create", only=RIGHTS)[0][1])
        self.api.rights = lambda one: True
        self.api.broken = [("/apis/authorization.k8s.io/v1/subjectaccessreviews", None)]
        self.assertEqual(1, len(self.follow("create", only=RIGHTS)))
        self.repositories[1]["access"]["kinds"][0]["kind"] = "Unknown"
        self.assertIn("does not know the kind Unknown of example.com", self.follow("create", only=RIGHTS)[0][1])
        del self.api.objects["/apis/apps/v1/namespaces/%s/statefulsets/c" % SPACE]
        self.assertIn("not one controller", self.follow("create", only=RIGHTS)[0][1])

    # Proves: RUNBOOK-43, ARGOCD-7, SAFETY-2
    def test_objects_of_others(self):
        others = [applications.root("west", self.repositories[2], SPACE),
                  dict(applications.engine_file(self.applications[1], self.repositories[1], SPACE)),
                  applications.limits(self.repositories[0], SPACE)]
        self.assertEqual([], self.hold())
        for one, operation, title, name in zip(others, ("activate", "create", "create"), (ACTIVATE, HOLD, LIMITS),
                                               ("root", "shop-web", "AppProject content-base")):
            path = self.api.path(one)
            mine = self.api.objects.pop(path, None)
            one["spec"].get("syncPolicy", {}).pop("automated", None)
            self.api.put(one)
            before = copy.deepcopy(self.api.objects[path])
            self.assertEqual(1, len(self.follow(operation, only=title)))
            self.assertIn("belongs to somebody else: " + name, self.said)
            self.assertEqual((before["spec"], []), (self.api.objects[path]["spec"], self.argo.syncs))
            del self.api.objects[path]
            if mine:
                self.api.objects[path] = mine

    # Proves: SAFETY-2, ENGINE-71
    def test_a_root_of_others(self):
        """Its applications have our names. So nothing is held, compared or called good."""
        self.hand_over()
        root = self.application("root")
        root["metadata"]["labels"] = {OWNER: "0123456789abcdefg-x"}
        for operation, title in ("create", HOLD), ("compare", COMPARE), ("activate", ACTIVATE), ("read", CHECK):
            before = self.state()
            self.assertIn("This Application belongs to somebody else: root, storage-operator, shop-web, team\n", self.follow(operation, only=title)[0][1])
            self.assertEqual(before, self.state())

    # Proves: ENGINE-67, ENGINE-68, ARGOCD-28, HANDOVER-7
    def test_each_difference(self):
        bare, labelled = self.content["shop-web"]
        self.api.change(bare, ("spec", "size"), 7)
        del self.api.objects[self.api.path(labelled)]
        self.api.put(labelled)  # without the mark of this context
        del self.one("ConfigMap", "settings", "v1", "storage")["data"]["level"]
        self.push("base", {"storage/clusters/west/operator": self.content["storage-operator"][1:] + [thing(
            "Namespace", "new", version="v1", namespace=None)]})
        self.push("apps", {"team": [thing("Widget", "team", {"size": 5}), thing("Secret", "x", version="v1"),
                                    thing("Widget", "bare", {"size": 1}, namespace="elsewhere")]})
        self.api.put(thing("Widget", "team", {"size": 5}, labels={"owner": "others"}))
        self.api.put(thing("Widget", "old", annotations={TRACKING: "team:example.com/Widget:demo/old"}))
        self.do("create")
        self.stops("compare", COMPARE, "shop-web: Widget demo/bare: Argo CD would change it.",
                   "shop-web: Widget demo/labelled: somebody replaced it.",
                   "storage-operator: ConfigMap storage/settings: Argo CD would change it.",
                   "storage-operator: Namespace new: nobody applied it.", "storage-operator: Namespace storage: Git does not have it.",
                   "team: Widget demo/team: it is there already and belongs to somebody else.",
                   "team: Widget demo/old: Argo CD would delete it.", "team: Secret demo/x: it is outside of the limits.",
                   "team: Widget elsewhere/bare: it is outside of the limits.")
        self.assertNotIn("disks.example.com", self.said)
        self.push_engine_files()
        self.stops("activate", ACTIVATE, "Argo CD must not take over yet.")

    # Proves: ENGINE-67
    def test_the_binding_names_an_object(self):
        crd = thing(CRD, "moons.example.com", {"group": "example.com"}, version=CRDS, namespace=None)
        moon = thing("Moon", "first", version="moons.example.com/v1")  # The cluster does not know this kind yet.
        self.push("base", {"added": [crd]})
        self.applications.append({"name": "added", "repository": "base", "path": "added", "selfHeal": True, "prune": False})
        self.api.put(crd)
        self.assertEqual(1, len(self.hold()))
        self.application("added")["status"]["resources"].append(self.argo.entry(moon))
        self.argo.stopped = True
        self.stops("compare", COMPARE, "added: %s moons.example.com: it is there already and belongs to somebody else." % CRD)
        self.assertNotIn("Moon", self.said)
        # An Argo CD made it. Only when ours would not change it, it does not matter which one.
        self.api.objects[self.api.path(crd)]["metadata"]["managedFields"] = [{"manager": MANAGER, "operation": "Apply"}]
        entry = next(one for one in self.application("added")["status"]["resources"] if one["kind"] == CRD)
        self.assertEqual([], self.follow("compare"), self.said)
        entry["status"] = "OutOfSync"
        self.stops("compare", COMPARE, "added: %s moons.example.com: it is there already and belongs to somebody else." % CRD)
        self.applications[-1]["existing"] = [{"apiVersion": CRDS, "kind": CRD, "name": "moons.example.com"}]
        self.assertEqual([], self.follow("compare"), self.said)

    # Proves: ENGINE-66, ENGINE-70, ARGOCD-30, RUNBOOK-40
    def test_what_goes_wrong_at_the_end(self):
        self.stops("compare", COMPARE, "storage-operator: it does not exist")
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.api.broken = [("/api/v1/namespaces/storage/configmaps/settings", (500, {}, b"{}"))]
        self.stops("activate", ACTIVATE)
        sync = self.api.serverside

        def replacing(wanted, manager, dry=False):
            if wanted["metadata"]["name"] == "labelled" and not dry:
                self.api.objects.pop(self.api.path(wanted), None)
            return sync(wanted, manager, dry)

        self.argo.failing = {"team": 2}
        with mock.patch.object(self.api, "serverside", replacing):
            said = self.follow("activate")[0][1]
        self.assertIn("not yet: team: its last sync is Running: one or more objects failed to apply, retrying", said)
        self.assertIn("STOP. shop-web: Widget demo/labelled: Argo CD replaced it", said)


class Questions(Follow):
    """What the pages ask about the Applications, when one field of one of them is not as in a good hand-over."""

    def ask(self, question, changes, objects=(), before=()):
        """The answer after these changes. Each has the name of an Application, a path and a value."""
        found = {name: copy.deepcopy(self.application(name)) for name in ("root", "shop-web", "storage-operator", "added")
                 if self.application(name)}
        for name, where, value in changes:
            *path, last = where.split("/")
            place = found[name]
            for step in path:
                place = place.setdefault(step, {})
            place[last] = value
        wanted = [{"name": "root", "branch": "main"},
                  {"name": "shop-web", "branch": "main", "commit": self.commits["apps"], "only_git": False},
                  {"name": "storage-operator", "branch": "main", "commit": self.commits["base"], "only_git": False,
                   "objects": listed(self.content["storage-operator"])}]
        if "added" in found:
            wanted.append({"name": "added", "branch": "main", "commit": self.commits["base"], "only_git": True})
        given = [text for name, value in (("wanted", wanted), ("objects", objects), ("before", before))
                 for text in ("--argjson", name, json.dumps(value))]
        with tempfile.TemporaryDirectory() as folder:
            pathlib.Path(folder, "argocd.jq").write_text(byhand.QUESTIONS)
            done = subprocess.run(["jq", "-L", folder, "-r", *given, "include \"argocd\"; ($wanted | given) as $wanted | " + question], input=json.dumps(
                {"items": list(found.values())}), capture_output=True, text=True)
        self.assertEqual("", done.stderr)
        return done.stdout

    def table(self, question, rows):
        self.assertEqual("", self.ask(question, []))
        for name, where, value, words in rows:
            with self.subTest(name + ": " + where, value=value):
                self.assertEqual(words and "%s: %s\n" % (name, words), self.ask(question, [(name, where, value)]))

    # Proves: ENGINE-66, ENGINE-78, ARGOCD-30
    def test_ready(self):
        self.add()
        self.hand_over()
        source, error = self.application("shop-web")["spec"]["source"], [{"type": "SyncError", "message": "x"}]
        unreadable = [{"type": "ComparisonError", "message": "x"}]
        marks = self.application("shop-web")["metadata"]["annotations"]
        form = "the root has not given it its final form"
        self.table("not_ready($wanted)", [
            ("root", "status/conditions", error, "SyncError: x"),
            ("root", "status/sync/status", "OutOfSync", "its sync is OutOfSync"),
            ("root", "status/health/status", "Degraded", "its health is Degraded"),
            ("shop-web", "metadata/annotations", dict(marks, **{REFRESH: "hard"}), "Argo CD looks at it"),
            ("shop-web", "metadata/annotations", {}, form),
            ("shop-web", "spec/source", dict(source, targetRevision=self.commits["apps"]), form),
            ("shop-web", "spec/ignoreDifferences", [applications.MARKS], form),
            ("shop-web", "spec/syncPolicy", {}, form),
            ("shop-web", "spec/syncPolicy", {"automated": {"enabled": False}}, form),
            ("shop-web", "status/sync/comparedTo/source", dict(source, targetRevision="x"), "Argo CD has not compared this form"),
            ("shop-web", "status/conditions", error, "SyncError: x"),
            ("shop-web", "status/operationState", {"phase": "Failed", "message": "x"}, "its last sync is Failed: x"),
            ("shop-web", "status/health/status", "Progressing", "its health is Progressing"),
            ("added", "spec/syncPolicy", {}, ""),
            ("added", "status/conditions", error, ""),
            ("added", "status/health/status", "Degraded", ""),
            ("added", "status/conditions", unreadable, "ComparisonError: x"),
            ("added", "metadata/annotations", {}, form)])

    # Proves: ENGINE-65, ENGINE-71, ARGOCD-27
    def test_compared(self):
        self.add()
        self.assertEqual([], self.hold())
        self.api.put(applications.root("west", self.repositories[2], SPACE))
        one = self.application("shop-web")
        looks = dict(one["metadata"].get("annotations") or {}, **{REFRESH: "hard"})
        open_ = "Argo CD has not compared it at this commit"
        self.table("not_compared($wanted)", [
            ("shop-web", "metadata/annotations", looks, "Argo CD looks at it"),
            ("shop-web", "status/conditions", [{"type": "ComparisonError", "message": "x"}], "ComparisonError: x"),
            ("shop-web", "status/sync/revision", "1" * 40, open_),
            ("shop-web", "status/sync/status", "Unknown", open_),
            ("shop-web", "status/sync/status", "OutOfSync", ""),
            ("shop-web", "status/sync/comparedTo/source", dict(one["spec"]["source"], path="x"), open_)])
        # Argo CD keeps it. So its status does not matter any more.
        self.assertEqual("", self.ask("not_compared($wanted)", [
            ("shop-web", "metadata/annotations", {TRACKING: "root:argoproj.io/Application:%s/shop-web" % SPACE}),
            ("shop-web", "status", {})]))


    # Proves: ENGINE-70, ARGOCD-30
    def test_taken_over(self):
        def ask(objects, before):
            return self.ask("not_taken($wanted; $objects; $before)", [], objects, before).splitlines()

        def live():
            return copy.deepcopy([self.api.objects[self.api.path(one)] for one in self.content["storage-operator"]])
        names = ["storage-operator: %s: " % name for name in ("Namespace storage", CRD + " disks.example.com", "ConfigMap storage/settings")]
        self.assertEqual([], self.hold())
        before = live()
        self.assertEqual([name + "Argo CD has not taken it over" for name in names], ask(before, before))
        self.push_engine_files()
        self.do("activate")
        self.assertEqual([], ask(live(), before))
        for number, name in enumerate(names):
            now = live()
            now[number]["metadata"]["uid"] = "another"
            self.assertEqual([name + "Argo CD replaced it"], ask(now, before))
            self.assertEqual([name + "it is gone"], ask(now[:number] + now[number + 1:], before))
        for writer in {"manager": "somebody", "operation": "Apply"}, {"manager": MANAGER, "operation": "Update"}:
            now = live()
            now[1]["metadata"]["managedFields"] = [writer]
            self.assertEqual([names[1] + "Argo CD has not taken it over"], ask(now, before))


class Interrupted(Follow):
    # Proves: RUNBOOK-14, RUNBOOK-40
    def test_an_answer_that_is_lost(self):
        """The cluster does the change, but the block hears an error. It repeats an apply itself. After any other error it ends,
        and the person pastes it again."""
        answer, apply, look = self.api._answer, "application/apply-patch+yaml", "application/merge-patch+json"

        def losing(name, kind):
            def lost(method, where, query, body, content):
                found = answer(method, where, query, body, content)
                if method == "PATCH" and where.endswith("/" + name) and content == kind:
                    self.api._answer = answer
                    return 500, {}, b"{}"
                return found
            return lost

        for operation, steps in {"create": ((LIMITS, "content-base", apply), (HOLD, "team", look)),
                                 "activate": ((ACTIVATE, "root", look),)}.items():
            for title, name, kind in steps:
                self.api._answer = losing(name, kind)
                failed = self.follow(operation, only=title, times=2)
                self.assertEqual([title] * (kind == look), [one[0] for one in failed], self.said)
                self.assertEqual(answer, self.api._answer)
            if operation == "create":
                self.assertEqual([], self.follow("compare"), self.said)
                self.assertEqual([], self.argo.syncs)
                self.push_engine_files()
        self.assertEqual("present", self.do("read").name)


if __name__ == "__main__":
    unittest.main()
