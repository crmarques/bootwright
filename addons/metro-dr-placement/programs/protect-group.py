"""Says once where a group is, proves that the hub can move it, and ends the protection (METRO-DR-10 to METRO-DR-13).

What it judges and may write is in `protection.py`. It never moves a group: only a person does that.
"""

import json

from bootwright import kube, wait
from bootwright.call import Failure
from programs import protection
from programs.protection import ARGO, CASCADE, RAMEN, SPACE, cascades, field, items, listed, note, path

PULL = "apps.open-cluster-management.io/pull-to-ocm-managed-cluster"
KEPT = "volumereplicationgroups.ramendr.openshift.io/vr-retained"  # the operator changed the policy, and will change it back
# In a clone of the engine repository. The README of the extension `argocd` has the same.
TAKE_FINALIZER = "sed -i -e '/^ *finalizers:$/d' -e '/^ *- %s$/d' clusters/%%s/*.yaml" % CASCADE


def program(call):
    group = of(call)

    def look():
        try:
            text = protection.turn(group)
        except kube.Refused as error:
            if error.reason not in ("Invalid", "NotFound"):
                raise
            text = "something changed at the same time"
        if text.startswith("!"):
            raise Failure("addons.not-ready", text[1:])
        if text:
            raise wait.NotYet(text)
        return True

    wait.until(call, "the hub can move `%s`" % group.name, look, every=10, passes=(kube.Unavailable,), code="addons.not-ready")
    for name in group.lost:
        call.note("`%s` is lost, so nothing can move there until it is back and `bootwright apply` ran again. The group `%s` runs on `%s`, and that"
                  " was checked." % (name, group.name, group.at()[0].name))


def read(call):
    group = of(call).look()
    if not group.control:
        return call.answer("absent")
    text = next(group.wrong(), "") or next(group.stuck(), "") or next(filter(None, group.missing()), "")
    return call.answer("partial", text) if text else call.answer("present")


def of(call):
    """The group with a client for the active hub and for each member that is not lost."""
    places, logins = call.inputs["places"], call.inputs["clusters"]
    names = call.objects[call.inputs["objects"]["group"]]["spec"]["clusterRefs"]
    members = {name: kube.Cluster(call, logins["KubernetesCluster/" + name]["kubeconfig"]) for name in names if "KubernetesCluster/" + name in logins}
    return protection.Group(places["name"], call.inputs["values"]["namespace"], names, places["objects"],
                            kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), members)


# --- The end --------------------------------------------------------------------------------------------------------------


def remove(call):
    """The hub lets go of the root first. Whatever deletes the root, an application or a claim before the protection is gone makes
    the operator delete the records of the volumes in both object stores, and with some policies the data too.

    Each look decides alone from what it sees what comes next, so a removal that was cut goes on, wherever that was."""
    end = End(call)
    wait.until(call, "the hub lets go of `%s`" % end.group.name, end.look, passes=(kube.Unavailable,), code="addons.not-ready")


class End:
    def __init__(self, call):
        self.group, self.owner, self.quiet = of(call), kube.owner(call.inputs["places"]["mark"]), 0

    def look(self):
        group, hub = self.group.look(), self.group.hub
        self.maker = hub.raw(path(ARGO, "applicationsets", SPACE, group.name))
        self.placed = [one for one in items(hub.raw(path(ARGO, "applications", SPACE))) if one["spec"]["project"] == "root-" + group.name]
        text = next(self.refused(), "")
        if text:
            raise Failure("addons.not-ready", text)
        try:
            for client, found, patch in self.writes():
                client.patch(found, patch)
                raise wait.NotYet("%s/%s was changed" % (found["kind"], found["metadata"]["name"]))
        except kube.Refused as error:
            if error.reason not in ("Invalid", "NotFound"):
                raise
            raise wait.NotYet("something changed at the same time") from None
        return True

    def refused(self):
        group = self.group
        if group.lost:
            yield ("`%s` is lost. The protection of `%s` can only end when both members answer: the operator there deletes its records. Bring the"
                   " member back first." % (group.lost[0], group.name))
        status, told = field(group.control, "status") or {}, group.said()["preferredCluster"]
        if group.control and not group.control["metadata"].get("deletionTimestamp") and (
                not group.settled() or not told and any(one.guard for one in group.members)):
            yield ("The hub works on the group `%s`: %s, %s. Wait until it is done, and delete nothing. When it waits for a person, `bootwright apply`"
                   " says what to do." % (group.name, status.get("phase") or "no phase", status.get("progression") or "no progress"))
        if len(self.placed) > 1 or len(group.roots) > 1:
            yield "The hub still has the group `%s` on two members. Wait until it has cleaned up the old one, and delete nothing." % group.name
        for one in group.members:
            still = sorted(child["metadata"]["name"] for child in one.children if cascades(child))
            if still:
                yield ("On `%s`, %s still have the finalizer `%s`. After the end of the protection, whoever deletes one of them would delete its"
                       " volumes too. In a clone of the engine repository, this takes it out of the files: `%s`. Look at the difference, then commit"
                       " and push it, and wait until Argo CD has it. Until the end, do not move the group." % (
                           one.name, listed(still), CASCADE, TAKE_FINALIZER % group.name))

    def writes(self):
        """The next change, one at a time. While something else has to happen first, it raises `NotYet`."""
        group, hub = self.group, self.group.hub
        # The volumes outlive their claims also when the operator has gone.
        for one in group.at():
            for volume in one.volumes():
                if note(volume, KEPT):
                    yield one.client, volume, [{"op": "replace", "path": "/spec/persistentVolumeReclaimPolicy", "value": "Retain"},
                                               {"op": "remove", "path": "/metadata/annotations/" + KEPT.replace("/", "~1")}]
        # 1. The root loses its finalizer. From here on, nothing on the hub can delete the content.
        policy = field(self.maker, "spec", "syncPolicy") or {}
        if self.maker and not policy.get("preserveResourcesOnDeletion"):
            yield hub, self.maker, [{"op": "add", "path": "/spec/syncPolicy", "value": dict(policy, preserveResourcesOnDeletion=True)}]
        if any(cascades(one.root) for one in group.members if one.root) or CASCADE in json.dumps([field(one, "spec") for one in group.roots]):
            raise wait.NotYet("the root still has the finalizer of the hub")
        # 2. The hub lets go of the root. Without the label, its controller does not write the work again, so `Orphan` stays there. All
        #    this comes before the ApplicationSet goes: within seconds after that, another controller would delete the work itself.
        if PULL in (field(self.maker, "spec", "template", "metadata", "labels") or {}):
            yield hub, self.maker, [{"op": "remove", "path": "/spec/template/metadata/labels/" + PULL.replace("/", "~1")}]
        if any(PULL in (one["metadata"].get("labels") or {}) for one in self.placed):
            raise wait.NotYet("the hub still brings the root")
        self.quiet = 0 if group.roots else self.quiet + 1
        for work in group.roots:
            if field(work, "spec", "deleteOption", "propagationPolicy") != "Orphan" and not work["metadata"].get("deletionTimestamp"):
                yield hub, work, [{"op": "add", "path": "/spec/deleteOption", "value": {"propagationPolicy": "Orphan"}}]
            hub.gone(work)
        if self.quiet < 3:  # one writing that was already on its way brings the work back
            raise wait.NotYet("the hub has let go of the root, and shall not bring it back")
        # 3. The protection goes, and with it what the operator made on the members and in the object stores.
        if group.control:
            hub.gone(dict(group.control, apiVersion=RAMEN, kind="DRPlacementControl"), dependents="Background")
        if group.works or any(one.guard for one in group.members):
            raise wait.NotYet("the operator still takes the protection away")
        # The root is Bootwright's from now on, so the engine of this member goes on with it. On the other one, nothing uses the project.
        for one in group.members:
            limits = one.client.raw(path(ARGO, "appprojects", SPACE, "root-" + group.name))
            if limits and not one.root:
                one.client.gone(dict(limits, apiVersion=ARGO, kind="AppProject"))
                continue
            for kind, found in (("Application", one.root), ("AppProject", limits)):
                labels = field(found, "metadata", "labels") or {}
                if found and labels.get(kube.OWNER) != self.owner:
                    yield one.client, dict(found, apiVersion=ARGO, kind=kind), [
                        {"op": "add", "path": "/metadata/labels", "value": dict(labels, **{kube.OWNER: self.owner})}]


# --- The same by hand -----------------------------------------------------------------------------------------------------

LIMIT = 2700  # seconds, as in addon.yaml
PROTECT = """\
protected() {
  local said
  said=$(python3 -I "$FILES/protection.py" %(group)s \\
    "%(space)s" "%(hub)s" \\
    %(members)s)
  [[ $said != !* ]] || stop "${said#!}"
  [ -z "$said" ] || { echo "$said"; return 1; }
}
retry %(limit)d protected
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the block below ends only when all this is true
    names, logins = call.real.objects[call.real.inputs["objects"]["group"]]["spec"]["clusterRefs"], call.inputs["clusters"]
    with open(protection.__file__, encoding="utf-8") as stream:
        code = stream.read()
    return {"programs": ["kubectl", "python3"], "instructions": [{
        "title": "Say where the group is, and prove its protection", "files": {"protection.py": code}, "run": PROTECT % {
            "group": call.inputs["places"]["name"], "space": call.inputs["values"]["namespace"], "hub": call.inputs["cluster"]["kubeconfig"], "limit": LIMIT,
            "members": " \\\n    ".join('%s="%s"' % (name, logins["KubernetesCluster/" + name]["kubeconfig"]) for name in names)},
        "about": "The block refuses what a move would lose. Else it gives each volume the policy `Retain`, tells the hub on which member the group is"
                 " already, and waits until the hub, both members and both object stores say that a move loses nothing. It moves nothing."}]}
