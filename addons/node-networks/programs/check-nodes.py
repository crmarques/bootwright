"""Waits until every node took over the bridge mapping of every policy (CLUSTER-ADDONS-22). It changes nothing."""

from bootwright import kube, wait
from bootwright.call import Failure

BY_HAND = """
kube() { kubectl --kubeconfig "%(cluster)s" "$@"; }
enacted() { # POLICY
  generation=$(kube get nodenetworkconfigurationpolicies.nmstate.io "$1" \\
    --output jsonpath='{.metadata.generation}')
  nodes=$(kube get nodes --output jsonpath='{.items[*].metadata.name}')
  [ -n "$nodes" ] || { echo 'The cluster names no node.'; return 1; }
  for node in $nodes; do
    kube get nodenetworkconfigurationenactments.nmstate.io "$node.$1" \\
      --output json > "$FILES/result"
    failed=$(jq -r --argjson now "$generation" 'select(.status.policyGeneration == $now)
      | .status.conditions[] | select(.type == "Failing" and .status == "True") | .message' "$FILES/result")
    [ -z "$failed" ] || stop "The node $node did not take over the policy $1: $failed"
    jq -e --argjson now "$generation" '.status | .policyGeneration == $now
      and any(.conditions[]; .type == "Available" and .status == "True")' "$FILES/result" ||
      { echo "The node $node still works on the policy $1."; return 1; }
  done
  kube wait nodenetworkconfigurationpolicies.nmstate.io "$1" \\
    --for condition=Available --timeout 5s
}
%(calls)s
"""


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    names = [one["name"] for one in call.inputs["values"]["bridges"]]
    wait.until(call, "every node has the bridge mappings", lambda: enacted(cluster, names), every=kube.EVERY,
               passes=(kube.Unavailable,))


def remove(call):
    """The check has no effect."""


def runbook(call):
    calls = ["retry 2700 enacted " + one["name"] for one in call.inputs["values"]["bridges"]]
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "calls": "\n".join(calls)}
    return {"programs": ["kubectl", "jq"], "instructions": [{
        "title": "Wait for the nodes", "run": BY_HAND % words,
        "about": "One node after the other takes over each policy. A node that loses its gateway or DNS takes the change back."}]}


def enacted(cluster, names):
    nodes = sorted(one["metadata"]["name"] for one in cluster.list("v1", "Node"))
    if not nodes:
        raise wait.NotYet("the cluster names no node")
    results = {one["metadata"]["name"]: one for one in cluster.list("nmstate.io/v1beta1", "NodeNetworkConfigurationEnactment")}
    late = []
    for name in names:
        policy = cluster.get("nmstate.io/v1", "NodeNetworkConfigurationPolicy", name)
        if policy is None:
            raise wait.NotYet("the policy `%s` does not exist" % name)
        for node in nodes:
            result = results.get("%s.%s" % (node, name))
            # A result of an older form of the policy says nothing about this one.
            if result is None or kube.field(result, "status.policyGeneration") != policy["metadata"]["generation"]:
                late.append("%s has no result of `%s`" % (node, name))
                continue
            failed = kube.condition_of(result, "Failing")
            if holds(failed):
                raise Failure("addons.not-ready", "The node %s did not take over the policy `%s`: %s: %s" % (
                    node, name, failed.get("reason"), failed.get("message") or "no message"))
            if not holds(kube.condition_of(result, "Available")):
                late.append("%s still works on `%s`" % (node, name))
        if not holds(kube.condition_of(policy, "Available")):
            late.append("the policy `%s` is not `Available`" % name)
    if late:
        raise wait.NotYet("; ".join(late))
    return True


def holds(condition):
    return condition is not None and condition.get("status") == "True"
