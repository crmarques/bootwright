"""Proves: SAFETY-1, SAFETY-2, SAFETY-3, ADDONS-28, ADDONS-29, ADDONS-30, ADDONS-31, ADDONS-32, ADDONS-33, ADDONS-39, ADDONS-43,
CONTROLLER-84 (the part of the helpers).

The client is the real one, the API of the cluster is a fake.
"""

import io
import json
import os
import pathlib
import shutil
import sys
import tempfile
import threading
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake_cluster import NOT_SERVED, Cluster
from support import certificate

from bootwright import kube
from bootwright.call import Failure, NoAnswer
from bootwright.testing import FakeCall


LABELS = pathlib.Path(__file__).resolve().parents[2] / "internal/call/testdata/owner-labels.json"


def widget(name="one", **spec):
    return {"apiVersion": "example.com/v1", "kind": "Widget", "metadata": {"name": name, "namespace": "demo"}, "spec": spec}


class Live:
    client = ""

    @classmethod
    def setUpClass(cls):
        if not shutil.which(cls.client):
            raise unittest.SkipTest("%s is not installed" % cls.client)
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.folder = folder.name
        cls.pair = certificate(folder.name)

    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.addCleanup(os.environ.__setitem__, "HOME", os.environ["HOME"])
        os.environ["HOME"] = home.name
        self.addCleanup(setattr, sys, "stderr", sys.stderr)
        sys.stderr = self.log = io.StringIO()
        self.api = Cluster(self.folder, *self.pair)
        self.addCleanup(self.api.server.stop)
        for name, value in (("pause", lambda _: None), ("EVERY", 0.1)):
            self.addCleanup(setattr, kube, name, getattr(kube, name))
            setattr(kube, name, value)
        self.call = FakeCall(unit="AddonBinding/demo on KubernetesCluster/west", tools={self.client: shutil.which(self.client)})
        self.cluster = kube.Cluster(self.call, self.api.kubeconfig)

    def test_get_proves_what_is_absent(self):
        self.api.put(widget(size=1))
        self.assertEqual(1, self.cluster.get("example.com/v1", "Widget", "one", "demo")["spec"]["size"])
        self.assertIsNone(self.cluster.get("example.com/v1", "Widget", "two", "demo"))
        for version, kind in (("example.com/v1", "Gadget"), ("other.example.com/v1", "Widget"), ("example.com/v2", "Widget"), ("v1", "Widget")):
            self.assertIsNone(self.cluster.get(version, kind, "one", "demo"))
            self.assertEqual([], self.cluster.list(version, kind))
        for path in ("/apis/other.example.com/v1/widgets/one", "/apis/example.com/v2", "/apis/example.com/v1/gadgets",
                     "/apis/example.com/v1/namespaces/demo/gadgets/one", "/api/v1/namespaces/demo/gadgets/one", "/api/v1/gadgets?limit=1"):
            self.assertIsNone(self.cluster.raw(path), path)

    def test_an_answer_without_a_proof_is_never_absent(self):
        """A 404 that names no object, or an answer of something else than the API of the cluster."""
        self.api.put(widget(size=1))
        page = 404, {"Content-Type": "text/html"}, b"<html><body>no such application</body></html>"
        other = 200, {"Content-Type": "application/json"}
        kinds, groups = "/apis/example.com/v1", "/apis"
        empty = other + (b"{}",)
        wrong = other + (json.dumps({"kind": "Status", "status": "Success"}).encode(),)
        for broken in ([("GET", page)] * 30, [("GET", NOT_SERVED)] * 3, [("GET", empty)], [("GET", wrong)], [("GET", other + (b"null",))],
                       [(groups, page)] * 9, [(groups, empty)], [(kinds, page)] * 9, [(kinds, NOT_SERVED)] * 3, [(kinds, empty)], [(kinds, wrong)],
                       [("/apis/example.com/v1/namespaces/demo/widgets/one", page)] * 3,
                       [("/apis/example.com/v1/namespaces/demo/widgets/one", empty)],
                       [("/apis/example.com/v1/namespaces/demo/widgets", page)] * 3,
                       [("/apis/example.com/v1/namespaces/demo/widgets", empty)]):
            for act in ("get", "list"):
                if "/one" in broken[0][0] and act == "list" or broken[0][0].endswith("/widgets") and act == "get":
                    continue
                self.api.broken = list(broken)
                with self.subTest(broken=broken[0], act=act), self.assertRaises(kube.Unavailable):
                    cluster = kube.Cluster(self.call, self.api.kubeconfig)
                    if act == "get":
                        cluster.get("example.com/v1", "Widget", "one", "demo")
                    else:
                        cluster.list("example.com/v1", "Widget", "demo")
        # The wrong answer comes when the kind is known already, and to a delete.
        self.api.broken = []
        found = self.cluster.get("example.com/v1", "Widget", "one", "demo")
        for broken in (page, NOT_SERVED, empty):
            self.api.broken = [("GET", broken)] * 999
            with self.subTest(delete=broken), self.assertRaises(Failure):
                self.cluster.delete(found, limit=1)
        self.api.broken = []
        self.assertIsNotNone(self.cluster.get("example.com/v1", "Widget", "one", "demo"))

    def test_a_client_that_is_not_there_yet(self):
        """`plan` downloads none. So nobody knows how the cluster is, and that is no defect."""
        with self.assertRaisesRegex(NoAnswer, "`%s` is not on the controller yet" % self.client):
            kube.Cluster(FakeCall(tools={self.client: ""}), self.api.kubeconfig)
        with self.assertRaisesRegex(KeyError, "does not list `kubectl`"):
            kube.Cluster(FakeCall(), self.api.kubeconfig)

    def test_a_namespace_that_is_forgotten(self):
        """Its answer would be that there is none, whatever the namespaces hold."""
        for act in (lambda: self.cluster.get("example.com/v1", "Widget", "one"),
                    lambda: self.cluster.delete(dict(widget(), metadata={"name": "one", "uid": "uid-1"}))):
            with self.assertRaises(ValueError):
                act()

    def test_a_failed_command_in_a_pod_shows_no_secret(self):
        """What the program printed is not of the client. Only the last line is."""
        fake = pathlib.Path(self.folder, "fake-client")
        fake.write_text("#!/bin/sh\necho out-secret\necho 'err-secret (NotFound)' >&2\necho 'command terminated with exit code 1' >&2\nexit 1\n")
        fake.chmod(0o755)
        self.call.tools = {self.client: str(fake)}
        with self.assertRaises(kube.run.Failed) as raised:
            kube.Cluster(self.call, self.api.kubeconfig).command(["exec", "pod/a", "--", "tool"], quiet=True)
        error = raised.exception
        self.assertEqual("`exec pod/a` ended with exit code 1: command terminated with exit code 1", error.message)
        self.assertNotIn("secret", error.detail + str(error.result) + self.log.getvalue())

    def test_the_last_line_of_a_pod_has_no_end(self):
        """Then the words of the client follow on the same line."""
        fake = pathlib.Path(self.folder, "fake-client")
        self.call.tools = {self.client: str(fake)}
        for said, shown in (("a-secretcommand terminated with exit code 1", "command terminated with exit code 1"),
                            ("error: a-secretError from server: error dialing backend", "Error from server: error dialing backend"),
                            ("a-secreterror: unable to upgrade connection: error: gone", "error: unable to upgrade connection: error: gone"),
                            ("only a-secret", "its last words can hold a secret, so they are not shown")):
            fake.write_text("#!/bin/sh\nprintf '%%s\\n' '%s' >&2\nexit 1\n" % said)
            fake.chmod(0o755)
            with self.subTest(said), self.assertRaises(kube.run.Failed) as raised:
                kube.Cluster(self.call, self.api.kubeconfig).command(["exec", "pod/a", "--", "tool"], quiet=True)
            self.assertEqual("`exec pod/a` ended with exit code 1: " + shown, raised.exception.message)
        fake.write_text("#!/bin/sh\necho 'error: password=a-secret' >&2\nkill -9 $$\n")
        with self.assertRaises(kube.run.Failed) as raised:
            kube.Cluster(self.call, self.api.kubeconfig).command(["exec", "pod/a", "--", "tool"], quiet=True)
        self.assertIn("so they are not shown", raised.exception.message)
        self.assertNotIn("a-secret", raised.exception.message + raised.exception.detail + self.log.getvalue())

    def test_an_api_that_is_silent(self):
        """The connection stands, and nothing comes. A program in a pod can need longer, so that is no silence."""
        fake, silent = pathlib.Path(self.folder, "fake-client"), pathlib.Path(self.folder, "silent")
        fake.write_text("#!/bin/sh\n[ ! -e '%s' ] || { rm '%s'; exec sleep 60; }\nexec '%s' \"$@\"\n" % (
            silent, silent, self.call.tools[self.client]))
        fake.chmod(0o755)
        self.call.tools = {self.client: str(fake)}
        cluster = kube.Cluster(self.call, self.api.kubeconfig)
        silent.touch()
        with self.assertRaises(kube.Unavailable) as raised:
            cluster.command(["create", "--filename", "-"], input="{}", timeout=1)
        self.assertEqual("The API of the cluster gives no answer to `create --filename` within 1 seconds.", raised.exception.message)
        silent.touch()
        with self.assertRaises(Failure) as raised:
            cluster.command(["exec", "pod/a", "--", "tool"], timeout=1)
        self.assertEqual("calls.time-limit", raised.exception.code)
        with mock.patch.object(kube.Cluster.command, "__defaults__", (None, 5, True)):
            for work in (lambda: cluster.apply([widget("a", size=1)], limit=60),
                         lambda: cluster.delete(cluster.get("example.com/v1", "Widget", "a", "demo"), limit=60)):
                silent.touch()
                work()
                self.assertFalse(silent.exists())
        self.assertEqual({}, self.api.objects)

    def test_get_never_takes_an_error_for_absent(self):
        busy = ("GET", Cluster.status(503, "ServiceUnavailable"))
        self.api.broken = [busy] * 2
        self.assertIsNone(self.cluster.get("example.com/v1", "Widget", "one", "demo"))
        for broken, kind in ((busy, kube.Unavailable), (("GET", Cluster.status(401, "Unauthorized")), NoAnswer),
                             (("GET", Cluster.status(403, "Forbidden")), kube.Refused), (("GET", None), kube.Unavailable)):
            self.api.broken = [broken] * 30
            with self.assertRaises(kind):
                self.cluster.get("v1", "ConfigMap", "one", "demo")
        self.api.server.stop()
        with self.assertRaises(kube.Unavailable):
            self.cluster.get("v1", "ConfigMap", "one", "demo")

    def test_apply_marks_and_owns(self):
        found = self.cluster.apply([widget("a", size=1), widget("b", size=2)])
        self.assertEqual(["uid-1", "uid-2"], sorted(one["metadata"]["uid"] for one in found))
        now = self.cluster.get("example.com/v1", "Widget", "a", "demo")
        self.assertTrue(self.cluster.owned(now))
        self.assertEqual("bootwright", now["metadata"]["managedFields"][0]["manager"])
        self.cluster.apply([widget("a", size=3)], field_manager="engine")
        now = self.cluster.get("example.com/v1", "Widget", "a", "demo")
        self.assertEqual((3, "engine"), (now["spec"]["size"], now["metadata"]["managedFields"][0]["manager"]))
        listed = self.cluster.list("example.com/v1", "Widget", "demo", {kube.OWNER: self.cluster.owner})
        self.assertEqual({"a", "b"}, {one["metadata"]["name"] for one in listed})
        self.assertEqual({"Widget"}, {one["kind"] for one in listed})
        self.assertEqual([], self.cluster.list("example.com/v1", "Widget", "demo", {kube.OWNER: "other"}))

    def test_apply_refuses_what_belongs_to_others(self):
        self.api.put(widget("b", size=1))
        with self.assertRaises(Failure) as raised:
            self.cluster.apply([widget("a", size=1), widget("b", size=2)])
        self.assertEqual("safety.foreign", raised.exception.code)
        self.assertIn("Widget/b in demo", raised.exception.message)
        self.assertEqual([1], [one["spec"]["size"] for one in self.api.objects.values()])

    def foreign(self, *objects, **more):
        with self.assertRaises(Failure) as raised:
            self.cluster.apply(list(objects), **more)
        self.assertEqual("safety.foreign", raised.exception.code)
        self.assertIn(kube._name(objects[-1]), raised.exception.message)

    def test_apply_when_somebody_makes_the_object_in_between(self):
        """Between the first look at all and its own write, and between its own look and its write."""
        self.api.after = lambda: self.api.put(widget("b", size=1))
        self.foreign(widget("a", size=1), widget("b", size=2))
        self.api.before = lambda: self.api.put(widget("c", size=1))
        self.foreign(widget("c", size=2))
        for name in "bc":
            now = self.cluster.get("example.com/v1", "Widget", name, "demo")
            self.assertEqual((1, False), (now["spec"]["size"], self.cluster.owned(now)))

    def replace(self, name, **metadata):
        path = next(path for path in self.api.objects if path.endswith("/" + name))
        del self.api.objects[path]
        self.api.put(widget(name, size=1), **metadata)

    def test_apply_when_somebody_replaces_the_object_in_between(self):
        self.cluster.apply([widget("a", size=1)])
        self.api.before = lambda: self.replace("a")
        self.foreign(widget("a", size=2))
        self.assertEqual([1], [one["spec"]["size"] for one in self.api.objects.values()])
        self.cluster.apply([widget("b", size=1)])
        self.api.before = lambda: self.replace("b", labels={kube.OWNER: self.cluster.owner})
        self.assertEqual(2, self.cluster.apply([widget("b", size=2)], limit=60)[0]["spec"]["size"])

    def test_apply_when_somebody_deletes_the_object_in_between(self):
        first, = self.cluster.apply([widget("a", size=1)])
        self.api.before = self.api.objects.clear
        now, = self.cluster.apply([widget("a", size=2)], limit=60)
        self.assertNotEqual(first["metadata"]["uid"], now["metadata"]["uid"])
        self.assertEqual((2, True), (now["spec"]["size"], self.cluster.owned(now)))

    def test_apply_waits_until_an_old_object_is_gone(self):
        self.cluster.apply([widget("a", size=1)])
        next(iter(self.api.objects.values()))["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
        said = "Waiting: Widget/a in demo is applied (the old one is on its way out)"
        step = self.call.step
        self.call.step = lambda text: (step(text), text == said and self.api.objects.clear())
        now, = self.cluster.apply([widget("a", size=2)], limit=60)
        self.assertNotIn("deletionTimestamp", now["metadata"])
        self.assertIn(said, self.call.steps)

    def test_apply_after_a_write_without_an_answer(self):
        self.api.lost = True
        now, = self.cluster.apply([widget("a", size=1)], limit=60)
        self.assertEqual("uid-1", now["metadata"]["uid"])
        self.assertFalse(self.api.lost)
        # The write arrived, and then the object became one of somebody else.
        self.api.lost, self.api.after = True, lambda: self.replace("b")
        self.foreign(widget("b", size=2), limit=60)
        self.assertFalse(self.api.lost)
        # The write never arrived, and somebody was faster.
        self.api.broken, self.api.after = [("PATCH", None)], None
        look, looks = self.cluster._find, []

        def finding(one):
            looks.append(one)
            if len(looks) == 3:
                self.api.put(widget("c", size=1))
            return look(one)

        self.cluster._find = finding
        self.foreign(widget("c", size=2), limit=60)
        self.assertEqual({"a": 1, "b": 1, "c": 1}, {one["metadata"]["name"]: one["spec"]["size"] for one in self.api.objects.values()})

    def test_apply_in_order_and_waits_for_a_crd(self):
        crd = {"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": {"name": "late.example.com"}, "spec": {}}
        late = dict(widget("l"), kind="Late")
        self.cluster.apply([widget("a"), late, crd, {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "demo"}}], limit=60)
        self.assertEqual(["Namespace", "CustomResourceDefinition", "Widget", "Late"], [one["kind"] for one in self.api.objects.values()])
        self.assertIn("Waiting: CustomResourceDefinition/late.example.com is served", self.call.steps)

    def test_apply_tries_again_what_can_go_away(self):
        self.api.broken = [("PATCH", Cluster.status(500, "InternalError", 'failed calling webhook "x": connection refused')),
                           ("PATCH", Cluster.status(429, "TooManyRequests")), ("PATCH", None)]
        self.cluster.apply([widget("a", size=1)], limit=60)
        self.assertEqual([], self.api.broken)
        self.api.broken = [("PATCH", Cluster.status(403, "Forbidden", "quota"))]
        with self.assertRaises(kube.Refused) as raised:
            self.cluster.apply([widget("a", size=2)])
        self.assertEqual("Forbidden", raised.exception.reason)
        self.assertIn("quota", raised.exception.message)

    def test_apply_names_what_the_schema_does_not_allow(self):
        """The API says it with the status 500 and without a reason."""
        for spec, words in (({"unknown": 2}, ".spec.unknown: field not declared in schema"),
                            ({"size": "big"}, ".spec.size: expected numeric (int or float), got string")):
            with self.assertRaises(kube.Refused) as raised:
                self.cluster.apply([widget("a", **spec)])
            self.assertEqual("Invalid", raised.exception.reason)
            self.assertIn("failed to create typed patch object (demo/a; example.com/v1, Kind=Widget): " + words, raised.exception.message)

    def test_apply_when_one_api_server_does_not_serve_the_kind_yet(self):
        write = ["apply", "--server-side", "-f", "-"]
        self.api.broken = [("PATCH", NOT_SERVED)]
        with self.assertRaises(kube.Unavailable) as raised:
            self.cluster.command(write, input=json.dumps(widget("a")))
        self.assertRegex(raised.exception.detail, r"Error from server \(NotFound\): the server could not find the requested resource")
        self.api.broken = [("PATCH", NOT_SERVED)]
        self.cluster.apply([widget("a", size=1)], limit=60)
        self.assertEqual([], self.api.broken)
        # A namespace that is missing does not come by waiting.
        self.api.broken = [("PATCH", Cluster.status(404, "NotFound", 'namespaces "demo" not found'))]
        with self.assertRaises(kube.Refused):
            self.cluster.apply([widget("a", size=2)])

    def test_what_an_earlier_cluster_served_is_forgotten(self):
        self.cluster.apply([widget("a", size=1)])
        self.assertEqual([], [path.name for path in pathlib.Path(os.environ["HOME"]).rglob("*")])
        self.assertTrue(any(pathlib.Path(self.call.private).rglob("servergroups.json")))

    def test_words_of_the_client(self):
        self.api.put(widget("b", size=1), annotations={"test/manager": "somebody"})
        with self.assertRaises(kube.Refused) as raised:
            self.cluster.command(["apply", "--server-side", "-f", "-"], input=json.dumps(widget("b", size=2)))
        self.assertEqual("Conflict", raised.exception.reason)
        # The name of a kind is no word about TLS.
        for kind in ("Gadget", "Certificate"):
            with self.assertRaises(kube.Unavailable):
                self.cluster.command(["apply", "--server-side", "-f", "-"], input=json.dumps(dict(widget("b"), kind=kind)))
        config = json.loads(pathlib.Path(self.api.kubeconfig).read_text())
        del config["clusters"][0]["cluster"]["certificate-authority-data"]
        other = pathlib.Path(os.environ["HOME"], "other")
        other.write_text(json.dumps(config))
        with self.assertRaises(NoAnswer) as raised:
            kube.Cluster(self.call, str(other)).command(["apply", "--server-side", "-f", "-"], input=json.dumps(widget("b")))
        self.assertNotIsInstance(raised.exception, kube.Unavailable)
        self.assertIn("x509: ", raised.exception.detail)

    def test_a_secret_is_not_in_arguments_or_log(self):
        self.cluster.apply([{"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "s", "namespace": "demo"},
                             "stringData": {"token": "secret-value-1"}}])
        self.assertNotIn("secret-value-1", self.log.getvalue())

    def test_delete_by_uid(self):
        first = self.api.put(widget("a"))
        self.cluster.delete(first, limit=60)
        self.assertEqual({}, self.api.objects)
        self.cluster.delete(first, limit=60)
        self.api.put(widget("a"))
        self.cluster.delete(first, limit=60)
        self.assertEqual(1, len(self.api.objects))

    def test_delete_says_what_goes_first(self):
        seen, answer = [], self.api._answer
        def look(method, path, query, body, content):
            seen.extend([json.loads(body)["propagationPolicy"]] if method == "DELETE" else [])
            return answer(method, path, query, body, content)
        with mock.patch.object(self.api, "_answer", look):
            self.cluster.delete(self.api.put(widget("a")), limit=60)
            self.cluster.delete(self.api.put(widget("a")), limit=60, dependents="Background")
        self.assertEqual(["Foreground", "Background"], seen)

    def test_delete_waits_for_finalizers(self):
        found = self.api.put(widget("a"), finalizers=["example.com/keep"])
        with self.assertRaises(Failure) as raised:
            self.cluster.delete(found, limit=5)
        self.assertIn("finalizers: example.com/keep", raised.exception.message)
        threading.Timer(1, self.api.objects.clear).start()
        self.cluster.delete(found, limit=60)

    def test_patch_only_what_was_read(self):
        found = self.api.put(widget("a", approved=False))
        change = [{"op": "test", "path": "/spec/approved", "value": False}, {"op": "replace", "path": "/spec/approved", "value": True}]
        self.assertTrue(self.cluster.patch(found, change)["spec"]["approved"])
        with self.assertRaises(kube.Refused) as raised:
            self.cluster.patch(found, change)
        self.assertEqual("Invalid", raised.exception.reason)


class WithOc(Live, unittest.TestCase):
    client = "oc"


class WithKubectl(Live, unittest.TestCase):
    client = "kubectl"


class Pure(unittest.TestCase):
    def test_owner_is_a_label(self):
        vectors = json.loads(LABELS.read_text(encoding="utf-8"))
        for mark, label in vectors.items():
            self.assertEqual(label, kube.owner(mark))
            self.assertRegex(label, r"^[A-Za-z0-9]([A-Za-z0-9._-]{0,61}[A-Za-z0-9])?\Z")
        self.assertEqual(len(vectors), len(set(vectors.values())))

    def test_a_condition_is_not_older_than_the_object(self):
        for own, outer, holds in ((None, None, True), (3, None, True), (2, None, False), (None, 2, False), (3, 2, False), (3, 3, True)):
            one, status = {"type": "Ready", "status": "True"}, {}
            if own:
                one["observedGeneration"] = own
            if outer:
                status["observedGeneration"] = outer
            status["conditions"] = [one]
            self.assertEqual(holds, kube.holds({"metadata": {"generation": 3}, "status": status}, "Ready"))

    def test_field(self):
        found = {"status": {"history": [{"state": "x"}], "n": 0}}
        self.assertEqual("x", kube.field(found, "status.history[0].state"))
        self.assertEqual(0, kube.field(found, "status.n"))
        for missing in ("status.history[1].state", "spec.a", "status.n.x", "status[0]"):
            self.assertIsNone(kube.field(found, missing))


if __name__ == "__main__":
    unittest.main()
