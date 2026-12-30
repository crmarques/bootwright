"""Gives the fence of each member its addresses, and proves the pair (METRO-DR-5 to METRO-DR-9).

It never reads or writes a volume, and never fences: only a person does that. What it judges is in `pair.py`.
"""

import json

from bootwright import kube, wait
from bootwright.call import Failure
from programs import pair

RAMEN = "ramendr.openshift.io/v1alpha1"


def program(call):
    hub, members = clusters(call)
    names = call.inputs["values"]["members"]

    def look():
        now = pair.Pair(names, objects(hub, pair.HUB), {name: asked(one) for name, one in members.items()})
        text = now.refusal()
        if text:
            raise Failure("addons.not-ready", text)
        for name, patch in now.additions().items():
            write(hub, pair.one_of(now.hub, "DRCluster", name), patch)
        text = now.problem()  # after a write, it is about the time before, so there is one more look
        if text:
            raise wait.NotYet(text)
        return now

    proved = wait.until(call, "the pair is proved", look, every=10, passes=(kube.Unavailable,), code="addons.not-ready")
    for name in names:
        if name not in members:
            text = "`%s` is lost, so there is no pair until it is back and `bootwright apply` ran again. `%s` was checked." % (name, " and ".join(members))
            if not proved.fence(name):
                text += (" No address of `%s` is in `spec.cidrs` of DRCluster/%s. So it cannot be cut off from the storage until a person writes"
                         " the addresses of its nodes there." % (name, name))
            call.note(text)


def read(call):
    hub, members = clusters(call)
    found = objects(hub, pair.HUB)
    if pair.one_of(found, "DRPolicy", pair.NAME) is None:
        return call.answer("absent")
    now = pair.Pair(call.inputs["values"]["members"], found, {name: asked(one) for name, one in members.items()})
    text = now.problem()
    return call.answer("partial", text) if text else call.answer("present")


def remove(call):
    """The addresses go with the pair. The operators would wait without a word for what this refuses."""
    hub, _ = clusters(call)

    def look():
        used = [one["metadata"]["name"] for one in hub.list(RAMEN, "DRPlacementControl")
                if pair.field(one, "spec", "drPolicyRef", "name") == pair.NAME]
        fenced = [one["metadata"]["name"] for one in hub.list(RAMEN, "DRCluster")
                  if one["metadata"]["name"] in call.inputs["values"]["members"] and pair.field(one, "spec", "clusterFence")]
        return [used, fenced]

    used, fenced = wait.until(call, "the hub answers", look, passes=(kube.Unavailable,), code="addons.not-ready")
    if used:
        raise Failure("addons.not-ready", "The pair protects %s. Take the protection of these workloads away first." % ", ".join(sorted(used)))
    if fenced:
        # With any value there, the operator looks for the other member when it deletes this one. It finds it only through the
        # policy, and as long as there is a policy, it deletes nothing.
        raise Failure("addons.not-ready", "`clusterFence` is set in DRCluster/%s. With it, the operator could never delete the pair. Set it to"
                      " `Unfenced`, wait until `status.phase` is `Unfenced` and the condition `Clean` is `True`, and only then delete the field."
                      " Deleted earlier, the hub says `Available`, and the storage still blocks the cluster." % " and DRCluster/".join(sorted(fenced)))


def clusters(call):
    """The active hub, and each member that is not lost."""
    logins = call.inputs["clusters"]
    return kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), {
        name: kube.Cluster(call, logins["KubernetesCluster/" + name]["kubeconfig"])
        for name in call.inputs["values"]["members"] if "KubernetesCluster/" + name in logins}


def objects(cluster, wanted):
    space, kinds = wanted
    return [one for version, kind in kinds for one in cluster.list(version, kind, space)]


def asked(member):
    """What a member says, and whether the agent of the hub may write there."""
    answers = member.command(["create", "--validate=false", "-f", "-", "-o", "json"], input=json.dumps(pair.REVIEWS))
    return [*objects(member, pair.MEMBER), *pair.parsed(answers)]


def write(hub, cluster, patch):
    """When the object changed since it was read, the API refuses the patch, and the next look reads it again."""
    try:
        hub.patch(cluster, patch)
    except kube.Refused as error:
        if error.reason not in ("Invalid", "NotFound"):
            raise


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMIT = 2700  # seconds, as in addon.yaml
PROVE = """\
hub() { kubectl --kubeconfig "%(hub)s" "$@"; }
of() { # NAME LOGIN: what a member says, and whether the agent of the hub may write there
  kubectl --kubeconfig "$2" --namespace %(space)s get --output json \\
    %(kinds)s > "$FILES/$1"
  kubectl --kubeconfig "$2" create --validate=false --output json \\
    --filename "$FILES/reviews.json" > "$FILES/$1-may"
}
proved() {
  local said sign name patch
  hub --namespace %(hub_space)s get --output json \\
    %(hub_kinds)s > "$FILES/hub"
%(members)s
  said=$(python3 -I "$FILES/pair.py" %(names)s \\
    %(files)s)
  [ -n "$said" ] || return 0
  [[ $said != !* ]] || stop "${said#!}"
  while read -r sign name patch; do
    [ "$sign" = + ] || continue
    echo "The fence of $name gets addresses: $patch"
    hub patch drclusters.ramendr.openshift.io "$name" --type json --patch "$patch"
  done <<< "$said"
  [[ $said = +* ]] || echo "$said"
  return 1
}
retry %(limit)d proved
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the block below ends only when all this is true
    names = call.real.inputs["values"]["members"]
    with open(pair.__file__, encoding="utf-8") as stream:
        code = stream.read()
    logins = call.inputs["clusters"]
    (hub_space, hub_kinds), (space, kinds) = pair.HUB, pair.MEMBER
    return {"programs": ["kubectl", "python3"], "instructions": [{
        "title": "Prove the pair",
        "files": {"pair.py": code, "reviews.json": json.dumps(pair.REVIEWS, indent=2) + "\n"},
        "run": PROVE % {
            "hub": call.inputs["cluster"]["kubeconfig"], "limit": LIMIT, "names": " ".join(names),
            "space": space, "kinds": spelled(kinds), "hub_space": hub_space, "hub_kinds": spelled(hub_kinds),
            "members": "\n".join('  of %s "%s"' % (name, logins["KubernetesCluster/" + name]["kubeconfig"]) for name in names),
            "files": " \\\n    ".join(['"$FILES/hub"'] + ['%s="$FILES/%s%s"' % (name, name, more) for name in names for more in ("", "-may")])},
        "about": "The block gives the fence of each member the addresses from which its nodes use the storage. Then it waits until the hub and both "
                 "members say all that a move needs. The operators need some minutes for it."}]}


def spelled(kinds):
    """The kinds as `kubectl get` takes them."""
    return ",\\\n".join("%s.%s.%s" % (kind, version.partition("/")[2], version.partition("/")[0]) if "/" in version else kind
                        for version, kind in kinds)
