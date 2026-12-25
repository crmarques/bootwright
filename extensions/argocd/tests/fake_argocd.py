"""A small cluster with Argo CD: the API server with the owners of fields, and the application controller.

The controller works right before each answer to a list of Applications. It compares as Argo CD 3 does it in its code: a
dry run of the server-side apply, then `ignoreDifferences` on both sides, then the JSON text of both sides.
"""

import base64
import copy
import json
import pathlib
import sys
import types

HERE = pathlib.Path(__file__).resolve().parent
RUNTIME = HERE.parent.parent.parent / "runtime"
sys.path[:0] = [str(HERE.parent), str(RUNTIME), str(RUNTIME / "tests")]

from bootwright.run import Result  # noqa: E402
from fake_cluster import Cluster  # noqa: E402

API = "argoproj.io/v1alpha1"
MANAGER = "argocd-controller"
TRACKING = "argocd.argoproj.io/tracking-id"
REFRESH = "argocd.argoproj.io/refresh"
SPACE = "gitops"


def leaves(fields, path=()):
    for name, value in fields.items():
        if isinstance(value, dict) and value:
            yield from leaves(value, path + (name,))
        else:
            yield path + (name,), value


def put_leaf(fields, path, value):
    for name in path[:-1]:
        fields = fields.setdefault(name, {})
    fields[path[-1]] = value


def drop_leaf(fields, path):
    if len(path) > 1 and isinstance(fields.get(path[0]), dict):
        drop_leaf(fields[path[0]], path[1:])
        if not fields[path[0]]:
            del fields[path[0]]
    elif len(path) == 1:
        fields.pop(path[0], None)


class FakeCluster(Cluster):
    """The API server. `rights` says for the attributes of a review whether Argo CD may do it."""

    def __init__(self, folder, key, cert):
        super().__init__(folder, key, cert)
        self.kinds[API] = [("applications", "Application", True), ("appprojects", "AppProject", True)]
        self.kinds["apps/v1"] = [("statefulsets", "StatefulSet", True), ("deployments", "Deployment", True)]
        self.kinds["authorization.k8s.io/v1"] = [("subjectaccessreviews", "SubjectAccessReview", False)]
        self.owners, self.rights, self.reviews = {}, lambda attributes: True, []
        self.argo = Argo(self)

    def put(self, one, **metadata):
        found = super().put(one, **metadata)
        if one["kind"] == "CustomResourceDefinition":
            found["status"] = {"conditions": [{"type": "Established", "status": "True"}]}
        return found

    def establish(self, crd):
        """Every definition works at once here."""

    def path(self, one):
        plural, namespaced = next((p, n) for p, kind, n in self.kinds[one["apiVersion"]] if kind == one["kind"])
        return "/%s/%s%s/%s/%s" % ("apis" if "/" in one["apiVersion"] else "api", one["apiVersion"],
                                   "/namespaces/" + one["metadata"]["namespace"] if namespaced else "", plural, one["metadata"]["name"])

    def serverside(self, wanted, manager, dry=False):
        """A forced server-side apply: a field that only this manager had, and no longer names, goes away."""
        path = self.path(wanted)
        one = copy.deepcopy(self.objects.get(path)) or {"metadata": {}}
        owners = copy.deepcopy(self.owners.get(path, {}))
        now = {leaf for leaf, _ in leaves(wanted)}
        for leaf in owners.get(manager, set()) - now:
            if not any(leaf in owned for other, owned in owners.items() if other != manager):
                drop_leaf(one, leaf)
        for leaf, value in leaves(wanted):
            if leaf[0] == "metadata" and value == {}:
                continue
            put_leaf(one, leaf, copy.deepcopy(value))
        for owned in owners.values():
            owned -= now
        owners[manager] = now
        if dry:
            return one
        self.owners[path] = owners
        return self.put(one, managedFields=[{"manager": name, "operation": "Apply"} for name in owners])

    def change(self, one, leaf, value):
        """Somebody changes a field by hand."""
        found = self.objects[self.path(one)]
        put_leaf(found, leaf, value)
        self.owners.setdefault(self.path(one), {}).setdefault("kubectl-edit", set()).add(leaf)
        self.put(found)

    def _answer(self, method, path, query, body, content):
        if method == "POST" and path.endswith("/subjectaccessreviews"):
            review = json.loads(body)
            self.reviews.append(review["spec"])
            return dict(review, status={"allowed": self.rights(review["spec"]["resourceAttributes"])})
        for version, _ in self.kinds.items():
            if "/" in version and path == "/apis/" + version.split("/")[0]:
                return {"kind": "APIGroup", "name": version.split("/")[0], "versions": [{"groupVersion": version, "version": "v1"}]}
        if method == "GET" and path.endswith("/applications"):
            self.argo.work()
        if method == "PATCH" and content.startswith("application/apply-patch"):
            wanted, now = json.loads(body), self.objects.get(path)
            uid, version = (wanted["metadata"].pop(name, None) for name in ("uid", "resourceVersion"))
            if version and now or uid and (now is None or uid != now["metadata"]["uid"]):
                return self.status(409, "Conflict", "Operation cannot be fulfilled on %s: it is another object" % path)
            return self.serverside(wanted, query["fieldManager"][0], dry="dryRun" in query)
        if method == "PATCH" and content == "application/merge-patch+json":
            # Only `kubectl annotate` sends one.
            one, wanted = self.objects[path], json.loads(body)
            one["metadata"].setdefault("annotations", {}).update(wanted["metadata"]["annotations"])
            return self.put(one)
        found = super()._answer(method, path, query, body, content)
        # The API that this one is made from knows only versions that are called `v1`.
        if path == "/apis":
            for group in found["groups"]:
                group["versions"][0]["version"] = group["versions"][0]["groupVersion"].rpartition("/")[2]
        elif path.startswith("/openapi/v3/"):
            for one in found["paths"].values():
                one["patch"]["x-kubernetes-group-version-kind"]["version"] = path.rpartition("/")[2]
        return found

    def client(self, argv, input=None, **_):
        """Stands for `oc` without a process: it asks this API in the same way, and says an error in the same words.
        Some tests run the real one."""
        verb, flags = argv[3], argv[4:]
        kind = "application/json"
        if verb == "get":
            requests = [("GET", flags[1], "")]
        elif verb == "delete":
            requests = [("DELETE", flags[1], input)]
        elif verb == "create":
            one, = {"/".join([one["apiVersion"], one["kind"]]) for one in json.loads(input)["items"]}
            assert one == "authorization.k8s.io/v1/SubjectAccessReview", one
            requests = [("POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", json.dumps(one)) for one in json.loads(input)["items"]]
        elif verb == "apply":
            manager = next(flag.partition("=")[2] for flag in flags if flag.startswith("--field-manager="))
            assert "--server-side" in flags and "--force-conflicts" in flags, flags
            dry = "&dryRun=All" if "--dry-run=server" in flags else ""
            requests = [("PATCH", self.path(json.loads(input)) + "?force=true&fieldManager=" + manager + dry, input)]
            kind = "application/apply-patch+yaml"
        elif verb == "patch":
            name, version, group = flags[0].split(".", 2)
            requests = [("PATCH", self.path({"apiVersion": group + "/" + version, "kind": name, "metadata": {
                "name": flags[1], "namespace": flags[flags.index("--namespace") + 1]}}), input)]
        else:
            server, = [flag for flag in flags if flag.startswith("deployment/")]
            if not any(path.endswith("/deployments/" + server.partition("/")[2]) for path in self.objects):
                return Result(1, "", "Error from server (NotFound): %s not found" % server)
            return Result(0, {"argocd": "argocd: v3.1.9+fixture\n", "kustomize": "v5.7.0\n"}[flags[flags.index("--") + 1]], "")
        out = ""
        for method, path, body in requests:
            code, _, text = self.answer(types.SimpleNamespace(headers={"Content-Type": kind}), method, path, body)
            if code != 200:
                error = json.loads(text)
                words = "The request is invalid: %s" if error["reason"] == "Invalid" else "Error from server (" + error["reason"] + "): %s"
                return Result(1, out, words % error["message"])
            out += text.decode()
        return Result(0, out, "")


class Repository:
    def __init__(self, password):
        self.password, self.head, self.commits = password, None, {}

    def push(self, folders):
        """A new commit. `folders` holds the objects of each folder that changes."""
        commit = "%040x" % (len(self.commits) + 0xabc000)
        self.commits[commit] = dict(self.commits.get(self.head, {}), **folders)
        self.head = commit
        return commit


class Argo:
    def __init__(self, cluster):
        self.cluster, self.repositories = cluster, {}
        # What goes wrong: syncs that fail first, the health per application, and whether the ignored fields count.
        self.failing, self.health, self.ignores, self.stopped = {}, {}, True, False
        # Applications that it does not come to for now, and the error of each one that has one at the head of its branch.
        self.asleep, self.broken = set(), {}
        self.syncs = []

    def work(self):
        found = [one for one in self.cluster.objects.values() if one["kind"] == "Application"]
        for one in [] if self.stopped else sorted(found, key=lambda one: one["metadata"]["name"] != "root"):
            now = self.cluster.objects.get(self.cluster.path(one))
            if now and one["metadata"]["name"] not in self.asleep:
                self.look(now)

    def look(self, one):
        name, spec = one["metadata"]["name"], copy.deepcopy(one["spec"])
        status = copy.deepcopy(one.get("status") or {})
        # It looks at a branch every few minutes, not at once: only a new source or the annotation makes it look now.
        seen = status.get("sync", {})
        known = seen.get("revision") if seen.get("comparedTo", {}).get("source") == spec["source"] else None
        try:
            commit, targets = self.render(spec, None if REFRESH in one["metadata"].get("annotations", {}) else known)
        except ValueError as error:
            status["conditions"] = [{"type": "ComparisonError", "message": str(error)}]
            status["sync"] = {"status": "Unknown", "comparedTo": {"source": spec["source"]}}
            return self.save(one, status)
        status["conditions"] = []
        status["resources"] = [self.compare(one, target) for target in targets]
        mine = {self.cluster.path(target) for target in targets}
        for path, live in self.cluster.objects.items():
            if (live["metadata"].get("annotations") or {}).get(TRACKING, "").startswith(name + ":") and path not in mine:
                status["resources"].append(dict(self.entry(live), status="OutOfSync", requiresPruning=True))
        synced = all(found["status"] == "Synced" for found in status["resources"])
        status["sync"] = {"status": "Synced" if synced else "OutOfSync", "revision": commit,
                          "comparedTo": {"source": spec["source"], "ignoreDifferences": spec.get("ignoreDifferences")}}
        status["health"] = {"status": self.health.get(name, "Healthy")}
        if name in self.broken and commit != spec["source"]["targetRevision"]:
            status["conditions"] = [{"type": self.broken[name], "message": "an example"}]
        status["sourceType"] = "Kustomize"
        self.save(one, status)
        differ = [found for found in status["resources"] if found["status"] != "Synced" and not found.get("requiresPruning")]
        if not differ or "automated" not in spec["syncPolicy"]:
            return None
        self.syncs.append((name, commit))
        if self.failing.get(name):
            self.failing[name] -= 1
            one["status"]["operationState"] = {"phase": "Running", "message": "one or more objects failed to apply, retrying"}
            return None
        for target in targets:
            self.cluster.serverside(self.tracked(name, spec, target), MANAGER)
        one["status"]["operationState"] = {"phase": "Succeeded", "message": "ok", "syncResult": {"revision": commit}}
        return self.look(one)

    def save(self, one, status):
        one["status"] = status
        one["metadata"].get("annotations", {}).pop(REFRESH, None)
        self.cluster.count += 1
        one["metadata"]["resourceVersion"] = str(self.cluster.count)

    def render(self, spec, known=None):
        source = spec["source"]
        project = self.cluster.objects.get("/apis/%s/namespaces/%s/appprojects/%s" % (API, SPACE, spec["project"]))
        if not project or source["repoURL"] not in project["spec"]["sourceRepos"]:
            raise ValueError("application repo %s is not permitted in project" % source["repoURL"])
        repository = self.repositories[source["repoURL"]]
        logins = [{key: base64.b64decode(value).decode() for key, value in one["data"].items()}
                  for one in self.cluster.objects.values() if one["kind"] == "Secret" and
                  (one["metadata"].get("labels") or {}).get("argocd.argoproj.io/secret-type") == "repository"]
        if not any(login == {"type": "git", "url": source["repoURL"], "username": "git", "password": repository.password} for login in logins):
            raise ValueError("failed to list refs: authentication required")
        commit = known or (repository.head if source["targetRevision"] == "main" else source["targetRevision"])
        if source["path"] not in repository.commits.get(commit, {}):
            raise ValueError("%s: app path does not exist" % source["path"])
        found = list(repository.commits[commit][source["path"]])
        if source.get("directory", {}).get("include") != "*.yaml":
            # Here are the files of a folder with other endings that Argo CD reads too, such as `.yml`.
            found += repository.commits[commit].get(source["path"] + " in other files", [])
        return commit, found

    def entry(self, one):
        group = one["apiVersion"].rpartition("/")[0]
        found = {"kind": one["kind"], "name": one["metadata"]["name"], "version": one["apiVersion"].rpartition("/")[2]}
        if group:
            found["group"] = group
        if one["metadata"].get("namespace"):
            found["namespace"] = one["metadata"]["namespace"]
        return found

    def tracked(self, name, spec, target):
        target = copy.deepcopy(target)
        if target["kind"] == "CustomResourceDefinition":
            return target  # Argo CD never marks one (seen with 3.3.2 and 3.5.13).
        namespace = target["metadata"].get("namespace", spec["destination"].get("namespace", ""))
        target["metadata"].setdefault("annotations", {})[TRACKING] = "%s:%s/%s:%s/%s" % (
            name, target["apiVersion"].rpartition("/")[0], target["kind"], namespace, target["metadata"]["name"])
        return target

    def compare(self, one, target):
        name, spec = one["metadata"]["name"], one["spec"]
        found = self.entry(target)
        project = self.cluster.objects["/apis/%s/namespaces/%s/appprojects/%s" % (API, SPACE, spec["project"])]["spec"]
        kinds = project["namespaceResourceWhitelist"] if "namespace" in found else project["clusterResourceWhitelist"]
        if not any(kind in ({"group": "*", "kind": "*"}, {"group": found.get("group", ""), "kind": found["kind"]}) for kind in kinds):
            return dict(found, status="Unknown")
        live = self.cluster.objects.get(self.cluster.path(target))
        if live is None:
            return dict(found, status="OutOfSync", health={"status": "Missing"})
        planned = self.cluster.serverside(self.tracked(name, spec, target), MANAGER, dry=True)
        texts = [self.normal(side, spec.get("ignoreDifferences") or []) for side in (live, planned)]
        return dict(found, status="Synced" if texts[0] == texts[1] else "OutOfSync")

    def normal(self, one, ignored):
        one = copy.deepcopy(one)
        for name in ("managedFields", "resourceVersion", "generation"):
            one["metadata"].pop(name, None)
        one.pop("status", None)
        for item in ignored if self.ignores else []:
            assert (item["group"], item["kind"]) == ("*", "*")
            for pointer in item["jsonPointers"]:
                _, parent, field, key = pointer.split("/")
                # Like a JSON patch: the map stays, also when it is empty now.
                one[parent].get(field, {}).pop(key.replace("~1", "/"), None)
            for expression in item.get("jqPathExpressions", []):
                parent, field = expression.split(" | ")[0].strip(".").split(".")
                assert expression == ".%s.%s | select(length == 0)" % (parent, field)
                if not one[parent].get(field):
                    one[parent].pop(field, None)
        return json.dumps(one, sort_keys=True)
