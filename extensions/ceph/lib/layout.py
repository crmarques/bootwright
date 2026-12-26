"""What the input says about a Ceph cluster: its members, and what each of them runs. Nothing here asks a machine."""

import collections
import ipaddress
import urllib.parse

from bootwright.network import nics, spec
from lib import shell

Member = collections.namedtuple("Member", "machine fqdn short address labels site")

# Where the daemons of a service listen, beside the ports that its `spec` names.
PORTS = {"mon": [3300, 6789], "mgr": [8443, 8765, 9283], "prometheus": [9095], "alertmanager": [9093, 9094],
         "grafana": [3000], "node-exporter": [9100], "ceph-exporter": [9926], "mgmt-gateway": [29443]}
IMAGES = {"prometheus": ["prometheus"], "grafana": ["grafana"], "alertmanager": ["alertmanager"],
          "node-exporter": ["node_exporter"], "mgmt-gateway": ["nginx"]}
USER = "ceph-admin"


# --- Members --------------------------------------------------------------------------------------

def members(call):
    found = []
    for node in call.spec["nodes"]:
        name = node["machineRef"]
        fqdn = call.objects["Machine/" + name]["facts"]["fqdn"]
        found.append(Member(name, fqdn, fqdn.split(".")[0], address(call, name, "publicRefs"), node.get("labels", []),
                            spec(call, "Machine", name).get("siteRef")))
    return found


def bootstrap(call):
    return next(one for one in members(call) if one.machine == call.spec["config"]["bootstrapMachineRef"])


def arbiter(call):
    """The member at the third site, or `None`."""
    name = call.spec.get("stretch", {}).get("arbiterMachineRef")
    return next((one for one in members(call) if one.machine == name), None)


def running(call, *types):
    """The members that a service of these types selects."""
    return [one for one in members(call) if any(one in placed(call, service) for service in services(call, *types))]


def key_holders(call):
    """The members with a monitor, when there are encrypted OSDs: each monitor has the keys of all (CEPH-210)."""
    encrypted = any(one["spec"].get("encrypted") for one in services(call, "osd"))
    return running(call, "mon") if encrypted else []


def needs_md5(call):
    """Whether the manager needs MD5 in FIPS mode: it compares certificates and logins by it (CEPH-208)."""
    ingress = [one for one in services(call, "ingress") if one["spec"].get("ssl")]
    return fips(call) and bool(ingress or services(call, "mgmt-gateway"))


def user(call):
    return call.spec["ssh"].get("user", USER)


def fips(call):
    return call.spec.get("security", {}).get("fips", {}).get("enabled", False)


def system(call, machine):
    """The `MachineOS` of a member, or `None` when others installed it."""
    install = spec(call, "Machine", machine)["os"].get("install")
    return install and spec(call, "MachineOS", install["osRef"])


# --- Networks -------------------------------------------------------------------------------------

def ranges(call, refs):
    """The range of each Network in `publicRefs` or `privateRefs`. Ceph uses one address family."""
    networks = [spec(call, "Network", name) for name in call.spec["networks"].get(refs, [])]
    return [ipaddress.ip_network((one.get("ipv4") or one["ipv6"])["cidr"]) for one in networks]


def lies_in(address, networks):
    try:
        return any(ipaddress.ip_address(address) in one for one in networks)
    except ValueError:
        return False  # a contact can be a name


def addresses(call, machine):
    """The addresses of a member. That of others has them as contacts (CEPH-5)."""
    found = spec(call, "Machine", machine)
    place = "contacts" if "provided" in found["os"] else "addresses"
    return [one["address"] for one in found.get("network", {}).get(place, [])]


def first_networks(call):
    """The public networks of the bootstrap host. cephadm refuses others there (CEPH-182)."""
    own = addresses(call, bootstrap(call).machine)
    return [one for one in ranges(call, "publicRefs") if any(lies_in(address, [one]) for address in own)]


def address(call, machine, refs):
    """The first address of a member in these networks, or `None`."""
    return next((one for one in addresses(call, machine) if lies_in(one, ranges(call, refs))), None)


def way_out(call, machine):
    """The `EgressProfile` of a member and its `Proxy`, or two empty ones (NETWORKS-42)."""
    name = (system(call, machine) or spec(call, "Machine", machine)).get("egressProfileRef")
    if not name:
        return {}, {}
    profile = spec(call, "EgressProfile", name)
    return profile, spec(call, "Proxy", profile["proxyRef"])


def reach(call, machine, url, authority):
    """The proxy for an address, or an empty text, and the authorities that count there (NETWORKS-42, TRUST-58)."""
    profile, server = way_out(call, machine)
    host = urllib.parse.urlsplit(url).hostname
    direct = [one for one in profile.get("noProxy", []) if host == one or one.startswith(".") and host.endswith(one)
              or "/" in one and lies_in(host, [ipaddress.ip_network(one, strict=False)])]
    way = "" if direct else server.get("httpsProxy", "")
    names = [authority] + ([server.get("trustBundleRef")] if way else [])
    return way, "".join(call.secret(name, "ca.crt").rstrip("\n") + "\n" for name in names if name)


def proxy(call, machine):
    """The way out of a member as variables for podman. The platform itself is reached directly (NETWORKS-44)."""
    profile, server = way_out(call, machine)
    if not server:
        return {}
    direct = (profile.get("noProxy", []) + [one.fqdn for one in members(call)]
              + [str(one) for one in ranges(call, "publicRefs") + ranges(call, "privateRefs")])
    found = {"HTTP_PROXY": server.get("httpProxy"), "HTTPS_PROXY": server.get("httpsProxy"),
             "NO_PROXY": ",".join(direct)}
    return {name: value for name, value in found.items() if value}


# --- Services -------------------------------------------------------------------------------------

def services(call, *types):
    return [one for one in call.spec["config"]["services"] if one["service_type"] in types]


def name_of(service):
    return service["service_type"] + ("." + service["service_id"] if "service_id" in service else "")


def placed(call, service):
    """The members that a placement selects. With `count`, cephadm takes some of them. One that Ceph has can name
    neither a label nor hosts, and then it means every member."""
    place = service["placement"]
    return [one for one in members(call) if not {"label", "hosts"} & set(place)
            or place.get("label") in one.labels or one.fqdn in place.get("hosts", [])]


def wanted(call, service):
    """How many daemons it runs when all is well."""
    most = len(placed(call, service)) * service["placement"].get("count_per_host", 1)
    return min(service["placement"].get("count", most), most)


def waits(service):
    """Whether it starts with its gateway, and not with the cluster."""
    return service["service_type"] == "rgw" or service.get("spec", {}).get("backend_service", "").startswith("rgw.")


def sign_on(call):
    return call.spec["config"].get("dashboard", {}).get("oidc")


def started(call):
    """The services of step 9 of the build. The others start before it, or with their gateway."""
    return [one for one in call.spec["config"]["services"]
            if one["service_type"] not in ("mon", "mgr", "osd") and not waits(one)]


def monitoring_login(call):
    return {part: call.secret(call.spec["config"]["monitoringRef"], part) for part in ("username", "password")}


def documents(call):
    """The documents of step 9 with their secrets, in two parts. The gateway reads the logins of the others when it
    starts (CEPH-47), so it comes last, with its ingress."""
    config, more = call.spec["config"], {}
    if services(call, "grafana"):
        more["grafana"] = {"initial_admin_password": call.secret(config["grafanaRef"])}
    certificate = config.get("dashboard", {}).get("certificateRef")
    if certificate:
        more["mgmt-gateway"] = {"ssl_cert": call.secret(certificate, "tls.crt"),
                                "ssl_key": call.secret(certificate, "tls.key")}
    if sign_on(call):
        more["mgmt-gateway"] = {**more.get("mgmt-gateway", {}), "enable_auth": True}
    found = [{**one, "spec": {**one.get("spec", {}), **more[one["service_type"]]}}
             if one["service_type"] in more else one for one in started(call)]
    gateway = [one for one in found if one["service_type"] == "mgmt-gateway"]
    gateway += [one for one in found if one.get("spec", {}).get("backend_service") == "mgmt-gateway"]
    return [part for part in ([one for one in found if one not in gateway], gateway) if part]


def services_of(call, member):
    return [one for one in call.spec["config"]["services"] if member in placed(call, one)]


def ports_of(call, member):
    return sorted({port for service in services_of(call, member) for port in ports(call, service)})


def ports(call, service):
    kind, options = service["service_type"], service.get("spec", {})
    found = PORTS.get(kind, []) + [options[name] for name in ("port", "frontend_port", "monitor_port")
                                   if name in options]
    if kind == "rgw":
        many = service["placement"].get("count_per_host", 1)
        found = [options["rgw_frontend_port"] + number for number in range(many)]
    return found + ([4180] if kind == "mgmt-gateway" and sign_on(call) else [])


def gateway(call, member):
    """The URL of the `mgmt-gateway` on a member."""
    port = services(call, "mgmt-gateway")[0].get("spec", {}).get("port", 443)
    return "https://%s:%d" % ("[%s]" % member.address if ":" in member.address else member.address, port)


def settings(call):
    """The settings of step 5 of the build, by name (CEPH-83, CEPH-182)."""
    found = {"mgr/cephadm/container_image_" + name: shell.image(call, image)
             for name, image in call.spec["config"].get("auxiliaryImages", {}).items()}
    found["mgr/cephadm/host_check_interval"] = "60"
    found["public_network"] = ",".join(str(one) for one in ranges(call, "publicRefs"))
    return found


def owner_of(name):
    """Whose setting it is: that of the managers or of all."""
    return "mgr" if "/" in name else "global"


def packages(call, member):
    """What a member installs, and where `cephadm` comes from (CEPH-29)."""
    version, found = call.spec["config"]["release"]["hostPackageVersion"], disks(call, member.machine)
    url = call.vendor.url.format(version=version.split("-")[0], system=version.split(".")[-1])
    source = call.spec["config"].get("packageRepository") or {"url": url, "keyURL": call.vendor.key}
    proxy, trust = reach(call, member.machine, source["url"], source.get("trustBundleRef"))
    return {"version": version, "environment": call.vendor.environment,
            "source": {**source, "proxy": proxy, "trust": trust},
            "others": ["podman", "lvm2"] + ["cryptsetup"] * any(disk["encrypted"] for disk in found)}


def images(call, services):
    """The names in `auxiliaryImages` that these services need (CEPH-83)."""
    found = []
    for service in services:
        kind = service["service_type"]
        found += IMAGES.get(kind, [])
        if kind == "ingress":
            found += ["keepalived"] if service["spec"].get("keepalive_only") else ["keepalived", "haproxy"]
        if kind == "mgmt-gateway" and sign_on(call):
            found.append("oauth2_proxy")
    return sorted(set(found))


def images_of(call, member):
    """The full name of each image that a member can run, that of Ceph first (CEPH-41)."""
    config = call.spec["config"]
    return [shell.image(call, name) for name in [config["release"]["daemonImage"]]
            + [config["auxiliaryImages"][name] for name in images(call, services_of(call, member))]]


def kernel(call, member):
    """What the daemons of a member need from its kernel after the next restart (CEPH-205)."""
    found = ["fs.aio-max-nr = 2097152"] if member in running(call, "osd") else []
    found += ["net.ipv4.ip_nonlocal_bind = 1"] if member in running(call, "ingress") else []
    return found and ["# cephadm leaves out what the running kernel still has from an earlier cluster.", *found]


# --- The firewall ---------------------------------------------------------------------------------

def firewall(call, member):
    """The rules that a member needs beside the ports that cephadm opens itself (CEPH-180, CEPH-173)."""
    rules = ['rule protocol value="vrrp" accept'] if member in running(call, "ingress") else []
    rules += ['rule port port="29443" protocol="tcp" accept'] if member in running(call, "mgmt-gateway") else []
    return rules + (only_gateway(call) if sign_on(call) and member in running(call, "mgr") else [])


def only_gateway(call):
    """Only the members and the gateway reach the dashboard. A rule with priority -1 counts before the last one."""
    port = 'port port="8443" protocol="tcp"'
    virtual = [one["spec"]["virtual_ip"].split("/")[0] for one in services(call, "mgmt-gateway")
               if "virtual_ip" in one["spec"]]
    accept = 'rule priority="-1" family="ipv%d" source address="%s" %s accept'
    return [accept % (ipaddress.ip_address(one).version, one, port)
            for one in [member.address for member in members(call)] + virtual] + ["rule %s reject" % port]


# --- Disks ----------------------------------------------------------------------------------------

def hardware(call, machine, found=None):
    """What proves a member and each of its OSD disks (CEPH-37). A member of others has no such disk and no NICs."""
    found = disks(call, machine) if found is None else found
    return {"macs": sorted(one["macAddress"] for one in nics(call, machine)) if found else [], "disks": found}


def to_clear(call, machine):
    """The same for what a removal can clear: the disks of the record, and what else the services name (CEPH-195)."""
    recorded = [{**one, "path": path_of(one), "recorded": True} for one in call.record.get("disks", [])
                if one["machine"] == machine]
    paths = [one["path"] for one in recorded]
    return hardware(call, machine, recorded + [
        {**one, "recorded": False} for one in disks(call, machine) if one["path"] not in paths])


def disks(call, machine):
    """The OSD disks of a member as its Machine declares them, with the options of their service."""
    declared = data_disks(call, machine)
    return [{**declared[path], "path": path, "encrypted": service["spec"].get("encrypted", False)}
            for service in services(call, "osd") if machine in [one.machine for one in placed(call, service)]
            for path in service["spec"]["data_devices"]["paths"]]


def data_disks(call, machine):
    """The data disks of a Machine by their path."""
    found = spec(call, "Machine", machine).get("hardware", {}).get("dataDisks", [])
    return {path_of(one): one for one in found if one.get("wwn")}


def path_of(disk):
    """The name that Linux gives a disk by its WWN: another one for SAS and SATA than for NVMe."""
    return "/dev/disk/by-id/%s-%s" % ("wwn" if disk["wwn"].startswith("0x") else "nvme", disk["wwn"])
