"""Waits until every network exists in every namespace with its labels (CLUSTER-ADDONS-23). It changes nothing."""

from bootwright import kube, wait

BY_HAND = """
kube() { kubectl --kubeconfig "%(cluster)s" "$@"; }
created() { # NETWORK LABELS
  kube wait clusteruserdefinednetworks.k8s.ovn.org "$1" \\
    --for condition=NetworkCreated --timeout 5s
  spaces=$(kube get namespaces --selector "$2" \\
    --output jsonpath='{.items[*].metadata.name}')
  for space in $spaces; do
    kube get network-attachment-definitions.k8s.cni.cncf.io "$1" \\
      --namespace "$space" --output name
  done
}
%(calls)s
"""


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    networks = call.inputs["values"]["networks"]
    wait.until(call, "every network is there", lambda: created(cluster, networks), every=kube.EVERY,
               passes=(kube.Unavailable,))


def remove(call):
    """The check has no effect."""


def runbook(call):
    labels = [(one["name"], ",".join("%s=%s" % pair for pair in one["namespaceLabels"].items()))
              for one in call.inputs["values"]["networks"]]
    calls = ['retry 900 created %s \\\n  "%s"' % one for one in labels]
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "calls": "\n".join(calls)}
    return {"programs": ["kubectl"], "instructions": [{
        "title": "Wait for the networks", "run": BY_HAND % words,
        "about": "The cluster makes one NetworkAttachmentDefinition in each namespace that has the labels of the network."}]}


def created(cluster, networks):
    late = []
    for network in networks:
        name = network["name"]
        found = cluster.get("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", name)
        condition = found and kube.condition_of(found, "NetworkCreated")
        if not condition or condition.get("status") != "True":
            late.append("`%s`: %s" % (name, (condition or {}).get("message") or "the cluster did not report on it yet"))
            continue
        # The network reports success also while a new namespace still waits for its attachment.
        for space in cluster.list("v1", "Namespace", labels=network["namespaceLabels"]):
            space = space["metadata"]
            if not space.get("deletionTimestamp") and cluster.get(
                    "k8s.cni.cncf.io/v1", "NetworkAttachmentDefinition", name, space["name"]) is None:
                late.append("`%s` is not in the namespace %s" % (name, space["name"]))
    if late:
        raise wait.NotYet("; ".join(late))
    return True
