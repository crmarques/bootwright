"""Argo CD as the engine of one cluster (`specs/extensions/argocd/argocd.md`).

It has a root for the folder of the cluster. On the primary of a group, it has one for the folder of the group too. When
something else places this one, the engine only waits for it.

`create` gives Argo CD its limits, its logins for the content, and each Application in a held form: it compares at the
pushed commit and cannot change anything. `compare` reads what Argo CD found. `activate` places the login for the engine
files and makes the root, which gives each Application its final form from Git. From then on the Applications belong to the
root, and nothing here writes them again.
"""

import copy
import json
import time

from bootwright import kube, run, wait
from bootwright.call import Failure

from lib import applications, comparison
from lib.applications import API, MANAGER, REFRESH, ROOT, TRACKING
from lib.byhand import runbook  # noqa: F401

EVERY = 5  # seconds between two looks at Argo CD
LOOK_AGAIN = 30  # seconds until Argo CD is asked again after an error, so that a Git server does not lock its login
PATIENCE = 300  # seconds that an error may stay: Argo CD needs some time to see a new login or authority
RESERVE = 60  # seconds before the deadline at which `activate` stops to wait, to say what is missing
VERBS = ("get", "list", "watch", "create", "update", "patch", "delete")
KINDS = ((API, "AppProject"), ("v1", "Secret"))


def validate(call):
    roots = [ROOT] + ["%s-%s" % (applications.limits_name(one["metadata"]["name"]), member) for name, one in sorted(call.objects.items())
                      if name.startswith("ClusterGroup/") for member in one["spec"]["clusterRefs"]]
    for name, one in sorted(call.objects.items()):
        if name.startswith("GitRepository/"):
            for number, item in enumerate((one["spec"].get("access") or {}).get("kinds") or []):
                if item["group"] == "argoproj.io":
                    call.finding("spec.access.kinds[%d].group" % number,
                                 "content with objects of Argo CD could give itself more rights", "argocd.invalid", name)
        if name.startswith("AddonBinding/") and one["spec"].get("gitOps"):
            for root in roots:
                # Only the application of the operator's own content has the plain name of its binding. Any other name
                # begins with that of the add-on, and ends with a step that nobody knows here.
                if one["metadata"]["name"] == root if one["spec"]["gitOps"].get("path") else root.startswith(one["spec"]["addon"] + "-"):
                    call.finding("metadata.name", "its application could be called `%s`, as a root application of Argo CD" % root,
                                 "argocd.invalid", name)


def render(call):
    # That of an application that only Git has is there already (ENGINE-78).
    ours = {one["name"] for one in call.inputs["applications"] if "path" in one}
    files = {"clusters/%s/%s.yaml" % (one.get("group", call.inputs["cluster"]["name"]), one["name"]): applications.text(one["own"])
             for one in comparison.prepared(call) if one["name"] in ours}
    # A folder without an application needs a file too: Git has no empty folders, and a root cannot end without its folder.
    return {"files": dict(files, **{"clusters/%s/README.md" % of: applications.ABOUT % (of, of) for of in applications.roots(call.inputs).values()})}


def create(call):
    cluster, namespace = _cluster(call)
    live = _own_applications(call, cluster, namespace)
    repositories = call.inputs["repositories"]
    held = {one["name"]: applications.held(one["file"], one["commit"]) for one in comparison.prepared(call)
            if not one["wrong"] and not _kept(live, one["name"])}
    _prove_rights(cluster, namespace, repositories)
    call.step("Places the logins and the limits of Argo CD")
    cluster.apply([applications.login(one, namespace, _password(one)) for one in repositories if not one["engine"]]
                  + [applications.limits(one, namespace) for one in repositories if one.get("access")])
    for name, owner in _written(call, cluster, live).items():
        owner.apply([applications.limits_of_root(name, applications.roots(call.inputs, live)[name], _engine(call), namespace)])
    call.step("Creates %d Applications that only compare" % len(held))
    cluster.apply(list(held.values()), field_manager=MANAGER)
    _wait_until_compared(call, cluster, namespace, held)


def compare(call):
    cluster, namespace = _cluster(call)
    return {"differences": _differences(call, cluster, namespace)}


def activate(call):
    cluster, namespace = _cluster(call)
    found = _differences(call, cluster, namespace)
    if found:
        raise Failure("handover.differs", "%d differences are left, the first in %s of `%s`: %s" % (
            len(found), found[0].get("object", "the engine file"), found[0]["application"], found[0]["message"]),
            json.dumps(found, indent=1))
    prepared, live = comparison.prepared(call), _own_applications(call, cluster, namespace)
    objects = _with_uids(cluster, prepared)
    # Not before: a root that is there already could apply what nobody has compared (ENGINE-24).
    cluster.apply([applications.login(_engine(call), namespace, _password(_engine(call)))])
    roots = {name: applications.root(name, folder, _engine(call), namespace) for name, folder in applications.roots(call.inputs, live).items()}
    for name, owner in _written(call, cluster, live).items():
        call.step("Creates the root application `%s`" % name)
        owner.apply([roots[name]], field_manager=MANAGER)
    _wait_until_ready(call, cluster, namespace, roots, prepared, objects)


def read(call):
    cluster, namespace = _cluster(call)
    live, more = _applications(call, cluster, namespace), {}
    roots = _roots(call, cluster, live)
    if "group" in call.inputs:
        more["group"] = sorted(name for name, one in live.items()
                               if one["ours"] and (name in roots and name != ROOT or one["root"] not in (None, ROOT)))
        more["leaving"] = [name for name in more["group"] if live[name]["metadata"].get("deletionTimestamp")]
    names = [*roots] + [one["name"] for one in call.inputs["applications"]]
    foreign = [name for name in names if name in live and not live[name]["ours"]]
    if foreign:
        return call.answer("foreign", "The Application `%s` in `%s` is there and does not belong to %s." % (
            foreign[0], namespace, call.unit), **more)
    if not any(name in live for name in names) and not any(_marked(owner, namespace) for owner in roots.values()):
        return call.answer("absent", **more)
    only_git = {one["name"] for one in call.inputs["applications"] if "path" not in one}
    problems, commits = [], {}
    for name in names:
        one = live.get(name)
        if one is None:
            problems.append("`%s` does not exist" % name)
        elif name not in only_git and not applications.automatic(one) or name not in roots and not one["tracked"]:
            problems.append("`%s` only compares" % name)
        else:
            trouble = applications.unreadable(one) if name in only_git else applications.trouble(one)
            problems += ["`%s`: %s" % (name, ", ".join(trouble))] if trouble else []
    # The mark of Bootwright is gone from what Argo CD took over. So its own mark says for whom it did it (CONTEXT-21).
    problems = problems or _not_taken_over(cluster, live, [
        (one["name"], found, None) for one in call.inputs["applications"] for found in one.get("objects") or []])
    if problems:
        return call.answer("partial", "Argo CD does not keep everything yet. " + "; ".join(problems), **more)
    for name in sorted(names[len(roots):], key=lambda name: name in only_git):  # those of a run are surely in sync
        revision = kube.field(live[name], "status.sync.revision")
        if revision:
            commits.setdefault(live[name]["spec"]["project"].partition("content-")[2], revision)
    return call.answer("present", commits=commits, **more)


def remove(call):
    cluster, namespace = _cluster(call)
    ours = _removable(call, cluster, namespace)
    roots = _roots(call, cluster, ours)
    for name in roots:
        if name in ours:
            call.step("Removes the root application `%s`" % name)
            cluster.delete(ours[name])
    # Now nothing brings an Application back. Look again: a root may have changed one until its end.
    rest = _removable(call, cluster, namespace)
    call.step("Removes %d Applications, the limits and the logins" % len(rest))
    if rest:
        call.note("This removes the Applications, and not what Argo CD applied for them: `%s`." % "`, `".join(sorted(rest)))
    run.each(cluster.delete, rest.values())
    for version, kind in KINDS:
        run.each(cluster.delete, [one for owner in roots.values() for one in _marked(owner, namespace, version, kind)])


def _cluster(call):
    return kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), call.inputs["namespace"]


def _roots(call, cluster, live):
    """The names of our roots, each with the cluster as the owner of its mark sees it. The root of a group and its project
    have the mark of the group (ARGOCD-35)."""
    owners = {name: copy.copy(cluster) for name in applications.roots(call.inputs, live)}
    for name, owner in owners.items():
        if name != ROOT:
            owner.owner = kube.owner(call.inputs["group"]["mark"])
    return owners


def _written(call, cluster, live):
    """The roots that this unit writes: not that of a group when something else places it (GROUPS-13)."""
    return {name: owner for name, owner in _roots(call, cluster, live).items() if name == ROOT or not applications.placed(call.inputs)}


def _engine(call):
    return next(one for one in call.inputs["repositories"] if one["engine"])


def _password(repository):
    with open(repository["login"]["password"], encoding="utf-8", newline="") as stream:
        return stream.read()


def _applications(call, cluster, namespace):
    """Every Application of the namespace by name. `root` is the name of the root of ours that applied it. `ours` says
    whether it belongs to this unit, `tracked` whether it is ours because our root applies it: then our mark is gone."""
    live, group = {one["metadata"]["name"]: one for one in cluster.list(API, "Application", namespace)}, call.inputs.get("group")
    roots = _roots(call, cluster, live)

    def ours(name, one):
        return roots.get(name, cluster).owned(one) or name in roots and name != ROOT and applications.placed(call.inputs)

    for name, one in live.items():
        root = (applications.annotation(one, TRACKING) or "").partition(":")[0]
        if applications.annotation(one, TRACKING) != applications.tracking(root, one, namespace) or root != ROOT and not (
                group and root.startswith(applications.limits_name(group["name"]) + "-")):  # a cluster is in one group only
            root = None
        one["root"] = root
        one["tracked"] = root is not None and (ours(root, live[root]) if root in live else _in_our_project(cluster, one, namespace))
        one["ours"] = ours(name, one) or one["tracked"]
    return live


def _own_applications(call, cluster, namespace):
    """The same, but it fails when one of the names that this unit needs belongs to somebody else."""
    live = _applications(call, cluster, namespace)
    for name in [*applications.roots(call.inputs, live)] + [one["name"] for one in call.inputs["applications"]]:
        if name in live and not live[name]["ours"]:
            raise Failure("safety.foreign", "The Application `%s` in `%s` is there already and does not belong to %s." % (
                name, namespace, call.unit))
    return live


def _in_our_project(cluster, one, namespace):
    """The proof for an Application of a root when `remove` has deleted the root already."""
    project = cluster.get(API, "AppProject", one["spec"]["project"], namespace)
    return project is not None and cluster.owned(project)


def _kept(live, name):
    """Whether Argo CD keeps an Application already. Then it is not held, changed or compared again (ENGINE-71)."""
    return name in live and (live[name]["tracked"] or applications.automatic(live[name]))


def _marked(cluster, namespace, *only):
    return [one for version, kind in ([only] if only else KINDS)
            for one in cluster.list(version, kind, namespace, {kube.OWNER: cluster.owner})]


def _removable(call, cluster, namespace):
    """Our Applications, when the deletion of none of them would delete what it applied (ARGOCD-17)."""
    ours = {name: one for name, one in _applications(call, cluster, namespace).items() if one["ours"]}
    for name, one in sorted(ours.items()):
        if any(found.startswith(applications.CASCADE) for found in one["metadata"].get("finalizers") or []):
            raise Failure("argocd.cascade", "The Application `%s` in `%s` has the finalizer `%s`: its deletion would delete "
                          "everything that it applied. Nothing more was removed." % (name, namespace, applications.CASCADE))
    return ours


def _prove_rights(cluster, namespace, repositories):
    """Asks the cluster whether Argo CD may do what the limits promise (ARGOCD-24)."""
    wanted = []
    for one in repositories:
        access = one.get("access") or {}
        if access.get("admin"):
            wanted.append({"verb": "*", "group": "*", "resource": "*"})
        for kind in access.get("kinds") or []:
            group = applications.api_group(kind["group"])
            resource = _resource(cluster, group, kind["kind"], one["name"])
            wanted += [{"verb": verb, "group": group, "resource": resource, "namespace": where}
                       for where in access["namespaces"] for verb in VERBS]
    if not wanted:
        return
    account = _service_account(cluster, namespace)
    reviews = [{"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview", "spec": {
        "user": "system:serviceaccount:%s:%s" % (namespace, account),
        "groups": ["system:serviceaccounts", "system:serviceaccounts:" + namespace, "system:authenticated"],
        "resourceAttributes": attributes}} for attributes in wanted]
    # One call of the client for all of them. It prints one document for each.
    text = cluster.command(["create", "--validate=false", "-f", "-", "-o", "json"],
                           input=json.dumps({"apiVersion": "v1", "kind": "List", "items": reviews}), timeout=300).strip()
    allowed = []
    while text:
        answer, end = json.JSONDecoder().raw_decode(text)
        allowed += [one["status"]["allowed"] for one in answer.get("items", [answer])]
        text = text[end:].lstrip()
    missing = [attributes for attributes, yes in zip(wanted, allowed) if yes is not True]
    if missing or len(allowed) != len(wanted):
        raise Failure("engine.no-rights", "Argo CD (service account `%s` in `%s`) lacks rights that `access` of the "
                      "repositories promises: %s." % (
                          account, namespace, ", ".join(sorted({_right(one) for one in missing})) or "no answer"))


def _right(attributes):
    if "namespace" not in attributes:
        return "everything on the cluster"
    resource = attributes["resource"] + ("." + attributes["group"] if attributes["group"] else "")
    return "%s %s in %s" % (attributes["verb"], resource, attributes["namespace"])


def _controllers(cluster, namespace):
    """The program of Argo CD that compares and applies."""
    label = {"app.kubernetes.io/component": "application-controller"}
    return [one for kind in ("StatefulSet", "Deployment") for one in cluster.list("apps/v1", kind, namespace, label)]


def _halted(cluster, namespace):
    """The end of a sentence about waiting: why no pod of this program is ready (ARGOCD-36)."""
    found = []
    try:
        for controller in _controllers(cluster, namespace):
            label = kube.field(controller, "spec.selector.matchLabels")
            if not label or (kube.field(controller, "status.readyReplicas") or 0) >= (kube.field(controller, "spec.replicas") or 1):
                continue
            pods = [pod for pod in cluster.list("v1", "Pod", namespace, label)
                    if kube.field(pod, "status.phase") not in ("Succeeded", "Failed")]
            found += ["; `%s` is not ready: %s" % (pod["metadata"]["name"], _why(pod.get("status") or {}))
                      for pod in pods if not _ready(pod)]
            if not pods:
                found.append("; `%s` has no pod" % controller["metadata"]["name"])
    except Failure:
        return ""  # it is only the reason of a wait that goes on
    return "".join(found)


def _ready(pod):
    return any(one["type"] == "Ready" and one["status"] == "True" for one in kube.field(pod, "status.conditions") or [])


def _why(status):
    """What the cluster says about a pod that is not ready. The first program that does not start holds up the others."""
    conditions = {one["type"]: one for one in status.get("conditions") or []}
    if conditions.get("PodScheduled", {}).get("status") == "False":
        return conditions["PodScheduled"].get("message") or "it has no node"
    for one in (status.get("initContainerStatuses") or []) + (status.get("containerStatuses") or []):
        state = one.get("state") or {}
        stopped = state.get("waiting") or state.get("terminated")
        if stopped and stopped.get("exitCode") != 0:
            return ": ".join(text for text in (stopped.get("reason"), stopped.get("message")) if text)
    return conditions.get("Ready", {}).get("message") or status.get("phase", "it is new")


def _service_account(cluster, namespace):
    found = _controllers(cluster, namespace)
    if len(found) != 1:
        raise Failure("engine.no-rights", "`%s` has %d application controllers of Argo CD, not one. So nothing proves their "
                      "rights." % (namespace, len(found)))
    return found[0]["spec"]["template"]["spec"].get("serviceAccountName", "default")


def _resource(cluster, group, kind, repository):
    """The name of a namespaced kind in the API."""
    served = cluster.raw("/apis/" + group) if group else {"versions": [{"groupVersion": "v1"}]}
    for version in (served or {}).get("versions", []):
        for one in cluster.raw(("/apis/" if group else "/api/") + version["groupVersion"])["resources"]:
            if one["kind"] == kind and one["namespaced"] and "/" not in one["name"]:
                return one["name"]
    raise Failure("engine.no-rights", "The cluster knows no namespaced kind `%s` of the group `%s`, which `access` of "
                  "`GitRepository/%s` names." % (kind, group or "core", repository))


def _ask(cluster, one, how):
    """Asks Argo CD for a new look at an Application. It takes the annotation away when the status is new."""
    marks = dict(one["metadata"].get("annotations") or {}, **{REFRESH: how})
    try:
        cluster.patch(one, [{"op": "add", "path": "/metadata/annotations", "value": marks}])
        return True
    except kube.Refused as error:
        if error.reason not in ("Invalid", "Conflict"):
            raise
        return False  # Argo CD wrote the Application meanwhile. The next round asks again.


def _look_again(cluster, one, commit, since, asked):
    """While Argo CD has an error, asks it for a new look. When the error stays, the call ends (ARGOCD-27)."""
    name, now, errors = one["metadata"]["name"], time.monotonic(), applications.errors(one)
    if not errors:
        since.pop(name, None)  # the next error is a new one
        return
    if now - since.setdefault(name, now) >= PATIENCE:
        raise Failure("engine.cannot-read", "Argo CD cannot read or render `%s` at `%s`: %s" % (name, commit, errors[0]),
                      "\n".join(errors))
    if now - asked.get(name, 0) >= LOOK_AGAIN and _ask(cluster, one, "hard"):
        asked[name] = now


def _wait_until_compared(call, cluster, namespace, held):
    """Until Argo CD has read and compared each held Application after this call began (ENGINE-65). So a login or a
    route that worked in an earlier try proves nothing."""
    asked, since = {}, {}

    def look():
        live, open_ = _own_applications(call, cluster, namespace), []
        for name, wanted in held.items():
            one, commit = live.get(name), wanted["spec"]["source"]["targetRevision"]
            if one and _kept(live, name):
                continue
            looked = one and not applications.annotation(one, REFRESH)
            if looked and name in asked:
                _look_again(cluster, one, commit, since, asked)
                if applications.compared(one, commit) and not applications.errors(one):
                    continue
            elif looked and _ask(cluster, one, "hard"):
                asked[name] = time.monotonic()
            open_.append(name)
        if open_:
            raise wait.NotYet("%d of %d are open, for example `%s`%s" % (len(open_), len(held), open_[0], _halted(cluster, namespace)))
        return True

    wait.until(call, "Argo CD has compared each Application", look, every=EVERY, passes=(kube.Unavailable,),
               code="engine.cannot-read")


def _without_errors(call, cluster, namespace, names):
    """The Applications, once none of these names has an error. Argo CD also looks when nobody asks, and one look can
    fail (ARGOCD-27)."""
    asked, since = {}, {}

    def look():
        live = _own_applications(call, cluster, namespace)
        held = [live[name] for name in names if name in live and not _kept(live, name)]
        for one in held:
            _look_again(cluster, one, one["spec"]["source"]["targetRevision"], since, asked)
        failed = [one for one in held if applications.errors(one)]
        if failed:
            raise wait.NotYet("%s: %s" % (failed[0]["metadata"]["name"], applications.errors(failed[0])[0]))
        return [live]

    live, = wait.until(call, "no Application has an error", look, every=EVERY, passes=(kube.Unavailable,), code="engine.cannot-read")
    return live


def _differences(call, cluster, namespace):
    prepared, found = comparison.prepared(call), []
    live = _without_errors(call, cluster, namespace, [one["name"] for one in prepared if not one["wrong"]])
    for wanted in prepared:
        name, commit = wanted["name"], wanted.get("commit")
        if _kept(live, name):
            continue
        if wanted["wrong"]:
            found += wanted["wrong"]
            continue
        one = live.get(name)
        if one is None or not applications.compared(one, commit):
            raise Failure("engine.cannot-read", "Argo CD did not compare `%s` at `%s`: its status says nothing about it." % (name, commit))
        found += comparison.differences(cluster, wanted, one, wanted["access"])
    return found


def _with_uids(cluster, prepared):
    """Each object of the runs with its application and the UID that it has right after the comparison (ENGINE-70). The
    one of the record can be old, when an earlier life of this engine made the object again."""
    objects = [(one["name"], found) for one in prepared for found in one.get("objects") or []]
    return [(name, one, live and live["metadata"]["uid"])
            for (name, one), live in zip(objects, run.each(lambda pair: comparison.live(cluster, pair[1]), objects))]


def _wait_until_ready(call, cluster, namespace, roots, prepared, objects):
    """Until all of ARGOCD-30 holds at the same time."""
    moved, open_, since, asked, engine = set(), [], {}, {}, _engine(call)
    commit = call.inputs["commits"][engine["name"]]
    wanted = [dict(name=name, file=file, commit=commit, only_git=False, is_root=True) for name, file in roots.items()] + prepared

    def look():
        live = _own_applications(call, cluster, namespace)
        open_[:] = []
        for given in wanted:
            name, commit = given["name"], given.get("commit")
            reasons = _not_ready(live.get(name), kube.field(given["file"], "spec.source.targetRevision"), given["only_git"], "is_root" in given)
            if "is_root" in given and name != ROOT and name in live and applications.placed(call.inputs):
                reasons += comparison.of_the_root(live[name], given["file"])
            if not reasons and kube.field(live[name], "status.sync.revision") != commit and name not in moved:
                # An old commit, or a newer one that somebody pushed since. After a new look it is the head of the branch.
                if _ask(cluster, live[name], "normal"):
                    moved.add(name)
                reasons = ["it is at another commit than %s" % commit]
            if reasons:
                open_.append("%s: %s" % (name, "; ".join(reasons)))
        for name in roots:
            # Only a root reads the engine repository, so this is the proof of its login (ENGINE-65).
            if name in live and not applications.annotation(live[name], REFRESH):
                _look_again(cluster, live[name], engine["branch"], since, asked)
        if not open_:
            open_.extend(_not_taken_over(cluster, live, objects))
        if open_:
            raise wait.NotYet("not ready: %s%s" % (", ".join(one.partition(":")[0] for one in open_), _halted(cluster, namespace)))
        return live

    try:
        live = wait.until(call, "every Application is in sync and healthy", look, limit=call.remaining() - RESERVE,
                          every=EVERY, passes=(kube.Unavailable,), code="handover.not-ready")
    except Failure as error:
        if error.code == "handover.not-ready":
            error.detail = "\n".join(open_)
        raise
    for name in (one["name"] for one in prepared if one["only_git"]):
        trouble = applications.trouble(live[name])
        if trouble:
            call.note("The Application `%s` comes only from Git, so nothing waited for it. It is not in order: %s." % (
                name, ", ".join(trouble)))


def _not_ready(one, branch, only_git, is_root):
    if one is None:
        return ["it does not exist"]
    if applications.annotation(one, REFRESH):
        return ["Argo CD looks at it"]
    final = ((only_git or applications.automatic(one)) and applications.MARKS not in one["spec"].get("ignoreDifferences", [])
             and one["spec"]["source"].get("targetRevision") == branch)
    reasons = applications.unreadable(one) if only_git else applications.trouble(one)
    if not final or not is_root and not one["tracked"]:
        reasons.append("the root has not given it its final form")
    if not applications.fresh(one):
        reasons.append("Argo CD has not compared this form yet")
    # When everything was in sync at once, Argo CD starts no operation.
    operation = kube.field(one, "status.operationState")
    if not (is_root or only_git) and operation and operation.get("phase") != "Succeeded":
        reasons.append("its last sync is %s: %s" % (operation.get("phase"), operation.get("message", "")))
    return reasons


def _not_taken_over(cluster, all_live, objects):
    """The objects that Argo CD has not taken over yet. One with a new UID ends the hand-over (ENGINE-70)."""
    def look(entry):
        name, one, uid = entry
        application, what, live = all_live[name], comparison.name(one), comparison.live(cluster, one)
        if live is None:
            # One that Git does not have either went away since Bootwright applied it.
            return "%s: %s is gone from the cluster" % (name, what) if comparison.renders(application, one) else None
        if uid and live["metadata"]["uid"] != uid:
            raise Failure("engine.replaced", "%s was replaced when Argo CD took `%s` over: its UID was %s and is %s." % (
                what, name, uid, live["metadata"]["uid"]))
        if applications.taken(live, name, kube.field(application, "spec.destination.namespace")):
            return None
        return "%s: %s does not show that Argo CD applied it for `%s`" % (name, what, name)

    return [text for text in run.each(look, objects) if text]
