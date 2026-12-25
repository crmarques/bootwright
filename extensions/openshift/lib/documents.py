"""What the installer gets: `install-config.yaml`, `agent-config.yaml` and the manifests of the install."""

import base64
import collections
import json
import re
import urllib.parse

from bootwright import network
from bootwright.network import spec

Member = collections.namedtuple("Member", "name role fqdn machine")
ROLES = {"controlPlane": "master", "worker": "worker"}
POOL = "pools.operator.machineconfiguration.openshift.io/"
CHRONY = "%sdriftfile /var/lib/chrony/drift\nmakestep 1.0 3\nrtcsync\nlogdir /var/log/chrony\n"


def direct(call, _, function, *arguments):
    """Gives a computed part of a document. A runbook puts a variable in its place, with this name."""
    return function(call, *arguments)


def domain(call):
    """`<cluster>.<domains.clusters>`."""
    domains = next(one["spec"]["domains"] for name, one in call.objects.items()
                   if name.startswith("Environment/"))
    return "%s.%s" % (call.object["metadata"]["name"], domains.get("clusters") or domains["base"])


def api_url(call):
    return "https://api.%s:6443" % domain(call)


def channel(call):
    """The update channel that the cluster gets."""
    return call.spec["config"].get("channel") or "stable-" + call.spec["version"].rpartition(".")[0]


def members(call):
    """The members by name, with their host names. The first control plane member is the rendezvous host."""
    return [Member(one["name"], one["role"], one.get("fqdn") or "%s.%s" % (one["name"], domain(call)),
                   one["machineRef"])
            for one in sorted(call.spec["nodes"], key=lambda one: one["name"])]


def control_plane(call):
    return [one for one in members(call) if one.role == "controlPlane"]


def rendezvous(call):
    return network.install_address(call, control_plane(call)[0].machine)["address"]


def endpoints(call):
    """The addresses of `api` and `ingress`. A cluster of one member has only that of this member (CLUSTERS-33)."""
    if len(call.spec["nodes"]) == 1:
        return dict.fromkeys(("api", "ingress"), rendezvous(call))
    return {name: call.spec["endpoints"][name]["address"] for name in ("api", "ingress")}


def member_networks(call):
    """The ranges of `networks.machineRefs`, else those of the install addresses."""
    names = call.spec.get("networks", {}).get("machineRefs")
    if names:
        found = [spec(call, "Network", name).get(family, {}).get("cidr") for name in names
                 for family in ("ipv4", "ipv6")]
    else:
        found = [str(network.subnet(call, one.machine, network.install_address(call, one.machine)["address"]))
                 for one in members(call)]
    return list(dict.fromkeys(cidr for cidr in found if cidr))


def fips(call):
    return call.spec.get("security", {}).get("fips", {}).get("enabled", False)


def encrypted(call):
    return bool(call.spec.get("security", {}).get("diskEncryption"))


def pod_network(one):
    """The installer has a default for the whole list, but none for the part of one node."""
    return dict({"hostPrefix": 64 if ":" in one["cidr"] else 23}, **one)


def networking(call):
    ranges = call.spec.get("networks", {})
    found = {"networkType": "OVNKubernetes",
             "machineNetwork": [{"cidr": cidr} for cidr in member_networks(call)]}
    if ranges.get("pods"):
        found["clusterNetwork"] = [pod_network(one) for one in ranges["pods"]]
    if ranges.get("services"):
        found["serviceNetwork"] = ranges["services"]
    return found


def install_config(call, part=direct):
    count = len(control_plane(call))
    found = {
        "apiVersion": "v1",
        "metadata": {"name": call.object["metadata"]["name"]},
        "baseDomain": domain(call).partition(".")[2],
        "controlPlane": {"name": "master", "replicas": count},
        "compute": [{"name": "worker", "replicas": len(call.spec["nodes"]) - count}],
        "platform": platform(call),
        "networking": part(call, "networking", networking),
        "fips": fips(call),
        "pullSecret": part(call, "pull secret", pull_secret),
        "sshKey": call.secret(call.spec["ssh"]["keyPairRef"], "ssh-publickey").strip(),
    }
    optional = {"additionalTrustBundle": trust(call),
                "imageDigestSources": part(call, "image mirrors", image_sources),
                "proxy": part(call, "proxy", proxy)}
    found.update({name: value for name, value in optional.items() if value})
    if "additionalTrustBundle" in found:
        # Else pods get the authorities only on a cluster with a proxy.
        found["additionalTrustBundlePolicy"] = "Always"
    return found


def platform(call):
    """OPENSHIFT-70."""
    if len(call.spec["nodes"]) == 1:
        return {"none": {}}
    held = endpoints(call)
    return {"baremetal": {"apiVIPs": [held["api"]], "ingressVIPs": [held["ingress"]],
                          "provisioningNetwork": "Disabled"}}


def pull_secret(call):
    """The logins of the registries, without a line end at the end of a password (OPENSHIFT-139)."""
    logins = json.loads(call.secret(call.spec["config"]["pullSecretRef"], ".dockerconfigjson"))
    for login in logins["auths"].values():
        if login.get("auth"):
            plain = base64.b64decode(login["auth"]).rstrip(b"\r\n")
            login["auth"] = base64.b64encode(plain).decode("ascii")
    return json.dumps(logins, separators=(",", ":"))


def trust(call):
    """Every authority that the nodes need, as one text."""
    names = list(call.spec.get("trustBundleRefs", []))
    for source in call.spec.get("registries", []):
        for use in [source] + source.get("mirrors", []):
            names.append(spec(call, "Registry", use["registryRef"]).get("trustBundleRef"))
    if call.spec.get("egressProfileRef"):
        profile = spec(call, "EgressProfile", call.spec["egressProfileRef"])
        names.append(spec(call, "Proxy", profile["proxyRef"]).get("trustBundleRef"))
    return "".join(call.secret(name, "ca.crt").strip() + "\n" for name in dict.fromkeys(names) if name)


def image_sources(call):
    """One entry per source with mirrors. A mirror without a path of its own has the copies under the same path."""

    def place(use, prefix):
        host = spec(call, "Registry", use["registryRef"])["url"].partition("://")[2]
        return "/".join(part for part in (host, prefix) if part)

    return [{"source": place(source, source.get("repositoryPrefix")),
             "mirrors": [place(one, one.get("repositoryPrefix") or source.get("repositoryPrefix"))
                         for one in source["mirrors"]]}
            for source in call.spec.get("registries", []) if source.get("mirrors")]


def covers(source, repository):
    return repository == source or repository.startswith(source + "/")


def proxy(call, with_login=True):
    """The proxy with its login (OPENSHIFT-64) and its exceptions (OPENSHIFT-78). Empty without a profile."""
    if not call.spec.get("egressProfileRef"):
        return {}
    profile = spec(call, "EgressProfile", call.spec["egressProfileRef"])
    server = spec(call, "Proxy", profile["proxyRef"])
    login = ""
    if server.get("credentialsRef") and with_login:
        parts = [call.secret(server["credentialsRef"], part) for part in ("username", "password")]
        login = ":".join(urllib.parse.quote(part, safe="") for part in parts) + "@"
    found = {name: server[name].replace("://", "://" + login) for name in ("httpProxy", "httpsProxy")
             if server.get(name)}
    direct = profile.get("noProxy", []) + ["." + domain(call)] + member_networks(call)
    return dict(found, noProxy=",".join(dict.fromkeys(direct)))


def time_servers(call):
    return [spec(call, "NTPServer", one["serverRef"])["address"] for one in call.spec.get("ntp", [])]


def agent_config(call, part=direct):
    addresses = {one["machine"]: one["macAddresses"] for one in call.inputs["members"]}
    found = {
        "apiVersion": "v1beta1",
        "kind": "AgentConfig",
        "metadata": {"name": call.object["metadata"]["name"]},
        "rendezvousIP": part(call, "rendezvous", rendezvous),
        "hosts": [host(call, one, addresses[one.machine], part) for one in members(call)],
    }
    if time_servers(call):
        found["additionalNTPSources"] = time_servers(call)
    return found


def host(call, member, addresses, part):
    found = {"hostname": member.fqdn, "role": ROLES[member.role],
             "interfaces": part(call, "interfaces", network.nics, member.machine, addresses),
             "networkConfig": part(call, "network of " + member.name, network.document, member.machine)}
    if spec(call, "Machine", member.machine)["hardware"].get("rootDisk"):
        found["rootDeviceHints"] = part(call, "root disk of " + member.name, root_disk, member.machine)
    return found


def root_disk(call, machine):
    """OPENSHIFT-86. The installer can read another serial number of a RAID volume than the hardware controller. It
    compares the whole text of a WWN with that of udev, which keeps the `eui.` or `uuid.` of an NVMe disk."""
    disk = spec(call, "Machine", machine)["hardware"]["rootDisk"]
    if disk.get("wwn", "").startswith("0x6"):
        return {"wwn": disk["wwn"]}
    return {name: disk[name] for name in ("serialNumber", "wwn") if disk.get(name)}


def manifests(call, part=direct):
    """The objects that the cluster gets with its install, by file name."""
    found = {"bootwright-owner": {"apiVersion": "v1", "kind": "ConfigMap",
                                  "metadata": {"name": "bootwright-owner", "namespace": "kube-system"},
                                  "data": {"owner": call.mark}}}
    config = call.spec["config"]
    if config.get("ovnKubernetesConfig"):
        found["bootwright-network"] = {
            "apiVersion": "operator.openshift.io/v1", "kind": "Network", "metadata": {"name": "cluster"},
            "spec": {"defaultNetwork": {"type": "OVNKubernetes",
                                        "ovnKubernetesConfig": config["ovnKubernetesConfig"]}}}
    for role in ROLES.values():
        if time_servers(call):
            found["bootwright-chrony-" + role] = chrony(role, part(call, "chrony", chrony_file))
        if config.get("kubelet", {}).get("autoSizingReserved"):
            found["bootwright-kubelet-" + role] = {
                "apiVersion": "machineconfiguration.openshift.io/v1", "kind": "KubeletConfig",
                "metadata": {"name": "bootwright-" + role},
                "spec": {"autoSizingReserved": True,
                         "machineConfigPoolSelector": {"matchLabels": {POOL + role: ""}}}}
    return found


def chrony_file(call):
    """The whole file, so that no public server of the default file stays (OPENSHIFT-57)."""
    text = CHRONY % "".join("server %s iburst\n" % server for server in time_servers(call))
    return "data:text/plain;charset=utf-8;base64," + base64.b64encode(text.encode("utf-8")).decode("ascii")


def chrony(role, source):
    return {"apiVersion": "machineconfiguration.openshift.io/v1", "kind": "MachineConfig",
            "metadata": {"name": "99-%s-bootwright-chrony" % role,
                         "labels": {"machineconfiguration.openshift.io/role": role}},
            "spec": {"config": {"ignition": {"version": "3.2.0"}, "storage": {"files": [
                {"path": "/etc/chrony.conf", "mode": 0o644, "overwrite": True,
                 "contents": {"source": source}}]}}}}


def files(call, part=direct):
    """The content of the folder of the installer, by file name."""
    found = {"install-config.yaml": install_config(call, part), "agent-config.yaml": agent_config(call, part)}
    found.update({"openshift/%s.yaml" % name: one for name, one in manifests(call, part).items()})
    return {name: to_yaml(one) for name, one in found.items()}


def to_yaml(content):
    """JSON is YAML with every text in double quotes (OPENSHIFT-138), except for characters above U+FFFF."""
    text = json.dumps(content, indent=2, ensure_ascii=False, allow_nan=False) + "\n"
    return re.sub(r"[^\n -~]", lambda found: "\\U%08x" % ord(found.group()), text)
