"""Waits until every node for machines offers every bridge (CLUSTER-ADDONS-28). It changes nothing."""

from bootwright import kube, wait

# A machine with such an attachment asks for one of this resource, because the attachment has it as its `resourceName`.
RESOURCE = "bridge.network.kubevirt.io/"
BY_HAND = """
kube() { kubectl --kubeconfig "%(cluster)s" "$@"; }
offered() { # BRIDGE
  kube get nodes --output json > "$FILES/nodes" || return 1
  jq '[.items[] | select(any(.spec.taints[]?; (.effect == "NoSchedule" or .effect == "NoExecute")
    and (.key | startswith("node.kubernetes.io/") | not)) | not)]' "$FILES/nodes" > "$FILES/open"
  jq -e 'length > 0' "$FILES/open" > /dev/null ||
    { echo 'The cluster names no node that takes ordinary pods.'; return 1; }
  missing=$(jq -r --arg name "%(resource)s$1" '[.[]
    | select((.status.allocatable[$name] // "0") == "0") | .metadata.name] | join(" ")' "$FILES/open")
  [ -z "$missing" ] || { echo "These nodes do not offer the bridge $1: $missing"; return 1; }
}
%(calls)s
"""


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    wait.until(call, "every node offers the bridges", lambda: offered(cluster, bridges(call)), every=kube.EVERY,
               passes=(kube.Unavailable,))


def remove(call):
    """The check has no effect."""


def runbook(call):
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "resource": RESOURCE,
             "calls": "\n".join('retry 600 offered "%s"' % one for one in bridges(call))}
    return {"programs": ["kubectl", "jq"], "instructions": [{
        "title": "Look for the bridges", "run": BY_HAND % words,
        "about": "Each node that takes ordinary pods must offer each bridge. A machine starts only on such a node."}]}


def bridges(call):
    return [one["bridge"] for one in call.inputs["values"]["attachments"]]


def offered(cluster, names):
    nodes = [node for node in cluster.list("v1", "Node") if takes_pods(node)]
    if not nodes:
        raise wait.NotYet("the cluster names no node that takes ordinary pods")
    late = []
    for node in sorted(nodes, key=lambda node: node["metadata"]["name"]):
        found = kube.field(node, "status.allocatable") or {}
        there = sorted(name[len(RESOURCE):] for name, count in found.items() if name.startswith(RESOURCE) and str(count) != "0")
        missing = [name for name in names if name not in there]
        if missing:
            late.append("%s does not offer %s (it shows %s)" % (
                node["metadata"]["name"], listed(missing), listed(there) or "no bridge at all"))
    if late:
        raise wait.NotYet("; ".join(late))
    return True


def takes_pods(node):
    """A taint keeps ordinary pods away, and so machines. Those of Kubernetes itself pass, such as the one of `cordon`."""
    return not any(taint.get("effect") in ("NoSchedule", "NoExecute") and not taint["key"].startswith("node.kubernetes.io/")
                   for taint in kube.field(node, "spec.taints") or [])


def listed(names):
    return ", ".join("`%s`" % name for name in names)
