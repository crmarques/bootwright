"""The network of a Machine as the input declares it: its NICs, its addresses, and the whole NMState document.

Each function takes the name of a Machine that the call holds. The rules are in specs/infra/networks.md.
"""

import copy
import ipaddress

from bootwright.call import Failure


def spec(call, kind, name):
    """The `spec` of the object of the call, or of one that it reaches."""
    found = call.object
    if (found["kind"], found["metadata"]["name"]) != (kind, name):
        found = call.objects["%s/%s" % (kind, name)]
    return found["spec"]


def nics(call, machine, given=None):
    """Each NIC with its permanent MAC address. `given` are those that the provider gave to a virtual machine, in the
    order of its NICs. Without `given`, an address that nobody declared is `None`."""
    hardware = spec(call, "Machine", machine)["hardware"]
    if hardware.get("hostRef"):
        found, given = spec(call, "BareMetalHost", hardware["hostRef"])["nics"], None
    else:
        found = hardware.get("nics", [])
    addresses = [nic.get("macAddress") for nic in found] if given is None else given
    if len(addresses) != len(found):
        raise Failure("safety.identity", "The provider gave %d MAC addresses for the %d NICs of Machine/%s." % (
            len(addresses), len(found), machine))
    return [{"name": nic["name"], "macAddress": address and address.lower()} for nic, address in zip(found, addresses)]


def subnet(call, machine, address):
    """The range of the one Network that has this address at the site of the Machine (NETWORKS-7)."""
    address, site = ipaddress.ip_address(address), spec(call, "Machine", machine).get("siteRef")
    for name, found in call.objects.items():
        if name.startswith("Network/") and site in (found["spec"].get("siteRefs") or [site]):
            for family in ("ipv4", "ipv6"):
                cidr = found["spec"].get(family, {}).get("cidr")
                if cidr and address in ipaddress.ip_network(cidr):
                    return ipaddress.ip_network(cidr)
    raise Failure("input.invalid", "The address %s of Machine/%s is in no Network that it reaches." % (address, machine))


def document(call, machine):
    """The whole NMState document: what the operator wrote, with the DNS servers and each static address. Every key that
    nobody here knows stays (NETWORKS-20)."""
    network = spec(call, "Machine", machine)["network"]
    config = spec(call, "MachineNetworkConfig", network["configRef"]) if network.get("configRef") else {}
    state = copy.deepcopy(config.get("nmstate") or {})
    servers = [spec(call, "DNSServer", one["serverRef"])["address"] for one in config.get("dns", [])]
    if servers:
        state.setdefault("dns-resolver", {}).setdefault("config", {})["server"] = servers
    interfaces = state.setdefault("interfaces", [])
    for one in network["addresses"]:
        interface = next((found for found in interfaces if found["name"] == one["interface"]), None)
        if interface is None:
            interface = {"name": one["interface"], "type": "ethernet", "state": "up"}
            interfaces.append(interface)
        address = ipaddress.ip_address(one["address"])
        family = interface.setdefault("ipv%d" % address.version, {"dhcp": False})
        family["enabled"] = True
        family.setdefault("address", []).append(
            {"ip": str(address), "prefix-length": subnet(call, machine, one["address"]).prefixlen})
    return state


def default_routes(state):
    """The default routes of the main table, of both address families (NETWORKS-40)."""
    return [route for route in state.get("routes", {}).get("config") or []
            if route.get("destination") in ("0.0.0.0/0", "::/0") and route.get("table-id", 0) in (0, 254)
            and route.get("state") != "absent"]


def install_address(call, machine):
    """The entry of `network.addresses` that the install uses (NETWORKS-16)."""
    network = spec(call, "Machine", machine)["network"]
    found = network["addresses"]
    if network.get("installAddressRef"):
        found = [one for one in found if one["name"] == network["installAddressRef"]]
    elif len(found) > 1:
        outside = [route.get("next-hop-interface") for route in default_routes(document(call, machine))]
        found = [one for one in found if one["interface"] in outside]
    if len(found) != 1:
        raise Failure("input.invalid", "Machine/%s does not say which address its install uses." % machine)
    return found[0]
