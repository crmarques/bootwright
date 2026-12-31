"""The objects of Argo CD as data: how they look, and what their status says. Nothing here talks to a cluster."""

import base64
import copy
import json
import re

from bootwright import kube

API = "argoproj.io/v1alpha1"
OWN_CLUSTER = "https://kubernetes.default.svc"
# The name with which Argo CD writes fields: `fieldManager` of the implementation.
MANAGER = "argocd-controller"
ROOT = "root"
# A backup of the cluster leaves out what has the first label. The root of a group belongs to the member that takes over
# (ARGOCD-34).
STAYS = {"velero.io/exclude-from-backup": "true"}
MOVES = {"cluster.open-cluster-management.io/backup": "cluster-activation"}
CRD = "CustomResourceDefinition"
TRACKING = "argocd.argoproj.io/tracking-id"
REFRESH = "argocd.argoproj.io/refresh"
# With this finalizer, the deletion of an Application deletes everything that it applied.
CASCADE = "resources-finalizer.argocd.argoproj.io"

# What a held Application does not count: the mark that Argo CD would set, and the label that it would take away.
# Argo CD compares the JSON text of both sides. A map that held only the mark is `{}` on one side and missing on the
# other, so the two expressions remove an empty one. They run after the pointers.
MARKS = {
    "group": "*",
    "kind": "*",
    "jsonPointers": ["/metadata/annotations/" + TRACKING.replace("/", "~1"),
                     "/metadata/labels/" + kube.OWNER.replace("/", "~1")],
    "jqPathExpressions": [".metadata.annotations | select(length == 0)", ".metadata.labels | select(length == 0)"],
}


# What the folder of a root says about itself (ARGOCD-11).
ABOUT = """\
# Applications of `%s`

Argo CD applies each file `*.yaml` that is directly in this folder. Keep this file: Git
has no empty folders, and without the folder Argo CD reports an error for `%s`.
"""


def engine_file(wanted, repository, namespace, cascade=False):
    """The final form of an Application (ARGOCD-8). With `cascade`, one of a group takes its content off a member when it goes
    with its root (ARGOCD-22)."""
    one = _application(wanted["name"], namespace, "content-" + repository["name"], repository, wanted["path"],
                       wanted.get("namespace"), wanted["selfHeal"], wanted["prune"])
    if "group" in wanted and cascade:
        one["metadata"]["finalizers"] = [CASCADE]
    return one


def placed(inputs):
    """Whether something else places the root of the group (GROUPS-13)."""
    return bool(inputs.get("group", {}).get("placed"))


def roots(inputs, live=None):
    """The folder that each root reads, by the name of the root (ARGOCD-11). `live` has the Applications of the cluster by
    name: a root of the group can be there with the name of another member, and its project tells it (ARGOCD-35)."""
    names = {ROOT: inputs["cluster"]["name"]}
    if "group" in inputs:
        project = limits_name(inputs["group"]["name"])
        there = sorted(name for name, one in (live or {}).items() if one["spec"]["project"] == project)
        names[there[0] if there else "%s-%s" % (project, inputs["cluster"]["name"])] = inputs["group"]["name"]
    return names


def limits_name(group):
    """The project of the root of a group."""
    return "%s-%s" % (ROOT, group)


def root(name, folder, repository, namespace):
    """The Application that applies the engine files of a cluster, or of a group (ARGOCD-11)."""
    project = ROOT if name == ROOT else limits_name(folder)
    one = _application(name, namespace, project, repository, "clusters/" + folder, namespace, True, False)
    one["metadata"]["labels"] = _labels(name)
    # With `directory`, Argo CD applies the files as they are, also next to a `kustomization.yaml`.
    one["spec"]["source"]["directory"] = {"include": "*.yaml"}
    return one


def _labels(name):
    return dict(MOVES if name.startswith(ROOT + "-") else STAYS)


def from_git(name, file):
    """The inputs of an application that only its engine file describes (ENGINE-78)."""
    found = {"name": name, "file": file, "repository": str(kube.field(file, "spec.project")).partition("content-")[2],
             "path": kube.field(file, "spec.source.path") or "", "selfHeal": True, "prune": False}
    namespace = kube.field(file, "spec.destination.namespace")
    return dict(found, namespace=namespace) if namespace else found


def _application(name, namespace, project, repository, path, target_namespace, self_heal, prune):
    destination = {"server": OWN_CLUSTER}
    if target_namespace:
        destination["namespace"] = target_namespace
    return {
        "apiVersion": API,
        "kind": "Application",
        "metadata": {
            "name": name,
            "namespace": namespace,
            "labels": dict(STAYS),
            "annotations": {"argocd.argoproj.io/compare-options": "ServerSideDiff=true"},
        },
        "spec": {
            "project": project,
            "source": {"repoURL": repository["url"], "path": path, "targetRevision": repository["branch"]},
            "destination": destination,
            "syncPolicy": {
                "automated": {"selfHeal": self_heal, "prune": prune},
                "syncOptions": ["ServerSideApply=true", "FailOnSharedResource=true"],
                "retry": {"limit": -1, "refresh": True, "backoff": {"duration": "30s", "factor": 2, "maxDuration": "10m"}},
            },
        },
    }


def held(file, commit):
    """The form that only compares, at one commit (ARGOCD-25)."""
    one = copy.deepcopy(file)
    one["metadata"].pop("finalizers", None)
    one["spec"]["syncPolicy"].pop("automated", None)
    one["spec"]["source"]["targetRevision"] = commit
    one["spec"]["ignoreDifferences"] = [MARKS]
    return one


def login(repository, namespace, password):
    """The Secret with which Argo CD reads one repository (ARGOCD-12)."""
    data = {"type": "git", "url": repository["url"], "username": repository["login"]["username"], "password": password}
    return {
        "apiVersion": "v1",
        "kind": "Secret",
        "metadata": {
            "name": "repository-" + repository["name"],
            "namespace": namespace,
            "labels": dict(STAYS, **{"argocd.argoproj.io/secret-type": "repository"}),
        },
        "type": "Opaque",
        "data": {key: base64.b64encode(value.encode("utf-8")).decode("ascii") for key, value in data.items()},
    }


def limits(repository, namespace):
    """The AppProject of one content repository (ARGOCD-10)."""
    name, access, everything = "content-" + repository["name"], repository["access"], [{"group": "*", "kind": "*"}]
    if access.get("admin"):
        return _project(name, STAYS, repository, namespace, ["*"], everything, everything)
    kinds = [{"group": api_group(one["group"]), "kind": one["kind"]} for one in access["kinds"]]
    return _project(name, STAYS, repository, namespace, access["namespaces"], [], kinds)


def limits_of_root(name, folder, repository, namespace):
    """The AppProject of a root (ARGOCD-11)."""
    return _project(ROOT if name == ROOT else limits_name(folder), _labels(name), repository, namespace, [namespace], [],
                    [{"group": "argoproj.io", "kind": "Application"}])


def _project(name, labels, repository, namespace, namespaces, cluster_kinds, kinds):
    return {
        "apiVersion": API,
        "kind": "AppProject",
        "metadata": {"name": name, "namespace": namespace, "labels": dict(labels)},
        "spec": {
            "sourceRepos": [repository["url"]],
            "destinations": [{"server": OWN_CLUSTER, "namespace": one} for one in namespaces],
            "clusterResourceWhitelist": cluster_kinds,
            "namespaceResourceWhitelist": kinds,
        },
    }


def api_group(name):
    """`core` in the input is the group without a name."""
    return "" if name == "core" else name


def tracking(application, one, target_namespace):
    """The mark that Argo CD sets on an object. One without a namespace has that of the destination in it."""
    group = one["apiVersion"].rpartition("/")[0]
    namespace = one["metadata"].get("namespace") or target_namespace or ""
    return "%s:%s/%s:%s/%s" % (application, group, one["kind"], namespace, one["metadata"]["name"])


def taken(live, application, target_namespace):
    """Whether an object of the cluster shows that this application applied it. Argo CD sets its mark on each object but
    a CRD. There the writer of the fields shows that an Argo CD did it, but not for which application."""
    if live["kind"] == CRD:
        writers = [(one.get("manager"), one.get("operation")) for one in live["metadata"].get("managedFields") or []]
        return kube.OWNER not in (live["metadata"].get("labels") or {}) and (MANAGER, "Apply") in writers
    return annotation(live, TRACKING) == tracking(application, live, target_namespace)


def automatic(one):
    """Whether an Application syncs by itself."""
    automated = kube.field(one, "spec.syncPolicy.automated")
    return automated is not None and automated.get("enabled") is not False


def annotation(one, name):
    return (one["metadata"].get("annotations") or {}).get(name)


def errors(one):
    """The conditions of an Application that are errors, each as one text."""
    conditions = kube.field(one, "status.conditions") or []
    return ["%s: %s" % (found["type"], found.get("message", "")) for found in conditions if found["type"].endswith("Error")]


def unreadable(one):
    """The errors that mean that Argo CD knows nothing about an Application. Another one is of a sync that failed."""
    return [found for found in errors(one) if found.startswith(("ComparisonError", "InvalidSpecError"))]


def fresh(one):
    """Whether the status of an Application is about its source of now."""
    source = kube.field(one, "status.sync.comparedTo.source") or {}
    return all(source.get(name) == one["spec"]["source"].get(name) for name in ("repoURL", "path", "targetRevision"))


def compared(one, commit):
    """Whether Argo CD has compared its source of now at this commit (ARGOCD-27)."""
    sync = kube.field(one, "status.sync") or {}
    return sync.get("status") in ("Synced", "OutOfSync") and sync.get("revision") == commit and fresh(one)


def trouble(one):
    """Why an Application is not in sync and healthy, as a list of texts."""
    found = errors(one)
    for name, path, good in (("sync", "status.sync.status", "Synced"), ("health", "status.health.status", "Healthy")):
        value = kube.field(one, path)
        if value != good:
            found.append("%s is %s" % (name, value or "not known yet"))
    return found


def text(one):
    """An engine file as YAML, in the layout of the platform repositories."""
    return "\n".join(_lines(one, "")) + "\n"


def _lines(fields, indent):
    lines, after_block = [], False
    for number, (name, value) in enumerate(fields.items()):
        block = isinstance(value, (dict, list))
        if number and (block or after_block) and (indent or name != "metadata"):
            lines.append("")
        after_block = block
        if isinstance(value, dict):
            lines += ["%s%s:" % (indent, name)] + _lines(value, indent + "  ")
        elif isinstance(value, list):
            lines += ["%s%s:" % (indent, name)] + ["%s  - %s" % (indent, _scalar(item)) for item in value]
        else:
            lines.append("%s%s: %s" % (indent, name, _scalar(value)))
    return lines


def _scalar(value):
    # A text that YAML could read as something else, such as the branch `1.0` or `on`, gets quotes.
    plain = isinstance(value, str) and re.fullmatch(r"[A-Za-z_]([A-Za-z0-9_./:=@+-]*[A-Za-z0-9_/=])?|[0-9]+[smh]", value)
    if plain and value.lower() not in ("null", "true", "false", "yes", "no", "on", "off", "y", "n"):
        return value
    return json.dumps(value)
