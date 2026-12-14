"""The KubeVirt arm's rules over a host cluster's API: names, ownership, the
provider proof, the VirtualMachine block and the machine port.

Every rule here is pure over a kubevirt_api.Client, so a fake API proves it:
objects are created, never applied over; a recorded UID proves ownership and
an owner mark recovers a lost create reply; a same-named object that neither
proves is foreign and refuses; only a 404 is absence, and a host that does
not answer is unknown, never absent.
"""

from __future__ import annotations

import hashlib
import json
import re
import time
from urllib.parse import quote

from ansible_collections.bootwright.core.plugins.module_utils.cluster_objects_model import timestamp
from ansible_collections.bootwright.core.plugins.module_utils.host_text import host_text
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_api import TRANSIENT_STATUSES, Answered, Refused, Unanswered, path
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_causes import failure

OWNER = "bootwright.io/owner"
MEDIA = "bootwright.io/media-identity"
DOMAIN = "bootwright.substrate.kubevirt.owner-v1"
MANAGED = ("app.kubernetes.io/managed-by", "bootwright")
CONTEXT, MACHINE = "bootwright.io/context", "bootwright.io/machine"
INCARNATION = "bootwright.io/ownership-id"
SPREAD = "bootwright.io/spread"
BIND = "cdi.kubevirt.io/storage.bind.immediate.requested"
DEFAULT_VIRT = "storageclass.kubevirt.io/is-default-virt-class"
DEFAULT_CLASS = "storageclass.kubernetes.io/is-default-class"
SCHEDULABLE = "kubevirt.io/schedulable"
KVM = "devices.kubevirt.io/kvm"
LOCALNET_CNI = "ovn-k8s-cni-overlay"
BRIDGE_CNI = ("bridge", "cnv-bridge")
CNI_TYPES = BRIDGE_CNI + (LOCALNET_CNI,)
TOPOLOGIES = ("localnet", "layer2", "layer3")
ACCESS_MODES = ("ReadWriteOnce", "ReadWriteMany", "ReadOnlyMany", "ReadWriteOncePod")
VOLUME_MODES = ("Filesystem", "Block")
INSTANCE_PHASES = ("Pending", "Scheduling", "Scheduled", "Running", "Succeeded", "Failed")
QUANTITY = re.compile(r"([0-9]{1,15})(k|M|G|T|P|E|Ki|Mi|Gi|Ti|Pi|Ei)?")
SKEW_SECONDS = 5
POLL_SECONDS = 5
POWER_SECONDS = 300
REPLACE_SECONDS = 60
VOLUME_SECONDS = 300
MAX_CLAIM_PAGES = 10
MAX_NODE_PAGES = 10
MAX_VM_NAME = 47
PROFILE_SECONDS = 120
MEDIA_VOLUME = "media"
GIB = 1 << 30
FINAL = ("Succeeded", "Failed")
CONDITION_MESSAGE = 200


def name(context, machine):
    digest = hashlib.sha256(("bootwright.substrate.kubevirt.name-v1\0" + context + "\0" + machine).encode()).hexdigest()
    suffix = "-" + digest[:8]
    return machine[:MAX_VM_NAME - len(suffix)].rstrip("-") + suffix


def machine_labels(identity):
    return dict(labels(identity["context"], identity["object"]), **{INCARNATION: context_incarnation(identity)})


def context_incarnation(identity):
    value = identity.get("ownershipId", "") if isinstance(identity, dict) else ""
    if not isinstance(value, str) or re.fullmatch(r"ctx-[0-9a-f]{32}", value) is None:
        raise Refused("the frozen Machine has no valid context ownership identity")
    return value


def incarnation_label(live):
    return (((live or {}).get("metadata") or {}).get("labels") or {}).get(INCARNATION)


def carries_incarnation(live, owner):
    return bool(owner) and incarnation_label(live) == owner


def machine_mark(operation, block, kind, namespace, object_name, owner):
    return hashlib.sha256("\0".join((DOMAIN, owner, operation, block, kind, namespace, object_name)).encode()).hexdigest()


def labels(context, machine):
    return {MANAGED[0]: MANAGED[1], CONTEXT: context, MACHINE: machine}


def derives(live, vm):
    """Whether a live object's labels derive the VirtualMachine name it is addressed by."""
    held = (live.get("metadata") or {}).get("labels") or {}
    if held.get(MANAGED[0]) != MANAGED[1] or not isinstance(held.get(CONTEXT), str) or not isinstance(held.get(MACHINE), str):
        return False
    return name(held[CONTEXT], held[MACHINE]) == vm


def uid(live):
    return ((live or {}).get("metadata") or {}).get("uid") or ""


def ownership(kind, live, receipts, context):
    """own, foreign or absent: a receipt's UID proves it; else the mark and a creation after registration."""
    if live is None:
        return "absent"
    metadata = live.get("metadata") or {}
    if not carries_incarnation(live, context["ownershipId"]):
        return "foreign"
    held = next((r for r in receipts if r["kind"] == kind and r["name"] == metadata.get("name")), None)
    if held is not None:
        return "own" if held["uid"] and metadata.get("uid") == held["uid"] else "foreign"
    expected = machine_mark(context["operation"], context["block"], kind, metadata.get("namespace", ""),
                            metadata.get("name", ""), context["ownershipId"])
    if (metadata.get("annotations") or {}).get(OWNER) != expected or not metadata.get("uid"):
        return "foreign"
    try:
        recent = timestamp(str(metadata["creationTimestamp"])) >= timestamp(str(context["registered"])) - SKEW_SECONDS
    except (KeyError, TypeError, ValueError):
        return "foreign"
    return "own" if recent else "foreign"


def controlled_by(live, owner_uid):
    """Whether an object's controller owner reference names exactly this owner."""
    return any(ref.get("controller") and ref.get("uid") == owner_uid
               for ref in ((live or {}).get("metadata") or {}).get("ownerReferences") or [])


def owned_by(live, owner_uids):
    return any(ref.get("uid") in owner_uids for ref in ((live or {}).get("metadata") or {}).get("ownerReferences") or [])


class Host:
    """One request's view of the host: its paths, a deadline and the cluster pin."""

    def __init__(self, client, namespace, deadline, clock=time.time, sleep=time.sleep, pin=None):
        self.client, self.namespace, self.deadline = client, namespace, deadline
        self.clock, self.sleep = clock, sleep
        self.pin = pin or {}

    def vm(self, vm=""):
        return path("kubevirt.io", "v1", "virtualmachines", self.namespace, vm)

    def vmi(self, vm):
        return path("kubevirt.io", "v1", "virtualmachineinstances", self.namespace, vm)

    def dv(self, volume=""):
        return path("cdi.kubevirt.io", "v1beta1", "datavolumes", self.namespace, volume)

    def pvc(self, claim=""):
        return path("", "v1", "persistentvolumeclaims", self.namespace, claim)

    def subresource(self, vm, verb):
        return path("subresources.kubevirt.io", "v1", "virtualmachines", self.namespace, vm, verb)

    def cluster_uid(self):
        live = self.client.get(path("", "v1", "namespaces", name="kube-system"))
        if live is None or not uid(live):
            raise Refused("the host answered without a kube-system namespace")
        return uid(live)

    def remaining(self):
        return self.deadline - self.clock()

    def wait(self, read, done, seconds):
        """Poll read until done holds or the bound ends; the last reading either way.

        A read the host answers transiently (a refused or reset connection, or
        HTTP 429, 502, 503 or 504) is not done and is polled again; when the bound
        ends after one, that error is raised rather than a stale reading returned.
        """
        end = min(self.deadline, self.clock() + seconds)
        while True:
            try:
                value, transient = read(), None
            except (Unanswered, Answered) as error:
                if not transient_error(error):
                    raise
                value, transient = None, error
            if transient is None and done(value):
                return value
            if self.clock() + POLL_SECONDS > end:
                if transient is not None:
                    raise transient
                return value
            self.sleep(POLL_SECONDS)


def transient_error(error):
    """Whether a host answer is one a later reading may find changed."""
    return error.transient if isinstance(error, Unanswered) else error.status in TRANSIENT_STATUSES


def answered_detail(error, where):
    """The bounded detail of a read the host answered with an error: its status and what was read."""
    return "HTTP %d %s" % (error.status, where)


def answered_failure(error, where):
    return failure("credential-refused" if error.status in (401, 403) else "read-refused", answered_detail(error, where))


def answered_reason(error):
    if error.status in (401, 403):
        return ("the host refused the kubeconfig's credential (HTTP %d); if it was rotated or expired, continue with "
                "--authorize rebind=<kubeconfig Secret>" % error.status)
    return "the host answered HTTP %d%s" % (error.status, (" (" + error.reason + ")") if error.reason else "")


# The provider proof.

def proof(client, request, clock=time.time, sleep=time.sleep):
    """Every check of the provider proof, in order; a check that cannot be read is a failure naming it."""
    evidence = {"failures": [], "kubeSystemUID": "", "macPool": "unknown", "networks": [], "postcondition": False,
                "readWriteMany": False, "rootAccessModes": [], "rootVolumeMode": "", "schedulableNodes": 0,
                "server": client.server, "storageClass": "", "uploadProxy": "", "version": ""}
    failures = evidence["failures"]

    def read(resource, query=""):
        try:
            return client.get(resource, query)
        except Unanswered:
            failures.append(failure("read-unanswered", resource))
        except Answered as error:
            failures.append(answered_failure(error, resource))
        return False

    version = read("/version")
    if version is False:
        return evidence
    if version is None or not isinstance(version.get("gitVersion"), str):
        failures.append(failure("not-kubernetes"))
        return evidence
    evidence["version"] = host_text(version["gitVersion"])
    kubevirt = read("/apis/subresources.kubevirt.io/v1/version")
    if kubevirt is None:
        failures.append(failure("virtualization-absent"))
    host = Host(client, request["namespace"], clock() + 600, clock, sleep)
    system = read(path("", "v1", "namespaces", name="kube-system"))
    if system is None:
        failures.append(failure("cluster-identity-absent"))
    elif system:
        evidence["kubeSystemUID"] = uid(system)
    namespace = read(path("", "v1", "namespaces", name=request["namespace"]))
    if namespace and uid(namespace):
        evidence["namespaceUID"] = uid(namespace)
    else:
        failures.append(failure("namespace-absent", request["namespace"]))
    config = read(path("cdi.kubevirt.io", "v1beta1", "cdiconfigs", name="config"))
    if config is None:
        failures.append(failure("cdi-config-absent"))
    elif config:
        proxy = (config.get("status") or {}).get("uploadProxyURL") or ""
        if proxy:
            evidence["uploadProxy"] = host_text(proxy if "://" in proxy else "https://" + proxy)
        else:
            failures.append(failure("upload-proxy-unpublished"))
    ingress = read(path("", "v1", "configmaps", "openshift-config-managed", "default-ingress-cert"))
    if ingress is None or (ingress and "-----BEGIN CERTIFICATE-----" not in ((ingress.get("data") or {}).get("ca-bundle.crt") or "")):
        failures.append(failure("ingress-ca-unpublished"))
    root_class(read, request, evidence, host)
    evidence["schedulableNodes"] = schedulable_nodes(read, failures)
    for access in request["access"]:
        allowed(client, host, access, failures)
    for network in request["networks"]:
        evidence["networks"].append(network_present(read, network, failures, client))
    evidence["macPool"] = mac_pool(client, request["macAddresses"])
    evidence["postcondition"] = not failures
    return evidence


def root_class(read, request, evidence, host):
    failures = evidence["failures"]
    chosen = request.get("storageClass") or default_class(read, failures)
    if not chosen:
        return
    evidence["storageClass"] = chosen
    resource = path("cdi.kubevirt.io", "v1beta1", "storageprofiles", name=chosen)
    profile = read(resource)
    end = min(host.deadline, host.clock() + PROFILE_SECONDS)
    # CDI fills a new class's StorageProfile shortly after the class appears.
    while (profile is None or profile and not claim_sets(profile)) and host.clock() + POLL_SECONDS <= end:
        host.sleep(POLL_SECONDS)
        profile = read(resource)
    if profile is None:
        failures.append(failure("storage-profile-absent", chosen))
    if not profile:
        return
    sets = claim_sets(profile)
    if not sets:
        failures.append(failure("claim-sets-absent", chosen))
        return
    first = sets[0] if isinstance(sets[0], dict) else {}
    modes = [mode for mode in first.get("accessModes") or [] if isinstance(mode, str)]
    evidence["rootAccessModes"] = [mode for mode in modes if mode in ACCESS_MODES][:8]
    evidence["rootVolumeMode"] = first["volumeMode"] if first.get("volumeMode") in VOLUME_MODES else ""
    evidence["readWriteMany"] = "ReadWriteMany" in modes
    if not evidence["readWriteMany"]:
        failures.append(failure("root-class-not-rwx", chosen))


def default_class(read, failures):
    """The one class the winning default annotation marks, or a failure naming every class it marks."""
    classes = read(path("storage.k8s.io", "v1", "storageclasses"))
    if classes is None:
        failures.append(failure("storage-classes-absent"))
    if not classes:
        return ""
    items = [item for item in classes.get("items") or [] if isinstance(item, dict)]
    for annotation in (DEFAULT_VIRT, DEFAULT_CLASS):
        named = sorted(str((item.get("metadata") or {}).get("name"))[:253] for item in items
                       if ((item.get("metadata") or {}).get("annotations") or {}).get(annotation) == "true")
        if len(named) == 1:
            return named[0]
        if named:
            failures.append(failure("default-class-ambiguous", ", ".join(named)))
            return ""
    failures.append(failure("default-class-absent"))
    return ""


def claim_sets(profile):
    sets = (profile.get("status") or {}).get("claimPropertySets")
    return sets if isinstance(sets, list) else []


def schedulable_nodes(read, failures):
    """How many nodes KubeVirt marks schedulable with KVM allocatable; a failure when none is or the list cannot be read."""
    count, token = 0, ""
    for ignored_page in range(MAX_NODE_PAGES):
        listing = read(path("", "v1", "nodes"), "limit=500" + ("&continue=" + token if token else ""))
        if listing is None:
            failures.append(failure("nodes-absent"))
        if not listing:
            return 0
        for item in listing.get("items") or []:
            if isinstance(item, dict) and ((item.get("metadata") or {}).get("labels") or {}).get(SCHEDULABLE) == "true" and \
                    quantity(((item.get("status") or {}).get("allocatable") or {}).get(KVM)) > 0:
                count += 1
        token = (listing.get("metadata") or {}).get("continue") or ""
        if not token:
            if not count:
                failures.append(failure("nodes-unschedulable"))
            return count
    failures.append(failure("nodes-unbounded"))
    return 0


def quantity(value):
    """A Kubernetes quantity's whole value, such as 1k for the 1000 KVM devices KubeVirt advertises; 0 for anything else."""
    matched = QUANTITY.fullmatch(value) if isinstance(value, str) else None
    if matched is None:
        return 0
    suffix = matched.group(2) or ""
    scale = 1024 ** ("KMGTPE".index(suffix[0]) + 1) if suffix.endswith("i") else 1000 ** ("kMGTPE".index(suffix) + 1) if suffix else 1
    return int(matched.group(1)) * scale


def allowed(client, host, access, failures):
    review = {"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectAccessReview",
              "spec": {"resourceAttributes": {"namespace": host.namespace, "group": access.get("group", ""),
                                              "resource": access["resource"], "subresource": access.get("subresource", ""),
                                              "verb": access["verb"]}}}
    label = "%s %s%s" % (access["verb"], access["resource"], "/" + access["subresource"] if access.get("subresource") else "")
    try:
        status, body = client.request("POST", path("authorization.k8s.io", "v1", "selfsubjectaccessreviews"), review, idempotent=True)
    except Unanswered:
        failures.append(failure("permission-unread", label))
        return
    if status not in (200, 201) or not isinstance(body, dict):
        failures.append(failure("permission-unread", "%s HTTP %d" % (label, status)))
    elif not (body.get("status") or {}).get("allowed"):
        failures.append(failure("permission-denied", "%s in %s" % (label, host.namespace)))


def network_present(read, network, failures, client):
    label, where = network["attachment"], "%s/%s" % (network["namespace"], network["name"])
    attachment = {"attachment": label, "cniType": "", "present": False}
    definition = read(path("k8s.cni.cncf.io", "v1", "network-attachment-definitions", network["namespace"], network["name"]))
    if definition is None:
        failures.append(failure("attachment-absent", "%s %s" % (label, where)))
    if not definition:
        return attachment
    try:
        members = json.loads((definition.get("spec") or {}).get("config"))
    except (TypeError, ValueError):
        members = None
    if not isinstance(members, dict):
        failures.append(failure("attachment-config-invalid", "%s %s" % (label, where)))
        return attachment
    record_kind(attachment, members)
    refusal = kind_refusal(network, attachment, members)
    if refusal:
        failures.append(failure(refusal, "%s %s type %s" % (label, where, printable(first_plugin(members).get("type")) or "none")))
        return attachment
    if network.get("derived") and not network_created(client, network, failures):
        return attachment
    attachment["present"] = True
    return attachment


def printable(value, limit=63):
    return "".join(char for char in value if char.isprintable())[:limit] if isinstance(value, str) else ""


def first_plugin(members):
    """A plugin list's first plugin, which a bridge definition chains others after; the config itself otherwise."""
    plugins = members.get("plugins")
    if "type" not in members and isinstance(plugins, list) and plugins and isinstance(plugins[0], dict):
        return plugins[0]
    return members


def closed(value, known):
    """A value of a closed set, `other` for any other text and empty for none."""
    return value if value in known else ("other" if value else "")


def record_kind(attachment, members):
    """The CNI type, topology, MTU and, for a bridge, MAC spoof checking a definition's config declares."""
    members = first_plugin(members)
    attachment["cniType"] = closed(printable(members.get("type")), CNI_TYPES)
    if isinstance(members.get("topology"), str):
        attachment["topology"] = closed(printable(members["topology"]), TOPOLOGIES)
    mtu = members.get("mtu")
    if isinstance(mtu, int) and not isinstance(mtu, bool) and 0 < mtu < 1 << 20:
        attachment["mtu"] = mtu
    if attachment["cniType"] in BRIDGE_CNI and isinstance(members.get("macspoofchk"), bool):
        attachment["macSpoofCheck"] = members["macspoofchk"]


def kind_refusal(network, attachment, members):
    """The cause for a definition that is neither a Localnet ClusterUserDefinedNetwork's nor a bridge; empty when it is the one its reference names."""
    if network.get("derived"):
        if attachment["cniType"] != LOCALNET_CNI or attachment.get("topology") != "localnet":
            return "attachment-not-localnet"
        return "attachment-ipam-enabled" if "subnets" in members else ""
    return "" if attachment["cniType"] in BRIDGE_CNI else "attachment-not-bridge"


def network_created(client, network, failures):
    """Require positive evidence that the declared ClusterUserDefinedNetwork exists and is ready."""
    where = "%s %s" % (network["attachment"], network["derived"])
    try:
        live = client.get(path("k8s.ovn.org", "v1", "clusteruserdefinednetworks", name=network["derived"]))
    except Unanswered:
        failures.append(failure("network-unread", where))
        return False
    except Answered as error:
        failures.append(failure("network-unread", "%s HTTP %d" % (where, error.status)))
        return False
    if live is None:
        failures.append(failure("network-absent", where))
        return False
    conditions = (live.get("status") or {}).get("conditions") or []
    created = [c for c in conditions if isinstance(c, dict) and c.get("type") == "NetworkCreated"]
    config = (live.get("spec") or {}).get("network") or {}
    localnet = config.get("localnet") or {}
    if (config.get("topology") != "Localnet" or localnet.get("role") != "Secondary"
            or (localnet.get("ipam") or {}).get("mode") != "Disabled"):
        failures.append(failure("network-config-invalid", where))
        return False
    if len(created) != 1 or created[0].get("status") != "True":
        failures.append(failure("network-not-created", where))
        return False
    return True


def mac_pool(client, macs):
    """Where the pinned MACs fall against KubeMacPool's range, read where the credential may; never a failure."""
    try:
        config = client.get(path("", "v1", "configmaps", "openshift-cnv", "kubemacpool-mac-range-config"))
    except (Unanswered, Answered):
        return "unknown"
    data = (config or {}).get("data") or {}
    try:
        start, end = (int(data[key].replace(":", ""), 16) for key in ("RANGE_START", "RANGE_END"))
        pinned = [int(mac.replace(":", ""), 16) for mac in macs]
    except (KeyError, ValueError, AttributeError):
        return "unknown"
    if not pinned:
        return "outside"
    inside = [start <= value <= end for value in pinned]
    return "inside" if all(inside) else ("outside" if not any(inside) else "unknown")


# The VirtualMachine block.

def storage_class(request, context):
    return request.get("storageClass") or context["pinned"]["storageClass"]


def root_source(request, context):
    source = request.get("templateSnapshot")
    if source is None:
        return {"blank": {}}
    check = context["pinned"].get("templateSnapshot") or {}
    if (check.get("namespace") != source["namespace"] or check.get("snapshotName") != source["name"]
            or check.get("snapshotUID") != source["uid"] or not check.get("volumeSnapshot")):
        raise Refused("the provider did not prove the frozen template snapshot")
    return {"snapshot": {"namespace": check["namespace"], "name": check["volumeSnapshot"]}}


BINARY_UNITS = ("Ki", "Mi", "Gi", "Ti", "Pi", "Ei")


def binary_quantity(amount, unit):
    """A positive amount of a binary unit in the canonical form the API server stores a quantity in, the largest unit that
    divides it: 32768 Mi reads back as 32Gi, so a body written as 32768Mi would differ from itself on the next read."""
    index = BINARY_UNITS.index(unit)
    while amount > 0 and amount % 1024 == 0 and index + 1 < len(BINARY_UNITS):
        amount, index = amount // 1024, index + 1
    return "%d%s" % (amount, BINARY_UNITS[index])


def vm_body(request, context):
    """The one VirtualMachine this block creates, with its root DataVolume template."""
    vm, namespace = request["name"], request["namespace"]
    held = machine_labels(request["identity"])

    def owner(kind, object_name):
        return machine_mark(context["operation"], context["block"], kind, namespace, object_name, held[INCARNATION])

    devices = {
        "disks": [{"name": "root", "bootOrder": 1, "disk": {"bus": "virtio"}}],
        "interfaces": [{"name": "nic%d" % index, "bridge": {}, "macAddress": iface["macAddress"]}
                       for index, iface in enumerate(request["interfaces"])],
    }
    if request.get("tpm") is not None:
        devices["tpm"] = {"persistent": bool(request["tpm"]["persistent"])}
    memory = binary_quantity(request["memoryMiB"], "Mi")
    template = {"labels": held}
    placement = {}
    if request.get("spread"):
        template = {"labels": dict(held, **{SPREAD: request["spread"]})}
        term = {"labelSelector": {"matchLabels": {SPREAD: request["spread"]}},
                "topologyKey": "kubernetes.io/hostname"}
        if request.get("requiredSpread"):
            anti = {"requiredDuringSchedulingIgnoredDuringExecution": [term]}
        else:
            anti = {"preferredDuringSchedulingIgnoredDuringExecution": [{"weight": 100, "podAffinityTerm": term}]}
        placement = {"affinity": {"podAntiAffinity": anti}}
    return {
        "apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine",
        "metadata": {"name": vm, "namespace": namespace, "labels": held, "annotations": {OWNER: owner("VirtualMachine", vm)}},
        "spec": {
            "runStrategy": "Manual",
            "dataVolumeTemplates": [{
                "metadata": {"name": request["rootVolume"], "labels": held,
                             "annotations": {OWNER: owner("DataVolume", request["rootVolume"]), BIND: "true"}},
                "spec": {"source": root_source(request, context),
                         "storage": {"resources": {"requests": {"storage": binary_quantity(request["diskGiB"], "Gi")}},
                                     "storageClassName": storage_class(request, context)}},
            }],
            "template": {
                "metadata": template,
                "spec": dict(placement, **{
                    "domain": {"cpu": {"cores": request["cpu"], "sockets": 1, "threads": 1},
                               "memory": {"guest": memory}, "resources": {"requests": {"memory": memory}},
                               "firmware": {"bootloader": {"efi": {"secureBoot": False}}},
                               "devices": devices},
                    "evictionStrategy": "LiveMigrate",
                    "networks": [{"name": "nic%d" % index, "multus": {"networkName": iface["network"]}}
                                 for index, iface in enumerate(request["interfaces"])],
                    "volumes": [{"name": "root", "dataVolume": {"name": request["rootVolume"]}}],
                }),
            },
        },
    }


def frozen_difference(request, context, live):
    """The first frozen field a live VirtualMachine differs from, ignoring the media volume the port adds."""
    from ansible_collections.bootwright.core.plugins.module_utils.cluster_objects_model import difference
    wanted = vm_body(request, context)["spec"]
    spec = json.loads(json.dumps(live.get("spec") or {}))
    template = (spec.get("template") or {}).get("spec") or {}
    devices = (template.get("domain") or {}).get("devices") or {}
    devices["disks"] = [disk for disk in devices.get("disks") or [] if disk.get("name") != MEDIA_VOLUME]
    template["volumes"] = [volume for volume in template.get("volumes") or [] if volume.get("name") != MEDIA_VOLUME]
    if request.get("tpm") is None and "tpm" in devices:
        return "spec.template.spec.domain.devices.tpm"
    for template_entry in wanted["dataVolumeTemplates"]:
        metadata = template_entry["metadata"]
        template_entry["metadata"] = {"name": metadata["name"], "labels": {INCARNATION: metadata["labels"][INCARNATION]}}
    return difference(wanted, spec)


def receipt_for(receipts, kind, object_name):
    return next((r for r in receipts if r["kind"] == kind and r["name"] == object_name), None)


def keep(receipts, kind, object_name, live, basis):
    if receipt_for(receipts, kind, object_name) is None:
        receipts.append({"basis": basis, "kind": kind, "name": object_name, "uid": uid(live)})


def base_evidence(server):
    return {"absent": False, "answered": False, "foreign": False, "instance": "", "kubeSystemUID": "", "owned": False,
            "postcondition": False, "receipts": [], "server": server, "virtualMachine": "", "volumes": []}


def pinned(host, context):
    # The controller checked both namespace UIDs before issuing the scoped
    # token. The guest account can only read its own identity in this namespace.
    pin = context["pinned"]
    if pin.get("serviceAccount"):
        account = host.client.get(path("", "v1", "serviceaccounts", host.namespace, pin["serviceAccount"]))
        if not pin.get("accountUID") or not account or uid(account) != pin["accountUID"]:
            raise Refused("the scoped service account changed")
        return pin["kubeSystemUID"]
    live = host.cluster_uid()
    expected = context["pinned"]["kubeSystemUID"]
    namespace_uid = context["pinned"].get("namespaceUID")
    if namespace_uid:
        namespace = host.client.get(path("", "v1", "namespaces", name=host.namespace))
        if uid(namespace) != namespace_uid:
            raise Refused("the provider namespace changed")
    if expected and live != expected:
        raise Refused("the host cluster the kubeconfig reaches is not the one the provider proof recorded (kube-system UID differs)")
    return live


def namespace_items(host, resource):
    """Read the whole namespace. Partial lists cannot prove a disk unused."""
    token = ""
    for _ in range(MAX_CLAIM_PAGES):
        query = "limit=500" + ("&continue=" + quote(token, safe="") if token else "")
        listing = host.client.get(resource, query)
        if not isinstance(listing, dict) or not isinstance(listing.get("items"), list):
            raise Unanswered()
        yield from listing["items"]
        token = (listing.get("metadata") or {}).get("continue")
        if not token:
            return
    raise Unanswered()


def prove_unused(host, request, owner):
    """Exclude other consumers, including stopped VMs and pending pods."""
    slots = {request["rootVolume"], request["mediaVolume"]}
    for resource in (host.vm(), host.vmi(""), path("", "v1", "pods", host.namespace)):
        for item in namespace_items(host, resource):
            spec = item.get("spec")
            if not isinstance(spec, dict):
                raise Unanswered()
            if resource == host.vm():
                if owner and uid(item) == owner:
                    continue
                spec = (spec.get("template") or {}).get("spec")
                if not isinstance(spec, dict):
                    raise Unanswered()
            for volume in spec.get("volumes") or []:
                claim = (volume.get("persistentVolumeClaim") or {}).get("claimName")
                data = (volume.get("dataVolume") or {}).get("name")
                if claim in slots or data in slots:
                    raise Refused("another workload references a reserved disk")


def read_machine(host, request, context, receipts, *, prove_shape=False):
    """One observation of the VirtualMachine and everything it owns; Unanswered leaves answered false."""
    context = dict(context, ownershipId=context_incarnation(request["identity"]))
    evidence = base_evidence(host.client.server)
    vm = request["name"]
    try:
        evidence["kubeSystemUID"] = pinned(host, context)
        live = host.client.get(host.vm(vm))
        state = ownership("VirtualMachine", live, receipts, context)
        owners = {r["uid"] for r in receipts if r["uid"]}
        if state == "foreign":
            evidence["foreign"] = True
        elif state == "own":
            if prove_shape:
                prove_frozen(request, context, live)
            evidence["owned"], evidence["virtualMachine"] = True, vm
            keep(receipts, "VirtualMachine", vm, live, "mark-recovered")
            owners.add(uid(live))
        instance = host.client.get(host.vmi(vm))
        if instance is not None:
            evidence["instance"] = phase_of(instance)
        if request.get("blankAllocation"):
            if instance is not None:
                raise Refused("a blank allocation must have no running or pending instance")
            prove_unused(host, request, uid(live))
        for volume in (request["rootVolume"], request["mediaVolume"]):
            held = host.client.get(host.dv(volume))
            mine = (held is not None and carries_incarnation(held, context["ownershipId"])
                    and (owned_by(held, owners) or ownership("DataVolume", held, receipts, context) == "own"))
            recorded = receipt_for(receipts, "DataVolume", volume)
            if recorded and held is not None and uid(held) != recorded["uid"]:
                mine = False
            if held is not None and not mine:
                evidence["foreign"] = True
            if mine:
                keep(receipts, "DataVolume", volume, held, "owner-referenced")
                owners.add(uid(held))
            if request.get("blankAllocation") and held is not None:
                if volume != request["rootVolume"] or (held.get("spec") or {}).get("source") != {"blank": {}}:
                    raise Refused("unexpected media or nonblank root volume")
            if volume == request["rootVolume"]:
                evidence["postcondition"] = bool(mine and (held.get("status") or {}).get("phase") == "Succeeded")
            evidence["volumes"].append({"kind": "DataVolume", "name": volume, "present": bool(mine)})
        held_claims = claims(host, owners)
        root = request["rootVolume"]
        claim = host.client.get(host.pvc(root))
        recorded = receipt_for(receipts, "PersistentVolumeClaim", root)
        if claim is not None and (not owned_by(claim, owners) or (recorded and uid(claim) != recorded["uid"])):
            evidence["foreign"] = True
        if request.get("blankAllocation") and state == "own":
            root_disk = receipt_for(receipts, "DataVolume", root)
            if (not root_disk or not uid(claim) or not owned_by(claim, {root_disk["uid"]})
                    or (claim.get("status") or {}).get("phase") != "Bound"
                    or not any(item["name"] == root and item["uid"] == uid(claim) for item in held_claims)):
                evidence["postcondition"] = False
        if claim is not None and not any(item["name"] == root for item in held_claims):
            evidence["postcondition"] = False
            evidence["foreign"] = True
        if not any(v["name"] == request["mediaVolume"] for v in held_claims) and media_claim(host, request["mediaVolume"], vm):
            held_claims = sorted(held_claims + [{"kind": "PersistentVolumeClaim", "name": request["mediaVolume"], "present": True}],
                                 key=lambda v: v["name"])
        evidence["volumes"].extend(held_claims)
        evidence["answered"] = True
    except Unanswered:
        evidence["answered"], evidence["postcondition"] = False, False
    evidence["receipts"] = sorted(receipts, key=lambda r: (r["kind"], r["name"]))
    return evidence


def media_claim(host, volume, vm):
    """Whether the upload claim a live eject left still exists: its DataVolume is gone, so no receipt holds the
    owner's UID, and it is counted present by its owner's kind and name or by labels that derive the VirtualMachine."""
    held = host.client.get(host.pvc(volume))
    if held is None:
        return False
    references = (held.get("metadata") or {}).get("ownerReferences") or []
    return derives(held, vm) or any(ref.get("kind") == "DataVolume" and ref.get("name") == volume for ref in references)


def claims(host, owners):
    """Every claim in the namespace an owner reference ties to the VirtualMachine or one of its DataVolumes."""
    found = []
    for item in namespace_items(host, host.pvc()):
        if owned_by(item, owners):
            found.append({"kind": "PersistentVolumeClaim", "name": str(item["metadata"]["name"])[:253], "present": True, "uid": uid(item)})
    return sorted(found, key=lambda v: v["name"])


class MachineDrifted(Refused):
    def __init__(self, field):
        self.field = field
        super().__init__("the VirtualMachine differs from its frozen request")


def prove_frozen(request, context, live):
    drift = frozen_difference(request, context, live)
    if drift:
        raise MachineDrifted(drift.removeprefix("spec.").replace("[", ".").replace("]", "").replace("/", "@"))


def settled(evidence, request):
    """Fill absent and postcondition for an observation that answered."""
    present = [v for v in evidence["volumes"] if v["present"]]
    if evidence["answered"] and not evidence["owned"] and not evidence["foreign"] and not present and not evidence["instance"]:
        evidence["absent"], evidence["postcondition"] = True, True
    elif evidence["answered"] and evidence["owned"] and not evidence["foreign"]:
        root = any(v["kind"] == "DataVolume" and v["name"] == request["rootVolume"] and v["present"] for v in evidence["volumes"])
        evidence["postcondition"] = evidence["postcondition"] and root and receipt_for(evidence["receipts"], "VirtualMachine", request["name"]) is not None
    return evidence


def power_object(host, resource, vm, kind):
    """Only NotFound for the exact named resource proves absence, including when a CRD is missing."""
    status, body = host.client.request("GET", resource, idempotent=True)
    if not isinstance(body, dict):
        raise Refused("the host did not identify the machine resource")
    if status == 404:
        details = body.get("details")
        if (isinstance(details, dict) and body.get("kind") == "Status" and body.get("reason") == "NotFound" and details.get("name") == vm
                and details.get("group") == "kubevirt.io" and details.get("kind") == kind.lower() + "s"):
            return None
    if status != 200:
        raise Answered(status, body)
    metadata = (body or {}).get("metadata") or {}
    if (body.get("apiVersion") != "kubevirt.io/v1" or body.get("kind") != kind or metadata.get("namespace") != host.namespace
            or metadata.get("name") != vm or not uid(body)):
        raise Refused("the host answered with a different machine object")
    return body


def observe_power(host, request):
    """Admission reads exact objects without acquiring access, checking storage or changing the cluster."""
    owner = context_incarnation(request["identity"])
    vm = request["name"]
    result = base_evidence(host.client.server)
    result["kubeSystemUID"] = host.cluster_uid()
    live = power_object(host, host.vm(vm), vm, "VirtualMachine")
    instance = power_object(host, host.vmi(vm), vm, "VirtualMachineInstance")
    result["answered"] = True
    if live is None:
        result["absent"] = instance is None
        result["foreign"] = instance is not None
        return result
    result["virtualMachine"] = vm
    # Under any other run strategy KubeVirt may start an absent or final instance on its own.
    held_off = (live.get("spec") or {}).get("runStrategy") in ("Manual", "Halted")
    result["foreign"] = (not held_off or not derives(live, vm) or not carries_incarnation(live, owner)
                         or (instance is not None and not controlled_by(instance, uid(live))))
    result["instance"] = phase_of(instance)
    result["receipts"] = [{"kind": "VirtualMachine", "name": vm, "uid": uid(live), "basis": "observed"}]
    return result


def observe(host, request, context):
    evidence = settled(read_machine(host, request, context, [dict(r) for r in context["pinned"]["receipts"]], prove_shape=True), request)
    if request.get("templateSnapshot") and evidence["owned"] and evidence["postcondition"]:
        prove_clone_root(host, request, context, evidence)
        if not context["pinned"].get("templateCloneCompleted"):
            if running(evidence["instance"]):
                raise Refused("the template clone must remain stopped during creation")
            prove_clone_source(host, request, context)
        evidence["templateSnapshot"] = context["pinned"]["templateSnapshot"]
    return evidence


def prove_clone_source(host, request, context):
    from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_template import read_template_source

    check = context["pinned"].get("templateSnapshot")
    if not check:
        raise Refused("the provider has no backing proof for the template snapshot")
    newest = read_template_source(host.client, context["pinned"]["kubeSystemUID"], request["templateSnapshot"])
    if newest != check:
        raise Refused("the backing of the template snapshot changed after the provider proved it")


def prove_clone_storage(host, request, context):
    check = context["pinned"].get("templateSnapshot") or {}
    if check.get("restoreBytes", 0) <= 0 or check["restoreBytes"] > request["diskGiB"] * GIB:
        raise Refused("the requested root disk is smaller than the proved template restore size")
    target = storage_class(request, context)
    storage = host.client.get(path("storage.k8s.io", "v1", "storageclasses", name=target))
    if storage is None or storage.get("provisioner") != check.get("driver"):
        raise Refused("the target storage class does not use the proved snapshot CSI driver")


def prove_clone_root(host, request, context, evidence):
    volume = request["rootVolume"]
    recorded = receipt_for(evidence["receipts"], "DataVolume", volume)
    held = host.client.get(host.dv(volume))
    if (recorded is None or not held or uid(held) != recorded["uid"]
            or (held.get("spec") or {}).get("source") != root_source(request, context)
            or (held.get("status") or {}).get("phase") != "Succeeded"):
        raise Refused("the owned root DataVolume does not prove the completed template clone")
    claim = host.client.get(host.pvc(volume))
    if not claim or not uid(claim) or not controlled_by(claim, recorded["uid"]) or (claim.get("status") or {}).get("phase") != "Bound":
        raise Refused("the template clone has no bound root claim owned by its DataVolume")
    earlier = receipt_for(context["pinned"]["receipts"], "PersistentVolumeClaim", volume)
    if earlier is not None and earlier["uid"] != uid(claim):
        raise Refused("the bound clone root claim was replaced")
    keep(evidence["receipts"], "PersistentVolumeClaim", volume, claim, "owner-referenced")
    evidence["receipts"].sort(key=lambda entry: (entry["kind"], entry["name"]))


def prove_new_slots_empty(host, request):
    """Refuse before creation if a native instance or either data slot is still occupied."""
    root, media = request["rootVolume"], request["mediaVolume"]
    resources = (host.vmi(request["name"]), host.dv(root), host.pvc(root), host.dv(media), host.pvc(media))
    if any(host.client.get(resource) is not None for resource in resources):
        purpose = "this template clone" if request.get("templateSnapshot") else "this VirtualMachine"
        raise Refused("a target instance, DataVolume or root claim exists before creating " + purpose)


def apply(host, request, context):
    """Create the VirtualMachine once, adopt it after a lost reply, and wait for its root disk; (changed, evidence)."""
    context = dict(context, ownershipId=context_incarnation(request["identity"]))
    receipts = [dict(r) for r in context["pinned"]["receipts"]]
    vm, changed = request["name"], False
    pinned(host, context)
    live = host.client.get(host.vm(vm))
    state = ownership("VirtualMachine", live, receipts, context)
    if state == "foreign":
        raise Refused("VirtualMachine %s/%s exists and is not this context's" % (request["namespace"], vm))
    if request.get("templateSnapshot"):
        prove_clone_source(host, request, context)
        prove_clone_storage(host, request, context)
        if live is not None and running(instance_phase(host, vm)):
            raise Refused("the template clone must remain stopped during creation")
    if state == "absent":
        prove_new_slots_empty(host, request)
        if request.get("blankAllocation"):
            prove_unused(host, request, None)
        try:
            status, created = host.client.request("POST", host.vm(), vm_body(request, context))
            if status in (200, 201) and uid(created):
                receipts.append({"basis": "created", "kind": "VirtualMachine", "name": vm, "uid": uid(created)})
                changed = True
            elif status != 409:
                raise Answered(status, created)
        except Unanswered:
            pass
        live = host.client.get(host.vm(vm))
        state = ownership("VirtualMachine", live, receipts, context)
        if state == "absent":
            raise Refused("creating VirtualMachine %s/%s was not answered and the host holds none" % (request["namespace"], vm))
        if state == "foreign":
            raise Refused("VirtualMachine %s/%s exists and is not this context's" % (request["namespace"], vm))
        if receipt_for(receipts, "VirtualMachine", vm) is None:
            receipts.append({"basis": "mark-recovered", "kind": "VirtualMachine", "name": vm, "uid": uid(live)})
            changed = True
    prove_frozen(request, context, live)
    root = host.wait(lambda: host.client.get(host.dv(request["rootVolume"])),
                     lambda held: held is not None and ((held.get("status") or {}).get("phase") == "Succeeded"), VOLUME_SECONDS)
    evidence = settled(read_machine(host, request, dict(context, pinned=dict(context["pinned"], receipts=receipts)), receipts, prove_shape=True), request)
    if not evidence["postcondition"]:
        raise Refused("VirtualMachine %s/%s was created but not proved: %s" % (request["namespace"], vm, unproved(evidence, request, root)))
    if request.get("templateSnapshot") and evidence["postcondition"]:
        if running(evidence["instance"]):
            raise Refused("the template clone did not remain stopped during creation")
        prove_clone_root(host, request, context, evidence)
        prove_clone_source(host, request, context)
        evidence["templateSnapshot"] = context["pinned"]["templateSnapshot"]
    return changed, evidence


def volume_state(held):
    """A DataVolume's phase and its conditions that do not hold, as one bounded printable line."""
    if held is None:
        return "absent"
    status = held.get("status") or {}
    said = "phase " + (printable(status.get("phase")) or "unset")
    for condition in status.get("conditions") or []:
        if isinstance(condition, dict) and condition.get("status") != "True" and (condition.get("reason") or condition.get("message")):
            said += "; %s: %s %s" % (printable(condition.get("type")), printable(condition.get("reason")), printable(condition.get("message"), 160))
    return said[:400]


def unproved(evidence, request, root):
    """Why an apply's evidence holds no postcondition."""
    if not evidence["answered"]:
        return "the host did not answer its reading"
    if evidence["foreign"]:
        return "an object of its name the context does not own is present"
    if not evidence["owned"]:
        return "the VirtualMachine read back is not this context's"
    if root is not None and (root.get("status") or {}).get("phase") == "Succeeded":
        return "root DataVolume %s is not owned by it" % request["rootVolume"]
    return "root DataVolume %s did not succeed within %d seconds (%s)" % (request["rootVolume"], VOLUME_SECONDS, volume_state(root))


def destroy(host, request, context):
    """Delete the stopped VirtualMachine and its upload media by UID, or each owned DataVolume an absent one left behind, then prove all
    it owned absent; (changed, evidence)."""
    context = dict(context, ownershipId=context_incarnation(request["identity"]))
    receipts = [dict(r) for r in context["pinned"]["receipts"]]
    vm, changed = request["name"], False
    pinned(host, context)
    live = host.client.get(host.vm(vm))
    state = ownership("VirtualMachine", live, receipts, context)
    if state == "foreign":
        raise Refused("VirtualMachine %s/%s exists and is not this context's, so nothing was deleted" % (request["namespace"], vm))
    if state == "own" and running(instance_phase(host, vm)):
        raise Refused("VirtualMachine %s/%s is running; stop it before its removal" % (request["namespace"], vm))
    # Record every DataVolume's UID before anything is deleted, so the claims
    # each one owns are still found by their owner reference once it is gone.
    observed = read_machine(host, request, context, receipts, prove_shape=True)
    if state == "own" and request.get("blankAllocation") and not observed["postcondition"]:
        raise Refused("blank storage could not be proved before removal")
    if not observed["answered"]:
        raise Refused("the host did not prove every object of VirtualMachine %s/%s, so nothing was deleted"
                      % (request["namespace"], vm))
    if observed["foreign"]:
        raise Refused("an object of VirtualMachine %s/%s's names is not this context's, so nothing was deleted" % (request["namespace"], vm))
    if state == "own":
        for receipt in context["pinned"]["receipts"]:
            if receipt["kind"] not in ("DataVolume", "PersistentVolumeClaim"):
                continue
            volume = receipt["name"]
            resource = host.dv(volume) if receipt["kind"] == "DataVolume" else host.pvc(volume)
            if uid(host.client.get(resource)) != receipt["uid"]:
                raise Refused("the recorded disk was replaced before removal")
    media = host.client.get(host.dv(request["mediaVolume"]))
    if media is not None and state == "own" and carries_incarnation(media, context["ownershipId"]) and owned_by(media, {uid(live)}):
        changed = delete(host, host.dv(request["mediaVolume"]), uid(media)) or changed
    if state == "own":
        keep(receipts, "VirtualMachine", vm, live, "mark-recovered")
        changed = delete(host, host.vm(vm), uid(live)) or changed
    scoped = dict(context, pinned=dict(context["pinned"], receipts=receipts))
    if state == "absent" and running(instance_phase(host, vm)):
        raise Refused("VirtualMachineInstance %s/%s is running without its VirtualMachine; stop it before its removal" % (request["namespace"], vm))
    if state == "absent":
        changed = delete_orphans(host, request, scoped, receipts, context["pinned"]["receipts"]) or changed
    evidence = host.wait(lambda: settled(read_machine(host, request, scoped, receipts), request),
                         lambda observed: observed["absent"], max(1, host.remaining() - 30))
    return changed, evidence


def delete_orphans(host, request, context, receipts, recorded):
    """Delete each owned DataVolume its VirtualMachine left behind, which garbage collection no longer removes: one this
    context owns with no controller other than a VirtualMachine of the receipts, now absent, and with no controller at all
    only one whose UID a receipt pinned before this removal proves; True when one was deleted."""
    machines = {r["uid"] for r in receipts if r["kind"] == "VirtualMachine" and r["uid"]}
    changed = False
    for volume in (request["rootVolume"], request["mediaVolume"]):
        held = host.client.get(host.dv(volume))
        controllers = [ref.get("uid") for ref in ((held or {}).get("metadata") or {}).get("ownerReferences") or [] if ref.get("controller")]
        if ownership("DataVolume", held, receipts, context) != "own" or not all(owner in machines for owner in controllers):
            continue
        if controllers or any(r["kind"] == "DataVolume" and r["name"] == volume and r["uid"] and r["uid"] == uid(held) for r in recorded):
            changed = delete(host, host.dv(volume), uid(held)) or changed
    return changed


def delete(host, resource, object_uid, propagation="Foreground"):
    options = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": object_uid}, "propagationPolicy": propagation}
    status, body = host.client.request("DELETE", resource, options)
    if status in (200, 202):
        return True
    if status in (404, 409):
        return False
    raise Answered(status, body)


# The machine port. Each entry point addresses one VirtualMachine by the
# target's endpoint and acts only on one whose labels derive its name.

class PortRefused(Refused):
    """A port refusal the consumer names to its runner by code."""

    def __init__(self, code, message):
        super().__init__(message)
        self.code = code


def endpoint(value):
    """The namespace and VirtualMachine one target endpoint names."""
    if not isinstance(value, str) or not value.startswith("kubevirt:") or value.count("/") != 1:
        raise Refused("the machine port endpoint is not kubevirt:<namespace>/<name>")
    namespace, vm = value[len("kubevirt:"):].split("/")
    if not namespace or not vm:
        raise Refused("the machine port endpoint is not kubevirt:<namespace>/<name>")
    return namespace, vm


def media_volume(value, vm):
    """The media volume the frozen machine port names for the VirtualMachine it addresses."""
    if not isinstance(value, str) or len(value) > 63 or not re.fullmatch(r"[a-z0-9]([-a-z0-9]*[a-z0-9])?", value):
        raise Refused("the machine port names no media volume of VirtualMachine %s" % vm)
    return value


def port_pin(cluster, serial):
    """Decode the exact allocation recorded after the approved VM creation."""
    try:
        pin = json.loads(serial)
    except (TypeError, ValueError):
        pin = None
    if (not cluster or not isinstance(pin, dict) or set(pin) != {"vm", "rootVolume", "rootClaim", "owner"}
            or not all(isinstance(value, str) and value for value in pin.values())
            or len(set(pin.values())) != len(pin)):
        raise PortRefused("identity-mismatch", "the machine port lacks a verified allocation")
    context_incarnation({"ownershipId": pin["owner"]})
    return dict(pin, cluster=cluster)


def port_vm(host, vm):
    """Recheck each UID and controller after allocation, including immediately before boot."""
    live = pinned_vm(host, vm)
    root = vm + "-root"
    spec = live.get("spec") or {}
    guest = (spec.get("template") or {}).get("spec") or {}
    volumes = guest.get("volumes") or []
    expected = [{"name": "root", "dataVolume": {"name": root}}]
    media = [{"name": MEDIA_VOLUME, "dataVolume": {"name": vm + "-media"}}]
    if (spec.get("runStrategy") != "Manual" or volumes not in (expected, expected + media)
            or not carries_incarnation(live, host.pin.get("owner"))):
        raise PortRefused("identity-mismatch", "the VM no longer presents its recorded root disk")
    volume, claim = host.client.get(host.dv(root)), host.client.get(host.pvc(root))
    if (not volume or not claim or not uid(volume) or not uid(claim)
            or uid(volume) != host.pin.get("rootVolume") or uid(claim) != host.pin.get("rootClaim")
            or any(obj["metadata"].get("deletionTimestamp") for obj in (live, volume, claim))
            or not controlled_by(volume, uid(live)) or not controlled_by(claim, uid(volume))
            or not carries_incarnation(volume, host.pin["owner"])
            or (volume.get("spec") or {}).get("source") != {"blank": {}}
            or (volume.get("status") or {}).get("phase") != "Succeeded"
            or (claim.get("status") or {}).get("phase") != "Bound"):
        raise PortRefused("identity-mismatch", "the recorded root DataVolume and claim could not be verified")
    return live


def pinned_vm(host, vm):
    """The pinned VirtualMachine, re-proved before any effect: the host must be
    the cluster and the object the VirtualMachine its machine block recorded."""
    cluster, recorded = host.pin.get("cluster", ""), host.pin.get("vm", "")
    if not cluster or not recorded:
        raise PortRefused("identity-mismatch", "VirtualMachine %s/%s has no cluster and UID its machine block recorded, so nothing was done; "
                          "apply the Machine so its block records them" % (host.namespace, vm))
    if host.cluster_uid() != cluster:
        raise PortRefused("identity-mismatch", "the host cluster the kubeconfig reaches is not the one VirtualMachine %s/%s was realized on "
                          "(kube-system UID differs), so nothing was done" % (host.namespace, vm))
    live = host.client.get(host.vm(vm))
    if live is None:
        raise Refused("VirtualMachine %s/%s does not exist; apply the Machine first" % (host.namespace, vm))
    if not derives(live, vm) or uid(live) != recorded:
        raise PortRefused("identity-mismatch", "VirtualMachine %s/%s is not the one this context's machine block recorded, so nothing was done"
                          % (host.namespace, vm))
    return live


def owns_media(live, held):
    if held is None:
        return False
    metadata = live.get("metadata") or {}
    owner = (metadata.get("labels") or {}).get(INCARNATION)
    return (carries_incarnation(held, owner) and derives(held, metadata.get("name"))
            and owned_by(held, {uid(live)}))


def media_of(host, live, volume):
    """The upload DataVolume proved against the pinned VM and its incarnation."""
    held = host.client.get(host.dv(volume))
    if held is not None and not owns_media(live, held):
        raise Refused("DataVolume %s/%s is not this context's, so it was not touched" % (host.namespace, volume))
    return held


def instance_value(phase):
    """An instance phase as the evidence's closed set holds it: a phase the arm does not know reads Unknown."""
    return phase if phase in INSTANCE_PHASES or not phase else "Unknown"


def phase_of(instance):
    return "" if instance is None else instance_value(str((instance.get("status") or {}).get("phase") or "Pending"))


def instance_phase(host, vm):
    return phase_of(host.client.get(host.vmi(vm)))


def running(phase):
    """Whether an instance in this phase runs: one absent or final under runStrategy Manual is stopped."""
    return bool(phase) and phase not in FINAL


def power_of(phase):
    return "On" if running(phase) else "Off"


def presented(live):
    for volume in (((live.get("spec") or {}).get("template") or {}).get("spec") or {}).get("volumes") or []:
        if volume.get("name") == MEDIA_VOLUME:
            return (volume.get("dataVolume") or {}).get("name") or ""
    return ""


def state_read(host, vm, media_identity="", media=True):
    live = port_vm(host, vm)
    phase = instance_phase(host, vm)
    result = {"power": power_of(phase), "power_state": power_of(phase).lower(), "media": "", "media_state": "unknown"}
    if not media:
        return result
    volume = presented(live)
    result["media"] = volume
    if not volume:
        result["media_state"] = "none"
        return result
    held = host.client.get(host.dv(volume))
    identity = ((held or {}).get("metadata") or {}).get("annotations", {}).get(MEDIA, "")
    mine = owns_media(live, held)
    result["media_state"] = "own" if mine and media_identity and identity == media_identity else "foreign"
    return result


def pre_boot(host, vm, require_tpm=False, expected=(), firmware=None):
    if firmware:
        raise Refused("firmware settings are applied only to a bare-metal Machine, and this machine's substrate created it; remove the firmware declaration")
    live = port_vm(host, vm)
    devices = (((live.get("spec") or {}).get("template") or {}).get("spec") or {}).get("domain", {}).get("devices") or {}
    macs = sorted(str(iface.get("macAddress", "")).lower() for iface in devices.get("interfaces") or [])
    if expected and macs != sorted(mac.lower() for mac in expected):
        raise Refused("VirtualMachine %s/%s does not present the interfaces its realization derived" % (host.namespace, vm))
    if require_tpm and not (devices.get("tpm") or {}).get("persistent"):
        raise PortRefused("tpm-absent", "VirtualMachine %s/%s presents no persistent vTPM" % (host.namespace, vm))
    if running(instance_phase(host, vm)):
        raise PortRefused("machine-running", "this machine is running, and an installation erases its disk; stop it explicitly before installing over it")
    return {"power": "Off", "power_state": "off"}


def change_power(host, vm, verb, force=False):
    """Start or stop through the subresource and poll the instance there; a stop the guest did not finish reports running."""
    if verb == "off":
        stop(host, vm, force)
        return {"power": "Off", "power_state": "off"}
    live = port_vm(host, vm)
    if verb == "restart":
        before = host.client.get(host.vmi(vm))
        if phase_of(before) != "Running" or not uid(before) or not controlled_by(before, uid(live)):
            raise Refused("restart requires the owned running instance")
        options = {"gracePeriodSeconds": 0} if force else {}
        status, answer = host.client.request("PUT", host.subresource(vm, "restart"), options)
        if status not in (200, 202):
            raise Answered(status, answer)

        def replaced(now):
            return (phase_of(now) == "Running" and uid(now) and uid(now) != uid(before)
                    and controlled_by(now, uid(live)))

        current = host.wait(lambda: host.client.get(host.vmi(vm)), replaced, POWER_SECONDS)
        if not replaced(current) or uid(port_vm(host, vm)) != uid(live):
            raise Refused("the replacement instance was not proved running")
    if verb == "on":
        phase = instance_phase(host, vm)
        phase = start(host, vm, phase) if not running(phase) else host.wait(
            lambda: instance_phase(host, vm), lambda value: value == "Running", POWER_SECONDS)
        if phase != "Running":
            raise Refused("VirtualMachine %s/%s did not run within %d seconds of its start%s" % (host.namespace, vm, POWER_SECONDS, diagnosis(host, vm)))
    phase = instance_phase(host, vm)
    return {"power": power_of(phase), "power_state": power_of(phase).lower()}


def stop(host, vm, force):
    """Give a recovering stop endpoint and the guest one shared power window."""
    end = min(host.deadline, host.clock() + POWER_SECONDS)
    first_uid, unavailable = "", None

    def submit():
        nonlocal first_uid, unavailable
        live = port_vm(host, vm)
        instance = host.client.get(host.vmi(vm))
        if not running(phase_of(instance)):
            return None
        if not uid(instance) or not controlled_by(instance, uid(live)):
            raise Refused("the running instance is not owned by the selected VM")
        if unavailable is not None:
            if not first_uid or uid(instance) != first_uid or not controlled_by(instance, uid(live)):
                raise Refused("VirtualMachine %s/%s's running instance changed before its stop could be retried" % (host.namespace, vm))
            if (instance.get("metadata") or {}).get("deletionTimestamp"):
                return None
        if host.clock() >= end:
            if unavailable is not None:
                raise unavailable
            raise Refused("VirtualMachine %s/%s did not answer its identity and power checks within the stop bound" % (host.namespace, vm))
        first_uid = uid(instance)
        try:
            status, answer = host.client.request("PUT", host.subresource(vm, "stop"), {"gracePeriod": 0} if force else {})
        except Unanswered as error:
            return error
        if status in (200, 202, 409):
            return None
        error = Answered(status, answer)
        if status == 503 and not force:
            unavailable = error
            raise error
        return error

    error = host.wait(submit, lambda value: True, end - host.clock())
    if error is not None:
        raise error
    if running(host.wait(lambda: instance_phase(host, vm), lambda value: not running(value), end - host.clock())):
        raise Refused("VirtualMachine %s/%s is still running %d seconds after it was asked to stop; stop it with --force"
                      % (host.namespace, vm, POWER_SECONDS))


def start(host, vm, phase):
    """Start over an absent or final instance, and the phase it reached; a final one the start has not replaced within
    REPLACE_SECONDS is stopped away once, so the whole start stays inside the published power bound."""
    final = uid(host.client.get(host.vmi(vm))) if phase in FINAL else ""
    status, answer = host.client.request("PUT", host.subresource(vm, "start"), {})
    if status not in (200, 202, 409) and phase not in FINAL:
        raise Answered(status, answer)
    if status in (200, 202, 409):
        bound = POWER_SECONDS
        if final:
            current = host.wait(lambda: host.client.get(host.vmi(vm)),
                                lambda live: live is None or uid(live) != final or phase_of(live) not in FINAL, REPLACE_SECONDS)
            phase = "" if current is None or uid(current) != final else phase_of(current)
            bound -= REPLACE_SECONDS
        if phase not in FINAL:
            phase = host.wait(lambda: instance_phase(host, vm), lambda value: value == "Running", bound)
    if phase in FINAL:
        status, answer = host.client.request("PUT", host.subresource(vm, "stop"), {})
        if status not in (200, 202, 409):
            raise Answered(status, answer)
        if host.wait(lambda: instance_phase(host, vm), lambda value: not value, POWER_SECONDS):
            raise Refused("VirtualMachineInstance %s/%s stayed %s and was not removed within %d seconds of its stop, so it was not started again"
                          % (host.namespace, vm, phase, POWER_SECONDS))
        status, answer = host.client.request("PUT", host.subresource(vm, "start"), {})
        if status not in (200, 202, 409):
            raise Answered(status, answer)
        phase = host.wait(lambda: instance_phase(host, vm), lambda value: value == "Running", POWER_SECONDS)
    return phase


def diagnosis(host, vm):
    """The first condition that is not True of the instance, or of the VirtualMachine when no instance exists."""
    try:
        instance = host.client.get(host.vmi(vm))
        subject = instance if instance is not None else host.client.get(host.vm(vm))
    except (Unanswered, Answered):
        return ""
    status = (subject or {}).get("status") or {}
    if instance is not None:
        said = "; its VirtualMachineInstance is " + phase_of(instance)[:32]
    else:
        said = "; it has no VirtualMachineInstance"
        if status.get("printableStatus"):
            said += "; the VirtualMachine is " + str(status["printableStatus"])[:64]
    failing = [c for c in status.get("conditions") or [] if isinstance(c, dict) and c.get("status") != "True"]
    scheduling = [c for c in failing if c.get("type") == "PodScheduled" or c.get("reason") == "Unschedulable"]
    for condition in (scheduling or failing)[:1]:
        said += ": %s %s (%s: %s)" % (str(condition.get("type"))[:64], str(condition.get("status"))[:16],
                                      str(condition.get("reason") or "")[:64], str(condition.get("message") or "")[:CONDITION_MESSAGE])
    return said


def patch_vm(host, live, operations):
    tested = [{"op": "test", "path": "/metadata/uid", "value": uid(live)}] + operations
    status, answer = host.client.request("PATCH", host.vm(live["metadata"]["name"]), tested, content_type="application/json-patch+json")
    if status != 200:
        raise Answered(status, answer)


def eject(host, vm, volume, media_identity):
    """Remove the media volume from the stopped VirtualMachine and delete the upload DataVolume by its UID."""
    live = port_vm(host, vm)
    held = media_of(host, live, volume)
    current = presented(live)
    identity = (((held or {}).get("metadata") or {}).get("annotations") or {}).get(MEDIA)
    if (current and current != volume) or ((held is not None or current) and (not media_identity or media_identity != identity)):
        raise Refused("media does not match the recorded insertion")
    template = ((live.get("spec") or {}).get("template") or {}).get("spec") or {}
    operations = []
    for index, disk in enumerate(((template.get("domain") or {}).get("devices") or {}).get("disks") or []):
        if disk.get("name") == MEDIA_VOLUME:
            operations += [{"op": "test", "path": "/spec/template/spec/domain/devices/disks/%d/name" % index, "value": MEDIA_VOLUME},
                           {"op": "remove", "path": "/spec/template/spec/domain/devices/disks/%d" % index}]
    for index, entry in enumerate(template.get("volumes") or []):
        if entry.get("name") == MEDIA_VOLUME:
            operations += [{"op": "test", "path": "/spec/template/spec/volumes/%d/name" % index, "value": MEDIA_VOLUME},
                           {"op": "remove", "path": "/spec/template/spec/volumes/%d" % index}]
    if operations:
        patch_vm(host, live, operations)
    if held is not None:
        delete(host, host.dv(volume), uid(held), "Background")
        if host.wait(lambda: host.client.get(host.dv(volume)), lambda value: value is None, VOLUME_SECONDS) is not None:
            raise Refused("DataVolume %s/%s was not deleted within %d seconds" % (host.namespace, volume, VOLUME_SECONDS))
    return {}


def upload_volume(host, vm, volume, media_identity, size_bytes):
    """Create, or reuse, the upload DataVolume once the machine is off; (reuse, the DataVolume)."""
    live = port_vm(host, vm)
    if running(instance_phase(host, vm)):
        raise PortRefused("machine-running", "this machine is running; media is written only to a stopped machine")
    root = ((((live.get("spec") or {}).get("dataVolumeTemplates") or [{}])[0].get("spec") or {}).get("storage") or {}).get("storageClassName")
    if not isinstance(root, str) or not root:
        raise Refused("VirtualMachine %s/%s names no storage class in its root template, so no upload DataVolume was created" % (host.namespace, vm))
    held = media_of(host, live, volume)
    if held is not None:
        identity = ((held.get("metadata") or {}).get("annotations") or {}).get(MEDIA, "")
        if identity == media_identity and (held.get("status") or {}).get("phase") == "Succeeded":
            return True, live
        eject(host, vm, volume, media_identity)
        live = port_vm(host, vm)
    if host.wait(lambda: host.client.get(host.pvc(volume)), lambda value: value is None, VOLUME_SECONDS) is not None:
        raise Refused("PersistentVolumeClaim %s/%s of an earlier upload still exists %d seconds on, so no upload DataVolume was created"
                      % (host.namespace, volume, VOLUME_SECONDS))
    metadata = (live.get("metadata") or {}).get("labels") or {}
    body = {"apiVersion": "cdi.kubevirt.io/v1beta1", "kind": "DataVolume",
            "metadata": {"name": volume, "namespace": host.namespace,
                         "labels": machine_labels({"context": metadata[CONTEXT], "object": metadata[MACHINE],
                                                   "ownershipId": metadata.get(INCARNATION)}),
                         "annotations": {MEDIA: media_identity, BIND: "true"},
                         "ownerReferences": [{"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine", "name": vm, "uid": uid(live)}]},
            "spec": {"source": {"upload": {}},
                     "storage": {"resources": {"requests": {"storage": "%dGi" % (-(-size_bytes // GIB) + 1)}}, "storageClassName": root}}}
    status, answer = host.client.request("POST", host.dv(), body)
    if status not in (200, 201):
        raise Answered(status, answer)
    ready = host.wait(lambda: host.client.get(host.dv(volume)),
                      lambda value: value is not None and (value.get("status") or {}).get("phase") == "UploadReady", VOLUME_SECONDS)
    if ready is None or (ready.get("status") or {}).get("phase") != "UploadReady":
        raise Refused("DataVolume %s/%s was not ready for upload within %d seconds" % (host.namespace, volume, VOLUME_SECONDS))
    return False, live


def upload_trust(host):
    """The upload proxy URL and the ingress certificate authority it is verified against, read through the verified API."""
    config = host.client.get(path("cdi.kubevirt.io", "v1beta1", "cdiconfigs", name="config"))
    proxy = ((config or {}).get("status") or {}).get("uploadProxyURL") or ""
    ingress = host.client.get(path("", "v1", "configmaps", "openshift-config-managed", "default-ingress-cert"))
    authority = ((ingress or {}).get("data") or {}).get("ca-bundle.crt") or ""
    if not proxy or "-----BEGIN CERTIFICATE-----" not in authority:
        raise Refused("the host publishes no upload proxy or no ingress certificate authority")
    return (proxy if "://" in proxy else "https://" + proxy), authority


def attach(host, vm, volume):
    """Present the uploaded volume to the stopped VirtualMachine as a SATA cdrom second in its boot order."""
    live = port_vm(host, vm)
    held = media_of(host, live, volume)
    if held is None or (held.get("status") or {}).get("phase") != "Succeeded":
        raise Refused("DataVolume %s/%s did not complete its upload" % (host.namespace, volume))
    if presented(live) == volume:
        return {}
    patch_vm(host, live, [
        {"op": "add", "path": "/spec/template/spec/domain/devices/disks/-",
         "value": {"name": MEDIA_VOLUME, "bootOrder": 2, "cdrom": {"bus": "sata"}}},
        {"op": "add", "path": "/spec/template/spec/volumes/-", "value": {"name": MEDIA_VOLUME, "dataVolume": {"name": volume}}},
    ])
    return {}
