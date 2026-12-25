"""The fake API of `runtime/tests`, with what real products need on top: versions other than `v1`, objects that are created,
and lists in a JSON patch."""

import copy
import json
import os
import pathlib
import shutil
import sys
import types
from unittest import mock

sys.path[:0] = [str(pathlib.Path(__file__).resolve().parents[3] / "runtime" / name) for name in ("", "tests")]
import fake_cluster  # noqa: E402

from bootwright import run  # noqa: E402

# The real client, for the tests that prove the arguments. The others take a stand-in that starts no process.
REAL, STAND_IN = shutil.which("kubectl") or shutil.which("oc"), "/fake/oc"


class Api(fake_cluster.Cluster):
    def __init__(self, folder, key, cert, kinds):
        super().__init__(folder, key, cert)
        # Else `kubectl` keeps something about each fake API in the home folder.
        os.environ["KUBECACHEDIR"] = str(folder)
        for version, more in kinds.items():
            self.kinds.setdefault(version, []).extend(more)

    def place(self, version, kind, name, namespace=None):
        plural = next(plural for plural, known, _ in self.kinds[version] if known == kind)
        return fake_cluster.base(version) + ("/namespaces/" + namespace if namespace else "") + "/%s/%s" % (
            plural, name)

    def find(self, version, kind, name, namespace=None):
        return self.objects.get(self.place(version, kind, name, namespace))

    def drop(self, one):
        del self.objects[self.place(one["apiVersion"], one["kind"], one["metadata"]["name"], one["metadata"].get("namespace"))]

    def client(self):
        """The stand-in for `oc`: it takes the same arguments and gives the output and the errors of the real one."""
        real = run.command

        def command(argv, input=None, **more):
            if argv[0] != STAND_IN:
                return real(argv, input=input, **more)
            _, _, _, verb, *words = argv
            if verb == "debug":
                return self.debug(words[0].partition("/")[2], words[words.index("--") + 1:])
            if verb == "config":
                return run.Result(0, self.server.url, "")
            method, path, content = {"get": "GET", "delete": "DELETE", "replace": "PUT",
                                     "create": "POST"}.get(verb, "PATCH"), None, "application/json"
            if "--raw" in words:
                path = words[words.index("--raw") + 1]
            elif verb == "patch":
                kind, version, group = words[0].split(".", 2)
                space = words[words.index("--namespace") + 1] if "--namespace" in words else None
                path, content = self.place("%s/%s" % (group, version) if group else version, kind, words[1],
                                           space), "application/json-patch+json"
            else:
                one = json.loads(input)
                path = self.place(one["apiVersion"], one["kind"], one["metadata"]["name"],
                                  one["metadata"].get("namespace"))
                path, content = (os.path.dirname(path), content) if verb == "create" else (
                    path + "?force=true&fieldManager=bootwright&fieldValidation=Strict",
                    "application/apply-patch+yaml")
            handler = types.SimpleNamespace(headers={"Accept": "application/json, */*",
                                                     "Content-Type": content})
            found = self.answer(handler, method, path, (input or "").encode())
            if found is None:
                return run.Result(1, "", "Unable to connect to the server: EOF")
            text = found[2].decode()
            if found[0] < 400:
                return run.Result(0, text, "")
            status = json.loads(text)
            return run.Result(1, "", "Error from server (%s): %s" % (status["reason"], status["message"]))

        return mock.patch.object(run, "command", command)

    def _answer(self, method, path, query, body, content):
        if path == "/version":
            return {"major": "1", "minor": "35", "gitVersion": "v1.35.2"}
        if path == "/apis":
            groups = {}
            for version in self.kinds:
                if "/" in version:
                    groups.setdefault(version.split("/")[0],
                                      []).append({"groupVersion": version, "version": version.split("/")[1]})
            return {"kind": "APIGroupList", "apiVersion": "v1", "groups": [
                {"name": name, "versions": versions, "preferredVersion": versions[0]} for name,
                versions in groups.items()]}
        if path.startswith("/openapi/v3/"):
            found = super()._answer(method, path, query, body, content)
            for one in found["paths"].values():
                one["patch"]["x-kubernetes-group-version-kind"]["version"] = path.rpartition("/")[2]
            return found
        if method == "POST":
            one = json.loads(body)
            if path + "/" + one["metadata"]["name"] in self.objects:
                return self.status(409, "AlreadyExists", "%s already exists" % one["metadata"]["name"])
            return self.put(one)
        if method == "PUT" and path in self.objects:
            one, known = json.loads(body), self.objects[path]["metadata"]
            if any(one["metadata"].get(field, known[field]) != known[field] for field in ("uid", "resourceVersion")):
                return self.status(409, "Conflict", "the object has been modified")
            return self.put(one)
        if method == "PATCH" and content == "application/merge-patch+json" and path in self.objects:
            return self.put(merge(self.objects[path], json.loads(body)))
        if method == "PATCH" and content == "application/json-patch+json" and path in self.objects:
            one = copy.deepcopy(self.objects[path])
            try:
                for operation in json.loads(body):
                    change(one, operation)
            except (AssertionError, LookupError):
                return self.status(422, "Invalid",
                                   "the server rejected our request due to an error in our request")
            return self.put(one)
        found = super()._answer(method, path, query, body, content)
        if isinstance(found, dict) and found.get("kind") == "List":
            # As the real one: the list says what its items are.
            version = next(version for version in self.kinds if path.startswith(fake_cluster.base(version) + "/"))
            kind = next(kind for plural, kind, _ in self.kinds[version] if plural == path.rpartition("/")[2])
            found.update(kind=kind + "List", apiVersion=version)
        return found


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
