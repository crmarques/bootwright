"""Bounded host observation and argument vectors for one libvirt substrate.

Every effect reaches the hypervisor through virsh with an exact argument
vector: the module chooses no target, workflow or implementation, and the
frozen Go request alone decides what is realized.
"""

from __future__ import annotations

import ipaddress
import json
import os
import re
import stat
import time
from xml.etree import ElementTree

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, held_directory, libvirt_disks
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_firewall_ready import observe as observe_firewall_ready
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import observe as observe_connections
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_routing import forwarding_required, routing_apply_refusals
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_routing import observe as observe_routing
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_vlan_refusal import observe as observe_vlan_refusal

VIRSH = "/usr/bin/virsh"
QEMU_IMG = "/usr/bin/qemu-img"
SYSTEMCTL = "/usr/bin/systemctl"
RPM = "/usr/bin/rpm"
IP = "/usr/sbin/ip"

MAX_OUTPUT = 1 << 20
ATTACHED_DISK_LIMIT = 32
NATIVE_UUID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
# An attached disk is listed only under a short kernel-style target, the name diff gives it; libvirt accepts any string there.
ATTACHED_TARGET = re.compile(r"[a-z]{1,8}[0-9a-z]{0,8}\Z")
MACHINE_NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\Z")
UNIT_STATES = ("active", "activating", "deactivating", "inactive", "failed")
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
# COMMAND_SECONDS bounds one host command of a libvirt substrate module. Neither the request nor the task
# carries a budget; it covers nmcli's own 60 second activation wait and systemd's default 90 second job
# timeout with room, so it only stops a command that would otherwise hang the task.
COMMAND_SECONDS = 300

# DOMAIN_STATES is libvirt's own vocabulary for what a domain is doing. Only
# `shut off` means removing it interrupts nothing: a paused, suspended or
# crashed domain still holds the memory and disks it was given.
DOMAIN_STATES = ("running", "idle", "paused", "in shutdown", "shut off", "crashed", "pmsuspended")

# OWNERSHIP is the metadata namespace a realized object carries. A same-named
# object without it is foreign and is never changed or removed.
OWNERSHIP = "https://bootwright.io/substrate/v1"
OWNERSHIP_ID = re.compile(r"ctx-[0-9a-f]{32}")
CREATOR_ID = re.compile(r"op-[0-9a-f]{32}")

# NETWORK_BRIDGE is what the network template sets on a managed bridge besides
# its name: the firewall zone its guests reach the controller's services
# through, and spanning tree on with no forwarding delay.
NETWORK_BRIDGE = {"zone": "trusted", "stp": "on", "delay": "0"}

# LOOKUP_REFUSED is how virsh reports that the connection opened and the name
# lookup failed. Every domain command resolves its argument through
# virshLookupDomainInternal, which discards libvirt's own reason and exits 1
# with `error: failed to get domain '<name>'`, while a connection that never
# opened reports `failed to connect to the hypervisor` instead
# (https://gitlab.com/libvirt/libvirt/-/blob/master/tools/virsh-util.c and
# tools/virsh.c). The message therefore proves the hypervisor was reached, not
# why the lookup failed, so a domain is only ever undefined when a listing the
# hypervisor completed does not name it either.
LOOKUP_REFUSED = "failed to get domain"

def command_runner():
    """The bounded run every libvirt substrate module hands its helpers, in run_command's call shape."""
    return bounded_process.runner(COMMAND_SECONDS, 4 * MAX_OUTPUT)


def invoke(runner, argv, limit=MAX_OUTPUT):
    """Run one pinned executable with an exact argument vector and no shell."""
    if not argv or not os.path.isabs(argv[0]):
        raise ValueError("executable")
    code, out, _err = runner(argv, check_rc=False, environ_update=ENVIRONMENT)
    return code, out[:limit]


def virsh(runner, uri, *arguments):
    """Run virsh; a host without the libvirt client is a hypervisor that does not answer."""
    try:
        return invoke(runner, [VIRSH, "--connect", uri] + [str(value) for value in arguments])
    except FileNotFoundError:
        return 127, ""


def virsh_reason(runner, uri, *arguments):
    """Run virsh and keep the diagnosis it writes to standard error.

    A caller that reports an unknown answer rather than an error has nothing
    else to report with, because the refusal is never on standard output.
    """
    argv = [VIRSH, "--connect", uri] + [str(value) for value in arguments]
    try:
        code, out, err = runner(argv, check_rc=False, environ_update=ENVIRONMENT)
    except FileNotFoundError:
        return 127, "", "virsh is not installed"
    return code, out[:MAX_OUTPUT], err[:MAX_OUTPUT]


def packages_present(runner, names):
    """Report whether every package of the closure is installed, by name."""
    for name in names:
        code, _output = invoke(runner, [RPM, "--query", str(name)])
        if code != 0:
            return False
    return bool(names)


class Unanswered(OSError):
    """A read the host did not answer, which proves neither presence nor absence."""


def unit_state(runner, service):
    """Report the unit's state, or the empty string when it is not defined.

    systemd answers `inactive` for a unit it has never heard of, so the load
    state is what separates a unit that is stopped from one that is gone. A
    removal proves absence through this, and `inactive` would never prove it.
    A failed call, or one that names no load state, is a systemd that did not
    answer, which proves neither.
    """
    code, shown = invoke(runner, [SYSTEMCTL, "show", "--property=LoadState", "--property=ActiveState", service], 256)
    properties = dict(line.split("=", 1) for line in shown.splitlines() if "=" in line)
    if code not in (0, 4) or not properties.get("LoadState", "").strip():
        raise Unanswered("systemctl show")
    if properties.get("LoadState", "").strip() == "not-found":
        return ""
    active = properties.get("ActiveState", "").strip()
    return active if active in UNIT_STATES else ""


def unit_enabled(runner, service):
    """Report whether the unit starts with the host.

    A libvirt driver that only answers because something woke its socket takes
    the networks and pools it owns down with it, so what the host does at boot
    is the question, not whether the daemon happens to be running now.
    """
    code, shown = invoke(runner, [SYSTEMCTL, "is-enabled", service], 256)
    return code == 0 and shown.strip() == "enabled"


def uri_answers(runner, uri):
    code, _output = virsh(runner, uri, "version")
    return code == 0


def listed(runner, uri, command, name, *, selector="--name"):
    """Report whether a driver's own listing names the object, or None when it is silent.

    Each listing exits 0 only after it has collected and printed every object,
    one name per line, so its answer is complete or it is no answer at all. An
    output the bound truncated could have dropped the name, so it is none.
    """
    code, output = virsh(runner, uri, command, "--all", selector)
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    return name in [line.strip() for line in output.splitlines()]


def info_field(text, key):
    """The stripped value one `virsh net-info` or `pool-info` line gives for `key`, or "".

    Each line is a label, a colon and the value padded with spaces
    (cmdNetworkInfo in tools/virsh-network.c and cmdPoolInfo in
    tools/virsh-pool.c, https://gitlab.com/libvirt/libvirt), so a line is split
    on its first colon only.
    """
    for line in str(text).splitlines():
        label, separator, value = line.partition(":")
        if separator and label.strip() == key:
            return value.strip()
    return ""


def names_owner(root, context, key, value, *, ownership_id, provider=None, creator=None):
    """Whether a definition's ownership metadata names exactly this context and `key` as `value`.

    A same-named object whose metadata names another context, or another
    attachment of this one, belongs to that owner and is foreign here.
    """
    owners = root.findall("./metadata/{%s}owner" % OWNERSHIP)
    if len(owners) != 1 or not context or not value:
        return False
    if not isinstance(ownership_id, str) or not OWNERSHIP_ID.fullmatch(ownership_id):
        return False
    fields = {"context": context, key: value, "ownershipId": ownership_id}
    if provider is not None:
        if not provider:
            return False
        fields["provider"] = provider
    if creator is not None:
        if not isinstance(creator, str) or not CREATOR_ID.fullmatch(creator):
            return False
        fields["creator"] = creator
    for field, expected in fields.items():
        nodes = owners[0].findall("{%s}%s" % (OWNERSHIP, field))
        if len(nodes) != 1 or nodes[0].text != expected:
            return False
    return True


def marked_creator(root, context, key, value, *, ownership_id):
    """The creation a definition's mark names when it names exactly this context and `key` as `value`.

    Only a take back reads it, for a thing with no record: the caller proves
    the whole mark again under the returned creator before it counts.
    """
    owners = root.findall("./metadata/{%s}owner" % OWNERSHIP)
    if len(owners) != 1 or not names_owner(root, context, key, value, ownership_id=ownership_id):
        return ""
    nodes = owners[0].findall("{%s}creator" % OWNERSHIP)
    if len(nodes) != 1 or not isinstance(nodes[0].text, str) or not CREATOR_ID.fullmatch(nodes[0].text):
        return ""
    return nodes[0].text


def same_address(element, host, prefix):
    """Whether one `ip` element holds exactly this host address and prefix."""
    try:
        return (
            ipaddress.ip_address(element.get("address") or "") == ipaddress.ip_address(host)
            and int(element.get("prefix") or "") == int(prefix)
            and element.get("family", "ipv4") == ("ipv6" if ipaddress.ip_address(host).version == 6 else "ipv4")
        )
    except ValueError:
        return False


def carries_definition(root, network, identity):
    """Whether one network definition carries everything the request froze for it.

    Only what the network template writes is compared: the bridge with its
    zone and spanning tree, the forward mode or none, the resolver off, the one
    host address with its prefix and no DHCP, and the ownership naming this
    context and network. The frozen UUID and ownership are also proved separately.
    Libvirt adds elements such as a bridge MAC address which are not compared.
    It formats each compared value
    as it was defined (virNetworkDefParseXML and virNetworkDefFormatBuf in
    https://gitlab.com/libvirt/libvirt/-/blob/master/src/conf/network_conf.c).
    """
    bridge = root.find("./bridge")
    if bridge is None or bridge.get("name") != network.get("bridge"):
        return False
    if network.get("forward") == "bridge":
        forward = root.find("./forward")
        return (forward is not None and forward.get("mode") == "bridge"
                and root.find("./ip") is None and root.find("./portgroup") is None
                and root.find("./vlan") is None and root.find("./virtualport") is None
                and names_owner(root, identity.get("context", ""), "attachment", network.get("name"),
                                ownership_id=identity.get("ownershipId", ""), provider=identity.get("object", "")))
    if any(bridge.get(name) != value for name, value in NETWORK_BRIDGE.items()):
        return False
    mtu = root.find("./mtu")
    if network.get("mtu") and (mtu is None or mtu.get("size") != str(network["mtu"])):
        return False
    forward = root.find("./forward")
    if (forward.get("mode") if forward is not None else "none") != str(network.get("forward") or "none"):
        return False
    resolver = root.find("./dns")
    if resolver is None or resolver.get("enable") != "no":
        return False
    addresses = root.findall("./ip")
    host, _separator, prefix = str(network.get("address") or "").partition("/")
    if len(addresses) != 1 or not same_address(addresses[0], host, prefix) or addresses[0].find("./dhcp") is not None:
        return False
    return names_owner(root, identity.get("context", ""), "attachment", network.get("name"),
                       ownership_id=identity.get("ownershipId", ""), provider=identity.get("object", ""))


def has_network_owner(root, name, uuid, identity, creator):
    """Prove the frozen network by its name, UUID and context/provider mark."""
    return (bool(creator and NATIVE_UUID.fullmatch(uuid)) and root.tag == "network" and
            [node.text for node in root.findall("name")] == [name] and
            [node.text for node in root.findall("uuid")] == [uuid] and
            names_owner(root, identity.get("context", ""), "attachment", name,
                        ownership_id=identity.get("ownershipId", ""), provider=identity.get("object", ""), creator=creator))


def kept_network(runner, uri, uuid):
    """The persistent definition found by exact UUID.

    Defining an active network leaves the running definition alone and keeps
    the new one for when the network next starts (virNetworkObjUpdateAssignDef,
    https://gitlab.com/libvirt/libvirt/-/blob/master/src/conf/virnetworkobj.c),
    and `--inactive` reads that one (tools/virsh-network.c).
    """
    code, output = virsh(runner, uri, "net-dumpxml", "--inactive", uuid)
    if code != 0 or len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
        return None
    try:
        return ElementTree.fromstring(output)
    except ElementTree.ParseError:
        return None


def network_state(runner, uri, name, frozen=None, identity=None, *, creator=""):
    """Report one network's state, ownership, bridge, identity and definition, unchanged.

    The UUID is frozen. Removing or changing a definition uses that UUID,
    never the reusable name.

    `definition` is whether the network runs, and keeps for its next start,
    everything the `frozen` request entry sets for this `context`, so a replay
    defines nothing a network already carries and a redefinition is proved.
    `drifted` is whether an owned active network runs another definition than
    the frozen one, which only a restart replaces.

    A network is read through the network driver, a daemon of its own that may
    be silent while the hypervisor the uri names answers, and virsh reports a
    lookup it failed the same way whatever the cause. `answered` is therefore
    true only when the driver returned the definition and its state, or
    completed a listing that does not name the network, because only that
    proves it absent; a state it did not return may be a running network.
    """
    unanswered = {
        "answered": False, "autostart": False, "definition": False, "drifted": False, "state": "",
        "owned": False, "bridge": "", "uuid": "",
    }
    code, output = virsh(runner, uri, "net-dumpxml", name)
    expected = (frozen or {}).get("uuid", "")
    if code != 0:
        answered = bool(expected) and listed(runner, uri, "net-list", name) is False
        answered = answered and listed(runner, uri, "net-list", expected, selector="--uuid") is False
        return dict(unanswered, answered=answered)
    bridge, uuid = "", ""
    try:
        if len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
            return unanswered
        root = ElementTree.fromstring(output)
    except ElementTree.ParseError:
        return unanswered
    identity = identity or {}
    owned = has_network_owner(root, name, expected, identity, creator)
    element = root.find("./bridge")
    if element is not None:
        bridge = element.get("name") or ""
    element = root.find("./uuid")
    if element is not None:
        uuid = (element.text or "").strip()
    code, active = virsh(runner, uri, "net-info", expected if owned else name)
    if code != 0:
        return unanswered
    state = "active" if "Active:         yes" in active else "inactive"
    autostart = info_field(active, "Autostart") == "yes"
    held = kept_network(runner, uri, expected) if owned else None
    owned = held is not None and has_network_owner(held, name, expected, identity, creator)
    runs = owned and carries_definition(root, frozen, identity)
    definition = runs and carries_definition(held, frozen, identity)
    drifted = frozen is not None and owned and state == "active" and not runs
    return {
        "answered": True, "autostart": autostart, "definition": definition, "drifted": drifted,
        "state": state, "owned": owned, "bridge": bridge, "uuid": uuid,
    }


def attaches(root, network, bridge):
    """Whether one domain definition plugs an interface into the network or the bridge it runs.

    An interface on a libvirt network names it, and a running domain's also
    names the bridge the network gave it; an interface bridged to the LAN
    names the bridge alone (https://libvirt.org/formatdomain.html#virtual-network
    and #bridge-to-lan). Stopping the network removes that bridge from under
    either. A trunk has no libvirt network, so its `network` is empty and only
    the bridge is matched.
    """
    for source in root.findall("./devices/interface/source"):
        if (network and source.get("network") == network) or (bridge and source.get("bridge") == bridge):
            return True
    return False


def domain_name(context, machine):
    return "bootwright-%s-%s" % (context, machine)


def guest_name(root, name, context):
    """How a refusal names one domain: as this context's Machine, or as a domain it does not own."""
    owner = root.find("./metadata/{%s}owner" % OWNERSHIP)
    if owner is not None and (owner.findtext("{%s}context" % OWNERSHIP) or "").strip() == context:
        machine = (owner.findtext("{%s}machine" % OWNERSHIP) or "").strip()
        if MACHINE_NAME.fullmatch(machine) and name == domain_name(context, machine):
            return "Machine " + machine
    return "domain " + name


def active_domains(runner, uri):
    """Read active definitions by UUID, never by a name virsh could resolve as an ID."""
    code, output = virsh(runner, uri, "list", "--uuid")
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    uuids = list(dict.fromkeys(line.strip() for line in output.splitlines() if line.strip()))
    if any(NATIVE_UUID.fullmatch(uuid) is None for uuid in uuids):
        return None
    domains = []
    for uuid in uuids:
        code, described = virsh(runner, uri, "dumpxml", uuid)
        if code != 0 or len(described) >= MAX_OUTPUT:
            return None
        try:
            root = ElementTree.fromstring(described)
        except ElementTree.ParseError:
            return None
        name = (root.findtext("name") or "").strip()
        if root.tag != "domain" or root.findtext("uuid") != uuid or not name:
            return None
        domains.append((name, root))
    return domains


def network_guests(runner, uri, network, bridge, context):
    """Every active domain plugged into this network or its running bridge, or None when unanswered."""
    domains = active_domains(runner, uri)
    if domains is None:
        return None
    return sorted(guest_name(root, name, context) for name, root in domains if attaches(root, network, bridge))


def bridge_present(name):
    """Whether the host carries a bridge device of that name.

    The kernel gives every bridge device a `bridge` directory of attributes
    beneath its sysfs entry (Documentation/ABI/stable/sysfs-class-net and
    net/bridge/br_sysfs_br.c, https://git.kernel.org/pub/scm/linux/kernel/git/
    torvalds/linux.git), which no other kind of interface carries.
    """
    return os.path.isdir("/sys/class/net/" + str(name) + "/bridge")


def bridge_mtu(name):
    """Read the kernel's bridge MTU; an unreadable value proves nothing."""
    try:
        with open("/sys/class/net/" + str(name) + "/mtu", encoding="ascii") as source:
            return int(source.read(32).strip())
    except (OSError, ValueError):
        return 0


def host_links(runner):
    """The names of every link the host carries, or None when `ip` did not answer."""
    code, output = invoke(runner, [IP, "-json", "link", "show"])
    if code != 0:
        return None
    try:
        return {str(item["ifname"]) for item in json.loads(output or "[]")}
    except (ValueError, KeyError, TypeError):
        return None


def host_routes(runner):
    """Every IPv4 and IPv6 route of every table, the host's own addresses included.

    The local table holds a route for each address the host carries, so one
    listing covers addresses and routes alike. Only a main-table default through
    gateways is exempt from collision and shadow checks. Each route is its prefix,
    the devices of its hops and its gateways. The gateways are empty unless
    the route is in the main table and every hop names one: a route of another
    table, which a policy rule such as a VPN's may consult before main, or a
    multipath route with an on-link hop, is never only a summary through a
    gateway. None means a listing did not answer, which proves nothing.
    """
    routes = []
    for family, width in (("-4", 32), ("-6", 128)):
        code, output = invoke(runner, [IP, "-json", family, "route", "show", "table", "all"])
        if code != 0:
            return None
        try:
            for item in json.loads(output or "[]"):
                destination = str(item.get("dst") or "")
                if destination in ("", "default"):
                    destination = "0.0.0.0/0" if width == 32 else "::/0"
                if "/" not in destination:
                    destination += "/" + str(width)
                prefix = ipaddress.ip_network(destination, strict=False)
                hops = item.get("nexthops") or [item]
                if not isinstance(hops, list) or not all(isinstance(hop, dict) for hop in hops):
                    return None
                devices = tuple(str(hop.get("dev") or "") for hop in hops)
                gateways = tuple(str(hop.get("gateway") or "") for hop in hops)
                main = str(item.get("table") or "main") in ("main", "254")
                if prefix.prefixlen == 0 and main and all(gateways):
                    continue
                routes.append((prefix, devices, ",".join(gateways) if main and all(gateways) else ""))
        except (ValueError, TypeError, AttributeError):
            return None
    return routes


def host_conflicts(runner, networks, ours):
    """What on the host a managed network would collide with or shadow, before it is defined.

    A link of the managed bridge's name, or a route overlapping the managed
    prefix, identical or nested, collides unless a network this context owns
    and runs holds it (`ours`, by bridge). A route through a gateway that is
    strictly broader than the managed prefix, a VPN `/8` for one, in the main
    table and with a gateway on every hop, does not collide: the managed
    network's connected route wins by longest prefix, so only the hosts of the
    managed prefix the summary route reached become unreachable through it. It
    is reported as a shadow, a warning and no refusal. A broader route on-link,
    with an on-link hop, or in another table still collides. A route counts as
    ours only when every hop is on a bridge in `ours`. The last value is
    whether the host answered: a listing it did not answer proves nothing.
    """
    managed = [network for network in networks if network.get("managed")]
    if not managed:
        return [], [], True
    links, routes = host_links(runner), host_routes(runner)
    if links is None or routes is None:
        return [], [], False
    found, shadows = [], []
    for network in managed:
        name, bridge = str(network["name"]), str(network["bridge"])
        if bridge in links and bridge not in ours:
            found.append("link %s, which no network of this context runs: change the bridge of attachment %s" % (bridge, name))
        address = str(network.get("address") or "")
        if not address:
            continue
        prefix = ipaddress.ip_network(address, strict=False)
        for route, devices, gateway in routes:
            if all(device in ours for device in devices) or route.version != prefix.version or not route.overlaps(prefix):
                continue
            device = ",".join(device for device in devices if device)
            if gateway and route.prefixlen < prefix.prefixlen:
                shadows.append(
                    "route %s via %s dev %s covers %s: the connected route of attachment %s wins by longest prefix,"
                    " so the hosts of %s are no longer reached through %s" % (route, gateway, device or "none", prefix, name, prefix, gateway))
            else:
                found.append("route %s dev %s, which overlaps %s: change the address of attachment %s" % (route, device or "none", prefix, name))
    return sorted(set(found)), sorted(set(shadows)), True


def collisions(runner, networks, ours):
    """What would collide with a managed network, and whether the host answered."""
    conflicts = host_conflicts(runner, networks, ours)
    return conflicts[0], conflicts[2]


def pool_identity(runner, uri, name):
    """The UUID and target path of a directory-backed native pool."""
    code, output = virsh(runner, uri, "pool-dumpxml", name)
    if code != 0:
        return None
    try:
        if len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
            return None
        root = ElementTree.fromstring(output)
        if root.tag != "pool" or root.get("type") != "dir":
            return None
        return root.findtext("./name"), root.findtext("./uuid"), root.findtext("./target/path")
    except ElementTree.ParseError:
        return None


def pool_state(runner, uri, name, path, uuid):
    """Report the pool's state, autostart and ownership, and whether the storage driver answered for it.

    The storage driver is a daemon of its own too, so a pool it did not answer
    for reports no state without being absent, exactly as a network does. A
    pool carries no metadata, so its definition proves the frozen UUID and path.
    """
    code, output = virsh(runner, uri, "pool-info", name)
    if code != 0:
        answered = listed(runner, uri, "pool-list", name) is False
        answered = bool(uuid) and answered and listed(runner, uri, "pool-list", uuid, selector="--uuid") is False
        return {"answered": answered, "state": "", "autostart": False, "owned": False}
    exact = (name, uuid, str(path))
    owned = bool(uuid) and pool_identity(runner, uri, name) == exact and pool_identity(runner, uri, uuid) == exact
    return {
        "answered": True,
        "state": "active" if "State:          running" in output else "inactive",
        "autostart": info_field(output, "Autostart") == "yes",
        "owned": owned,
    }


def domain_listed(runner, uri, name):
    """Report whether the hypervisor lists the domain, or None when it is silent."""
    return listed(runner, uri, "list", name)


MEDIA_TARGET = "sdz"


def media_name(domain, identity):
    """The pool file name MACHINES-70 derives from the domain and the media identity."""
    if not isinstance(identity, str) or not re.fullmatch(r"[0-9a-f]{64}", identity):
        raise ValueError("media identity")
    return "%s-%s.iso" % (domain, identity[:32])


def media_pool(request):
    """The provider's virtual-media pool of a frozen Machine request, refused unless it is this context's."""
    pool, context = request.get("poolPath"), request["identity"]["context"]
    prefix = "%s/%s/providers/" % (libvirt_disks.IMAGES, context)
    if (not isinstance(pool, str) or os.path.normpath(pool) != pool or not pool.startswith(prefix)
            or not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?/vmedia", pool[len(prefix):])):
        raise libvirt_disks.Refused("the Machine request names no virtual-media pool of this context")
    return pool


def domain_media(runner, request, *, remove=False):
    """The pool files MACHINES-70 names for this domain, proved unused by every other domain (MACHINES-75).

    The name derives from the domain, so a file of that name is this
    domain's whether it is inserted or was left behind. With remove the
    domain must be undefined already; the files are then deleted and the
    pool read back without them. Nothing is deleted while another domain
    reads one of them.
    """
    pool, domain, uri, uuid = media_pool(request), request["domain"], request["uri"], request["uuid"]
    pattern = re.compile(re.escape(domain) + r"-[0-9a-f]{32}\.iso")
    try:
        folder = os.open(pool, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    except FileNotFoundError:
        return []
    try:
        names = sorted(name for name in os.listdir(folder) if pattern.fullmatch(name))
        if not names:
            return []
        paths, identities = set(), set()
        for name in names:
            info = os.stat(name, dir_fd=folder, follow_symlinks=False)
            if not stat.S_ISREG(info.st_mode):
                raise libvirt_disks.Refused("the media pool entry %s is not a regular file, so nothing was removed" % name)
            paths.add(os.path.join(pool, name))
            identities.add((info.st_dev, info.st_ino))
        code, output = virsh(runner, uri, "list", "--all", "--uuid")
        guests = output.split()
        if code or len(output) >= MAX_OUTPUT or len(guests) > 1024 or any(not NATIVE_UUID.fullmatch(guest) for guest in guests):
            raise libvirt_disks.Refused("the hypervisor did not list its domains, so the media of %s was kept" % domain)
        if remove and uuid in guests:
            raise libvirt_disks.Refused("domain %s is still defined, so its media was kept" % domain)
        for guest in guests:
            if guest != uuid and not reads_no_image(runner, uri, guest, paths, identities):
                raise libvirt_disks.Refused("domain %s reads the media of %s or could not be read, so nothing was removed" % (guest, domain))
        if not remove:
            return names
        for name in names:
            try:
                os.unlink(name, dir_fd=folder)
            except FileNotFoundError:
                pass
        os.fsync(folder)
        if any(pattern.fullmatch(name) for name in os.listdir(folder)):
            raise libvirt_disks.Refused("the media pool still holds media of %s after its removal" % domain)
        return names
    finally:
        os.close(folder)


def media_drive(root, domain, pool):
    """The source of the one CD-ROM MACHINES-69 creates, "" when empty, or None when the drive is absent or not that one.

    Inserted media is only a file of the provider's pool named for this
    domain, so a definition that lends any other file to the guest is drift,
    and so is a definition without the drive.
    """
    drives = root.findall("./devices/disk[@device='cdrom']")
    if len(drives) != 1:
        return None
    item = drives[0]
    target, driver, address = item.find("target"), item.find("driver"), item.find("address")
    if (item.get("type") != "file" or target is None or target.get("dev") != MEDIA_TARGET or target.get("bus") != "sata"
            or item.find("readonly") is None or driver is None or driver.get("name") != "qemu" or driver.get("type") != "raw"
            or address is None or address.get("type") != "drive"
            or any(address.get(key) != "0" for key in ("controller", "bus", "target", "unit"))
            or item.find("backingStore") is not None and not chain_end(item.find("backingStore"))):
        return None
    source = item.find("source")
    path = "" if source is None else source.get("file", "")
    if source is not None and (set(source.attrib) - {"file", "index"} or len(source)):
        return None
    if not path:
        return ""
    folder, base = os.path.split(path)
    if not pool or folder != pool or not re.fullmatch(re.escape(domain) + r"-[0-9a-f]{32}\.iso", base):
        return None
    return path


def domain_metadata(runner, uri, name, context="", machine="", uuid="", disks=None, *, ownership_id="", creator="", inactive=False,
                    media_pool=""):
    """Report one domain's ownership and identity without changing it.

    `answered` separates a hypervisor that says it defines no such domain from
    one that did not answer, because only the first proves the domain absent.
    A domain that is not present and not answered for may be running. `owned`
    holds only when the ownership names exactly this context and Machine and
    the domain's UUID is the frozen one; any other same-named domain is foreign.
    """
    arguments = ("--inactive", name) if inactive else (name,)
    code, output, err = virsh_reason(runner, uri, "dumpxml", *arguments)
    if code != 0:
        undefined = LOOKUP_REFUSED in err and domain_listed(runner, uri, name) is False
        return {"answered": undefined, "present": False, "owned": False, "uuid": ""}
    try:
        if len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
            raise ElementTree.ParseError()
        root = ElementTree.fromstring(output)
        if root.tag != "domain":
            raise ElementTree.ParseError()
    except ElementTree.ParseError:
        return {"answered": True, "present": True, "owned": False, "uuid": ""}
    element = root.find("./uuid")
    observed = (element.text or "").strip() if element is not None else ""
    owned = (bool(machine and uuid) and observed == uuid
             and names_owner(root, context, "machine", machine, ownership_id=ownership_id, creator=creator))
    result = {
        "answered": True,
        "present": True,
        "owned": owned,
        "uuid": observed,
    }
    if not owned and machine and uuid and observed == uuid:
        marked = marked_creator(root, context, "machine", machine, ownership_id=ownership_id)
        if marked and marked != creator:
            result["markedCreator"] = marked
    if disks and any(d.get("media") in ("ssd", "hdd") for d in disks):
        result["diskMedia"] = {disk["name"]: disk_media(root, disk) for disk in disks if disk.get("media") in ("ssd", "hdd")}
    if disks:
        result["diskBindings"] = domain_disk_bindings(root, disks)
        media = media_drive(root, name, media_pool)
        result["auxiliary"] = (domain_auxiliary_custody(root) and media is not None
                               and len(root.findall("./devices/disk")) == len(disks) + 1)
        result["media"] = media or ""
        attached = attached_disks(root, disks)
        if attached:
            result["attached"] = attached
    return result


DEFINITION_NAME = re.compile(r"[A-Za-z0-9_.-]{1,255}\Z")
DEFINITION_MAC = re.compile(r"[0-9a-f]{2}(?::[0-9a-f]{2}){5}\Z")
DEFINITION_LIMIT = 32
MEMORY_UNITS = {
    "b": 1, "bytes": 1,
    "kb": 1000, "mb": 1000 ** 2, "gb": 1000 ** 3, "tb": 1000 ** 4,
    "k": 1024, "kib": 1024, "m": 1024 ** 2, "mib": 1024 ** 2,
    "g": 1024 ** 3, "gib": 1024 ** 3, "t": 1024 ** 4, "tib": 1024 ** 4,
}


def definition_number(value, maximum):
    if not 1 <= len(value) <= 20 or not value.isascii() or not value.isdigit():
        raise ValueError("domain definition number")
    number = int(value)
    if not 0 < number <= maximum:
        raise ValueError("domain definition number")
    return number


def definition_interfaces(root):
    interfaces = []
    for item in root.findall("./devices/interface"):
        mac = _attribute(item, "mac", "address").lower()
        kind = item.get("type", "")
        network = _attribute(item, "source", "network") if kind == "network" else ""
        bridge = _attribute(item, "source", "bridge") if kind == "bridge" else ""
        if not DEFINITION_MAC.fullmatch(mac) or not DEFINITION_NAME.fullmatch(kind):
            raise ValueError("domain definition interface")
        if any(value and not DEFINITION_NAME.fullmatch(value) for value in (network, bridge)):
            raise ValueError("domain definition interface source")
        interfaces.append({"mac": mac, "type": kind, "network": network, "bridge": bridge})
    if len({entry["mac"] for entry in interfaces}) != len(interfaces):
        raise ValueError("domain definition interfaces")
    return interfaces


def definition_boot(root):
    order = [element.get("dev", "") for element in root.findall("./os/boot")]
    devices = []
    for item in root.findall("./devices/*"):
        if not (value := _attribute(item, "boot", "order")):
            continue
        target = _attribute(item, "target", "dev") or _attribute(item, "mac", "address").lower()
        if not DEFINITION_NAME.fullmatch(item.tag) or not (DEFINITION_NAME.fullmatch(target) or DEFINITION_MAC.fullmatch(target)):
            raise ValueError("domain definition boot target")
        devices.append({"order": definition_number(value, (1 << 32) - 1), "type": item.tag, "target": target})
    if len(order) > 4 or any(item not in ("fd", "hd", "cdrom", "network") for item in order) or len(devices) > DEFINITION_LIMIT:
        raise ValueError("domain definition boot order")
    if len({device["order"] for device in devices}) != len(devices):
        raise ValueError("domain definition device boot order")
    return order, sorted(devices, key=lambda device: device["order"])


def definition_memory(memory):
    scale = MEMORY_UNITS[memory.get("unit", "KiB").lower()]
    return definition_number((memory.text or "").strip(), ((1 << 64) - 1) // scale) * scale


def definition_fields(runner, uri, name, identity=None, uuid="", *, creator=""):
    """Read the persistent definition and whether its own XML carries the frozen owner."""
    owned = None
    try:
        code, output, _detail = virsh_reason(runner, uri, "dumpxml", "--inactive", name)
        if code != 0 or len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
            return None, owned
        root = ElementTree.fromstring(output)
        if root.tag != "domain":
            return None, owned
        if identity is not None:
            owned = root.findtext("uuid") == uuid and names_owner(
                root, identity["context"], "machine", identity["object"], ownership_id=identity.get("ownershipId", ""), creator=creator)
            if not owned:
                return None, owned
        memory, vcpu = root.find("memory"), root.find("vcpu")
        if memory is None or vcpu is None:
            return None, owned
        size = definition_memory(memory)
        current_memory = root.find("currentMemory")
        current_size = size if current_memory is None else definition_memory(current_memory)
        cpus = definition_number((vcpu.text or "").strip(), (1 << 32) - 1)
        current_cpus = definition_number(vcpu.get("current", str(cpus)), cpus)
        tpms = root.findall("./devices/tpm")
        tpm = tpms[0].get("model", "") if tpms else ""
        if len(tpms) > 1 or (tpms and not DEFINITION_NAME.fullmatch(tpm)) or current_size > size:
            return None, owned
        order, devices = definition_boot(root)
        return {
            "vcpu": cpus,
            "currentVCPU": current_cpus,
            "memoryBytes": size,
            "currentMemoryBytes": current_size,
            "interfaces": definition_interfaces(root),
            "tpm": tpm,
            "bootOrder": order,
            "deviceBootOrder": devices,
        }, owned
    except (OSError, ValueError, KeyError, ElementTree.ParseError):
        return None, owned


def _attribute(parent, path, name):
    element = parent.find(path)
    return "" if element is None else element.get(name, "")


def uuid_listed(runner, uri, uuid):
    """Report whether the hypervisor's complete domain listing names the UUID, or None when it is silent."""
    code, output = virsh(runner, uri, "list", "--all", "--uuid")
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    return uuid in [line.strip() for line in output.splitlines()]


def uuid_holder(runner, uri, uuid, name):
    """Name the domain that holds the frozen UUID under a name other than the frozen one.

    It is empty when no domain holds the UUID, or the frozen name does, and None
    when the hypervisor did not answer, which proves nothing. A refused lookup
    proves only that the connection opened, so no domain holds the UUID only
    while a listing the hypervisor completed does not name it either.
    """
    code, output, err = virsh_reason(runner, uri, "domname", uuid)
    if code != 0:
        return "" if LOOKUP_REFUSED in err and uuid_listed(runner, uri, uuid) is False else None
    held = output.strip()
    return "" if held == name else held


def attached_disks(root, disks):
    """List the disks the domain holds beyond the frozen ones, read-only and bounded.

    A disk is outside the request when its target is not one the request froze,
    whoever attached it. Each is named by its target, in target order.
    """
    frozen = {disk.get("target", "") for disk in disks}
    found = {}
    for item in root.findall("./devices/disk[@device='disk']"):
        target = item.find("target")
        device = target.get("dev", "") if target is not None else ""
        if ATTACHED_TARGET.fullmatch(device) is None or device in frozen or device in found:
            continue
        rate = target.get("rotation_rate", "")
        found[device] = {
            "bus": target.get("bus", ""),
            "rotationRate": int(rate) if rate.isascii() and rate.isdigit() and len(rate) <= 5 else 0,
            "target": device,
        }
    return [found[device] for device in sorted(found)[:ATTACHED_DISK_LIMIT]]


def disk_media(root, disk):
    """Read a frozen SSD target's actual bus and virtual rotation rate."""
    matches = [item.find("target") for item in root.findall("./devices/disk[@device='disk']")
               if item.find("target") is not None and item.find("target").get("dev") == disk["target"]]
    if len(matches) != 1:
        return {"bus": "", "target": "", "rotationRate": 0}
    target = matches[0]
    rate = target.get("rotation_rate", "")
    return {"bus": target.get("bus", ""), "target": target.get("dev", ""),
            "rotationRate": int(rate) if rate.isascii() and rate.isdigit() and len(rate) <= 5 else 0}


def uses_exclusive_qcow2(item, source):
    driver = item.find("driver")
    return (driver is not None and driver.get("name") == "qemu" and driver.get("type") == "qcow2"
            and item.find("readonly") is None and item.find("shareable") is None and item.find("mirror") is None
            and chain_end(item.find("backingStore")) and source.find("dataStore") is None)


def domain_disk_bindings(root, disks):
    """Prove frozen volumes, targets, serials and explicit SSD presentation."""
    observed = root.findall("./devices/disk[@device='disk']")
    if len(observed) != len(disks):
        return False
    if any(disk.get("media") in ("ssd", "hdd") for disk in disks):
        addresses = []
        for item in root.findall("./devices/disk"):
            target, address = item.find("target"), item.find("address")
            if target is not None and target.get("bus") == "scsi":
                if address is None or address.get("type") != "drive":
                    return False
                addresses.append(tuple(address.get(key) for key in ("controller", "bus", "target", "unit")))
        if len(addresses) != len(set(addresses)):
            return False
    for disk in disks:
        matches = [d for d in observed if d.find("target") is not None and d.find("target").get("dev") == disk["target"]]
        if len(matches) != 1:
            return False
        item = matches[0]
        source, target = item.find("source"), item.find("target")
        if item.get("type") != "file" or source is None or source.get("file") != disk["path"] or target.get("bus") != disk.get("bus", "virtio"):
            return False
        if not uses_exclusive_qcow2(item, source):
            return False
        if (item.findtext("serial") or "") != disk.get("serial", ""):
            return False
        # MACHINES-73: only an installed Machine's SCSI root carries the WWN its installer selects.
        wwn = item.findtext("wwn") or ""
        if (wwn and "0x" + wwn.lower()) != disk.get("wwn", "") or disk.get("wwn") and disk.get("bus") != "scsi":
            return False
        if disk.get("media") in ("ssd", "hdd"):
            rate = 1 if disk["media"] == "ssd" else 7200
            if disk.get("bus") != "scsi" or disk.get("rotationRate") != rate or target.get("rotation_rate") != str(rate):
                return False
            controllers = root.findall("./devices/controller[@type='scsi'][@index='0']")
            address = item.find("address")
            if len(controllers) != 1 or controllers[0].get("model") != "virtio-scsi" or address is None:
                return False
            if not re.fullmatch(r"sd[a-h]", disk["target"]):
                return False
            expected = {"type": "drive", "controller": "0", "bus": "0", "target": "0", "unit": str(ord(disk["target"][-1]) - ord("a"))}
            if any(address.get(key) != value for key, value in expected.items()):
                return False
        elif any(key in disk for key in ("bus", "media", "rotationRate")) or target.get("rotation_rate") is not None:
            return False
    return True


def domain_state(runner, uri, name):
    """Report what the domain is doing, or the empty string when it has no state.

    A domain the hypervisor does not define, and one whose state cannot be
    read, both answer the empty string: neither proves the domain is idle, and
    a removal never assumes it.
    """
    code, output = virsh(runner, uri, "domstate", name)
    if code != 0:
        return ""
    lines = [line.strip() for line in output.splitlines() if line.strip()]
    state = lines[0] if lines else ""
    return state if state in DOMAIN_STATES else ""


def attached_size(runner, uri, uuid, target):
    """Read capacity through libvirt, without opening the device named by foreign XML."""
    code, output = virsh(runner, uri, "domblkinfo", uuid, target)
    capacity = info_field(output, "Capacity")
    if code or not capacity.isascii() or not capacity.isdigit() or len(capacity) > 20:
        return 0
    gib, remainder = divmod(int(capacity), 1 << 30)
    return gib if not remainder else 0


def disk_size_gib(runner, path):
    """Report an exact whole-GiB virtual size, or zero without that proof.

    A running or paused QEMU holds a write lock on every image it opened, and
    qemu-img refuses to open a locked image unless it is told to share it, so
    a disk a live domain holds would otherwise read as zero.
    """
    if not os.path.isfile(path):
        return 0
    code, output = invoke(runner, [QEMU_IMG, "info", "--force-share", "--output", "json", path], 1 << 16)
    if code != 0:
        return 0
    try:
        size = json.loads(output).get("virtual-size")
        if not isinstance(size, int) or isinstance(size, bool) or size <= 0:
            return 0
        gib, remainder = divmod(size, 1 << 30)
        return gib if remainder == 0 else 0
    except (ValueError, AttributeError, TypeError):
        return 0


def observe_networks(runner, request, answers, identity, creator):
    """Read network ownership, definition drift and native bridge occupancy."""
    networks, drifted, ours, active = [], [], set(), []
    context = str(identity.get("context") or "")
    for network in request.get("networks") or []:
        entry = {"name": network["name"], "managed": bool(network["managed"]), "bridge": bridge_present(network["bridge"])}
        if network.get("mtu"):
            entry["mtu"] = bridge_mtu(network["bridge"])
        entry["answered"], entry["definition"], entry["state"], entry["owned"], entry["uuid"] = False, False, "", False, ""
        entry["autostart"] = False
        if entry["managed"] and answers:
            state = network_state(runner, request["uri"], network["name"], network, identity, creator=creator)
            entry["answered"], entry["definition"], entry["state"] = state["answered"], state["definition"], state["state"]
            entry["owned"], entry["uuid"], entry["autostart"] = state["owned"], state["uuid"], state["autostart"]
            if state["owned"] and state["state"] == "active":
                ours.update({str(network["bridge"]), str(state["bridge"] or "")} - {""})
                active.append((network["name"], state["bridge"]))
            if state["drifted"]:
                guests = network_guests(runner, request["uri"], network["name"], state["bridge"], context)
                drifted.append({"name": network["name"], "guests": guests or [], "guestsAnswered": guests is not None})
        networks.append(entry)
    return networks, drifted, ours, active


PROVIDER_SOCKETS = tuple(
    "/run/libvirt/%s-sock%s" % (daemon, suffix)
    for daemon in ("libvirt", "virtqemud", "virtstoraged", "virtnetworkd")
    for suffix in ("", "-ro")
)
POOL_DEFINITIONS = ("/etc/libvirt/storage", "/etc/libvirt/storage/autostart")


def missing(path):
    """Report whether a stat of the path proves nothing is there; any other failure proves nothing."""
    try:
        os.lstat(path)
    except (FileNotFoundError, NotADirectoryError):
        return True
    except OSError:
        return False
    return False


def host_untouched(request, root="/"):
    """Whether nothing of the provider exists on the host: no libvirt socket, pool definition or pool folder.

    A path whose stat fails for any reason but its absence leaves the host
    unproved, so the answer is then false.
    """
    name = str(request["poolName"])
    paths = list(PROVIDER_SOCKETS) + ["%s/%s.xml" % (parent, name) for parent in POOL_DEFINITIONS] + [str(request["poolPath"])]
    return all(missing(os.path.join(root, path.lstrip("/"))) for path in paths)


def observe_host(runner, request, check_routing_apply=False, routing_presence=True, *, creator=""):
    """Bounded read-only observation of everything the host block owns.

    `uri` reports whether the connection answered. Without an answer no
    network or pool is read, so their empty fields prove nothing. With one,
    each managed network's `answered` and `poolAnswered` report whether the
    driver that owns it answered for it, because the uri answering proves only
    that the hypervisor did. An external network is never read, so it is never
    answered for. The pool directory is observed by its path either way. Each
    managed network's `definition` is whether it carries its frozen entry, and
    an external network, never read, carries none. `drifted` names each owned
    managed network that runs another definition than its frozen entry, which
    only a restart converges, with the `guests` a restart would cut off and
    whether the hypervisor answered for them all; evidence never carries it,
    nor `collisions`, what a managed network would collide with on the host,
    `shadows`, the broader routes through a gateway whose hosts inside a
    managed prefix the network's connected route takes over, which the apply
    warns of and never refuses, or `collisionsAnswered`, whether the host
    answered for its links and routes.
    Each managed network answered for reports `autostart`, whether it starts
    with the host, and `owned` only when its metadata names this context and
    that network. `poolAutostart` is whether the pool starts with the host and
    `poolOwned` whether it targets the frozen directory. `vlanRefusal` covers
    the unit that holds the unreachable routes of the frozen VLAN subnets and
    those routes. `networkManager`, `connections` and `routing` are the
    evidence of the trunks, the VLAN legs and the routing table that holds
    them, `connectionsAnswered` whether NetworkManager answered every read and
    `unfrozenConnections` each owned trunk or leg the request no longer
    freezes, and `routingForwarding` whether that table needs IPv4 forwarding,
    which the evidence never carries; `connectionRefusals` and `routingRefusals` say why an apply would
    refuse them before any effect, and `trunks` names, for each trunk the host
    holds, whether it drifted and the domains plugged into it, which neither a
    reactivation nor a removal may disconnect. A trunk or leg device is a link
    the host collision check reads too, and a leg's prefix a route, so both
    reach `collisions`. `networkGuests` names, for each owned active managed
    network, the domains plugged into it, which a removal may not disconnect.
    """
    answers = uri_answers(runner, request["uri"])
    identity = request.get("identity") or {}
    context = str(identity.get("context") or "")
    networks, drifted, ours, active = observe_networks(runner, request, answers, identity, creator)
    pool = {"answered": False, "state": "", "autostart": False, "owned": False}
    if answers:
        pool = pool_state(runner, request["uri"], request["poolName"], request["poolPath"], request.get("poolUUID", ""))
    services = []
    for service in request.get("services") or []:
        services.append({
            "name": service,
            "state": unit_state(runner, service),
            "enabled": unit_enabled(runner, service),
        })
    connections = observe_connections(runner, request)
    routing, routing_refusals, reference_refusals = observe_routing(runner, request, prove_presence=routing_presence)
    collided, shadows, probed = host_conflicts(
        runner, (request.get("networks") or []) + connections["pseudo"], ours | set(connections["devices"]))
    return {
        "collisions": collided,
        "collisionsAnswered": probed,
        "carrierPolicy": connections["carrierPolicy"],
        "connectionRefusals": connections["refusals"],
        "connections": connections["connections"],
        "connectionsAnswered": connections["connectionsAnswered"],
        "directory": os.path.lexists(request["poolPath"]),
        "firewallReady": observe_firewall_ready(runner, request),
        "drifted": drifted,
        "hypervisor": packages_present(runner, request.get("packages") or []),
        "networkManager": connections["networkManager"],
        "networks": networks,
        "networkGuests": networks_guests(runner, request["uri"], active, context),
        "pool": pool["state"],
        "poolAnswered": pool["answered"],
        "poolAutostart": pool["autostart"],
        "poolOwned": pool["owned"],
        "routing": routing,
        "routingForwarding": forwarding_required(request),
        "routingRefusals": routing_refusals,
        "routingApplyRefusals": reference_refusals + (routing_apply_refusals(request) if check_routing_apply else []),
        "services": services,
        "shadows": shadows,
        "trunks": trunk_guests(runner, request, connections["trunks"], answers, context),
        "unfrozenConnections": connections["unfrozenConnections"],
        "untouched": host_untouched(request),
        "uri": answers,
        "vlanRefusal": observe_vlan_refusal(runner, request),
    }


def networks_guests(runner, uri, networks, context):
    """For each owned active network, the domains plugged into it, or unanswered.

    One listing and one definition per domain serve every network, so the
    removal that stops them proves none of them in use first.
    """
    if not networks:
        return []
    roots = active_domains(runner, uri)
    found = []
    for network, bridge in networks:
        if roots is None:
            found.append({"name": network, "guests": [], "guestsAnswered": False})
            continue
        guests = sorted(guest_name(root, name, context) for name, root in roots if attaches(root, network, bridge))
        found.append({"name": network, "guests": guests, "guestsAnswered": True})
    return found


def trunk_guests(runner, request, trunks, answers, context):
    """Each trunk the host holds, whether it drifted, and the domains plugged into it, or unanswered."""
    found = []
    for trunk in trunks:
        entry = {"name": trunk["name"], "bridge": trunk["bridge"], "present": trunk["present"], "drifted": trunk["drifted"],
                 "guests": [], "guestsAnswered": True}
        if trunk["present"]:
            guests = network_guests(runner, request["uri"], "", trunk["bridge"], context) if answers else None
            entry["guests"], entry["guestsAnswered"] = guests or [], guests is not None
        found.append(entry)
    return found


def unused_domain_storage():
    """A clean host has neither domain storage directory, persistent or runtime."""
    for parent in ("/etc/libvirt", "/run/libvirt"):
        with held_directory.hold(parent, {0}, absent=True, prove=True) as directory:
            if directory is not None and held_directory.exists(directory, "qemu"):
                return False
    return True


def no_hypervisor_process(proc="/proc"):
    """A removed package can leave its process running. Inspect the host's root-owned process namespace."""
    if os.geteuid() != 0 or os.path.basename(os.readlink(proc + "/1/exe")) != "systemd":
        return False
    if os.readlink(proc + "/self/ns/pid") != os.readlink(proc + "/1/ns/pid"):
        return False
    with os.scandir(proc) as processes:
        for index, process in enumerate(processes):
            if index > 32768:
                return False
            if not process.name.isdecimal():
                continue
            try:
                target = os.path.basename(os.readlink(process.path + "/exe")).removesuffix(" (deleted)")
            except FileNotFoundError:
                # A disappearing process, zombie or kernel thread has no user executable.
                try:
                    with open(process.path + "/stat", "rb") as source:
                        status = source.read(4097)
                except FileNotFoundError:
                    continue
                fields = status.rpartition(b") ")[2].split()
                if len(status) > 4096 or len(fields) < 7 or (fields[0] not in (b"Z", b"X") and not int(fields[6]) & 0x00200000):
                    return False
                continue
            if target.startswith(("qemu-", "qemu:", "virtqemud", "virtproxyd", "libvirtd")) or target in ("kvm", "qemu"):
                return False
    return True


def unprovisioned_hypervisor(runner):
    """Prove a pristine native host from its RPM database, domain storage and process inventory."""
    packages = ("libvirt-daemon-driver-qemu", "qemu-kvm-core")
    argv = [RPM, "--query", "--queryformat", "%{NAME}\n", "rpm", *packages]
    code, out, err = runner(argv, check_rc=False, environ_update=ENVIRONMENT)
    expected = ["rpm"] + ["package %s is not installed" % package for package in packages]
    return code != 0 and not err and sorted(out.splitlines()) == sorted(expected) and unused_domain_storage() and no_hypervisor_process()


def observe_machine_power(runner, request, *, bootstrap=False, creator="", require_custody=False):
    """Read only the domain identity and power, without waking an inactive hypervisor."""
    identity = request["identity"]
    if request["uri"] != "qemu:///system":
        raise ValueError("unsupported power admission URI")
    try:
        active = any(unit_state(runner, unit) == "active" for unit in ("virtqemud.service", "libvirtd.service"))
    except Unanswered:
        # A silent systemd proves nothing about the daemons; only an empty process table proves the host idle.
        idle = no_hypervisor_process()
        return {"absent": False, "answered": idle, "domain": "", "hostIdle": idle, "owned": False, "state": "", "uuid": ""}
    if not active:
        # An idle socket-activated daemon exits once no guest runs; waking it could autostart one.
        if bootstrap and unprovisioned_hypervisor(runner):
            return {"absent": True, "answered": True, "domain": "", "hostIdle": False, "owned": False, "state": "", "uuid": ""}
        idle = no_hypervisor_process()
        return {"absent": False, "answered": idle, "domain": "", "hostIdle": idle, "owned": False, "state": "", "uuid": ""}
    metadata = domain_metadata(runner, request["uri"], request["domain"], identity["context"], identity["object"], request["uuid"],
                               request.get("disks") if require_custody else None,
                               ownership_id=identity.get("ownershipId", ""), creator=creator, media_pool=request.get("poolPath", ""))
    evidence = {
        "hostIdle": False,
        "absent": metadata["answered"] and not metadata["present"],
        "answered": metadata["answered"],
        "domain": request["domain"] if metadata["present"] else "",
        "owned": metadata["owned"],
        "state": domain_state(runner, request["uri"], metadata["uuid"]) if metadata["owned"] else "",
        "uuid": metadata["uuid"],
    }
    if require_custody and metadata["owned"] and not machine_custody(runner, request, metadata, creator):
        evidence["custodyDrift"] = True
    return evidence


def inventory_runner(clock=time.monotonic, run=bounded_process.runner):
    """Limit individual and cumulative native command time under the disk lock."""
    deadline = clock() + 30

    def invoke_native(argv, **kwargs):
        remaining = deadline - clock()
        if remaining <= 0:
            raise TimeoutError("the libvirt disk inventory did not answer in time")
        return run(min(5, remaining), MAX_OUTPUT)(argv, **kwargs)

    return invoke_native


def unused_images(runner, request, *, retiring):
    """Prove no other domain's active or persistent XML references an image."""
    uri, uuid = request["uri"], request["uuid"]
    paths = {disk["path"] for disk in request["disks"]}
    paths |= {os.path.join(os.path.dirname(path), libvirt_disks.stage_of(os.path.basename(path))) for path in paths}
    try:
        identities = {identity for path in paths if (identity := image_identity(path)) is not None}
    except OSError:
        return False
    code, output = virsh(runner, uri, "list", "--all", "--uuid")
    guests = output.split()
    if code or len(output) >= MAX_OUTPUT or len(guests) > 1024 or any(not NATIVE_UUID.fullmatch(guest) for guest in guests):
        return False
    if retiring and uuid in guests:
        return False
    for guest in guests:
        if guest != uuid and not reads_no_image(runner, uri, guest, paths, identities):
            return False
    return True


def image_identity(path):
    try:
        info = os.stat(path)
    except FileNotFoundError:
        return None
    return (info.st_dev, info.st_ino)


def image_source(runner, uri, source):
    path = source.get("file") or source.get("dev")
    if path is None and ("pool" in source.attrib or "volume" in source.attrib):
        pool, volume = source.get("pool", ""), source.get("volume", "")
        if any(re.fullmatch(r"[A-Za-z0-9_.-]{1,255}", value) is None for value in (pool, volume)):
            raise ValueError("unproved libvirt volume name")
        code, output = virsh(runner, uri, "vol-path", "--pool", pool, "--vol", volume)
        if code or len(output) >= MAX_OUTPUT or len(output.splitlines()) != 1:
            raise ValueError("unproved libvirt volume path")
        path = output.rstrip("\n")
    if path is not None and not os.path.isabs(path):
        raise ValueError("unproved libvirt image path")
    if "fdgroup" in source.attrib:
        raise ValueError("unproved libvirt file descriptor source")
    return path


def chain_end(backing):
    return backing is not None and not backing.attrib and not len(backing)


def disk_chain_proved(runner, uri, disk, root):
    """Prove that the disk cannot implicitly use an unlisted local file."""
    source = disk.find("source")
    if source is None:
        return disk.get("device") in {"cdrom", "floppy"}
    if disk.find("mirror") is not None:
        return False
    driver = disk.find("driver")
    if driver is None or driver.get("name") != "qemu":
        return False
    path = image_source(runner, uri, source)
    if path is None:
        return False
    backing = disk.find("backingStore")
    if driver.get("type") == "raw":
        return backing is None or chain_end(backing)
    if driver.get("type") != "qcow2" or not chain_end(backing) or source.find("dataStore") is not None:
        return False
    field = "./metadata/{%s}owner/{%s}" % (OWNERSHIP, OWNERSHIP)
    return libvirt_disks.standalone_image(
        path, root.findtext(field + "ownershipId"), root.findtext(field + "creator"),
        root.findtext(field + "context"), root.findtext(field + "machine"), root.findtext("uuid"))


def domain_auxiliary_custody(root):
    """Refuse edited definitions that lend paths to native undefine."""
    if any(root.find("./os/" + name) is not None for name in ("nvram", "loader", "varstore")):
        return False
    tpm = root.findall("./devices/tpm")
    if not tpm:
        return True
    if len(tpm) != 1 or tpm[0].get("model") != "tpm-crb":
        return False
    backend = tpm[0].findall("backend")
    return (len(backend) == 1 and backend[0].get("type") == "emulator"
            and backend[0].get("version") == "2.0" and not len(backend[0]))


def reads_no_image(runner, uri, uuid, paths, identities):
    for flags in ((), ("--inactive",)):
        code, output = virsh(runner, uri, "dumpxml", *flags, uuid)
        if code or len(output) >= MAX_OUTPUT or "<!DOCTYPE" in output:
            return False
        try:
            root = ElementTree.fromstring(output)
        except ElementTree.ParseError:
            return False
        if root.tag != "domain" or root.findtext("uuid") != uuid:
            return False
        try:
            for source in root.findall("./devices/disk//source"):
                path = image_source(runner, uri, source)
                if path is None or os.path.realpath(path) in paths or image_identity(path) in identities:
                    return False
            if any(not disk_chain_proved(runner, uri, disk, root) for disk in root.findall("./devices/disk")):
                return False
        except (OSError, ValueError):
            return False
    return True


def machine_custody(runner, request, metadata, creator):
    """Prove both the current and persistent disk bindings remain in the owning apply."""
    if not metadata.get("owned") or not metadata.get("diskBindings") or not metadata.get("auxiliary"):
        return False
    identity = request["identity"]
    inactive = domain_metadata(
        runner, request["uri"], request["domain"], identity["context"], identity["object"], request.get("uuid", ""),
        request.get("disks"), ownership_id=identity.get("ownershipId", ""), creator=creator, inactive=True, media_pool=request.get("poolPath", ""))
    return inactive.get("owned", False) and inactive.get("diskBindings", False) and inactive.get("auxiliary", False)


def observe_machine(runner, request, *, creator=""):
    """Read the actual domain and disk bindings directly through libvirt."""
    identity = request["identity"]
    metadata = domain_metadata(
        runner, request["uri"], request["domain"], identity["context"], identity["object"], request["uuid"], request.get("disks"),
        ownership_id=identity.get("ownershipId", ""), creator=creator, media_pool=request.get("poolPath", ""))
    disks = []
    for disk in request.get("disks") or []:
        entry = {
            "name": disk["name"],
            "present": os.path.lexists(disk["path"]),
            "sizeGiB": disk_size_gib(runner, disk["path"]),
        }
        if disk.get("media") in ("ssd", "hdd") and disk["name"] in metadata.get("diskMedia", {}):
            entry.update(metadata["diskMedia"][disk["name"]])
        disks.append(entry)
    observation = {
        "answered": metadata["answered"],
        "domainAnswered": metadata["answered"],
        "disks": disks,
        "domain": request["domain"] if metadata["present"] else "",
        "owned": metadata["owned"],
        "state": domain_state(runner, request["uri"], request["domain"]) if metadata["present"] else "",
        "uuid": metadata["uuid"],
    }
    if metadata.get("markedCreator"):
        observation["markedCreator"] = metadata["markedCreator"]
    if metadata["owned"] and metadata.get("auxiliary"):
        observation["media"] = metadata["media"]
    if not metadata["present"]:
        try:
            with open("/proc/meminfo", encoding="ascii") as source:
                total = next(line for line in source if line.startswith("MemTotal:")).split()
            if total[2] == "kB":
                observation["memoryMiB"] = int(total[1]) >> 10
            fs = os.statvfs(os.path.dirname(os.path.dirname(request["directory"])))
            observation["diskGiB"] = fs.f_frsize * fs.f_blocks >> 30
        except (OSError, StopIteration, ValueError, IndexError):
            pass
    attached = [
        {"name": disk["target"], "present": True, "sizeGiB": attached_size(runner, request["uri"], metadata["uuid"], disk["target"]),
         "bus": disk["bus"], "target": disk["target"], "rotationRate": disk["rotationRate"]}
        for disk in metadata.get("attached", []) if metadata["owned"]
    ]
    if attached:
        observation["attached"] = attached
    if metadata["owned"] and not machine_custody(runner, request, metadata, creator):
        observation["custodyDrift"] = True
    return observation


def matches_domain(request, observation):
    definition = observation.get("definition")
    if not definition or observation.get("attached") or observation.get("custodyDrift"):
        return False
    interfaces = [{"type": "network" if nic["network"] else "bridge", "network": nic["network"],
                   "bridge": "" if nic["network"] else nic["bridge"], "mac": nic["macAddress"]}
                  for nic in request["interfaces"]]
    expected = {"vcpu": request["vcpu"], "currentVCPU": request["vcpu"],
                "memoryBytes": request["memoryMiB"] << 20, "currentMemoryBytes": request["memoryMiB"] << 20,
                "interfaces": interfaces, "tpm": "tpm-crb" if request["tpm"] else "",
                "bootOrder": ["hd", "cdrom"], "deviceBootOrder": []}
    actual = observation["disks"]
    if definition != expected or len(actual) != len(request["disks"]):
        return False
    for disk, seen in zip(request["disks"], actual):
        if not seen["present"] or any(seen.get(key) != disk[key] for key in ("name", "sizeGiB")):
            return False
        if disk.get("media") and any(seen.get(key) != disk[key] for key in ("bus", "rotationRate", "target")):
            return False
    return True
