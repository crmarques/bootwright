"""The hand-over of one cluster, with the real client and a fake of the cluster and of Argo CD."""

import copy
import io
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from fake_argocd import API, MANAGER, REFRESH, SPACE, TRACKING, FakeCluster, Repository  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import kube, run  # noqa: E402
from bootwright.call import Failure, NoAnswer, Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from GitOpsEngine import main  # noqa: E402
from lib import applications  # noqa: E402

CLIENT = shutil.which("oc") or shutil.which("kubectl")
UNIT = "GitOpsEngine/argocd on KubernetesCluster/west"
CRD, CRDS = "CustomResourceDefinition", "apiextensions.k8s.io/v1"
OWNER = kube.OWNER
FILES = {}
README = "clusters/west/README.md"

EXAMPLE = """\
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: ingress-operator
  namespace: gitops

  labels:
    velero.io/exclude-from-backup: "true"

  annotations:
    argocd.argoproj.io/compare-options: ServerSideDiff=true

spec:
  project: content-base

  source:
    repoURL: https://git.example.test/platform/base.git
    path: ingress/clusters/west/operator
    targetRevision: main

  destination:
    server: https://kubernetes.default.svc

  syncPolicy:
    automated:
      selfHeal: true
      prune: false

    syncOptions:
      - ServerSideApply=true
      - FailOnSharedResource=true

    retry:
      limit: -1
      refresh: true

      backoff:
        duration: 30s
        factor: 2
        maxDuration: 10m
"""


def setUpModule():
    if not CLIENT:
        raise unittest.SkipTest("neither oc nor kubectl is installed")
    folder = tempfile.TemporaryDirectory()
    unittest.addModuleCleanup(folder.cleanup)
    FILES.update(folder=folder.name, pair=certificate(folder.name))


def thing(kind, name, spec=None, version="example.com/v1", namespace="demo", **metadata):
    one = {"apiVersion": version, "kind": kind, "metadata": dict(metadata, name=name)}
    if namespace:
        one["metadata"]["namespace"] = namespace
    return dict(one, **({"data": spec} if kind == "ConfigMap" else {"spec": spec or {}}))


class Case(unittest.TestCase):
    """What the core does, in small: add-ons first, then the operations in their order."""

    CLUSTER, GROUP = "west", None  # the inputs `cluster` and `group`

    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.addCleanup(setattr, sys, "stderr", sys.stderr)
        sys.stderr = self.log = io.StringIO()
        for target, name, value in ((kube, "pause", lambda _: None), (kube, "EVERY", 0.02), (main, "EVERY", 0.02),
                                    (main, "LOOK_AGAIN", 0), (main, "PATIENCE", 0.3), (main, "RESERVE", 0)):
            patch = mock.patch.object(target, name, value)
            patch.start()
            self.addCleanup(patch.stop)
        environment = mock.patch.dict(os.environ, HOME=home.name)
        environment.start()
        self.addCleanup(environment.stop)

        self.api = FakeCluster(FILES["folder"], *FILES["pair"])
        self.addCleanup(self.api.server.stop)
        self.argo = self.api.argo
        self.client = mock.patch.object(run, "command", self.api.client)
        self.client.start()
        self.addCleanup(self.client.stop)
        self.api.put({"apiVersion": "apps/v1", "kind": "StatefulSet", "spec": {"selector": {"matchLabels": {"app": "c"}},
                                                                               "template": {"spec": {"serviceAccountName": "argo"}}},
                      "metadata": {"name": "c", "namespace": SPACE, "labels": {"app.kubernetes.io/component": "application-controller"}}})

        self.content = {
            "storage-operator": [thing("Namespace", "storage", version="v1", namespace=None),
                                 thing(CRD, "disks.example.com", {"group": "example.com"}, version=CRDS, namespace=None),
                                 thing("ConfigMap", "settings", {"level": "info"}, version="v1", namespace="storage",
                                       annotations={"example.com/note": "x"})],
            "shop-web": [thing("Widget", "bare", {"size": 1}), thing("Widget", "labelled", {"size": 2}, labels={"app": "shop"})],
        }
        self.repositories = [
            self.repository("base", access={"admin": True}),
            self.repository("apps", access={"namespaces": ["demo"], "kinds": [{"group": "example.com", "kind": "Widget"},
                                                                             {"group": "core", "kind": "ConfigMap"}]}),
            self.repository("engines", engine=True)]
        self.applications = [
            {"name": "storage-operator", "repository": "base", "path": "storage/clusters/west/operator", "selfHeal": True, "prune": False},
            {"name": "shop-web", "repository": "apps", "path": "shop/clusters/west/web", "namespace": "demo", "selfHeal": True, "prune": True},
            {"name": "team", "repository": "apps", "path": "team", "namespace": "demo", "selfHeal": True, "prune": False}]
        self.commits = {}
        self.push("base", {"storage/clusters/west/operator": self.content["storage-operator"]})
        self.push("apps", {"shop/clusters/west/web": self.content["shop-web"], "team": [thing("Widget", "team", {"size": 5})]})
        self.push("engines", {"clusters/west": []})
        for one in self.applications[:2]:
            unit = "AddonBinding/%s on KubernetesCluster/west" % one["name"]
            applied = kube.Cluster(self.call("create", unit), self.api.kubeconfig).apply(self.content[one["name"]], field_manager=MANAGER)
            one["objects"] = [dict(wanted, metadata=dict(wanted["metadata"], uid=found["metadata"]["uid"]))
                              for wanted in self.content[one["name"]] for found in applied
                              if (found["kind"], found["metadata"]["name"]) == (wanted["kind"], wanted["metadata"]["name"])]

    def repository(self, name, engine=False, **more):
        url = "https://git.example.test/platform/%s.git" % name
        self.argo.repositories[url] = Repository("fixture-token-" + name)
        path = pathlib.Path(FILES["folder"], "password-" + name)
        path.write_text("fixture-token-" + name)
        return dict(more, name=name, url=url, branch="main", engine=engine, login={"username": "git", "password": str(path)})

    def push(self, name, folders):
        self.commits[name] = self.argo.repositories["https://git.example.test/platform/%s.git" % name].push(folders)

    def call(self, operation, unit=UNIT, limit=300):
        inputs = {"cluster": {"name": self.CLUSTER, "kubeconfig": self.api.kubeconfig}, "namespace": SPACE,
                  "applications": copy.deepcopy(self.applications), "repositories": self.repositories, "commits": dict(self.commits),
                  **({"group": self.GROUP} if self.GROUP else {})}
        if operation in ("read", "remove"):
            del inputs["repositories"], inputs["commits"]
        if operation == "render":
            # Pure: there is no login yet, and nothing was pushed.
            del inputs["cluster"]["kubeconfig"], inputs["commits"]
            inputs["repositories"] = [{name: value for name, value in one.items() if name != "login"} for one in self.repositories]
        return FakeCall(operation, unit, tools={"oc": CLIENT}, inputs=inputs, limit=limit)

    def do(self, operation, **more):
        self.last = self.call(operation, **more)
        return getattr(main, operation)(self.last)

    def refused(self, code, operation, **more):
        with self.assertRaises(Failure) as caught:
            self.do(operation, **more)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        return caught.exception

    def one(self, kind, name, version=API, namespace=SPACE):
        found = {"apiVersion": version, "kind": kind, "metadata": {"name": name, "namespace": namespace}}
        return self.api.objects.get(self.api.path(found))

    def application(self, name):
        return self.one("Application", name)

    def file(self, one):
        """The engine file of an application, as the branch has it in the end."""
        return one.get("file") or applications.engine_file(one, next(r for r in self.repositories if r["name"] == one["repository"]), SPACE,
                                                           applications.placed({"group": self.GROUP or {}}))

    def push_engine_files(self):
        folders = {"clusters/west": []}
        for one in self.applications:
            folders.setdefault("clusters/" + one.get("group", "west"), []).append(self.file(one))
        self.push("engines", folders)

    def only_git(self, one):
        """The same application, when nothing but its engine file is known (ENGINE-78)."""
        return {"name": one["name"], "file": self.file(one)}

    def add(self):
        """Somebody adds an application through Git."""
        self.push("base", {"added": [thing("Namespace", "added", version="v1", namespace=None)]})
        self.applications.append(self.only_git(
            {"name": "added", "repository": "base", "path": "added", "selfHeal": False, "prune": True}))

    def hold(self):
        self.do("create")
        return self.do("compare")["differences"]

    def hand_over(self):
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.do("activate")

    def platform(self):
        """Everything that is not of Argo CD, without what no apply changes."""
        return {path: (one["metadata"]["resourceVersion"], one["metadata"].get("labels")) for path, one in self.api.objects.items()
                if "/namespaces/%s/" % SPACE not in path}


class Empty(Case):
    # Proves: ARGOCD-11, ARGOCD-30
    def test_a_cluster_without_content_of_its_own(self):
        """Git has no empty folders. For Argo CD, a folder that is not there is an error that never ends."""
        for path in [path for path in self.api.objects if "/namespaces/%s/" % SPACE not in path]:
            del self.api.objects[path]
        self.applications = []
        files = self.do("render")["files"]
        self.argo.repositories[self.repositories[2]["url"]] = Repository("fixture-token-engines")  # without the folder of setUp
        self.push("engines", {name.rpartition("/")[0]: [] for name in files})
        self.assertEqual([], self.hold())
        self.do("activate")
        found = self.do("read")
        self.assertEqual("present", found.name, found.reason)
        self.assertIn("`west`", files[README])


class Pure(Case):
    # Proves: ARGOCD-8, ARGOCD-22, ENGINE-73, ENGINE-74
    def test_engine_file(self):
        self.applications = [{"name": "ingress-operator", "repository": "base", "path": "ingress/clusters/west/operator",
                              "selfHeal": True, "prune": False}]
        files = self.do("render")["files"]
        self.assertEqual(({"clusters/west/ingress-operator.yaml", README}, EXAMPLE), (set(files), files["clusters/west/ingress-operator.yaml"]))
        self.applications = [dict(self.applications[0], repository="apps", selfHeal=False, namespace="demo")]
        text = self.do("render")["files"]["clusters/west/ingress-operator.yaml"]
        self.assertIn("    server: https://kubernetes.default.svc\n    namespace: demo\n", text)
        self.assertIn("      selfHeal: false\n", text)
        self.assertNotIn("finalizer", text)

    # Proves: ARGOCD-8
    def test_yaml_keeps_its_types(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("no YAML parser is installed")
        for branch in ("main", "1.0", "on", "release/4.20", "a: b", "null", "0x10", "12e3", "-", "a#b", "ü"):
            self.repositories[0]["branch"] = branch
            wanted = applications.engine_file(self.applications[0], self.repositories[0], SPACE)
            self.assertEqual(wanted, yaml.safe_load(applications.text(wanted)))

    # Proves: ARGOCD-21, ENGINE-46
    def test_validate(self):
        call = self.call("validate")
        kinds = [{"group": "core", "kind": "ConfigMap"}, {"group": "argoproj.io", "kind": "Application"}]
        call.objects = {"GitRepository/apps": {"spec": {"access": {"namespaces": ["demo"], "kinds": kinds}}},
                        "GitRepository/base": {"spec": {"access": {"admin": True}}}, "GitRepository/engines": {"spec": {}},
                        "AddonBinding/root": {"metadata": {"name": "root"}, "spec": {"addon": "own", "gitOps": {"repositoryRef": "apps", "path": "root"}}}}
        main.validate(call)
        self.assertEqual([("AddonBinding/root", "metadata.name", "argocd.invalid"),
                          ("GitRepository/apps", "spec.access.kinds[1].group", "argocd.invalid")],
                         [(found["object"], found["path"], found["code"]) for found in call.findings])
        # `<add-on>-<step>` is never `root`. But it can be the name of the root of a group on one of its members.
        call = self.call("validate")
        call.objects = {"AddonBinding/" + name: {"metadata": {"name": name}, "spec": dict({"addon": addon}, **more)} for name, addon, more in (
            ("root", "tools", {"gitOps": {"repositoryRef": "apps"}}), ("one", "root", {}), ("two", "roots", {"gitOps": {"repositoryRef": "apps"}}),
            ("three", "root", {"gitOps": {"repositoryRef": "apps"}}), ("root-pair-east", "own", {"gitOps": {"repositoryRef": "apps", "path": "x"}}))}
        main.validate(call)
        self.assertEqual([], call.findings)
        call.objects["ClusterGroup/pair"] = {"metadata": {"name": "pair"}, "spec": {"clusterRefs": ["west", "east"], "primaryRef": "west"}}
        main.validate(call)
        self.assertEqual([("AddonBinding/root-pair-east", "metadata.name"), ("AddonBinding/three", "metadata.name")],
                         sorted({(found["object"], found["path"]) for found in call.findings}))
        self.assertIn("`root-pair-east`", call.findings[0]["message"])
        self.applications[2]["name"] = "root"
        self.refused("argocd.invalid", "render")

    # Proves: ARGOCD-25
    def test_an_empty_map_does_not_count(self):
        if not shutil.which("jq"):
            self.skipTest("jq is not installed")
        text = json.dumps({"metadata": {"labels": {}, "name": "a"}, "spec": {"labels": {}}})
        for expression in applications.MARKS["jqPathExpressions"]:
            text = subprocess.run(["jq", "-c", "del(%s)" % expression], input=text, check=True, capture_output=True, text=True).stdout
        self.assertEqual({"metadata": {"name": "a"}, "spec": {"labels": {}}}, json.loads(text))


class Create(Case):
    # Proves: ENGINE-24, ENGINE-63, ENGINE-65, ENGINE-66, ARGOCD-7, ARGOCD-10, ARGOCD-11, ARGOCD-12, ARGOCD-23, ARGOCD-25, HANDOVER-7
    def test_held_applications_change_nothing(self):
        before = self.platform()
        self.assertEqual([], self.hold())
        self.assertEqual((before, []), (self.platform(), self.argo.syncs))
        for name in ("storage-operator", "shop-web", "team"):
            one = self.application(name)
            self.assertNotIn("automated", one["spec"]["syncPolicy"])
            self.assertNotIn("operation", one)
            self.assertIn(one["spec"]["source"]["targetRevision"], self.commits.values())
            self.assertEqual(self.last_owner(), one["metadata"]["labels"][OWNER])
        everything = [{"group": "*", "kind": "*"}]
        server = "https://kubernetes.default.svc"
        self.assertEqual({
            "sourceRepos": ["https://git.example.test/platform/base.git"], "destinations": [{"server": server, "namespace": "*"}],
            "clusterResourceWhitelist": everything, "namespaceResourceWhitelist": everything}, self.one("AppProject", "content-base")["spec"])
        self.assertEqual({
            "sourceRepos": ["https://git.example.test/platform/apps.git"], "destinations": [{"server": server, "namespace": "demo"}],
            "clusterResourceWhitelist": [], "namespaceResourceWhitelist": [{"group": "example.com", "kind": "Widget"},
                                                                          {"group": "", "kind": "ConfigMap"}]},
            self.one("AppProject", "content-apps")["spec"])
        self.assertEqual({
            "sourceRepos": ["https://git.example.test/platform/engines.git"], "destinations": [{"server": server, "namespace": SPACE}],
            "clusterResourceWhitelist": [], "namespaceResourceWhitelist": [{"group": "argoproj.io", "kind": "Application"}]},
            self.one("AppProject", "root")["spec"])
        self.assertEqual({"type", "url", "username", "password"}, set(self.one("Secret", "repository-base", "v1")["data"]))
        # A root that is here already, from a backup or a hub, can read nothing before the comparison is over.
        self.assertIsNone(self.one("Secret", "repository-engines", "v1"))
        self.assertNotIn("content-engines", str(sorted(self.api.objects)))
        self.assertIsNone(self.application("root"))
        for name in ("base", "apps", "engines"):
            self.assertNotIn("fixture-token-" + name, self.log.getvalue() + str(self.last.steps))
        self.assertEqual("partial", self.do("read").name)

    def last_owner(self):
        return kube.owner(self.last.mark)

    # Proves: ENGINE-65, ARGOCD-27
    def test_argo_cannot_read_a_repository(self):
        self.argo.repositories["https://git.example.test/platform/apps.git"].password = "another"
        failure = self.refused("engine.cannot-read", "create")
        self.assertIn("authentication required", failure.message)
        self.assertEqual([], self.argo.syncs)
        # The login works again: the next try needs no other help.
        self.argo.repositories["https://git.example.test/platform/apps.git"].password = "fixture-token-apps"
        self.assertEqual([], self.hold())

    # Proves: ENGINE-65
    def test_an_old_status_proves_nothing(self):
        self.do("create")
        self.argo.stopped = True
        self.refused("engine.cannot-read", "create", limit=1)

    # Proves: ARGOCD-36
    def test_argo_does_not_run(self):
        self.argo.stopped = True

        def says(wanted, operation="create", **status):
            pod = thing("Pod", "c-0", version="v1", namespace=SPACE, labels={"app": "c"})
            self.api.put(dict(pod, status=status))
            code = {"create": "engine.cannot-read", "activate": "handover.not-ready"}[operation]
            self.assertIn(wanted, self.refused(code, operation, limit=0.2).message + "|")

        waiting = {"type": "Ready", "status": "False", "message": "containers with unready status: [c]"}
        state = lambda **one: {"name": "c", "ready": False, "state": one}
        self.assertIn("; `c` has no pod", self.refused("engine.cannot-read", "create", limit=0.2).message)
        says("; `c-0` is not ready: 0/1 nodes are available: 1 Insufficient memory.", phase="Pending", conditions=[
            {"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "0/1 nodes are available: 1 Insufficient memory."}])
        says("; `c-0` is not ready: ImagePullBackOff: Back-off", phase="Pending", conditions=[waiting],
             initContainerStatuses=[state(waiting={"reason": "ImagePullBackOff", "message": "Back-off"})],
             containerStatuses=[state(waiting={"reason": "PodInitializing"})])
        says("; `c-0` is not ready: OOMKilled|", phase="Running", conditions=[waiting],
             initContainerStatuses=[state(terminated={"reason": "Completed", "exitCode": 0})],
             containerStatuses=[state(terminated={"reason": "OOMKilled", "exitCode": 137})])
        says("; `c-0` is not ready: containers with unready status: [c]", phase="Running", conditions=[waiting],
             containerStatuses=[state(running={})])
        says("; `c` has no pod", phase="Failed", reason="Evicted")
        second = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "c-1", "namespace": SPACE, "labels": {"app": "c"}},
                  "status": {"phase": "Running", "conditions": [{"type": "Ready", "status": "True"}]}}
        self.api.put(second)
        said = self.refused("engine.cannot-read", "create", limit=0.2).message
        self.assertNotIn("c-1", said)  # this one works
        del self.api.objects[self.api.path(second)]

        self.argo.stopped = False
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.argo.stopped = True
        says("; `c-0` is not ready: Pending", "activate", phase="Pending")
        controller = self.one("StatefulSet", "c", "apps/v1")
        controller["status"] = {"readyReplicas": 1}
        says("not ready: root, storage-operator, shop-web, team|", "activate", phase="Pending")
        del controller["status"]
        # When it cannot be read, the wait goes on without the reason.
        real = kube.Cluster.list
        for error in (kube.Refused("no", "Forbidden", ""), NoAnswer("no login"), Failure("calls.time-limit", "the client was silent")):
            def no_pods(cluster, version, kind, *more, error=error, **words):
                if kind == "Pod":
                    raise error
                return real(cluster, version, kind, *more, **words)
            with mock.patch.object(kube.Cluster, "list", no_pods):
                says("not ready: root, storage-operator, shop-web, team|", "activate", phase="Pending")

    # Proves: ENGINE-65, ARGOCD-27
    def test_an_error_that_goes_away(self):
        def failing(operation):
            """The next seven looks of Argo CD fail. In `compare` and `activate`, nobody asked for them."""
            look, count = self.argo.render, []

            def render(spec, known):
                count.append(1)
                if len(count) < 8:
                    raise ValueError("x509: certificate signed by unknown authority")
                return look(spec, known)

            with mock.patch.object(self.argo, "render", render), mock.patch.object(main, "PATIENCE", 20):
                return self.do(operation)

        failing("create")
        self.assertEqual([], failing("compare")["differences"])
        self.push_engine_files()
        failing("activate")

    # Proves: ARGOCD-27
    def test_an_error_that_comes_back(self):
        """It is a new one. `b` holds the wait open meanwhile. Between two looks, 90 seconds pass, and an error may stay for 300."""
        def application(name, errors=0):
            source = {"repoURL": "https://git.example.test/apps.git", "path": name, "targetRevision": "main"}
            return {"metadata": {"name": name}, "tracked": False, "spec": {"source": source}, "status": {
                "conditions": [{"type": "ComparisonError"}] * errors,
                "sync": {"status": "Synced", "revision": "main", "comparedTo": {"source": source}}}}
        for wait in (lambda call: main._without_errors(call, None, SPACE, ["a", "b"]),
                     lambda call: main._wait_until_compared(call, None, SPACE, {name: application(name) for name in "ab"})):
            looks, clock = iter(["ab", "ab", "b", "b", "a", "a", ""]), mock.Mock(**{"monotonic.return_value": -90})

            def live(*_):
                clock.monotonic.return_value += 90
                failed = next(looks)
                return {name: application(name, name in failed) for name in "ab"}
            with mock.patch.multiple(main, time=clock, PATIENCE=300, _own_applications=live, _ask=lambda *_: True, _halted=lambda *_: ""):
                wait(FakeCall("create", UNIT))
            self.assertEqual([], list(looks))

    # Proves: ENGINE-64, ARGOCD-24
    def test_rights(self):
        self.api.rights = lambda attributes: attributes["group"] != "example.com" or attributes["verb"] != "delete"
        failure = self.refused("engine.no-rights", "create")
        self.assertIn("delete widgets.example.com in demo", failure.message)
        self.assertNotIn("configmaps", failure.message)
        self.assertEqual({"system:serviceaccount:gitops:argo"}, {review["user"] for review in self.api.reviews})
        self.assertIn({"verb": "*", "group": "*", "resource": "*"}, [review["resourceAttributes"] for review in self.api.reviews])
        self.api.rights = lambda attributes: attributes["group"] != "*"
        self.assertIn("everything on the cluster", self.refused("engine.no-rights", "create").message)
        self.api.rights = lambda attributes: True
        self.repositories[1]["access"]["kinds"].append({"group": "example.com", "kind": "Gadget"})
        self.assertIn("Gadget", self.refused("engine.no-rights", "create").message)
        self.assertEqual(["StatefulSet"], [one["kind"] for path, one in self.api.objects.items() if "/namespaces/%s/" % SPACE in path])

    # Proves: ARGOCD-7, SAFETY-1, SAFETY-2
    def test_objects_of_others(self):
        others = [("Application", "root", API), ("Application", "shop-web", API), ("AppProject", "content-base", API),
                  ("Secret", "repository-apps", "v1")]
        for kind, name, version in others:
            with self.subTest(kind + "/" + name):
                foreign = self.api.put({"apiVersion": version, "kind": kind, "spec": {"project": "default", "source": {}},
                                        "metadata": {"name": name, "namespace": SPACE, "labels": {OWNER: "another"},
                                                     "annotations": {TRACKING: "root:argoproj.io/Application:gitops/" + name}}})
                before = json.dumps(foreign, sort_keys=True)
                self.argo.stopped = True
                self.refused("safety.foreign", "create")
                if kind == "Application":
                    self.assertEqual("foreign", self.do("read").name)
                self.do("remove")
                self.assertEqual(before, json.dumps(self.one(kind, name, version), sort_keys=True))
                del self.api.objects[self.api.path(foreign)]
                self.argo.stopped = False

    # Proves: ENGINE-66, ARGOCD-22, ARGOCD-25, ARGOCD-33
    def test_a_file_from_the_branch(self):
        file = applications.engine_file(self.applications[1], self.repositories[1], SPACE)
        file["spec"]["ignoreDifferences"] = [{"group": "example.com", "kind": "Widget", "jsonPointers": ["/spec/size"]}]
        file["spec"]["syncPolicy"]["retry"]["limit"] = 3
        self.applications[1]["file"] = file
        self.argo.ignores = False
        self.do("create")
        spec = self.application("shop-web")["spec"]
        # What the file ignores would hide a difference.
        self.assertEqual((3, [applications.MARKS]), (spec["syncPolicy"]["retry"]["limit"], spec["ignoreDifferences"]))

    # Proves: ARGOCD-33, ENGINE-68, ENGINE-78
    def test_a_file_that_could_do_more(self):
        """It is never placed, not even held: an `operation` in it would start a sync at once."""
        good = applications.engine_file(self.applications[1], self.repositories[1], SPACE)
        spec, policy = good["spec"], good["spec"]["syncPolicy"]
        for change, words in (
                ({"operation": {"sync": {"syncStrategy": {"apply": {"force": True}}}}}, "has the field `operation`"),
                ({"metadata": dict(good["metadata"], finalizers=[applications.CASCADE])}, "`metadata.finalizers`"),
                ({"metadata": dict(good["metadata"], annotations=dict(good["metadata"]["annotations"], **{
                    "argocd.argoproj.io/hook": "PreSync"}))}, 'has the field `metadata.annotations["argocd.argoproj.io/hook"]`'),
                ({"metadata": dict(good["metadata"], annotations={"argocd.argoproj.io/compare-options": "IgnoreExtraneous"})}, "compare-options"),
                ({"metadata": dict(good["metadata"], name="another")}, 'has "another" as `metadata.name`, not "shop-web"'),
                ({"spec": dict(spec, sources=[spec["source"]])}, "has the field `spec.sources`"),
                ({"spec": dict(spec, project="default")}, "default"),
                ({"spec": dict(spec, source=dict(spec["source"], repoURL="https://example.com/x.git"))}, "`spec.source.repoURL`"),
                ({"spec": dict(spec, source=dict(spec["source"], targetRevision="v1"))}, 'has "v1" as `spec.source.targetRevision`, not "main"'),
                ({"spec": dict(spec, source=dict(spec["source"], kustomize={"namePrefix": "x"}))}, "`spec.source.kustomize`"),
                ({"spec": dict(spec, destination={"server": "https://api.example.com:6443", "namespace": "demo"})}, "`spec.destination.server`"),
                ({"spec": dict(spec, syncPolicy=dict(policy, syncOptions=policy["syncOptions"] + ["Replace=true"]))}, "Replace=true"),
                ({"spec": dict(spec, syncPolicy=dict(policy, automated={"enabled": False}))}, "has the field `spec.syncPolicy.automated.enabled`"),
                ({"spec": dict(spec, syncPolicy={"syncOptions": policy["syncOptions"]})}, "lacks the field `spec.syncPolicy.automated`"),
                ({"spec": {name: value for name, value in spec.items() if name != "syncPolicy"}}, "lacks the field `spec.syncPolicy`"),
                (None, "belongs to no repository")):
            file = dict(good, **change) if change else {"resources": ["shop-web.yaml"]}  # a `kustomization.yaml`
            for one in dict(self.applications[1], file=file), {"name": "shop-web", "file": file}:
                # Only the sync of an application of a run cannot be off.
                if "path" in one and not change or "path" not in one and words.endswith("automated`"):
                    continue
                with self.subTest(words, only_git="path" not in one):
                    everything = self.applications
                    self.applications = [everything[0], one]
                    found = self.hold()
                    self.applications = everything
                    self.assertEqual({"shop-web"}, {difference["application"] for difference in found})
                    self.assertTrue(all(set(difference) == {"application", "message"} for difference in found))
                    self.assertIn(words, str([difference["message"] for difference in found]))
                    self.assertIsNone(self.application("shop-web"))
        self.applications[1]["file"] = dict(good, operation={})
        self.do("create")
        self.assertIn("the engine file of `shop-web`", self.refused("handover.differs", "activate").message)
        self.assertEqual((None, []), (self.application("root"), self.argo.syncs))


class Compare(Case):
    def named(self):
        found = self.hold()
        for one in found:
            self.assertLessEqual(set(one), {"application", "object", "message", "path", "cluster", "git"})
            self.assertNotIn(None, one.values())
        return sorted((one["application"], one["object"], one.get("path"), one.get("cluster"), one.get("git")) for one in found)

    # Proves: ENGINE-67, ARGOCD-28, ARGOCD-29, HANDOVER-7
    def test_each_difference(self):
        widget = self.content["shop-web"][0]
        self.api.change(widget, ("spec", "size"), 7)
        self.api.change(widget, ("metadata", "labels", "added"), "by-hand")
        del self.one("ConfigMap", "settings", "v1", "storage")["data"]["level"]
        self.push("base", {"storage/clusters/west/operator": self.content["storage-operator"][1:] + [thing(
            "Namespace", "new", version="v1", namespace=None)]})
        found = self.named()
        self.assertEqual([("shop-web", "Widget demo/bare", "spec.size", 7, 1),
                          ("storage-operator", "ConfigMap storage/settings", "data.level", None, "info"),
                          ("storage-operator", "Namespace new", None, None, None),
                          ("storage-operator", "Namespace storage", None, None, None)], found)
        self.assertEqual([], self.argo.syncs)
        messages = {one["object"]: one["message"] for one in self.do("compare")["differences"]}
        self.assertIn("would create it", messages["Namespace new"])
        self.assertIn("does not have it", messages["Namespace storage"])
        # Also the last operation looks, whatever the core made of the answer (ENGINE-68).
        self.refused("handover.differs", "activate")
        self.assertIsNone(self.application("root"))

    # Proves: ENGINE-67, ARGOCD-29
    def test_argo_renders_in_another_way(self):
        changed = copy.deepcopy(self.content["shop-web"])
        changed[1]["spec"]["size"] = 3
        self.push("apps", {"shop/clusters/west/web": changed})
        found = self.hold()
        self.assertEqual(["Widget demo/labelled"], [one["object"] for one in found])
        self.assertIn("Argo CD of an unknown version with Kustomize of an unknown version", found[0]["message"])
        self.api.put({"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {
            "name": "server", "namespace": SPACE, "labels": {"app.kubernetes.io/component": "repo-server"}}})
        self.assertIn("Argo CD v3.1.9+fixture with Kustomize v5.7.0", self.do("compare")["differences"][0]["message"])

    # Proves: ENGINE-67
    def test_objects_that_are_gone_or_new(self):
        for one in self.content["shop-web"]:
            del self.api.objects[self.api.path(one)]
        self.api.put(self.content["shop-web"][0])
        messages = {one["object"]: one["message"] for one in self.hold()}
        self.assertIn("another UID", messages["Widget demo/bare"])
        self.assertIn("gone from the cluster", messages["Widget demo/labelled"])

    # Proves: ENGINE-67
    def test_argo_would_delete(self):
        old = self.api.put(thing("Widget", "old", annotations={TRACKING: "team:example.com/Widget:demo/old"}))
        found = self.hold()
        self.assertEqual([("team", "Widget demo/old")], [(one["application"], one["object"]) for one in found])
        self.assertIn("would delete it", found[0]["message"])
        self.assertIn(self.api.path(old), self.api.objects)

    # Proves: ENGINE-67
    def test_content_of_the_operator_with_an_object_of_others(self):
        self.api.put(thing("Widget", "team", {"size": 1}, labels={"owner": "others"}))
        found = self.hold()
        self.assertEqual([("team", "Widget demo/team")], [(one["application"], one["object"]) for one in found])
        self.assertIn("on the cluster already", found[0]["message"])
        self.push_engine_files()
        self.refused("handover.differs", "activate")
        self.assertEqual((1, []), (self.one("Widget", "team", "example.com/v1", "demo")["spec"]["size"], self.argo.syncs))
        # Neither the mark of another application nor the same content makes it ours.
        self.api.put(thing("Widget", "team", {"size": 5}, annotations={TRACKING: "others:example.com/Widget:demo/team"}))
        self.assertEqual(1, len(self.hold()))
        self.applications[2]["existing"] = [{"apiVersion": "example.com/v1", "kind": "Widget", "name": "team", "namespace": "other"}]
        self.assertEqual(1, len(self.hold()))
        self.applications[2]["existing"][0]["namespace"] = "demo"
        self.hand_over()
        self.assertEqual("present", self.do("read").name)

    # Proves: ENGINE-67
    def test_content_of_the_operator_with_a_crd(self):
        """Argo CD never marks one. So only the writer of its fields can show that an Argo CD applied it."""
        ours = thing(CRD, "moons.example.com", {"group": "example.com"}, version=CRDS, namespace=None)
        self.push("base", {"moons": [ours]})
        self.applications.append({"name": "moons", "repository": "base", "path": "moons", "selfHeal": True, "prune": False})
        self.api.put(ours)
        self.assertEqual([CRD + " moons.example.com"], [one["object"] for one in self.hold()])
        # Bootwright writes with the same name, for an add-on that keeps its content out of Git.
        self.api.serverside(dict(ours, metadata=dict(ours["metadata"], labels={OWNER: "an-add-on"})), MANAGER)
        self.assertEqual([CRD + " moons.example.com"], [one["object"] for one in self.hold()])
        self.api.serverside(ours, MANAGER)
        self.assertEqual([], self.hold())
        self.push("base", {"moons": [dict(ours, spec={"group": "example.com", "scope": "Cluster"})]})
        self.assertEqual([CRD + " moons.example.com"], [one["object"] for one in self.hold()])

    # Proves: ENGINE-67, ENGINE-23
    def test_content_of_the_operator_outside_of_its_limits(self):
        self.push("apps", {"team": [thing("Widget", "team"), thing("Widget", "far", namespace="other"),
                                    thing("Namespace", "mine", version="v1", namespace=None)]})
        self.assertEqual({"Widget other/far", "Namespace mine"}, {one["object"] for one in self.hold()})

    # Proves: ARGOCD-25, ENGINE-68
    def test_argo_counts_the_marks(self):
        """When an Argo CD counted them after all, the hand-over must stop, not go on."""
        self.argo.ignores = False
        found = self.hold()
        self.assertEqual(5, len(found))
        self.assertTrue(all("counts the marks" in one["message"] for one in found))
        self.refused("handover.differs", "activate")
        self.assertEqual([], self.argo.syncs)

    # Proves: ENGINE-67
    def test_no_comparison_is_no_empty_one(self):
        self.refused("engine.cannot-read", "compare")
        self.do("create")
        self.push("apps", {"team": []})
        self.refused("engine.cannot-read", "compare")


class Activate(Case):
    # Proves: ENGINE-70, ENGINE-75, ARGOCD-11, ARGOCD-23, ARGOCD-30, HANDOVER-8, ENGINE-71, ARGOCD-26, ARGOCD-7
    def test_the_whole_way(self):
        self.client.stop()
        self.assertEqual("absent", self.do("read").name)
        self.argo.failing = {"team": 2, "storage-operator": 1}
        uids = {path: one["metadata"]["uid"] for path, one in self.api.objects.items()}
        self.hand_over()
        found = self.do("read")
        self.assertEqual(("present", {"base": self.commits["base"], "apps": self.commits["apps"]}), (found.name, found.outputs["commits"]),
                         found.reason)
        self.client.start()
        self.assertEqual(uids, {path: self.api.objects[path]["metadata"]["uid"] for path in uids})
        for name in ("storage-operator", "shop-web", "team"):
            one = self.application(name)
            self.assertEqual(("main", None), (one["spec"]["source"]["targetRevision"], one["spec"].get("ignoreDifferences")))
            self.assertNotIn(OWNER, one["metadata"].get("labels", {}))
        bare = self.one("Widget", "bare", "example.com/v1", "demo")
        self.assertEqual((None, "shop-web:example.com/Widget:demo/bare"), (bare["metadata"].get("labels"), bare["metadata"]["annotations"][TRACKING]))
        self.assertNotIn(TRACKING, str(self.one(CRD, "disks.example.com", CRDS, None)))
        self.assertNotIn(OWNER, self.one(CRD, "disks.example.com", CRDS, None)["metadata"].get("labels") or {})
        root = self.application("root")["spec"]
        self.assertEqual(("root", "clusters/west", "main", {"selfHeal": True, "prune": False}),
                         (root["project"], root["source"]["path"], root["source"]["targetRevision"], root["syncPolicy"]["automated"]))
        # Once more: what Argo CD keeps is not written again.
        before = {name: self.application(name)["spec"] for name in ("storage-operator", "shop-web", "team")}
        self.argo.syncs.clear()
        self.assertEqual([], self.hold())
        self.do("activate")
        self.assertEqual((before, []), ({name: self.application(name)["spec"] for name in before}, self.argo.syncs))

    # Proves: ENGINE-78, ARGOCD-33, ENGINE-70
    def test_a_new_cluster_from_git_alone(self):
        """A captured state is built again: Git has every engine file, and the cluster has nothing."""
        for path in [path for path in self.api.objects if "/namespaces/%s/" % SPACE not in path]:
            del self.api.objects[path]
        self.applications = [self.only_git(one) for one in self.applications]
        self.push_engine_files()
        self.assertEqual({README}, set(self.do("render")["files"]))
        self.assertEqual([], self.hold())
        self.assertEqual(({}, []), (self.platform(), self.argo.syncs))
        self.assertEqual(sorted(["storage-operator", "shop-web", "team"]),
                         sorted(one["metadata"]["name"] for one in self.api.objects.values() if one["kind"] == "Application"))
        self.do("activate")
        found = self.do("read")
        self.assertEqual(("present", {"base": self.commits["base"], "apps": self.commits["apps"]}), (found.name, found.outputs["commits"]))
        self.assertEqual(5, self.one("Widget", "team", "example.com/v1", "demo")["spec"]["size"])
        self.do("remove")
        self.assertEqual("absent", self.do("read").name)

    # Proves: ENGINE-78, ENGINE-71, ARGOCD-30, ARGOCD-33
    def test_nobody_waits_for_an_application_of_git(self):
        """People switched its sync off, and it does not run. But one with an error proves nothing."""
        self.add()
        del self.applications[-1]["file"]["spec"]["syncPolicy"]["automated"]
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.argo.health = {"added": "Degraded"}
        for error in "ComparisonError", "InvalidSpecError":
            self.argo.broken = {"added": error}
            self.assertIn("added: %s: an example" % error, self.refused("handover.not-ready", "activate", limit=1).detail)
            self.assertIn(error, self.do("read").reason)
        self.argo.broken = {"added": "SyncError"}
        self.do("activate")
        self.assertEqual([{"message": "The Application `added` comes only from Git, so nothing waited for it. It is not in order: "
                           "SyncError: an example, sync is OutOfSync, health is Degraded."}], self.last.notes)
        self.assertIsNone(self.one("Namespace", "added", "v1", None))
        self.assertEqual("present", self.do("read").name)
        # Without a sync of its own it is kept all the same, and no later call holds it again.
        self.do("create")
        spec = self.application("added")["spec"]
        self.assertEqual(("main", False), (spec["source"]["targetRevision"], "ignoreDifferences" in spec))
        # The same with a sync that fails. While Argo CD tries again, this is no error condition.
        self.argo.failing = {"added": float("inf")}
        self.api.change(self.application("added"), ("spec", "syncPolicy", "automated"), {})
        self.do("read")
        self.assertEqual("Running", self.application("added")["status"]["operationState"]["phase"])
        self.do("activate")
        self.argo.asleep, self.applications = {"added"}, self.applications[-1:]
        self.application("added")["status"] = {}
        self.assertEqual({}, self.do("read").outputs["commits"])

    # Proves: ENGINE-78, ENGINE-67
    def test_git_added_an_application(self):
        """One application more in Git, next to those of the runs."""
        self.add()
        self.assertEqual({"storage-operator", "shop-web", "team"}, {name[14:-5] for name in self.do("render")["files"] if name != README})
        self.api.put(thing("Namespace", "added", version="v1", namespace=None))
        self.assertEqual([("added", "Namespace added")], [(one["application"], one["object"]) for one in self.hold()])
        del self.api.objects["/api/v1/namespaces/added"]
        self.hand_over()
        self.assertEqual("added:/Namespace:/added", self.one("Namespace", "added", "v1", None)["metadata"]["annotations"][TRACKING])

    # Proves: ARGOCD-11
    def test_the_root_reads_only_what_was_compared(self):
        unseen = applications.engine_file({"name": "unseen", "path": "team", "selfHeal": True, "prune": True}, self.repositories[1], SPACE)
        self.push("engines", {"clusters/west in other files": [unseen]})
        self.hand_over()
        self.assertIsNone(self.application("unseen"))

    # Proves: ARGOCD-30, HANDOVER-8
    def test_in_sync_at_once(self):
        """Argo CD starts an operation only when something differs."""
        self.push("apps", {"team": []})
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.argo.asleep = {"team"}
        failure = self.refused("handover.not-ready", "activate", limit=1)
        self.assertIn("team: Argo CD has not compared this form yet", failure.detail)
        self.argo.asleep = set()
        self.do("activate")
        self.assertNotIn("operationState", self.application("team")["status"])
        self.assertEqual("present", self.do("read").name)

    # Proves: ENGINE-67, ENGINE-77, ARGOCD-30
    def test_the_engine_again(self):
        """It was removed, and is made again. Meanwhile it made an object again, Git gained some objects and lost one."""
        self.hand_over()
        again = self.content["shop-web"][0]
        del self.api.objects[self.api.path(again)]
        self.do("read")
        self.assertNotIn(self.one("Widget", "bare", "example.com/v1", "demo")["metadata"]["uid"], str(self.applications))
        base, web = "storage/clusters/west/operator", "shop/clusters/west/web"
        crd = thing(CRD, "moons.example.com", {"group": "example.com"}, version=CRDS, namespace=None)
        gained = thing("Widget", "gained", {"size": 3})
        self.push("base", {base: self.content["storage-operator"] + [crd]})
        self.push("apps", {web: self.content["shop-web"] + [gained]})
        for name in ("storage-operator", "shop-web"):
            self.application(name)["metadata"].setdefault("annotations", {})[REFRESH] = "normal"
        self.do("read")
        self.do("remove")
        # Without the engine, nobody deletes what Git lost.
        self.push("apps", {web: [self.content["shop-web"][0], gained]})
        self.assertEqual([("shop-web", "Widget demo/labelled", "Argo CD would delete it: the repository does not have it.")],
                         [(one["application"], one["object"], one["message"]) for one in self.hold()])
        del self.api.objects[self.api.path(self.content["shop-web"][1])]
        self.argo.syncs.clear()
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.do("activate")
        self.assertEqual({"root"}, {name for name, _ in self.argo.syncs})
        self.assertEqual("present", self.do("read").name)

    # Proves: BUILD-22, ENGINE-65, ENGINE-71, ARGOCD-30
    def test_a_new_server_and_no_new_application(self):
        """The Git server was lost and built again. The engine stands, and gets only the new logins."""
        self.hand_over()
        kept = {name: copy.deepcopy(self.application(name)["spec"]) for name in ("storage-operator", "shop-web", "team")}
        everything, self.applications = self.applications, []
        for one in self.repositories:
            self.argo.repositories[one["url"]] = Repository("another-token-" + one["name"])
            pathlib.Path(one["login"]["password"]).write_text("another-token-" + one["name"])
        self.push("base", {"storage/clusters/west/operator": self.content["storage-operator"]})
        self.push("apps", {"shop/clusters/west/web": self.content["shop-web"], "team": [thing("Widget", "team", {"size": 5})]})
        self.push("engines", {"clusters/west": [self.file(one) for one in everything]})
        # The root has the old commit and the old login, so the engine is not ready before both are new.
        self.assertEqual({README}, set(self.do("render")["files"]))
        self.argo.syncs.clear()
        self.assertEqual([], self.hold())
        self.do("activate")
        self.assertEqual("present", self.do("read").name)
        self.assertEqual(self.commits["engines"], self.application("root")["status"]["sync"]["revision"])
        self.assertEqual(kept, {name: self.application(name)["spec"] for name in kept})
        for name in kept:  # with its next look, each one reads the new server
            self.application(name)["metadata"].setdefault("annotations", {})[REFRESH] = "normal"
        self.applications = everything
        found = self.do("read")
        self.assertEqual(("present", {"base": self.commits["base"], "apps": self.commits["apps"]}), (found.name, found.outputs["commits"]),
                         found.reason)

    # Proves: ARGOCD-30, ENGINE-70
    def test_the_branch_moves_meanwhile(self):
        """Another cluster gets its engine files, and somebody pushes content, before the end."""
        self.assertEqual([], self.hold())
        self.push_engine_files()
        engines, apps = self.commits["engines"], self.commits["apps"]
        self.push("engines", {"clusters/east": []})
        self.push("apps", {"other": []})
        self.commits.update(engines=engines, apps=apps)
        self.do("activate")
        self.assertNotIn(REFRESH, str(self.api.objects))

    # Proves: ENGINE-72, ENGINE-69
    def test_a_later_run(self):
        everything = self.applications
        self.applications, later = everything[:2], everything[2:]
        self.hand_over()
        self.applications = later
        self.push("apps", {"unrelated": []})
        self.do("create")
        self.assertNotIn("automated", self.application("team")["spec"]["syncPolicy"])
        self.assertIn("automated", self.application("shop-web")["spec"]["syncPolicy"])
        self.assertEqual([], self.do("compare")["differences"])
        # The folder of the cluster keeps the files of the runs before.
        earlier, self.applications = self.applications, everything
        self.push_engine_files()
        self.applications = earlier
        self.do("activate")
        self.applications = everything
        self.assertEqual("present", self.do("read").name)
        # A change in Git is no difference: Argo CD keeps this application. The end waits until it has the new commit.
        self.content["shop-web"][0]["spec"]["size"] = 9
        self.push("apps", {"shop/clusters/west/web": self.content["shop-web"]})
        self.do("create")
        self.assertEqual([], self.do("compare")["differences"])
        self.do("activate")
        self.assertEqual(self.commits["apps"], self.application("shop-web")["status"]["sync"]["revision"])
        self.assertEqual(9, self.one("Widget", "bare", "example.com/v1", "demo")["spec"]["size"])
        self.assertEqual([], self.do("compare")["differences"])

    # Proves: ENGINE-70
    def test_a_replaced_object(self):
        self.assertEqual([], self.hold())
        self.push_engine_files()
        sync = self.api.serverside

        def replacing(wanted, manager, dry=False):
            if wanted["metadata"]["name"] == "labelled" and not dry:
                self.api.objects.pop(self.api.path(wanted), None)
            return sync(wanted, manager, dry)

        with mock.patch.object(self.api, "serverside", replacing):
            failure = self.refused("engine.replaced", "activate")
        self.assertIn("Widget demo/labelled", failure.message)

    # Proves: ARGOCD-31, HANDOVER-8
    def test_the_time_ends(self):
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.argo.failing, self.argo.health = {"team": 999}, {"shop-web": "Degraded"}
        failure = self.refused("handover.not-ready", "activate", limit=1)
        self.assertIn("shop-web", failure.message)
        self.assertNotIn("storage-operator", failure.message + failure.detail)
        self.assertIn("team: sync is OutOfSync; its last sync is Running: one or more objects failed to apply", failure.detail)
        self.assertIn("shop-web: health is Degraded", failure.detail)
        self.assertIn("`team`", self.do("read").reason)
        self.argo.failing, self.argo.health = {}, {}
        self.hand_over()

    # Proves: ARGOCD-30
    def test_argo_marks_objects_in_another_way(self):
        """With labels instead of the annotation, nothing would show later which application has an object."""
        tracked = self.argo.tracked
        self.assertEqual([], self.hold())
        self.push_engine_files()
        with mock.patch.object(self.argo, "tracked", lambda name, *more: more[1] if name == "shop-web" else tracked(name, *more)):
            failure = self.refused("handover.not-ready", "activate", limit=1)
        self.assertIn("shop-web: Widget demo/bare does not show that Argo CD applied it", failure.detail)

    # Proves: ENGINE-65
    def test_the_root_cannot_read_the_engine_repository(self):
        self.assertEqual([], self.hold())
        self.push_engine_files()
        self.argo.repositories["https://git.example.test/platform/engines.git"].password = "another"
        self.assertIn("authentication required", self.refused("engine.cannot-read", "activate").message)
        self.argo.repositories["https://git.example.test/platform/engines.git"].password = "fixture-token-engines"
        self.do("activate")

    # Proves: SAFETY-3
    def test_no_answer_is_unknown(self):
        self.hand_over()
        self.client.stop()
        self.api.server.stop()
        with self.assertRaises(NoAnswer):
            self.do("read")
        with self.assertRaises(NoAnswer):
            self.do("remove")

    # Proves: CONTEXT-21, ARGOCD-30
    def test_read_with_the_objects_of_a_run(self):
        """`context take` gives them: our mark is gone, so the mark of Argo CD has to be there."""
        self.hand_over()
        self.assertEqual("present", self.do("read").name)
        self.argo.stopped = True  # else it brings its mark back at once
        whole = self.applications
        for kind, name, version, namespace, application in (
                ("Widget", "bare", "example.com/v1", "demo", 1), (CRD, "disks.example.com", CRDS, None, 0)):
            one = self.api.objects[self.api.path(thing(kind, name, version=version, namespace=namespace))]
            before = copy.deepcopy(one)
            self.api.put(dict(one, metadata=dict(one["metadata"], annotations={}, managedFields=[])))
            # Only those of one run.
            self.applications = [whole[application]]
            answer = self.do("read")
            self.assertEqual("partial", answer.name)
            self.assertIn("%s: %s %s does not show that Argo CD applied it for `%s`" % (
                whole[application]["name"], kind, "demo/bare" if namespace else name, whole[application]["name"]), answer.reason)
            self.applications = [{name: value for name, value in whole[application].items() if name != "objects"}]
            self.assertEqual("present", self.do("read").name)
            self.api.put(before)
        self.applications = whole
        self.assertEqual("present", self.do("read").name)


class Interrupted(Case):
    # Proves: CALLS-5, HANDOVER-3, ENGINE-71, ENGINE-66
    def test_a_cut_after_each_write(self):
        """The call ends right after its n-th write. Then everything starts again from the first operation."""
        self.applications[2] = self.only_git(self.applications[2])
        before = self.platform()
        for number in range(1, 40):
            writes = []
            command = kube.Cluster.command

            def cut(cluster, arguments, **more):
                answer = command(cluster, arguments, **more)
                if arguments[0] in ("apply", "patch", "delete") and "--dry-run=server" not in arguments:
                    writes.append(arguments)
                    if len(writes) == number:
                        raise Stopped("the test")
                return answer

            with mock.patch.object(kube.Cluster, "command", cut):
                try:
                    self.hand_over()
                    break
                except Stopped:
                    pass
            if not self.application("root"):
                self.assertEqual((before, []), (self.platform(), self.argo.syncs))
        self.assertGreater(number, 10)
        self.assertEqual("present", self.do("read").name)


class Remove(Case):
    # Proves: ENGINE-77, ARGOCD-17, CALLS-5
    def test_remove(self):
        self.hand_over()
        others = self.api.put({"apiVersion": API, "kind": "Application", "metadata": {"name": "others", "namespace": SPACE},
                               "spec": {"project": "content-base", "source": {}}})
        self.argo.stopped = True
        before = self.platform()
        one = self.application("team")
        one["metadata"]["finalizers"] = [applications.CASCADE + "/background"]
        count = len(self.api.objects)
        self.assertIn("`team`", self.refused("argocd.cascade", "remove").message)
        self.assertEqual(count, len(self.api.objects))
        del one["metadata"]["finalizers"]

        order, notes, delete = [], [], kube.Cluster.delete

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
                notes += self.last.notes
                continue
        self.assertEqual("Application/root", order[0])
        self.assertIn({"message": "This removes the Applications, and not what Argo CD applied for them: `shop-web`, `storage-operator`, `team`."}, notes)
        self.assertEqual(["Application"] * 4 + ["AppProject"] * 3 + ["Secret"] * 3, [name.split("/")[0] for name in order])
        self.assertEqual("absent", self.do("read").name)
        self.assertEqual(before, self.platform())
        self.assertIn(self.api.path(others), self.api.objects)
        self.do("remove")

    # Proves: ARGOCD-17
    def test_the_root_changes_one_until_its_end(self):
        """The first look was too early. Now the deletion of this one would delete what it applied."""
        self.hand_over()
        self.argo.stopped = True
        before, one, delete = self.platform(), self.application("team"), kube.Cluster.delete

        def last(cluster, found, **more):
            if found["metadata"]["name"] == "root" and found["kind"] == "Application":
                one["metadata"]["finalizers"] = [applications.CASCADE]
            delete(cluster, found, **more)

        with mock.patch.object(kube.Cluster, "delete", last):
            self.assertIn("The Application `team`", self.refused("argocd.cascade", "remove").message)
        self.assertEqual(4, len([1 for one in self.api.objects.values() if one["kind"] == "Application"]) + 1)  # only the root is gone
        self.assertEqual(before, self.platform())


if __name__ == "__main__":
    unittest.main()
