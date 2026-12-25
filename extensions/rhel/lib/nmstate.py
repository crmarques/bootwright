"""What the installer needs of the composed network, and what the running system lacks of it."""

import ipaddress
import re

from bootwright import network
from bootwright.call import Failure


def bind(state, nics):
    """Each Ethernet interface is the NIC with its name, found by the permanent MAC address (NETWORKS-24)."""
    macs = {nic["name"]: nic["macAddress"].upper() for nic in nics}
    for interface in state["interfaces"]:
        if interface.get("type") == "ethernet" and interface["name"] in macs:
            interface.update({"identifier": "mac-address", "mac-address": macs[interface["name"]]})
    return state


def for_installer(call, machine):
    """What the install address needs, and nothing else (NETWORKS-41): its ports, bond, VLAN, route and DNS servers."""
    state, chosen = network.document(call, machine), network.install_address(call, machine)
    interfaces = {one["name"]: one for one in state["interfaces"]}
    top = base = interfaces[chosen["interface"]]
    vlan = bond = None
    if top.get("type") == "vlan":
        if top["vlan"].get("protocol", "802.1q") != "802.1q":
            raise unusable(top, "its VLAN protocol is not `802.1q`")
        if not str(top["vlan"]["id"]).isdigit():
            raise unusable(top, "its VLAN id is no number")
        vlan = {"name": top["name"], "id": int(top["vlan"]["id"])}
        name = top["vlan"]["base-iface"]
        base = interfaces.get(name, {"name": name, "type": "ethernet"})
    ports = [base["name"]]
    if base.get("type") == "bond":
        link = base["link-aggregation"]
        options = {"mode": link["mode"], **(link.get("options") or {})}
        options = {key: int(value) if isinstance(value, bool) else value for key, value in options.items()}
        bond, ports = {"name": base["name"], "options": options}, link.get("port") or []
    elif base.get("type") != "ethernet":
        raise unusable(base, "it has the type `%s`" % base.get("type"))
    if not ports or not set(ports) <= {nic["name"] for nic in network.nics(call, machine)}:
        raise unusable(base, "not every port of it is a NIC of the machine")
    for text in [top["name"], base["name"], *ports, *(["%s%s" % pair for pair in bond["options"].items()] if bond else [])]:
        if not re.fullmatch(r"[A-Za-z0-9._:;,+-]+", text):
            raise unusable(base, "a line of the Kickstart cannot hold `%s`" % text)
    gateways = [route["next-hop-address"] for route in network.default_routes(state)
                if route["destination"] == "0.0.0.0/0" and route.get("next-hop-interface") == top["name"]
                and route.get("next-hop-address")]
    servers = state.get("dns-resolver", {}).get("config", {}).get("server") or []
    for text in gateways + servers:
        try:
            ipaddress.ip_address(str(text))
        except ValueError:
            raise unusable(top, "`%s` is no IP address" % text) from None
    return {"address": chosen["address"], "prefix": network.subnet(call, machine, chosen["address"]).prefixlen,
            "gateway": next(iter(gateways), None), "dns": servers, "ports": ports, "bond": bond, "vlan": vlan}


def unusable(interface, reason):
    return Failure("input.invalid", "The installer cannot use the interface `%s` of the install address: %s." % (
        interface["name"], reason))


def differences(state, running):
    """What the running network lacks of the declared one: interfaces, addresses, MTU and routes (OS-45)."""
    found = {}
    for one in running.get("interfaces", []):
        found.setdefault(one["name"], one)
    for wanted in state.get("interfaces", []):
        name, there = wanted["name"], found.get(wanted["name"], {})
        if wanted.get("state", "up") != "up":
            continue
        for key, value in (("state", "up"), ("type", wanted.get("type")), ("mtu", wanted.get("mtu"))):
            if value is not None and there.get(key) != value:
                yield "`%s` has %s `%s` instead of `%s`" % (name, key, there.get(key), value)
        for family in ("ipv4", "ipv6"):
            has = {address(one) for one in there.get(family, {}).get("address") or []}
            for lost in sorted({address(one) for one in wanted.get(family, {}).get("address") or []} - has):
                yield "`%s` lacks the address %s" % (name, lost)
    routes = {route(one) for one in running.get("routes", {}).get("config") or []}
    for one in state.get("routes", {}).get("config") or []:
        if one.get("state") != "absent" and route(one) not in routes:
            yield "the route to %s through %s is missing" % (one.get("destination"), one.get("next-hop-address"))


def lines(state):
    """What the running network must have of the declared one, one fact in each line. `byhand.RUNNING` writes the same
    lines for the running system."""
    for one in state.get("interfaces", []):
        name = one["name"]
        if one.get("state", "up") == "up":
            yield name + " is up"
            yield from ("%s has the %s %s" % (name, key, one[key]) for key in ("type", "mtu") if one.get(key))
            for family in ("ipv4", "ipv6"):
                has = one.get(family, {}).get("address") or []
                yield from ("%s has the address %s" % (name, address(found)) for found in has)
    for one in state.get("routes", {}).get("config") or []:
        if one.get("state") != "absent":
            yield "the route to %s goes through %s at %s in the table %s" % tuple(part or "null" for part in route(one))


def address(one):
    return "%s/%s" % (ipaddress.ip_address(one["ip"]), one["prefix-length"])


def route(one):
    hop, table = one.get("next-hop-address"), one.get("table-id") or 254
    return (str(ipaddress.ip_network(one["destination"], strict=False)), hop and str(ipaddress.ip_address(hop)),
            one.get("next-hop-interface"), 254 if table == 0 else table)
