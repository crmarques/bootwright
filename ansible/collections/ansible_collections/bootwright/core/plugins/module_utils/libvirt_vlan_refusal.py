"""The routes a libvirt provider host refuses for the VLAN subnets its bridges carry.

A managed bridge carries a tagged Network between guests only, so the host holds
no connected route for its subnet and a guest's packet for it would follow the
host's default route out through the NAT. One owned systemd unit holds an
unreachable route per subnet instead. libvirt's network XML cannot express it:
its `<route>` element needs a gateway and adds a route through that gateway.
"""

from __future__ import annotations

import hashlib
import ipaddress
import json
import os
import re

from ansible_collections.bootwright.core.plugins.module_utils import owned_unit
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import context_owner
from ansible_collections.bootwright.core.plugins.module_utils.systemd_dropins import vendor_dropins

SYSTEMD = "/etc/systemd/system"
SYSTEMCTL = "/usr/bin/systemctl"
IP = "/usr/sbin/ip"
WANTS = "multi-user.target.wants"
MARK = "# Bootwright owned VLAN refusal: "
# The route protocol every refusing route carries, which kernel and the routing
# daemons iproute2 names leave unused, so a route of this protocol is never one
# a daemon of the host installed.
PROTOCOL = "251"
MAX_PREFIXES = 64
# The kernel keys a route by table, destination, TOS and metric, so each unit's
# routes carry a metric of their own derived from its name: two units that refuse
# one subnet hold two routes, and a unit adds, deletes and claims only its own.
METRIC_BASE = 1 << 30
METRIC_SPAN = 1 << 30
# ip -N prints a route's type and table by number.
TYPES = {"1": "unicast", "2": "local", "3": "broadcast", "4": "anycast", "5": "multicast", "6": "blackhole",
         "7": "unreachable", "8": "prohibit", "9": "throw", "10": "nat"}
TABLES = {"253": "default", "254": "main", "255": "local"}
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
IDENTIFIER = re.compile(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\Z")
UNIT_FILE = re.compile(r"bootwright-[a-z0-9-]+-vlan-refusal\.service\Z")


def unit_name(request):
    """The frozen unit, named whether or not it refuses a subnet so a later apply or removal takes it back."""
    name = request.get("vlanRefusalUnit", "")
    identity = request["identity"]
    for value in (identity["context"], identity["object"]):
        if not isinstance(value, str) or not IDENTIFIER.match(value):
            raise ValueError("invalid VLAN refusal unit identity")
    if name != "bootwright-%s-%s-vlan-refusal.service" % (identity["context"], identity["object"]) or len(name) > 255:
        raise ValueError("the VLAN refusal unit does not match the frozen provider")
    return name


def metric(name):
    """The metric every route of the named unit carries, the same on every host and build."""
    digest = hashlib.sha256(name.encode()).digest()
    return METRIC_BASE + int.from_bytes(digest[:4], "big") % METRIC_SPAN


def canonical_order(network):
    return (network.version, int(network.network_address), network.prefixlen)


def prefixes(request):
    """The frozen subnets, each canonical and the list in canonical order."""
    values = request.get("refusedPrefixes") or []
    if not isinstance(values, list) or len(values) > MAX_PREFIXES:
        raise ValueError("invalid refused VLAN subnets")
    networks = []
    for value in values:
        network = ipaddress.ip_network(value, strict=True)
        if str(network) != value or network.prefixlen == 0 or network.is_multicast or network.is_loopback:
            raise ValueError("invalid refused VLAN subnet")
        networks.append(network)
    if networks != sorted(set(networks), key=canonical_order):
        raise ValueError("the refused VLAN subnets are not canonical")
    return networks


def route_arguments(verb, network, value):
    return [IP, "-%d" % network.version, "route", verb, "unreachable", str(network), "proto", PROTOCOL, "metric", str(value)]


def sharing_metric(name, root):
    """The other refusal unit files on this host whose names hash to this unit's metric."""
    if not os.path.isdir(root):
        return []
    value = metric(name)
    return sorted(entry for entry in os.listdir(root) if UNIT_FILE.match(entry) and entry != name and metric(entry) == value)


def owner_mark(context_id):
    return MARK + context_id + " "


def unit_content(name, networks, context_id):
    value = metric(name)
    lines = [owner_mark(context_id) + name, "[Unit]", "Description=Bootwright refuses host routing of VLAN subnets carried on managed bridges", "",
             "[Service]", "Type=oneshot", "RemainAfterExit=yes"]
    lines += ["ExecStart=" + " ".join(route_arguments("add", network, value)) for network in networks]
    lines += ["ExecStopPost=-" + " ".join(route_arguments("del", network, value)) for network in networks]
    lines += ["", "[Install]", "WantedBy=multi-user.target", ""]
    return "\n".join(lines).encode()


def command(runner, arguments):
    return runner(arguments, check_rc=False, environ_update=ENVIRONMENT)


def owned(request, networks, root=SYSTEMD, owner=0):
    name, context_id = unit_name(request), context_owner(request)
    return owned_unit.unit(name, (owner_mark(context_id) + name + "\n").encode(), unit_content(name, networks, context_id), WANTS, root, owner)


def inspect_files(name, networks, context_id, root=SYSTEMD, owner=0):
    """Never follow the owned file or accept another enablement target.

    Returns whether the unit file exists, whether it is this block's own (any
    set of subnets), whether it holds exactly the frozen set, and whether it is
    enabled.
    """
    mark = (owner_mark(context_id) + name + "\n").encode()
    return owned_unit.inspect(owned_unit.unit(name, mark, unit_content(name, networks, context_id), WANTS, root, owner))


def host_routes(runner):
    """Every IPv4 and IPv6 route of every table, or None when a listing did not answer.

    The listing is numeric, because ip prints a protocol by the name the host's
    rt_protos gives it, and protocol 251 may have one there.
    """
    found = []
    for family, width in (("-4", 32), ("-6", 128)):
        code, output, _error = command(runner, [IP, "-N", "-json", family, "route", "show", "table", "all"])
        if code != 0 or len(output) >= (1 << 20):
            return None
        try:
            for item in json.loads(output or "[]"):
                destination = str(item.get("dst") or "")
                if destination in ("", "default"):
                    destination = "0.0.0.0/0" if width == 32 else "::/0"
                if "/" not in destination:
                    destination += "/" + str(width)
                hops = item.get("nexthops") or [item]
                found.append({
                    "network": ipaddress.ip_network(destination, strict=False),
                    "type": TYPES.get(str(item.get("type") or "unicast"), str(item.get("type") or "unicast")),
                    "protocol": str(item.get("protocol") or ""),
                    "table": TABLES.get(str(item.get("table") or "main"), str(item.get("table") or "main")),
                    "metric": int(item.get("metric") or 0),
                    "devices": [str(hop.get("dev") or "") for hop in hops],
                    "gateways": [str(hop.get("gateway") or "") for hop in hops],
                })
        except (ValueError, TypeError, AttributeError):
            return None
    return found


def refusal_shaped(route):
    return route["type"] == "unreachable" and route["protocol"] == PROTOCOL and route["table"] == "main"


def is_refusal(route, networks, value):
    return refusal_shaped(route) and route["metric"] == value and route["network"] in networks


def held(routes, networks, value):
    return sorted({route["network"] for route in routes if is_refusal(route, networks, value)}, key=canonical_order)


def conflicts(routes, networks, value, running):
    """What the host already routes inside or equal to a refused subnet, by name.

    A route in the main table through a gateway on every hop that is strictly
    broader than the subnet, the default route for one, is what the refusal
    exists to override, so it is admitted. Another unit's refusing route, of
    protocol 251 in the main table under another metric, refuses the same
    traffic and has its own kernel key, so it coexists. A refusing route under
    this unit's metric for a frozen subnet is the unit's own key, which the
    apply adopts as the removal deletes it; one for another subnet is exempt
    only while the owned unit runs, since its stop deletes it. Every other
    overlapping route is foreign and is refused, whatever its table or type,
    because replacing or shadowing it would change what the host reaches.
    """
    found = []
    for network in networks:
        for route in routes:
            other = route["network"]
            if other.version != network.version or not other.overlaps(network):
                continue
            if refusal_shaped(route) and (route["metric"] != value or running or other in networks):
                continue
            main = route["table"] == "main"
            if main and route["type"] == "unicast" and other.prefixlen < network.prefixlen and all(route["gateways"]):
                continue
            found.append("%s route %s dev %s in table %s overlaps the VLAN subnet %s a managed bridge carries" % (
                route["type"], other, ",".join(device for device in route["devices"] if device) or "none", route["table"], network))
    return sorted(set(found))


def observe(runner, request, root=SYSTEMD, owner=0):
    name = request.get("vlanRefusalUnit", "")
    result = {"name": name, "answered": True, "present": False, "owned": False, "enabled": False, "state": "", "routes": []}
    try:
        name = unit_name(request)
        networks = prefixes(request)
    except (ValueError, KeyError, TypeError):
        result["answered"] = False
        return result
    try:
        present, mine, _current, enabled = inspect_files(name, networks, context_owner(request), root, owner)
        result.update(present=present or enabled, owned=mine and (present or enabled), enabled=enabled)
        code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=LoadState", "--property=ActiveState",
                                                "--property=FragmentPath", "--property=DropInPaths", "--property=NeedDaemonReload", name])
        values = dict(line.split("=", 1) for line in output.splitlines() if "=" in line)
        if code not in (0, 4) or values.get("LoadState") not in ("loaded", "not-found"):
            result["answered"] = False
        else:
            result["state"] = values.get("ActiveState", "")
            if values.get("LoadState") == "not-found" and result["state"] == "inactive":
                result["state"] = ""
            fragment = values.get("FragmentPath", "")
            if not vendor_dropins(values.get("DropInPaths")) or fragment not in ("", os.path.join(root, name)):
                result.update(present=True, owned=False)
            pending = values.get("NeedDaemonReload") == "yes" and result["state"] in ("inactive", "failed")
            if not present and values.get("LoadState") == "loaded" and not pending:
                result.update(present=True, owned=False)
        routes = host_routes(runner)
        if routes is None:
            result["answered"] = False
        else:
            result["routes"] = [str(network) for network in held(routes, networks, metric(name))]
            if result["routes"] and sharing_metric(name, root):
                result.update(present=True, owned=False)
    except (OSError, ValueError):
        result["answered"] = False
    return result


def require(runner, arguments):
    code, _output, _error = command(runner, arguments)
    if code != 0:
        raise ValueError("a VLAN refusal operation failed; check systemctl status of the unit and repeat")


def settle(runner, request, root, owner):
    """Install and start the unit, or restore its routes, once nothing foreign overlaps.

    A unit whose subnets change is stopped first, so its stop deletes the
    routes it held; systemd reloads only when a file or link changed or still
    holds an older definition."""
    networks = prefixes(request)
    name = unit_name(request)
    unit = owned(request, networks, root, owner)
    files = owned_unit.inspect(unit)
    before = observe(runner, request, root, owner)
    active = before["state"] == "active"
    changed = False
    if files.present and active and not files.current:
        require(runner, [SYSTEMCTL, "stop", name])
        active, changed = False, True
    changed = owned_unit.converge(runner, unit, files) or changed
    if not active:
        if before["routes"]:
            delete_held(runner, request, root, owner, before)
        require(runner, [SYSTEMCTL, "start", name])
        changed = True
    elif before["routes"] != [str(network) for network in networks]:
        require(runner, [SYSTEMCTL, "restart", name])
        changed = True
    after = observe(runner, request, root, owner)
    if not (after["answered"] and after["owned"] and after["enabled"] and after["state"] == "active"
            and after["routes"] == [str(network) for network in networks]):
        raise ValueError("the host does not hold every unreachable route for the VLAN subnets its managed bridges carry")
    return changed


def retire(runner, request, root, owner):
    name = unit_name(request)
    before = observe(runner, request, root, owner)
    changed = False
    if before["state"] not in ("", "inactive"):
        require(runner, [SYSTEMCTL, "stop", name])
        changed = True
    remaining = observe(runner, request, root, owner)
    if not remaining["answered"]:
        raise ValueError("the host did not answer for the unit after stopping it")
    changed = delete_held(runner, request, root, owner, remaining) or changed
    changed = owned_unit.remove(runner, owned(request, prefixes(request), root, owner)) or changed
    if before["state"] == "failed":
        command(runner, [SYSTEMCTL, "reset-failed", name])
    return changed


def delete_held(runner, request, root, owner, observed):
    """Delete the routes an observation proved held under the unit's own key, then prove none remains.

    A route of the reserved protocol, in the main table, of type unreachable,
    under the metric the unit's own name derives and equal to a frozen subnet
    is attributed to the unit only while its ownership mark remains on disk.
    The observation also refuses when another unit uses the same metric. The IPv4 delete matches type, protocol, metric
    and table; the IPv6 delete matches table, destination, metric and
    protocol but not type, which is as exact because the kernel keys an IPv6
    route by table, destination and metric, so only the route the
    observation read as unreachable can hold that key. A delete that fails
    because the route went meanwhile is settled by the observation after it.
    """
    if not observed["routes"]:
        return False
    name = unit_name(request)
    if not observed["present"] or not observed["owned"]:
        raise ValueError("refusing routes remain without an owned unit for %s, so none is deleted" % name)
    value = metric(name)
    for network in prefixes(request):
        if str(network) in observed["routes"]:
            command(runner, route_arguments("del", network, value) + ["table", "main"])
    after = observe(runner, request, root, owner)
    if not after["answered"] or after["routes"]:
        raise ValueError("the host still holds a refusing route of %s after its deletion, or did not answer; check ip route and repeat" % name)
    return bool(observed["routes"])


def manage(runner, request, state, root=SYSTEMD, owner=0):
    """Hold the refusing routes of the frozen subnets, or remove the unit and them.

    A frozen request with no subnet holds none, so an apply that stops refusing
    a subnet removes the unit it installed earlier.
    """
    name = unit_name(request)
    networks = prefixes(request)
    before = observe(runner, request, root, owner)
    sharing = sharing_metric(name, root) if before["routes"] else []
    if sharing:
        raise ValueError("another VLAN refusal unit, %s, has a name that hashes to the route metric of %s, so nothing proves whose "
                         "the refusing routes under it are; remove the other context's unit or rename a provider, then repeat"
                         % (", ".join(sharing), name))
    if not before["answered"] or (before["present"] and not before["owned"]):
        raise ValueError("the host did not answer for the VLAN refusal unit or its routes, or the unit or its enablement is unknown or foreign: %s" % name)
    if before["routes"] and not (before["present"] and before["owned"]):
        raise ValueError("refusing routes remain without an owned unit for %s, so none is deleted" % name)
    if state == "absent" or not networks:
        return retire(runner, request, root, owner)
    routes = host_routes(runner)
    if routes is None:
        raise ValueError("the host did not answer ip route show table all, so nothing proves no route overlaps a VLAN subnet to refuse")
    found = conflicts(routes, networks, metric(name), before["present"] and before["owned"] and before["state"] == "active")
    if found:
        raise ValueError("the host already routes a VLAN subnet a managed bridge carries, and a route this block does not own is never "
                         "replaced: %s; change the Network's cidr or remove the route, then repeat the apply" % "; ".join(found))
    return settle(runner, request, root, owner)
