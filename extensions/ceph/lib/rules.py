"""What `validate` refuses: the first section of the rules, in its order. A rule gives a path and a sentence."""

import collections

from bootwright.network import spec
from lib import layout

SERVICES = "spec.config.services"


def broken(call):
    """Every finding. The rules of a stretch cluster build on the others, so they come after them."""
    needed = [name for name in ("ssh", "adminRef", "registry") if name not in call.spec]
    if needed:
        return [("spec." + name, "A Ceph cluster needs this field.") for name in needed]
    found = [one for rule in (counts, accounts, first_member, addresses, virtual_addresses, placements, disks, ports,
                              images, logins, fips, ways) for one in rule(call)]
    if "stretch" in call.spec and not found:
        found = [one for rule in (data_sites, arbiter, both_sites) for one in rule(call)]
    return found


def open_monitors(call):
    """CEPH-210, for the systems that Bootwright installs."""
    systems = [(one.machine, layout.system(call, one.machine)) for one in layout.key_holders(call)]
    return [name for name, system in systems if system and "diskEncryption" not in system.get("security", {})]


def each(call):
    """Every service with its path and the members that its placement selects."""
    for number, service in enumerate(call.spec["config"]["services"]):
        yield "%s[%d]" % (SERVICES, number), service, layout.placed(call, service)


# --- Any cluster ----------------------------------------------------------------------------------

def counts(call):
    """CEPH-1, CEPH-9."""
    if len(call.spec["nodes"]) < 3:
        yield "spec.nodes", "A cluster needs at least 3 members."
    found = collections.Counter(service["service_type"] for service in call.spec["config"]["services"])
    for kind, least, most in ("mon", 1, 1), ("mgr", 1, 1), ("osd", 1, None), ("rgw", 0, 1):
        if found[kind] < least or most and found[kind] > most:
            yield SERVICES, "There are %d `%s` services, and not %s %d." % (
                found[kind], kind, "at least" if not most else "exactly" if least else "at most", most or least)
    for path, service, _ in each(call):
        if service["service_type"] == "mon" and layout.wanted(call, service) < 3:
            yield path + ".placement", "It gives %d monitors, and not at least 3." % layout.wanted(call, service)


def accounts(call):
    """CEPH-166."""
    if layout.user(call) == "cephadm":
        yield "spec.ssh.user", "This account belongs to the package of cephadm."
    name = call.spec["registry"]["registryRef"]
    login = spec(call, "Registry", name).get("credentialsRef")
    if login and spec(call, "Secret", login)["type"] != "usernamePassword":
        yield "spec.credentialsRef", "The login must be a `usernamePassword`.", "Registry/" + name


def first_member(call):
    """CEPH-4."""
    path, name = "spec.config.bootstrapMachineRef", call.spec["config"]["bootstrapMachineRef"]
    member = next((one for one in layout.members(call) if one.machine == name), None)
    if not member:
        yield path, "`%s` is no member." % name
        return
    if not layout.system(call, name):
        yield path, "Bootwright did not install `%s`, so the cluster cannot start there." % name
    if "_admin" not in member.labels:
        yield path, "`%s` does not have the label `_admin`." % name
    for kind in "mon", "mgr":
        if member not in layout.running(call, kind):
            yield path, "`%s` does not run the `%s` service." % (name, kind)


def addresses(call):
    """CEPH-175, CEPH-5, CEPH-6, NETWORKS-28."""
    members, storing = layout.members(call), layout.running(call, "osd")
    publics, privates = layout.ranges(call, "publicRefs"), layout.ranges(call, "privateRefs")
    for number, member in enumerate(members):
        path = "spec.nodes[%d].machineRef" % number
        if member.short in [one.short for one in members[:number]]:
            yield path, "Another member has the short name `%s` too." % member.short
        if not member.address:
            yield path, "`%s` has no address in a Network of `publicRefs`." % member.machine
        if member in storing and privates and not layout.address(call, member.machine, "privateRefs"):
            yield path, "`%s` has OSDs, but no address in a Network of `privateRefs`." % member.machine
    for private in privates:
        for public in publics:
            if private.version == public.version and private.overlaps(public):
                yield "spec.networks.privateRefs", "The range %s overlaps the public range %s." % (private, public)


def virtual_addresses(call):
    """CEPH-16."""
    taken = {address: name for name in call.objects if name.startswith("Machine/")
             for address in layout.addresses(call, name[len("Machine/"):])}
    routers = {}
    for path, service, _ in each(call):
        options, name = service.get("spec", {}), layout.name_of(service)
        address, router = options.get("virtual_ip", "").split("/")[0], options.get("first_virtual_router_id")
        # The gateway for people and what moves its address are two services with one address.
        shares = options.get("keepalive_only") and options["backend_service"] == "mgmt-gateway"
        owner = "mgmt-gateway" if shares else name
        if address and not layout.lies_in(address, layout.ranges(call, "publicRefs")):
            yield path + ".spec.virtual_ip", "%s lies in no Network of `publicRefs`." % address
        if address and taken.setdefault(address, owner) != owner:
            yield path + ".spec.virtual_ip", "%s belongs to `%s` already." % (address, taken[address])
        if router and routers.setdefault(router, name) != name:
            yield path + ".spec.first_virtual_router_id", "`%s` has this value too." % routers[router]


def placements(call):
    """CEPH-10, CEPH-2."""
    names = [one.fqdn for one in layout.members(call)]
    for path, service, placed in each(call):
        for name in service["placement"].get("hosts", []):
            if name not in names:
                yield path + ".placement.hosts", "`%s` is not the full DNS name of a member." % name
        if not placed and "label" in service["placement"]:
            yield path + ".placement.label", "No member has the label `%s`." % service["placement"]["label"]
        for member in placed if service["service_type"] == "osd" else []:
            if not layout.system(call, member.machine):
                yield path + ".placement.hosts", "Others installed `%s`. Such a member runs no OSD." % member.machine


def disks(call):
    """CEPH-12, CEPH-206."""
    seen = set()
    for path, service, placed in each(call):
        if service.get("spec", {}).get("tpm2"):
            yield path + ".spec.tpm2", (
                "After an update of the kernel, the TPM does not open the disks, and nobody else has the key. Leave "
                "it out: with `encrypted: true` alone, the monitors keep the keys.")
        for number, disk in enumerate(service.get("spec", {}).get("data_devices", {}).get("paths", [])):
            where = "%s.spec.data_devices.paths[%d]" % (path, number)
            if disk in seen:
                yield where, "Another service has this disk too."
            seen.add(disk)
            for member in placed:
                if disk not in layout.data_disks(call, member.machine):
                    yield where, "The Machine `%s` declares no data disk with this WWN." % member.machine


def ports(call):
    """CEPH-183."""
    taken = {}
    for path, service, placed in each(call):
        for port in layout.ports(call, service):
            others = [taken.setdefault((member.machine, port), service) for member in placed]
            for name in sorted({layout.name_of(other) for other in others if other is not service}):
                yield path, "It uses the port %d, and `%s` on the same member uses it too." % (port, name)


def images(call):
    """CEPH-83."""
    path, config = "spec.config.auxiliaryImages", call.spec["config"]
    given, needed = config.get("auxiliaryImages", {}), layout.images(call, config["services"])
    for name in sorted(set(needed) - set(given)):
        yield path, "The services need the image `%s`." % name
    for name in sorted(set(given) - set(needed)):
        yield path + "." + name, "No service needs this image."
    every = {"spec.config.release.daemonImage": config["release"]["daemonImage"],
             **{path + "." + name: image for name, image in given.items()}}
    for where, image in every.items():
        tag = image.split("/")[-1].partition(":")[2]
        if "@" not in image and tag in ("", "latest"):
            yield where, "The content of `%s` can change. Name another tag or a digest." % image


def logins(call):
    """CEPH-17, CEPH-18."""
    config, path = call.spec["config"], "spec.config.dashboard.oidc"
    for kind, field in ("prometheus", "monitoringRef"), ("alertmanager", "monitoringRef"), ("grafana", "grafanaRef"):
        if layout.services(call, kind) and field not in config:
            yield "spec.config." + field, "`%s` needs it." % kind
    if layout.sign_on(call):
        if not layout.services(call, "mgmt-gateway"):
            yield path, "The sign-on needs a `mgmt-gateway` service."
        for member in layout.running(call, "mgr"):
            if not turned_on(call, member, "firewall"):
                yield path, "The MachineOS of the manager `%s` must have `firewall.enabled: true`." % member.machine


def fips(call):
    """CEPH-7."""
    if layout.fips(call):
        for member in layout.members(call):
            if layout.system(call, member.machine) and not turned_on(call, member, "fips"):
                yield "spec.security.fips.enabled", "The MachineOS of `%s` does not turn FIPS on." % member.machine
        key = call.spec["ssh"]["keyPairRef"]
        if spec(call, "Secret", key).get("generate", {}).get("keyType") == "ed25519":
            yield "spec.ssh.keyPairRef", "FIPS mode does not allow the `ed25519` key `%s`." % key


def turned_on(call, member, name):
    system = layout.system(call, member.machine) or {}
    return system.get("security", {}).get(name, {}).get("enabled", False)


def ways(call):
    """CEPH-199."""
    for number, member in enumerate(layout.members(call)):
        if "credentialsRef" in layout.way_out(call, member.machine)[1]:
            yield "spec.nodes[%d].machineRef" % number, (
                "The proxy of `%s` asks for a login. podman would show it to others." % member.machine)


# --- A stretch cluster ----------------------------------------------------------------------------

def data_sites(call):
    """CEPH-20, CEPH-90."""
    sites, storing, sizes, monitors = call.spec["stretch"]["siteRefs"], layout.running(call, "osd"), [], []
    for number, member in enumerate(layout.members(call)):
        if member != layout.arbiter(call) and member.site not in sites:
            yield "spec.nodes[%d].machineRef" % number, "`%s` is at none of the two data sites." % member.machine
    for number, site in enumerate(sites):
        for what, members in ("monitors", layout.running(call, "mon")), ("members with OSDs", storing):
            here = [one for one in members if one.site == site]
            if len(here) < 2:
                yield "spec.stretch.siteRefs[%d]" % number, "`%s` has %d %s. It needs 2." % (site, len(here), what)
        sizes.append(sum(disk["sizeBytes"] for one in storing if one.site == site
                         for disk in layout.disks(call, one.machine)))
        monitors.append(len([one for one in layout.running(call, "mon")
                             if one.site == site and one != layout.arbiter(call)]))
    if min(monitors) >= 2 and monitors[0] != monitors[1]:
        yield "spec.stretch.siteRefs", ("`%s` has %d monitors, and `%s` %d. When the site with more is lost, the others "
                                        "are no majority, and the storage stops. Give both the same number." % (
                                            sites[0], monitors[0], sites[1], monitors[1]))
    if sizes[0] != sizes[1]:
        yield SERVICES, "The OSD disks of `%s` have %d bytes, and those of `%s` %d. Ceph needs the same." % (
            sites[0], sizes[0], sites[1], sizes[1])


def arbiter(call):
    """CEPH-21."""
    member, path = layout.arbiter(call), "spec.stretch.arbiterMachineRef"
    if member.site in call.spec["stretch"]["siteRefs"]:
        yield path, "`%s` is at a data site. The arbiter must be at a third one." % member.machine
    kinds = [service["service_type"] for service in layout.services_of(call, member)]
    if kinds != ["mon"]:
        yield path, "The arbiter runs %s. It must run a monitor and nothing else." % (", ".join(kinds) or "nothing")


def both_sites(call):
    """CEPH-88. cephadm knows no sites: with a small `count`, all daemons can start at one."""
    for path, service, placed in each(call):
        if service["service_type"] in ("mgr", "mds", "rgw", "ingress"):
            here = [len([one for one in placed if one.site == site]) for site in call.spec["stretch"]["siteRefs"]]
            if min(here) == 0:
                yield path + ".placement", "It must select members at both data sites."
            elif layout.wanted(call, service) <= max(here) * service["placement"].get("count_per_host", 1):
                yield path + ".placement.count", "With this value, all daemons can be at one site."
