"""The API of a small Kubernetes cluster, as far as `oc` and `kubectl` need it."""

import base64
import copy
import io
import json
import os
import pathlib
import shutil
import sys
import tempfile
import threading
import unittest
import urllib.parse
from unittest import mock

from support import Server, certificate

from bootwright import kube

KINDS = {"v1": [("namespaces", "Namespace", False), ("configmaps", "ConfigMap", True), ("secrets", "Secret", True)],
         "example.com/v1": [("widgets", "Widget", True)],
         "apiextensions.k8s.io/v1": [("customresourcedefinitions", "CustomResourceDefinition", False)]}
LATE = ("lates", "Late", True)
SHORT = {"persistentvolumeclaims": ["pvc"], "persistentvolumes": ["pv"]}
# An API server that does not serve a kind. The client makes "the server could not find the requested resource" of it.
NOT_SERVED = 404, {"Content-Type": "text/plain; charset=utf-8", "X-Content-Type-Options": "nosniff"}, b"404 page not found\n"
CLIENT = shutil.which("oc") or shutil.which("kubectl")


def base(version):
    return ("/apis/" if "/" in version else "/api/") + version


def merge(one, wanted):
    """A merge patch (RFC 7386)."""
    if not isinstance(wanted, dict):
        return wanted
    found = dict(one if isinstance(one, dict) else {})
    found.update({name: merge(found.get(name), value) for name, value in wanted.items()})
    return found


def change(one, operation):
    """One step of a JSON patch (RFC 6902)."""
    *names, last = [name.replace("~1", "/").replace("~0", "~") for name in operation["path"].split("/")[1:]]
    for name in names:
        one = one[int(name)] if isinstance(one, list) else one[name]
    if isinstance(one, list):
        last = len(one) if last == "-" else int(last)
    verb = operation["op"]
    if verb == "test":
        assert one[last] == operation["value"]
    elif verb == "remove":
        del one[last]
    elif verb == "add" and isinstance(one, list):
        one.insert(last, operation["value"])
    else:
        assert verb == "add" or one[last] is not None
        one[last] = operation["value"]


class Cluster:
    def __init__(self, folder, key, cert):
        self.objects, self.count, self.fresh = {}, 0, set()
        self.kinds = {version: list(kinds) for version, kinds in KINDS.items()}
        # What the server does wrong before it works: pairs of a method or path, and the answer.
        self.broken = []
        # What happens right before, or right after, the next write: a function. With `lost`, nobody hears of the write.
        self.before, self.after, self.lost = None, None, False
        self.server = Server(self.answer, key, cert)
        self.kubeconfig = str(pathlib.Path(folder, "kubeconfig"))
        ca = base64.b64encode(pathlib.Path(cert).read_bytes()).decode()
        pathlib.Path(self.kubeconfig).write_text(json.dumps({
            "apiVersion": "v1", "kind": "Config", "current-context": "x",
            "clusters": [{"name": "x", "cluster": {"server": self.server.url, "certificate-authority-data": ca}}],
            "users": [{"name": "x", "user": {"token": "example-token"}}],
            "contexts": [{"name": "x", "context": {"cluster": "x", "user": "x"}}]}))

    def path(self, one):
        plural, namespaced = next((p, n) for p, kind, n in self.kinds[one["apiVersion"]] if kind == one["kind"])
        return "%s%s/%s/%s" % (base(one["apiVersion"]), "/namespaces/" + one["metadata"]["namespace"] if namespaced else "",
                               plural, one["metadata"]["name"])

    def put(self, one, **metadata):
        """Stores an object as the server would."""
        self.count += 1
        one, path = copy.deepcopy(one), self.path(one)
        old = self.objects.get(path, {"metadata": {"uid": "uid-%d" % self.count}})
        one["metadata"].update(uid=old["metadata"]["uid"], resourceVersion=str(self.count), **metadata)
        self.objects[path] = one
        if one["kind"] == "CustomResourceDefinition" and "status" not in one:
            self.fresh.add(path)
        return one

    def establish(self, crd):
        """The definition of `Late` works only some time after it was accepted."""
        self.kinds["example.com/v1"].append(LATE)
        crd["status"] = {"conditions": [{"type": "Established", "status": "True"}]}

    @staticmethod
    def status(code, reason, message="no", **more):
        more.update({"reason": reason} if reason else {})
        return code, {"Content-Type": "application/json"}, json.dumps(
            {"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": code, "message": message, **more}).encode()

    def answer(self, handler, method, path, body):
        path, _, query = path.partition("?")
        if self.broken and self.broken[0][0] in (path, method):
            return self.broken.pop(0)[1]
        if method == "PATCH" and self.before:
            act, self.before = self.before, None
            act()
        found = self._answer(method, path, urllib.parse.parse_qs(query), body, handler.headers.get("Content-Type"))
        if method == "PATCH" and self.after:
            act, self.after = self.after, None
            act()
        if method == "PATCH" and self.lost:
            self.lost = False
            return None
        return found if isinstance(found, tuple) else (200, {"Content-Type": "application/json"}, json.dumps(found).encode())

    def _answer(self, method, path, query, body, content):
        if path == "/api":
            return {"kind": "APIVersions", "versions": ["v1"]}
        if path == "/apis":
            groups = {}
            for group, version in (version.split("/") for version in self.kinds if "/" in version):
                groups.setdefault(group, []).append({"groupVersion": group + "/" + version, "version": version})
            return {"kind": "APIGroupList", "apiVersion": "v1", "groups": [
                {"name": name, "versions": versions, "preferredVersion": versions[0]} for name, versions in groups.items()]}
        for version, kinds in self.kinds.items():
            if path == base(version):
                return {"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": version, "resources": [
                    {"name": plural, "singularName": "", "namespaced": namespaced, "kind": kind, "shortNames": SHORT.get(plural, []),
                     "verbs": ["get", "list", "patch", "create", "delete"]} for plural, kind, namespaced in kinds]}
        # The client asks here whether the server itself refuses fields that it does not know.
        if path == "/openapi/v3":
            return {"paths": {base(version)[1:]: {"serverRelativeURL": "/openapi/v3" + base(version)} for version in self.kinds}}
        for version, kinds in self.kinds.items():
            if path == "/openapi/v3" + base(version):
                group, _, short = version.rpartition("/")
                return {"openapi": "3.0.0", "info": {"title": "x", "version": "1"}, "paths": {"/%s/{name}" % plural: {"patch": {
                    "parameters": [{"name": "fieldValidation", "in": "query"}], "responses": {},
                    "x-kubernetes-group-version-kind": {"group": group, "version": short, "kind": kind}}} for plural, kind, _ in kinds}}
        one = self.objects.get(path)
        if method == "GET" and one:
            if path in self.fresh:  # so the first look always comes too early
                self.fresh.discard(path)
                threading.Timer(0.5, self.establish, [one]).start()
                return copy.deepcopy(one)
            return one
        plural = path.rpartition("/")[2]
        listed = [(version, kind) for version, kinds in self.kinds.items() for name, kind, _ in kinds
                  if name == plural and path.startswith(base(version) + "/")]
        if method == "GET" and listed:
            wanted = dict(pair.split("=") for text in query.get("labelSelector", []) for pair in text.split(","))
            version, kind = listed[0]
            items = [o for p, o in self.objects.items() if p.split("/")[-2] == plural and p.startswith(path.rpartition("/")[0])
                     and wanted.items() <= (o["metadata"].get("labels") or {}).items()]
            # The objects of a list do not say what they are. The list does.
            return {"kind": kind + "List", "apiVersion": version, "metadata": {}, "items": [
                {k: v for k, v in o.items() if k not in ("kind", "apiVersion")} for o in items]}
        if method == "PATCH" and content.startswith("application/apply-patch"):
            wanted = json.loads(body)
            # As a real API server does it (seen with 1.35).
            version, uid = wanted["metadata"].get("resourceVersion"), wanted["metadata"].get("uid")
            kind, name = path.split("/")[-2:]
            if uid and not one or version and one and version != one["metadata"]["resourceVersion"]:
                return self.status(409, "Conflict", 'Operation cannot be fulfilled on %s "%s": %s' % (kind, name, (
                    "the object has been modified; please apply your changes to the latest version and try again" if one else
                    "uid mismatch: the provided object specified uid %s, and no existing object was found" % uid)))
            if uid and uid != one["metadata"]["uid"]:
                cause = {"reason": "FieldValueInvalid", "field": "metadata.uid", "message": 'Invalid value: "%s": field is immutable' % uid}
                return self.status(422, "Invalid", '%s "%s" is invalid: metadata.uid: %s' % (wanted["kind"], name, cause["message"]),
                                   details={"name": name, "kind": wanted["kind"], "causes": [cause]})
            owner = one and one["metadata"].get("annotations", {}).get("test/manager")
            if owner and query.get("force") != ["true"]:
                return self.status(409, "Conflict", 'Apply failed with 1 conflict: conflict with "%s": .spec.size' % owner)
            for field, words in (("unknown", "field not declared in schema"), ("size", "expected numeric (int or float), got string")):
                if field in wanted.get("spec", {}) and (field == "unknown" or isinstance(wanted["spec"][field], str)):
                    return self.status(500, "", "failed to create typed patch object (%s/%s; %s, Kind=%s): .spec.%s: %s" % (
                        wanted["metadata"].get("namespace", ""), name, wanted["apiVersion"], wanted["kind"], field, words))
            merged = dict(one or {}, **wanted)
            merged["metadata"] = dict((one or {}).get("metadata", {}), **wanted["metadata"])
            return self.put(merged, managedFields=[{"manager": query["fieldManager"][0], "operation": "Apply"}])
        if method == "PATCH" and one and content == "application/merge-patch+json":
            return self.put(merge(one, json.loads(body)))
        if method == "PATCH" and one:
            one = copy.deepcopy(one)
            try:
                for operation in json.loads(body):
                    change(one, operation)
            except (AssertionError, LookupError):
                return self.status(422, "Invalid", "the server rejected our request due to an error in our request")
            return self.put(one)
        if method == "DELETE" and one:
            options = json.loads(body)
            by_a_person = options == {"propagationPolicy": "Background"}  # all that `kubectl delete NAME` sends. A program proves the uid.
            if not by_a_person and options["preconditions"]["uid"] != one["metadata"]["uid"]:
                return self.status(409, "Conflict", "the UID in the precondition does not match")
            if one["metadata"].get("finalizers"):
                one["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
            else:
                del self.objects[path]
            return {"kind": "Status", "apiVersion": "v1", "status": "Success"}
        return self.status(404, "NotFound", "%s not found" % path)


@unittest.skipUnless(CLIENT, "neither `oc` nor `kubectl` is installed")
class Case(unittest.TestCase):
    """A test with the real client and one such cluster, `api`. What the module logs is in `log`."""

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder, self.log = pathlib.Path(folder.name), io.StringIO()
        for patch in (mock.patch.dict(os.environ, HOME=folder.name), mock.patch.object(sys, "stderr", self.log),
                      mock.patch.multiple(kube, EVERY=0.1, pause=lambda _: None)):
            patch.start()
            self.addCleanup(patch.stop)
        self.api = Cluster(self.folder, *certificate(self.folder))
        self.addCleanup(self.api.server.stop)
