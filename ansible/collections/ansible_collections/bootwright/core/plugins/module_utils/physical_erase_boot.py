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
HOSTNAME = re.compile(r"[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?")
# The installer's own bond option grammar: a name of [a-z0-9_] and a value with
# no whitespace, quote, backslash, semicolon, equals sign or hash, the options
# separated by semicolons once a value holds a comma.
BOND_NAME = re.compile(r"[a-z0-9_]{1,64}")
BOND_VALUE = re.compile(r"[^\s;=\"'\\#]{1,1024}")
PROFILES = "/etc/NetworkManager/system-connections"
PROFILE_NAMESPACE = uuid.UUID("5a2f6f0e-3b1d-4c55-9f0e-8b7c3c1d2e40")
NETWORK_FLAGS = {"activate"}
NETWORK_FIELDS = {"bootproto", "device", "bondslaves", "bondopts", "vlanid", "interfacename", "ip", "netmask",
                  "hostname", "onboot", "gateway", "nameserver"}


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
        network.rstrip(),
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


def network_fields(network):
    """The options of the frozen install's one static Kickstart network line, or refuse."""
    lines = network.splitlines() if isinstance(network, str) else []
    words = lines[0].split() if len(lines) == 1 else []
    if not words or words[0] != "network":
        raise physical_erase_worker.Refusal("install-network")
    fields = {}
    for word in words[1:]:
        key, separator, value = word.partition("=")
        name = key[2:]
        known = NETWORK_FIELDS if separator else NETWORK_FLAGS
        if not key.startswith("--") or name not in known or name in fields or (separator and not value):
            raise physical_erase_worker.Refusal("install-network")
        fields[name] = value
    if fields.get("bootproto") != "static" or not {"device", "ip", "netmask", "hostname"} <= set(fields):
        raise physical_erase_worker.Refusal("install-network")
    return fields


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
    """The NetworkManager profiles that raise the frozen install network, and the order to activate them.

    The worker resolves no name, so the line's resolvers are not carried; the
    host name is not needed to answer the controller either.
    """
    fields = network_fields(network)
    try:
        address = ipaddress.IPv4Address(fields["ip"])
        prefix = ipaddress.IPv4Network("0.0.0.0/" + fields["netmask"]).prefixlen
        gateway = str(ipaddress.IPv4Address(fields["gateway"])) if "gateway" in fields else ""
    except ValueError:
        raise physical_erase_worker.Refusal("install-network") from None
    device = fields["device"]
    if not INTERFACE.fullmatch(device) or not HOSTNAME.fullmatch(fields["hostname"]):
        raise physical_erase_worker.Refusal("install-network")
    addressed = [("ipv4", [("method", "manual"), ("address1", str(address) + "/" + str(prefix) + ("," + gateway if gateway else ""))]),
                 ("ipv6", [("method", "disabled")])]
    unaddressed = [("ipv4", [("method", "disabled")]), ("ipv6", [("method", "disabled")])]
    vlan = "vlanid" in fields or "interfacename" in fields
    if vlan:
        identifier = fields.get("vlanid", "")
        if not INTERFACE.fullmatch(fields.get("interfacename", "")) or not re.fullmatch("[1-9][0-9]{0,3}", identifier) or int(identifier) > 4094:
            raise physical_erase_worker.Refusal("install-network")
    profiles, activation = {}, []
    base = "bootwright-erase-" + device
    if "bondslaves" in fields or "bondopts" in fields:
        ports = fields.get("bondslaves", "").split(",")
        text = fields.get("bondopts", "")
        options = [option.partition("=") for option in text.split(";" if ";" in text else ",")]
        if (len(set(ports)) != len(ports) or not all(INTERFACE.fullmatch(port) for port in ports) or device in ports
                or not options or options[0][0] != "mode" or len({name for name, unused, unused_value in options}) != len(options)
                or not all(separator and BOND_NAME.fullmatch(name) and BOND_VALUE.fullmatch(value) for name, separator, value in options)):
            raise physical_erase_worker.Refusal("install-network")
        for port in ports:
            profiles["bootwright-erase-port-" + port + ".nmconnection"] = profile(
                "bootwright-erase-port-" + port, "ethernet", port, [], [("master", device), ("slave-type", "bond")])
        profiles[base + ".nmconnection"] = profile(
            base, "bond", device, [("bond", [(name, value) for name, unused, value in options])] + (unaddressed if vlan else addressed),
            [("autoconnect-slaves", "1")])
    else:
        profiles[base + ".nmconnection"] = profile(base, "ethernet", device, unaddressed if vlan else addressed)
    activation.append(base)
    if vlan:
        name = "bootwright-erase-" + fields["interfacename"]
        if fields["interfacename"] == device:
            raise physical_erase_worker.Refusal("install-network")
        profiles[name + ".nmconnection"] = profile(
            name, "vlan", fields["interfacename"], [("vlan", [("id", fields["vlanid"]), ("parent", device)])] + addressed)
        activation.append(name)
    return profiles, activation
