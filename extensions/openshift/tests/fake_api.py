"""The fake API of `runtime/tests`, with what real products need on top: objects that are created and replaced, and a client
that starts no process."""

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
        return self.path({"apiVersion": version, "kind": kind, "metadata": {"name": name, "namespace": namespace}})

    def find(self, version, kind, name, namespace=None):
        return self.objects.get(self.place(version, kind, name, namespace))

    def drop(self, one):
        del self.objects[self.path(one)]

    def takes(self, argv):
        """Whether this command is for this API. A test with several of them has to look at the kubeconfig."""
        return argv[0] == STAND_IN

    def client(self):
        """The stand-in for `oc`: it takes the same arguments and gives the output and the errors of the real one."""
        real = run.command

        def command(argv, input=None, **more):
            if not self.takes(argv):
                return real(argv, input=input, **more)
            _, _, _, verb, *words = argv
            if verb == "debug":
                return self.debug(words[0].partition("/")[2], words[words.index("--") + 1:])
            if verb == "config":
                return run.Result(0, pathlib.Path(self.kubeconfig).read_text() if "--output=json" in words else self.server.url, "")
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
                path = self.path(one)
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
        return super()._answer(method, path, query, body, content)
