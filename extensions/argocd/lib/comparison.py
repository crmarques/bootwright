"""Names each difference between what Argo CD would do and what Bootwright did (ENGINE-67)."""

import functools
import json

from bootwright import kube, run
from bootwright.call import Failure

from lib import applications

# What the API server or a controller keeps in an object, and nobody applies.
KEPT_BY_THE_CLUSTER = ("managedFields", "resourceVersion", "generation", "creationTimestamp", "uid")
# What people may change in an engine file in Git. A held Application has neither the first two nor the last.
FREE = ("spec.syncPolicy.automated.selfHeal", "spec.syncPolicy.automated.prune", "spec.syncPolicy.retry",
        "spec.ignoreDifferences")


def prepared(call):
    """The applications of the inputs, each with these: `own`, the engine file as `render` gives it. `file`, the one of
    the branch where there is one. `wrong`, what is not good in it. `commit` and `access` of its repository. `only_git`,
    whether no run has it (ENGINE-78)."""
    repositories = {one["name"]: one for one in call.inputs["repositories"] if not one["engine"]}
    commits, found = call.inputs.get("commits", {}), []
    for one in call.inputs["applications"]:
        if one["name"] in applications.roots(call.inputs):
            raise Failure("argocd.invalid", "An application cannot have the name `%s`: a root of Argo CD has it." % one["name"])
        only_git = "path" not in one
        if only_git:
            one = applications.from_git(one["name"], one["file"])
        one = dict(one, only_git=only_git)
        repository = repositories.get(one["repository"])
        if repository:
            own = applications.engine_file(one, repository, call.inputs["namespace"], applications.placed(call.inputs))
            file = one.get("file", own)
            found.append(dict(one, own=own, file=file, access=repository.get("access"), commit=commits.get(repository["name"]),
                              wrong=of_the_file(one["name"], file, own, only_git)))
        else:
            text = "The project in its engine file, `%s`, belongs to no repository of this cluster."
            found.append(dict(one, wrong=[{"application": one["name"],
                                           "message": text % kube.field(one["file"], "spec.project")}]))
    return found


def of_the_root(root, wanted):
    """What in the root that something else placed is not as it must be, as a list of texts (ARGOCD-30). A controller that reads it
    into its own types writes it without `prune: false`, and with an empty `jsonnet`. Both say the same as no field."""
    return ["it has %s as `spec.%s`, not %s" % (json.dumps(now), path, json.dumps(own))
            for path, now, own in _fields(root["spec"], wanted["spec"], "") if now or own]


def of_the_file(name, file, wanted, only_git):
    """What in an engine file from Git is not as `render` gives it (ARGOCD-33). Such a file is never placed. In one of
    an application that only Git has, people can have switched the sync off."""
    found = []
    for path, git, own in _fields(file, wanted, ""):
        if path.startswith(FREE) or only_git and git is None and path == "spec.syncPolicy.automated":
            continue
        if own is None:
            text = "has the field `%s`, which Bootwright does not know" % path
        elif git is None:
            text = "lacks the field `%s`" % path
        else:
            text = "has %.200s as `%s`, not %.200s" % (json.dumps(git), path, json.dumps(own))
        found.append({"application": name, "message": "Its engine file in Git %s." % text})
    return found


def differences(cluster, wanted, application, access):
    """`wanted` is the application of the inputs, `application` the held one with its status.

    A difference has `application`, `object` and `message`. One of a field also has `path`, and the value on the
    `cluster` and in `git`. Where the field is not there, its value is left out.
    """
    applied = {_key(one): one for one in wanted.get("objects") or []}
    may_be_there = {_key(dict(one, metadata=one)) for one in wanted.get("existing") or []}
    rendered = {_key(_named(one)): one for one in kube.field(application, "status.resources") or []}
    every = {**{key: _named(one) for key, one in rendered.items()}, **applied}
    found_live = dict(zip(every, run.each(lambda one: live(cluster, one), every.values())))
    namespace = kube.field(application, "spec.destination.namespace")
    renderer = functools.lru_cache(None)(lambda: _renderer(cluster, application))
    found = []

    def add(key, message, **field):
        found.append(dict(application=wanted["name"], object=_text(key), message=message, **field))

    for key, one in rendered.items():
        now = found_live[key]
        if one.get("requiresPruning"):
            add(key, "Argo CD would delete it: the repository does not have it.")
        elif not _allowed(access, key) or one.get("status") == "Unknown":
            add(key, "It is outside of the limits of its repository.")
        elif key not in applied:
            if now is None and "objects" in wanted:
                add(key, "Argo CD would create it, and Bootwright did not apply it.")
            elif now and key not in may_be_there and not _was_ours(now, one, wanted["name"], namespace):
                add(key, "It is on the cluster already, and nothing shows that this application applied it.")
        elif now is None:
            add(key, "It is gone from the cluster, and Argo CD would create it again.")
        elif now["metadata"]["uid"] != applied[key]["metadata"]["uid"] and not _was_ours(now, one, wanted["name"], namespace):
            # Argo CD does not see this when the content is the same. It would take over an object of somebody else.
            add(key, "Somebody replaced it since Bootwright applied it: it has another UID.")
        elif one.get("status") != "Synced":
            for message, field in _changes(cluster, renderer, applied[key], now):
                add(key, message, **field)
    for key in sorted(set(applied) - set(rendered)):
        # One that went away in Git and on the cluster since is no difference.
        if found_live[key]:
            add(key, "Bootwright applied it, and Argo CD does not have it.")
    return found


def _was_ours(now, entry, application, namespace):
    """Whether an earlier life of this engine applied an object for this application."""
    # No mark shows the application of a CRD. So it counts only when Argo CD would not change it now.
    return applications.taken(now, application, namespace) and (now["kind"] != applications.CRD or entry["status"] == "Synced")


def _named(entry):
    """An entry of `status.resources` in the form of an object."""
    version = "/".join(part for part in (entry.get("group"), entry["version"]) if part)
    return {"apiVersion": version, "kind": entry["kind"],
            "metadata": {"name": entry["name"], "namespace": entry.get("namespace")}}


def _key(one):
    metadata = one["metadata"]
    return one["apiVersion"].rpartition("/")[0], one["kind"], metadata.get("namespace") or "", metadata["name"]


def name(one):
    """An object as the operator reads it."""
    return _text(_key(one))


def renders(application, one):
    """Whether an Application has this object now."""
    return _key(one) in [_key(_named(entry)) for entry in kube.field(application, "status.resources") or []]


def _text(key):
    _, kind, namespace, name = key
    return "%s %s%s" % (kind, namespace + "/" if namespace else "", name)


def _allowed(access, key):
    group, kind, namespace, _ = key
    if access.get("admin"):
        return True
    return namespace in access["namespaces"] and any(
        (applications.api_group(one["group"]), one["kind"]) == (group, kind) for one in access["kinds"])


def live(cluster, one):
    """The object of the cluster that Bootwright applied as `one`, or `None`."""
    return cluster.get(one["apiVersion"], one["kind"], one["metadata"]["name"], one["metadata"].get("namespace"))


def _changes(cluster, renderer, one, now):
    """Why Argo CD calls an object `OutOfSync`. It does not say it, so the cluster is asked what the content of
    Bootwright would change now (ARGOCD-29)."""
    content = dict(one, metadata={name: value for name, value in one["metadata"].items() if name != "uid"})
    try:
        planned = json.loads(cluster.command(
            ["apply", "--server-side", "--dry-run=server", "--force-conflicts",
             "--field-manager=" + applications.MANAGER, "-f", "-", "-o", "json"], input=json.dumps(content)))
    except kube.Refused as error:
        return [("The cluster would refuse it. " + error.message, {})]
    changed = [("The field `%s` differs." % path, dict({"path": path}, **{
        side: value for side, value in (("cluster", before), ("git", after)) if value is not None}))
               for path, before, after in _fields(_applied_part(now), _applied_part(planned), "")]
    return changed or [("Argo CD would change it, but the content of Bootwright would not. %s renders it in another way, "
                        "or it counts the marks." % renderer(), {})]


def _applied_part(one):
    """An object without its status, without what the cluster keeps in it, and without the two marks."""
    metadata = {name: value for name, value in one["metadata"].items() if name not in KEPT_BY_THE_CLUSTER}
    for name, mark in (("labels", kube.OWNER), ("annotations", applications.TRACKING)):
        rest = {key: value for key, value in (metadata.pop(name, None) or {}).items() if key != mark}
        if rest:
            metadata[name] = rest
    return dict({name: value for name, value in one.items() if name != "status"}, metadata=metadata)


def _fields(before, after, path):
    """Each field that differs: its path and both values. `None` stands for a field that is not there."""
    if isinstance(before, dict) and isinstance(after, dict):
        for name in sorted(set(before) | set(after)):
            step = '["%s"]' % name if "." in name or "/" in name else "." * bool(path) + name
            yield from _fields(before.get(name), after.get(name), path + step)
    elif isinstance(before, list) and isinstance(after, list) and len(before) == len(after):
        for number, (one, other) in enumerate(zip(before, after)):
            yield from _fields(one, other, "%s[%d]" % (path, number))
    elif before != after:
        yield path, before, after


def _renderer(cluster, application):
    """Argo CD and the tool with which it rendered, each with its version, for a message."""
    text = "Argo CD " + _version(cluster, application, "argocd", "version", "--client", "--short")
    kind = kube.field(application, "status.sourceType")
    if kind == "Helm":
        return text + " with Helm " + _version(cluster, application, "helm", "version", "--short")
    if kind == "Kustomize":
        return text + " with Kustomize " + _version(cluster, application, "kustomize", "version")
    return text


def _version(cluster, application, *command):
    namespace = application["metadata"]["namespace"]
    try:
        server = cluster.list("apps/v1", "Deployment", namespace, {"app.kubernetes.io/component": "repo-server"})[0]
        return cluster.command(
            ["exec", "-n", namespace, "deployment/" + server["metadata"]["name"], "--", *command]).split()[-1]
    except (Failure, IndexError) as error:
        # Only evidence for the operator: the difference stands without it.
        run.log("argocd", "no version of %s: %s" % (command[0], error))
        return "of an unknown version"
