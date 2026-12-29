"""What `validate` refuses in a `KubernetesCluster` with this extension."""

import ipaddress
import re

from bootwright import network
from bootwright.network import spec
from lib import documents

# Each field that becomes a part of the install, or that the core uses itself.
FIELDS = {"managed", "extension", "version", "nodes", "endpoints", "networks", "placement", "security", "ssh",
          "artifactServer", "registries", "trustBundleRefs", "egressProfileRef", "ntp", "config"}
RELEASE, CONTENT = "quay.io/openshift-release-dev/ocp-release", "quay.io/openshift-release-dev/ocp-v4.0-art-dev"
# As cluster-etcd-operator compares them, on the first member.
RESERVED = "192.0.2.", "2001:db8:"
# What OVN-Kubernetes needs for its own headers.
OVERHEAD = 100


def check(call):
    def refuse(path, message, object=None):
        call.finding("spec." + path, message, code="input.invalid", object=object)

    for name in sorted(set(call.spec) - FIELDS):
        refuse(name, "The extension `openshift` does nothing with this field.")
    if not re.fullmatch(r"\d+\.\d+\.\d+", call.spec["version"]):
        refuse("version", "The version must be `<major>.<minor>.<patch>`, for example `4.22.26`.")
    masters = len(documents.control_plane(call))
    if masters not in (1, 3, 4, 5):
        refuse("nodes", "OpenShift needs 1, 3, 4 or 5 nodes with the role `controlPlane`, and there are %d."
               % masters)
    elif masters == 1 and len(call.spec["nodes"]) > 1:
        refuse("nodes", "A cluster with one `controlPlane` node cannot have a `worker`.")
    login(call, refuse)
    if documents.encrypted(call):
        for member in documents.members(call):
            if not spec(call, "Machine", member.machine)["hardware"].get("hostRef"):
                refuse("security.diskEncryption",
                       "The disk encryption needs physical machines, and Machine/%s is virtual."
                       % member.machine)
    families(call, refuse)
    mirrors(call, refuse)
    for member in documents.members(call):
        interfaces(call, member, refuse)


def login(call, refuse):
    if not call.spec.get("ssh"):
        refuse("ssh", "Without `ssh`, nobody can look into a node whose install failed.")
    elif documents.fips(call):
        key = spec(call, "Secret", call.spec["ssh"]["keyPairRef"])
        if key.get("generate", {}).get("keyType") == "ed25519":
            refuse("ssh.keyPairRef", "With FIPS the key cannot be of the type `ed25519`. Use `rsa` or `ecdsaP256`.")


def families(call, refuse):
    ranges = call.spec.get("networks", {})
    found = (documents.member_networks(call) + [one["cidr"] for one in ranges.get("pods", [])]
             + ranges.get("services", []))
    found += [one["address"] for one in call.spec.get("endpoints", {}).values()]
    for cidr in documents.member_networks(call):
        if cidr.startswith(RESERVED):
            refuse("networks", "The first member refuses the machine network %s in the middle of the install, because it is "
                   "an example of documents. Use another one." % cidr)
    if len({ipaddress.ip_interface(one).version for one in found}) > 1:
        refuse("networks", "The networks of the members, `pods`, `services` and `endpoints` must all be IPv4 or all "
               "be IPv6.")


def mirrors(call, refuse):
    sources = [one["source"] for one in documents.image_sources(call)]
    if (any(documents.covers(one, RELEASE) for one in sources)
            and not any(documents.covers(one, CONTENT) for one in sources)):
        refuse("registries", "There is a mirror for `%s`, but none for `%s` with the images of the same release."
               % (RELEASE, CONTENT))


def interfaces(call, member, refuse):
    """OPENSHIFT-63, OPENSHIFT-71: the installer builds `br-ex` on the interface with the install address."""
    config = "MachineNetworkConfig/%s" % spec(call, "Machine", member.machine)["network"].get("configRef")
    found = network.document(call, member.machine)["interfaces"]
    main = network.install_address(call, member.machine)["interface"]
    for one in found:
        if one.get("type", "").startswith("ovs-") or one["name"] in ("br-ex", "br-int"):
            refuse("nmstate.interfaces", "`%s` belongs to Open vSwitch, which the installer sets up itself."
                   % one["name"], config)
        elif one.get("type", "").endswith("bridge") and main in [one["name"]] + bridge_ports(one):
            refuse("nmstate.interfaces", "The bridge `%s` has the install address of Machine/%s. The installer "
                   "builds its own bridge there." % (one["name"], member.machine), config)
    wanted = call.spec["config"].get("ovnKubernetesConfig", {}).get("mtu", 0) + OVERHEAD
    if wanted > OVERHEAD and mtu(found, main) < wanted:
        refuse("config.ovnKubernetesConfig.mtu", "It needs an MTU of %d on `%s` of Machine/%s, which has %d."
               % (wanted, main, member.machine, mtu(found, main)))


def pod_mtu(call):
    """The MTU of the pod network when the input says nothing."""
    machine = documents.control_plane(call)[0].machine
    main = network.install_address(call, machine)["interface"]
    return mtu(network.document(call, machine)["interfaces"], main) - OVERHEAD


def below(interface):
    """The names of the interfaces that carry this one."""
    names = [interface.get(kind, {}).get("base-iface") for kind in ("vlan", "mac-vlan", "mac-vtap", "vxlan")]
    names += interface.get("link-aggregation", {}).get("port", [])
    names += bridge_ports(interface)
    return [name for name in names if name]


def bridge_ports(interface):
    return [port["name"] for port in interface.get("bridge", {}).get("port", [])]


def mtu(interfaces, name):
    """What an interface takes: its own value, else the smallest below it, else 1500 (NETWORKS-15)."""
    interface = next((one for one in interfaces if one["name"] == name), {})
    return interface.get("mtu") or min([mtu(interfaces, one) for one in below(interface)], default=1500)
