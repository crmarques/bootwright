"""The host cluster: its login, what it must have before the first machine, and the namespace."""

import json

from bootwright import kube
from bootwright.call import Failure, NoAnswer

OWNER = "bootwright.io/owner"
VM, CDI = "kubevirt.io/v1", "cdi.kubevirt.io/v1beta1"
VIRTUAL_DEFAULT = "storageclass.kubevirt.io/is-default-virt-class"
DEFAULT = "storageclass.kubernetes.io/is-default-class"


def provider(call):
    return call.objects["MachineProvider/" + call.spec["hardware"]["providerRef"]]["spec"]


def namespace(call):
    return provider(call)["config"]["namespace"]


def login(call):
    """The kubeconfig that the object of the host cluster has (KUBEVIRT-8)."""
    found = call.objects["KubernetesCluster/" + provider(call)["config"]["hostClusterRef"]]
    if found["spec"].get("managed", True):
        return found["facts"]["kubeconfig"]
    return call.secret_file(found["spec"]["kubeconfigRef"], "kubeconfig")


def connect(call):
    """The host cluster. It answers, or the call ends here."""
    cluster = kube.Cluster(call, login(call))
    try:
        cluster.raw("/version")
    except NoAnswer as error:
        raise NoAnswer("KubernetesCluster/%s gives no answer: %s" % (
            provider(call)["config"]["hostClusterRef"], error.message), error.detail, "kubevirt.no-answer") from None
    return cluster


def mine(call, found):
    return bool(found) and (found["metadata"].get("annotations") or {}).get(OWNER) == call.mark


def attachments(call):
    """The attachment of each NIC. One that names none uses the only one (PROVIDERS-67)."""
    known = provider(call).get("networkAttachments", [])
    return [next(one for one in known if nic.get("attachmentRef", known[0]["name"]) == one["name"])
            for nic in call.spec["hardware"].get("nics", [])]


def network_name(call, attachment):
    """What Multus calls it. A `ClusterUserDefinedNetwork` is in each of its namespaces under its own name."""
    network = attachment["config"]["hostNetwork"]
    return "%s/%s" % (network.get("namespace") or namespace(call), network["name"])


def storage_class(call, cluster):
    declared = provider(call)["config"].get("storageClassName")
    if declared:
        return declared
    marks = {one["metadata"]["name"]: one["metadata"].get("annotations") or {}
             for one in cluster.list("storage.k8s.io/v1", "StorageClass")}
    return next((name for mark in (VIRTUAL_DEFAULT, DEFAULT) for name, found in sorted(marks.items())
                 if found.get(mark) == "true"), None)


def check(call, cluster):
    """Refuses before anything is made when the host cluster lacks something (PROVIDERS-42)."""
    lacks = []
    if cluster.raw("/apis/" + VM) is None:
        lacks.append("KubeVirt does not answer")
    if not kube.field(cluster.get(CDI, "CDIConfig", "config"), "status.uploadProxyURL"):
        lacks.append("CDI has no address for uploads")
    nodes = cluster.list("v1", "Node", labels={"kubevirt.io/schedulable": "true"})
    if not any((kube.field(one, "status.allocatable") or {}).get("devices.kubevirt.io/kvm", "0") != "0"
               for one in nodes):
        lacks.append("no node takes virtual machines and offers KVM")
    lacks += storage_lacks(cluster, storage_class(call, cluster))
    for attachment in attachments(call):
        network = attachment["config"]["hostNetwork"]
        if network.get("kind") == "NetworkAttachmentDefinition":
            there = cluster.get("k8s.cni.cncf.io/v1", network["kind"], network["name"],
                                network.get("namespace") or namespace(call))
        else:
            there = cluster.get("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", network["name"])
            there = there and (kube.condition_of(there, "NetworkCreated") or {}).get("status") == "True"
        if not there:
            lacks.append("the network `%s` of the attachment `%s` does not exist or is not created yet"
                         % (network["name"], attachment["name"]))
    found = cluster.get("v1", "Namespace", namespace(call))
    lacks += namespace_lacks(call, found) if found else []
    if lacks:
        raise Failure("kubevirt.host-not-ready", "The host cluster `%s` is not ready for %s: %s." % (
            provider(call)["config"]["hostClusterRef"], call.unit, "; ".join(lacks)))


def storage_lacks(cluster, name):
    if name is None:
        return ["it has no default storage class, and the provider names none"]
    if cluster.get("storage.k8s.io/v1", "StorageClass", name) is None:
        return ["the storage class `%s` does not exist" % name]
    offers = kube.field(cluster.get(CDI, "StorageProfile", name), "status.claimPropertySets") or []
    if not any("ReadWriteMany" in one.get("accessModes", []) for one in offers):
        return ["the storage class `%s` does not offer `ReadWriteMany`" % name]
    return []


def namespace_lacks(call, found):
    labels, wanted = found["metadata"].get("labels") or {}, provider(call)["config"].get("namespaceLabels", {})
    return ["the namespace `%s` has not the label `%s=%s`" % (namespace(call), name, value)
            for name, value in wanted.items() if labels.get(name) != value]


def namespace_body(call):
    return {"apiVersion": "v1", "kind": "Namespace",
            "metadata": {"name": namespace(call), "labels": provider(call)["config"].get("namespaceLabels", {}),
                         "annotations": {OWNER: call.mark}}}


def make_namespace(call, cluster):
    """Makes it when it is missing, and changes none that is there (KUBEVIRT-9). Another machine can be faster."""
    if cluster.get("v1", "Namespace", namespace(call)):
        return
    try:
        cluster.command(["create", "-f", "-"], input=json.dumps(namespace_body(call)))
    except kube.Refused as error:
        if error.reason != "AlreadyExists":
            raise
