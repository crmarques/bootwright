"""Judges a pair for Metro-DR by what the hub and its members say (METRO-DR-5, METRO-DR-7). It asks and changes nothing.

The program of the step uses it, and a person who follows the runbook runs the same file. So it needs only the standard
library. Each file holds what `kubectl get --output json` printed, and a cluster can have several:

    python3 -I pair.py FIRST SECOND HUB_FILE FIRST=FILE SECOND=FILE...

It prints nothing when all is proved. A line with `!` is a refusal: waiting does not help. A line with `+` has a member and
the patch that its `DRCluster` needs. Any other text says what is still missing.
"""

import ipaddress
import json
import sys

NAME = "metro-dr"  # of each object that the chart makes
# What to ask: the namespace, and the kinds. Those without a namespace are in the same answer.
HUB = "openshift-gitops", (("multicluster.odf.openshift.io/v1alpha1", "MirrorPeer"), ("ramendr.openshift.io/v1alpha1", "DRCluster"),
                           ("ramendr.openshift.io/v1alpha1", "DRPolicy"), ("apps.open-cluster-management.io/v1beta1", "GitOpsCluster"),
                           ("cluster.open-cluster-management.io/v1", "ManagedCluster"))
MEMBER = "openshift-storage", (("csiaddons.openshift.io/v1alpha1", "CSIAddonsNode"), ("operator.open-cluster-management.io/v1", "Klusterlet"),
                               ("storage.k8s.io/v1", "CSINode"), ("v1", "ConfigMap"))
# Whether the agent of the hub may write applications there. The answer comes with the object, so each question makes one.
REVIEWS = {"apiVersion": "v1", "kind": "List", "items": [{"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview", "spec": {
    "user": "system:serviceaccount:open-cluster-management-agent:klusterlet-work-sa",
    "resourceAttributes": {"namespace": "openshift-gitops", "group": "argoproj.io", "resource": resource, "verb": verb}}}
    for resource in ("applications", "appprojects") for verb in ("create", "update", "delete")]}
DRIVER, MONITORS = "openshift-storage.rbd.csi.ceph.com", "rook-ceph-mon-endpoints"
HOURS = 24
LIFTED = "Unfenced", "ManuallyUnfenced"  # what `clusterFence` holds after a fence, until a person takes it away


class Pair:
    """`names` are both members. `hub` holds the objects of the hub, and `members` those of each member that is not lost."""

    def __init__(self, names, hub, members):
        self.names, self.hub, self.members = names, hub, members
        self.whole = set(names) == set(members)

    # --- The addresses ---

    def told(self, name):
        """For each node of a member, the addresses from which it uses the storage, as the storage driver there says them."""
        nodes = {}
        for one in every(self.members.get(name, []), "CSIAddonsNode"):
            nodes.setdefault(field(one, "spec", "driver", "nodeID"), set()).update(
                network(cidr) for storage in field(one, "status", "networkFenceClientStatus") or []
                for client in storage.get("ClientDetails") or [] for cidr in client.get("cidrs") or [])
        return nodes

    def used(self, name):
        return set().union(*self.told(name).values())

    def fence(self, name):
        cluster = one_of(self.hub, "DRCluster", name)
        return [network(one) for one in field(cluster, "spec", "cidrs") or []]

    def monitors(self):
        """Those that the members know. The other addresses of Ceph are in no object of a cluster."""
        found = [one_of(items, "ConfigMap", MONITORS) for items in self.members.values()]
        parts = [part for one in found for part in (field(one, "data", "data") or "").split(",") if "=" in part]
        return {network(part.partition("=")[2].rpartition(":")[0].strip("[]")) for part in parts}

    def refusal(self):
        """Why a fence would do harm, or why there is one already. Waiting does not change that."""
        try:
            for name, other in (self.names, self.names[::-1]):
                for mine in [*self.fence(name), *self.used(name)]:
                    for theirs, what in [(self.used(other), "`%s` uses the storage from" % other), (self.monitors(), "a monitor of Ceph has")]:
                        hit = sorted(str(one) for one in theirs if mine.overlaps(one))
                        if hit:
                            return "A fence of `%s` would block %s, and %s %s. When it stands in `spec.cidrs` of DRCluster/%s, take it out there." % (
                                name, mine, what, hit[0], name)
        except ValueError as error:
            return "The hub or a member names something that is no address: %s." % error
        for name in self.members:
            state = field(one_of(self.hub, "DRCluster", name), "spec", "clusterFence")
            if state in LIFTED:
                return ("The fence of `%s` was lifted, but `clusterFence` of DRCluster/%s still is `%s`. A hub that gets this back from a backup"
                        " can start a group a second time while the first one still writes. When the phase is `Unfenced` and the condition"
                        " `Clean` is `True`, take the value away: oc patch drcluster %s --type merge -p '{\"spec\":{\"clusterFence\":null}}'"
                        % (name, name, state, name))
            if state:
                return "`%s` is cut off from the storage: `clusterFence` of DRCluster/%s is `%s`. So there is no pair now." % (name, name, state)
        return ""

    def additions(self):
        """The patch for each `DRCluster` that lacks an address of its member. It takes none away: an old one does no harm,
        and somebody can know one that no node tells. It never touches `clusterFence`."""
        patches = {}
        for name in self.members:
            cluster, fence = one_of(self.hub, "DRCluster", name), self.fence(name)
            more = sorted(str(one) for one in self.used(name) if not any(within(one, wide) for wide in fence))
            if cluster and more:
                patches[name] = [{"op": "add", "path": "/spec/cidrs", "value": (field(cluster, "spec", "cidrs") or []) + more}]
        return patches

    # --- The proof ---

    def problem(self):
        """Why the pair is not proved, or an empty text."""
        text = self.refusal()
        new = {} if text else self.additions()
        return text or ("the fence of %s lacks addresses" % " and ".join("`%s`" % name for name in new) if new else self.missing())

    def missing(self):
        """The first thing that does not hold yet, or an empty text. With a lost member, only the other one is judged."""
        return next(filter(None, [*(self.between() if self.whole else []), *(text for name in self.members for text in self.member(name)),
                                  *(self.agreed() if self.whole else [])]), "")

    def between(self):
        yield phase(one_of(self.hub, "MirrorPeer", NAME), "MirrorPeer/" + NAME, "Ready")
        yield phase(one_of(self.hub, "GitOpsCluster", NAME), "GitOpsCluster/" + NAME, "successful")

    def member(self, name):
        cluster, items = one_of(self.hub, "DRCluster", name), self.members[name]
        if cluster is None:
            yield "the hub has no DRCluster/%s yet" % name
            return
        nodes, told = [driver["nodeID"] for one in every(items, "CSINode") for driver in field(one, "spec", "drivers") or []
                       if driver["name"] == DRIVER], self.told(name)
        silent = sorted(node for node in nodes if not told.get(node))
        if silent or not nodes:
            yield "a fence of `%s` would miss %s: the storage driver there did not tell its address yet" % (name, ", ".join(silent) or "each node")
        yield says(cluster, "Clean")
        yield says(cluster, "Validated")
        yield says(cluster, "CIDRsValidated")
        time = field(one_of(items, "Klusterlet", "klusterlet"), "spec", "workConfiguration", "appliedManifestWorkEvictionGracePeriod")
        if time != "INFINITE" and hours(time or "") < HOURS:
            yield "the agent of `%s` keeps what a lost hub brought for %s and not for %d hours" % (name, time or "one hour", HOURS)
        may = [field(one, "spec", "resourceAttributes") for one in every(items, "SubjectAccessReview") if field(one, "status", "allowed")]
        for one in REVIEWS["items"]:
            if one["spec"]["resourceAttributes"] not in may:
                yield "the agent of the hub may not %(verb)s %(resource)s of Argo CD on `%%s` yet" % one["spec"]["resourceAttributes"] % name

    def agreed(self):
        policy = one_of(self.hub, "DRPolicy", NAME)
        yield says(policy, "Validated") if policy else "the hub has no DRPolicy/%s yet" % NAME
        ids = set()
        for name in self.names:
            claims = field(one_of(self.hub, "ManagedCluster", name), "status", "clusterClaims") or []
            ids |= {one["value"] for one in claims if one["name"] == "id.k8s.io"}
        classes = field(policy, "status", "sync", "peerClasses") or []
        if len(ids) != 2 or not any(ids <= set(one.get("clusterIDs") or []) for one in classes):
            yield "no storage class is on both members with the same storage. They need one Ceph cluster, one pool and one user or namespace in it"


def network(text):
    return ipaddress.ip_network(text, strict=False)


def within(one, wide):
    return one.version == wide.version and one.subnet_of(wide)


def hours(text):
    """The whole hours of a time as Go writes it, such as `24h0m0s`."""
    number = text.partition("h")[0]
    return int(number) if "h" in text and number.isdigit() else 0


def field(found, *path):
    for name in path:
        found = (found or {}).get(name)
    return found


def every(items, kind):
    return [one for one in items if one["kind"] == kind]


def one_of(items, kind, name):
    return next((one for one in every(items, kind) if one["metadata"]["name"] == name), None)


def phase(found, what, wanted):
    now = field(found, "status", "phase")
    return "" if now == wanted else "%s is `%s`: %s" % (what, now or "not there", field(found, "status", "message") or "no message")


def says(found, kind):
    """What is wrong with a condition. One that is older than the object says nothing about it."""
    what = "%s/%s" % (found["kind"], found["metadata"]["name"])
    for one in field(found, "status", "conditions") or []:
        if one["type"] == kind:
            if one.get("observedGeneration", found["metadata"].get("generation")) != found["metadata"].get("generation"):
                return "`%s` of %s is from an older state of the object" % (kind, what)
            return "" if one["status"] == "True" else "`%s` of %s is `%s`: %s" % (kind, what, one["status"], one.get("message") or "no message")
    return "%s has no condition `%s` yet" % (what, kind)


def parsed(text):
    """The objects that `kubectl` printed: a list, or one after the other."""
    found, decoder = [], json.JSONDecoder()
    text = text.strip()
    while text:
        one, end = decoder.raw_decode(text)
        found += one["items"] if "items" in one else [one]
        text = text[end:].strip()
    return found


def read(path):
    with open(path, encoding="utf-8") as stream:
        return parsed(stream.read())


def main(first, second, hub, *files):
    hub, members = read(hub), {}
    for name, _, path in (one.partition("=") for one in files):
        members.setdefault(name, []).extend(read(path))
    pair = Pair((first, second), hub, members)
    text = pair.refusal()
    if text:
        return "!" + text
    patches = pair.additions()
    lines = []
    for name, patch in patches.items():
        about = one_of(hub, "DRCluster", name)["metadata"]
        tests = [{"op": "test", "path": "/metadata/" + one, "value": about[one]} for one in ("uid", "resourceVersion")]
        lines.append("+ %s %s" % (name, json.dumps(tests + patch)))
    return "\n".join(lines) or pair.missing()


if __name__ == "__main__":
    print(main(*sys.argv[1:]))
