"""Dedicated erase-only Anaconda entrypoint; it never returns to installation."""

from __future__ import annotations

import base64
import inspect
import ipaddress
import json
import re
import uuid
from ansible_collections.bootwright.core.plugins.module_utils import physical_erase_runtime
from ansible_collections.bootwright.core.plugins.module_utils import physical_erase_worker
from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils import physical_machine_identity

RAM = "/run/bootwright-erase"
# The installer runtime keeps python3 but not coreutils' base64 (Lorax
# runtime-cleanup.tmpl), so the %pre decodes its payload with python3.
DECODE = "/usr/bin/python3 -I -c 'import base64,sys;sys.stdout.buffer.write(base64.b64decode(sys.stdin.buffer.read().strip(),validate=True))'"
# The API's interface name (LexicalIfname): IFNAMSIZ characters of [A-Za-z0-9_.+-], never "." or "..".
INTERFACE = re.compile(r"(?!\.\.?$)[A-Za-z0-9_.+-]{1,15}")
# The installer's own bond option grammar: a name of [a-z0-9_] and a value with
# no whitespace, quote, backslash, semicolon, equals sign or hash, the options
# separated by semicolons once a value holds a comma.
BOND_NAME = re.compile(r"[a-z0-9_]{1,64}")
BOND_VALUE = re.compile(r"[^\s;=\"'\\#]{1,1024}")
PROFILES = "/etc/NetworkManager/system-connections"
PROFILE_NAMESPACE = uuid.UUID("5a2f6f0e-3b1d-4c55-9f0e-8b7c3c1d2e40")
# The closed key set of the frozen installation.BootNetwork fact.
FACT_KEYS = {"address", "bondOptions", "bondPorts", "gateway", "interface", "prefix", "type", "vlanBase", "vlanID"}


def kickstart(network, request, private_key, authorized_key):
    profiles, activation = network_profiles(network)
    files = {
        "physical_erase_worker.py": inspect.getsource(physical_erase_worker),
        "bounded_process.py": inspect.getsource(bounded_process),
        "physical_machine_identity.py": inspect.getsource(physical_machine_identity),
        "runtime.py": inspect.getsource(physical_erase_runtime),
        "request.json": json.dumps(request),
        "host-key": private_key,
        "authorized_keys": "restrict " + authorized_key.strip() + "\n",
    }
    lines = [
        network_line(network),
        "%pre --erroronfail --interpreter=/bin/bash",
        "umask 077",
        "fail_closed() { trap '' HUP INT TERM; while :; do sleep 60; done; }",
        "trap fail_closed EXIT HUP INT TERM",
        "set -euo pipefail",
        "test ! -e /run/bootwright-erase",
        "mkdir -m 0700 /run/bootwright-erase",
    ]
    for name, data in files.items():
        encoded = base64.b64encode(data.encode()).decode()
        lines.append(DECODE + " > " + RAM + "/" + name + " <<'BOOTWRIGHT_ERASE_DATA'")
        lines.extend((encoded, "BOOTWRIGHT_ERASE_DATA"))
    # Anaconda applies the Kickstart network only after %pre returns, and this
    # %pre never returns, so it raises the install network itself: the same
    # interface, bond with every option, VLAN and address as NetworkManager
    # profiles, written private, loaded and activated in order. A network that
    # does not come up fails closed before any erase starts.
    for name, data in profiles.items():
        encoded = base64.b64encode(data.encode()).decode()
        lines.append(DECODE + " > " + PROFILES + "/" + name + " <<'BOOTWRIGHT_ERASE_DATA'")
        lines.extend((encoded, "BOOTWRIGHT_ERASE_DATA"))
    lines.extend(("systemctl start NetworkManager.service", "nmcli connection reload"))
    lines.extend("nmcli --wait 120 connection up id " + name for name in activation)
    lines.extend(
        (
            "cat > /run/systemd/system/bootwright-erase-sshd.service <<'BOOTWRIGHT_ERASE_SSH_UNIT'",
            "[Unit]",
            "Description=Bootwright RAM receipt transport",
            "[Service]",
            "Type=simple",
            "ExecStart=/usr/sbin/sshd -D -f /run/bootwright-erase/sshd_config",
            "Restart=no",
            "UMask=0077",
            "StandardOutput=null",
            "StandardError=null",
            "BOOTWRIGHT_ERASE_SSH_UNIT",
            "cat > /run/systemd/system/bootwright-erase.service <<'BOOTWRIGHT_ERASE_UNIT'",
            "[Unit]",
            "Description=Bootwright authorized offline logical overwrite",
            "[Service]",
            "Type=simple",
            "ExecStart=/usr/bin/python3 /run/bootwright-erase/runtime.py",
            "Restart=no",
            "UMask=0077",
            "StandardOutput=null",
            "StandardError=null",
            "BOOTWRIGHT_ERASE_UNIT",
            "systemctl daemon-reload",
            "systemctl start --no-block bootwright-erase.service",
            "fail_closed",
            "%end",
            "",
        )
    )
    return "\n".join(lines)


def fact_shape(network):
    """Refuse a fact outside the closed key set or with a value of another type than Go freezes."""
    required = {"address", "interface", "prefix", "type"}
    if not isinstance(network, dict) or not set(network) <= FACT_KEYS or not required <= set(network):
        raise physical_erase_worker.Refusal("install-network")
    texts = [network.get(key, "") for key in ("address", "gateway", "interface", "vlanBase", "type")]
    lists = [network.get(key, []) for key in ("bondPorts", "bondOptions")]
    numbers = [network.get(key, 0) for key in ("prefix", "vlanID")]
    texts_typed = all(isinstance(value, str) for value in texts)
    lists_typed = all(isinstance(value, list) and all(isinstance(item, str) for item in value) for value in lists)
    if not texts_typed or not lists_typed or not all(isinstance(value, int) and not isinstance(value, bool) for value in numbers):
        raise physical_erase_worker.Refusal("install-network")


def bond_options(device, ports, options):
    """A bond's distinct ports other than its device and its options, mode first, as (name, value) pairs, or refuse."""
    parsed = [option.partition("=") for option in options]
    if (not ports or len(set(ports)) != len(ports) or not all(INTERFACE.fullmatch(port) for port in ports) or device in ports
            or not parsed or parsed[0][0] != "mode" or len({name for name, unused, unused_value in parsed}) != len(parsed)
            or not all(separator and BOND_NAME.fullmatch(name) and BOND_VALUE.fullmatch(value) for name, separator, value in parsed)):
        raise physical_erase_worker.Refusal("install-network")
    return [(name, value) for name, unused, value in parsed]


def network_fields(network):
    """The frozen boot-network fact's fields, checked against the one grammar Go validates, or refuse.

    The fact is the typed installation.BootNetwork Go froze in the erase
    request from the installer's own inputs; a key outside its closed set or a
    value the installer never writes refuses before anything is rendered.
    """
    fact_shape(network)
    kind, vlan = network["type"], network["type"] == "vlan"
    try:
        address = ipaddress.IPv4Address(network["address"])
        gateway = str(ipaddress.IPv4Address(network["gateway"])) if network.get("gateway", "") else ""
    except ValueError:
        raise physical_erase_worker.Refusal("install-network") from None
    prefix, identifier, base = network["prefix"], network.get("vlanID", 0), network.get("vlanBase", "")
    if (kind not in ("ethernet", "bond", "vlan") or str(address) != network["address"] or gateway != network.get("gateway", "")
            or not 1 <= prefix <= 32 or not INTERFACE.fullmatch(network["interface"])):
        raise physical_erase_worker.Refusal("install-network")
    if vlan and (not INTERFACE.fullmatch(base) or base == network["interface"] or not 1 <= identifier <= 4094) or not vlan and (base or identifier):
        raise physical_erase_worker.Refusal("install-network")
    device = base if vlan else network["interface"]
    ports, options = network.get("bondPorts", []), network.get("bondOptions", [])
    if kind == "bond" or vlan and ports:
        options = bond_options(device, ports, options)
    elif ports or options:
        raise physical_erase_worker.Refusal("install-network")
    return {"address": str(address), "prefix": prefix, "gateway": gateway, "device": device, "ports": ports,
            "options": options, "vlan": network["interface"] if vlan else "", "vlanID": identifier}


def network_line(network):
    """The Kickstart network line of the frozen fact, in the installer's own grammar, without resolvers or host name."""
    fields = network_fields(network)
    words = ["network", "--bootproto=static", "--device=" + fields["device"]]
    if fields["ports"]:
        options = [name + "=" + value for name, value in fields["options"]]
        words.extend(("--bondslaves=" + ",".join(fields["ports"]), "--bondopts=" + (";" if any("," in option for option in options) else ",").join(options)))
    if fields["vlan"]:
        words.extend(("--vlanid=" + str(fields["vlanID"]), "--interfacename=" + fields["vlan"]))
    netmask = str(ipaddress.IPv4Network("0.0.0.0/" + str(fields["prefix"])).netmask)
    words.extend(("--ip=" + fields["address"], "--netmask=" + netmask, "--onboot=on", "--activate"))
    if fields["gateway"]:
        words.append("--gateway=" + fields["gateway"])
    return " ".join(words)


def profile(name, kind, interface, sections, connection=()):
    """One NetworkManager keyfile; its UUID follows from its name, so a rebuild renders the same bytes."""
    lines = ["[connection]", "id=" + name, "uuid=" + str(uuid.uuid5(PROFILE_NAMESPACE, name)), "type=" + kind,
             "interface-name=" + interface, "autoconnect=true", "autoconnect-priority=100"]
    lines.extend(key + "=" + value for key, value in connection)
    for section, values in sections:
        lines.extend(("", "[" + section + "]"))
        lines.extend(key + "=" + value for key, value in values)
    return "\n".join(lines) + "\n"


def network_profiles(network):
    """The NetworkManager profiles that raise the frozen boot network, and the order to activate them.

    The worker resolves no name and answers by address, so the fact carries
    no resolver and no host name.
    """
    fields = network_fields(network)
    device, vlan = fields["device"], fields["vlan"]
    address = fields["address"] + "/" + str(fields["prefix"]) + ("," + fields["gateway"] if fields["gateway"] else "")
    addressed = [("ipv4", [("method", "manual"), ("address1", address)]), ("ipv6", [("method", "disabled")])]
    unaddressed = [("ipv4", [("method", "disabled")]), ("ipv6", [("method", "disabled")])]
    profiles, activation = {}, []
    base = "bootwright-erase-" + device
    if fields["ports"]:
        for port in fields["ports"]:
            profiles["bootwright-erase-port-" + port + ".nmconnection"] = profile(
                "bootwright-erase-port-" + port, "ethernet", port, [], [("master", device), ("slave-type", "bond")])
        profiles[base + ".nmconnection"] = profile(
            base, "bond", device, [("bond", fields["options"])] + (unaddressed if vlan else addressed), [("autoconnect-slaves", "1")])
    else:
        profiles[base + ".nmconnection"] = profile(base, "ethernet", device, unaddressed if vlan else addressed)
    activation.append(base)
    if vlan:
        name = "bootwright-erase-" + vlan
        profiles[name + ".nmconnection"] = profile(name, "vlan", vlan, [("vlan", [("id", str(fields["vlanID"])), ("parent", device)])] + addressed)
        activation.append(name)
    return profiles, activation
