"""Reads a running cluster: whether it is ours, what it still lacks, and its real values."""

from bootwright import kube
from bootwright.call import Failure
from lib import declaration, documents

ROLE = "node-role.kubernetes.io/"
# What the installer takes when the input says nothing.
PODS, SERVICES = [{"cidr": "10.128.0.0/14", "hostPrefix": 23}], ["172.30.0.0/16"]


def version(cluster):
    return cluster.get("config.openshift.io/v1", "ClusterVersion", "version")


def foreign(call, cluster, found):
    """Why this is not the cluster that this context installed, or an empty text (CLUSTERS-14)."""
    known, real = call.record.get("clusterID"), kube.field(found or {}, "spec.clusterID")
    if known and real and known != real:
        return "Another cluster answers at the address of %s: its identity is `%s` and not `%s`." % (
            call.unit, real, known)
    owner = mark(cluster)
    if owner and owner["data"].get("owner") != call.mark:
        return "The cluster at the address of %s belongs to `%s`." % (call.unit, owner["data"].get("owner"))
    return ""


def mark(cluster):
    return cluster.get("v1", "ConfigMap", "bootwright-owner", "kube-system")


def ours(call, cluster, found):
    """Whether the recorded identity or our mark is there. `foreign` only says that nothing speaks against it."""
    known = call.record.get("clusterID")
    return bool(known and known == kube.field(found or {}, "spec.clusterID") or mark(cluster))


def lacks(call, cluster, found):
    """What the cluster lacks to be complete, one text per row of OPENSHIFT-27."""
    texts = []
    newest = kube.field(found or {}, "status.history[0]") or {}
    if (not kube.holds(found, "Available") or newest.get("state") != "Completed"
            or newest.get("version") != call.spec["version"]):
        progress = kube.condition_of(found, "Progressing") if found else None
        texts.append("the release %s is not complete: it reports `%s` of %s%s" % (
            call.spec["version"], newest.get("state"), newest.get("version"),
            ", " + progress["message"] if progress and progress.get("message") else ""))
    texts += nodes(call, cluster)
    for one in cluster.list("config.openshift.io/v1", "ClusterOperator"):
        for name, wanted in (("Available", "True"), ("Degraded", "False")):
            state = kube.condition_of(one, name) or {}
            if state.get("status") != wanted:
                texts.append("the operator `%s` has `%s` `%s`: %s" % (
                    one["metadata"]["name"], name, state.get("status"),
                    state.get("message") or "no message"))
    if mark(cluster) is None:
        texts.append("the ConfigMap `kube-system/bootwright-owner` with the owner mark is not there")
    return texts


def nodes(call, cluster):
    found = {one["metadata"]["name"]: one for one in cluster.list("v1", "Node")}
    texts = []
    for member in documents.members(call):
        node = found.pop(member.fqdn, None)
        if node is None:
            texts.append("the member `%s` did not join" % member.fqdn)
        elif role(node) != member.role:
            texts.append("the member `%s` has the role `%s`" % (member.fqdn, role(node)))
        elif not kube.holds(node, "Ready"):
            texts.append("the member `%s` is not ready: %s" % (
                member.fqdn, (kube.condition_of(node, "Ready") or {}).get("message")))
    return texts + ["the node `%s` is not declared" % name for name in found]


def role(node):
    """A control plane member can have the label of a worker too, when it runs workload."""
    labels = node["metadata"].get("labels", {})
    return "controlPlane" if ROLE + "control-plane" in labels or ROLE + "master" in labels else "worker"


def declared(call, cluster, found):
    """The real values of the fields that `reads` lists (OPENSHIFT-143), as far as the cluster has them already. One
    that the input leaves out is there only when it is not what the install sets without it (CALLS-4)."""
    config, ranges = call.spec["config"], call.spec.get("networks", {})
    values = {"version": next((one["version"] for one in kube.field(found, "status.history") or []
                               if one["state"] == "Completed"), None)}
    # `wait` sets the channel before it gives the identity. When it did not end, `create` does it (BUILD-19).
    channel = found["spec"].get("channel") if call.record.get("clusterID") else documents.channel(call)
    if "channel" in config or channel != documents.channel(call):
        values["config.channel"] = channel
    named = {one["name"] for one in call.spec["nodes"] if "fqdn" in one}
    real = {one["metadata"]["name"]: one for one in cluster.list("v1", "Node")}
    for member in documents.members(call):
        if member.fqdn in real:
            if member.name in named:
                values["nodes[name=%s].fqdn" % member.name] = member.fqdn
            values["nodes[name=%s].role" % member.name] = role(real[member.fqdn])
    if len(call.spec["nodes"]) > 1:
        held = cluster.get("config.openshift.io/v1", "Infrastructure", "cluster")
        for name, field in (("api", "apiServerInternalIPs"), ("ingress", "ingressIPs")):
            values["endpoints.%s.address" % name] = kube.field(
                held, "status.platformStatus.baremetal.%s[0]" % field)
    else:  # both are the address of the only node, when the input names them (CLUSTERS-33)
        address = next((one["address"] for node in real.values() for one in kube.field(node, "status.addresses") or []
                        if one["type"] == "InternalIP"), None)
        values.update(("endpoints.%s.address" % name, address) for name in call.spec.get("endpoints", {}))
    network = cluster.get("config.openshift.io/v1", "Network", "cluster")
    real = pods(ranges.get("pods", []), kube.field(network, "status.clusterNetwork"))
    if "pods" in ranges or real != PODS:
        values["networks.pods"] = real
    real = kube.field(network, "status.serviceNetwork")
    if "services" in ranges or real != SERVICES:
        values["networks.services"] = real
    network = cluster.get("operator.openshift.io/v1", "Network", "cluster")
    values["config.ovnKubernetesConfig"] = unusual(
        kube.field(network, "spec.defaultNetwork.ovnKubernetesConfig") or {}, config.get("ovnKubernetesConfig", {}),
        {"mtu": declaration.pod_mtu(call), "gatewayConfig": {"routingViaHost": False, "ipForwarding": "Restricted"}})
    real = auto_sizing(cluster)
    if real or "autoSizingReserved" in config.get("kubelet", {}):
        values["config.kubelet.autoSizingReserved"] = real
    return {"KubernetesCluster.spec." + name: value for name, value in values.items()
            if value not in (None, [], {})}


def pods(wanted, real):
    """The cluster fills in `hostPrefix`. An input that leaves it out would look different with it."""
    silent = [documents.pod_network(one) for one in wanted if "hostPrefix" not in one]
    return [{"cidr": one["cidr"]} if one in silent else one for one in real or []]


def unusual(real, wanted, usual):
    """The real values of the fields that the input has, and of the others that are not as usual. The operator of the
    cluster leaves out, or keeps empty, what is as usual."""
    found = {}
    for name, value in usual.items():
        if isinstance(value, dict):
            now, value = unusual(real.get(name) or {}, wanted.get(name, {}), value), {}
        else:
            now = real.get(name) or value
        if name in wanted or now != value:
            found[name] = now
    return found


def auto_sizing(cluster):
    done = set()
    for one in cluster.list("machineconfiguration.openshift.io/v1", "KubeletConfig"):
        if one["spec"].get("autoSizingReserved"):
            done.update(kube.field(one, "spec.machineConfigPoolSelector.matchLabels") or {})
    return {documents.POOL + name for name in documents.ROLES.values()} <= done


def of_others(call):
    """`read` of a cluster that others run (OPENSHIFT-128, CLUSTERS-27)."""
    cluster = kube.Cluster(call, call.secret_file(call.spec["kubeconfigRef"], "kubeconfig"))
    if not kube.field(version(cluster) or {}, "spec.clusterID"):
        raise Failure("clusters.wrong-product",
                      "The cluster of the kubeconfig of %s is not OpenShift: it has no `ClusterVersion`."
                      % call.unit)
    identity = cluster.get("v1", "Namespace", "kube-system")["metadata"]["uid"]
    if call.record.get("clusterID", identity) != identity:
        return call.answer("foreign", "The kubeconfig of %s leads to another cluster than before." % call.unit)
    ingress = cluster.get("config.openshift.io/v1", "Ingress", "cluster")
    server = cluster.command(["config", "view", "--minify", "-o", "jsonpath={.clusters[0].cluster.server}"])
    return call.answer("present", clusterID=identity, apiURL=server, appsDomain=ingress["spec"]["domain"],
                       kubernetesVersion=release(cluster))


def release(cluster):
    """The version of the Kubernetes API."""
    return cluster.raw("/version")["gitVersion"].lstrip("v")
