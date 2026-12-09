"""The NetworkManager connections one libvirt provider host owns: its trunks and VLAN legs.

A tagged managed Network is a VLAN leg holding its host address on a trunk
bridge that carries no address. Both are NetworkManager profiles, so one daemon
owns parent and legs, their boot order and their autoconnect path, and NM binds
each to firewalld's trusted zone at runtime without touching firewalld's own
configuration.

nmcli has no property for a profile's user data (its `user` setting carries
none it can set or show), so each profile is published as a keyfile that
Bootwright writes atomically and NetworkManager loads by path; nmcli only reads,
loads, activates and deletes. A profile is this provider's only when its UUID,
name, type and backing file are the frozen ones and its keyfile carries each of
the five user data keys with the frozen value. Its device, VLAN and parent are
shape, never ownership: an owned profile whose keyfile or activation names
other ones is owned and drifted, and the apply redefines that connection alone
once no domain uses the device it holds. A keyfile whose user data names this
context, provider and ownership ID, but which the request no longer freezes, is
still this provider's when its name, UUID and type are the ones the same
derivation gives, whatever device it names: the apply and the removal delete it,
so a dropped Network never leaves a leg up outside the routing table.
"""

from __future__ import annotations

import hashlib
import ipaddress
import json
import os
import re
import stat
import time

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish
from ansible_collections.bootwright.core.plugins.module_utils import libvirt_nm_carrier as carrier

NMCLI = "/usr/bin/nmcli"
SYSTEMCTL = "/usr/bin/systemctl"
SERVICE = "NetworkManager.service"
CONNECTIONS = "/etc/NetworkManager/system-connections"
CARRIER_CONFIG = carrier.CONFIG
NET = "/sys/class/net"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
MAX_OUTPUT = 1 << 20
MAX_TRUNKS = 20
MAX_LEGS = 20
MAX_PROFILES = 1024
MAX_KEYFILE = 1 << 16
WAIT = "60"
LINK_POLLS = 20
IDENTIFIER = re.compile(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\Z")
BRIDGE = re.compile(r"[A-Za-z0-9_-]{1,15}\Z")
DEVICE = re.compile(r"[A-Za-z0-9_.-]{1,15}\Z")
VLAN_ID = re.compile(r"[1-9][0-9]{0,3}\Z")
UUID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\Z")
MAC = re.compile(r"[0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5}\Z")
FORWARDS = ("", "none", "nat")
TRUNK_KEYS = frozenset(("bridge", "mac", "name", "uuid"))
LEG_KEYS = frozenset(("address", "cidr", "device", "forward", "name", "network", "trunk", "uuid", "vlan"))
ZONE = "trusted"
SUFFIX = ".nmconnection"
CONNECTION_DOMAIN = "bootwright.substrate.libvirt.connection-v1"
OWNER_ID = re.compile(r"ctx-[0-9a-f]{32}")
USER_KEYS = frozenset(("bootwright.io.context", "bootwright.io.ownership-id", "bootwright.io.network", "bootwright.io.provider", "bootwright.io.role"))


def command(runner, arguments):
    code, output, error = runner(arguments, check_rc=False, environ_update=ENVIRONMENT)
    return code, output[:MAX_OUTPUT], error[:MAX_OUTPUT]


def identity(request):
    found = request.get("identity") or {}
    context, provider = found.get("context"), found.get("object")
    for value in (context, provider):
        if not isinstance(value, str) or not IDENTIFIER.match(value):
            raise ValueError("invalid provider identity")
    return context, provider


def context_owner(request):
    owner = request["identity"].get("ownershipId")
    if not isinstance(owner, str) or not OWNER_ID.fullmatch(owner):
        raise ValueError("invalid provider ownership ID")
    return owner


def trunks_of(request):
    """The frozen trunks, each validated, in request order."""
    context, provider = identity(request)
    owner = context_owner(request)
    values = request.get("trunks") or []
    if not isinstance(values, list) or len(values) > MAX_TRUNKS:
        raise ValueError("invalid trunks")
    found = []
    for value in values:
        if not isinstance(value, dict) or set(value) != TRUNK_KEYS or not all(isinstance(value[key], str) for key in TRUNK_KEYS):
            raise ValueError("invalid trunk")
        mac = value["mac"]
        if not BRIDGE.match(value["bridge"]) or not UUID.match(value["uuid"]) or not MAC.match(mac) or int(mac[:2], 16) & 1:
            raise ValueError("invalid trunk identity")
        if (value["name"] != "bootwright-%s-%s-trunk-%s" % (context, provider, value["bridge"])
                or value["uuid"] != connection_uuid(context, owner, value["name"])):
            raise ValueError("the trunk connection does not match the frozen provider")
        found.append(dict(value))
    return found


def legs_of(request, trunks=None):
    """The frozen VLAN legs, each validated against its trunk, in request order."""
    context, _provider = identity(request)
    owner = context_owner(request)
    trunks = trunks_of(request) if trunks is None else trunks
    bridges = {trunk["bridge"] for trunk in trunks}
    values = request.get("legs") or []
    if not isinstance(values, list) or len(values) > MAX_LEGS:
        raise ValueError("invalid legs")
    found = []
    for value in values:
        if not isinstance(value, dict) or not set(value) <= LEG_KEYS or set(value) | {"address", "forward"} != LEG_KEYS:
            raise ValueError("invalid leg")
        forward = value.get("forward", "")
        texts = [value[key] for key in ("cidr", "device", "name", "network", "trunk", "uuid")] + [value.get("address", ""), forward]
        vlan = value["vlan"]
        if not all(isinstance(text, str) for text in texts) or isinstance(vlan, bool) or not isinstance(vlan, int) or not 1 <= vlan <= 4094:
            raise ValueError("invalid leg")
        if forward not in FORWARDS or not IDENTIFIER.match(value["network"]) or not UUID.match(value["uuid"]):
            raise ValueError("invalid leg identity")
        if (value["name"] != "bootwright-%s-%s" % (context, value["network"]) or value["trunk"] not in bridges
                or value["uuid"] != connection_uuid(context, owner, value["name"])):
            raise ValueError("the leg connection does not match the frozen provider")
        if value["device"] != "%s.%d" % (value["trunk"], value["vlan"]) or not DEVICE.match(value["device"]):
            raise ValueError("the leg device does not name its trunk and VLAN")
        network = ipaddress.ip_network(value["cidr"], strict=True)
        if network.version != 4 or str(network) != value["cidr"] or network.prefixlen == 0:
            raise ValueError("invalid leg subnet")
        if "address" in value:
            address = ipaddress.ip_interface(value["address"])
            if address.version != 4 or str(address) != value["address"] or address.network != network:
                raise ValueError("invalid leg address")
        elif forward != "none":
            raise ValueError("an addressless leg cannot enable NAT")
        found.append(dict(value, address=value.get("address", ""), forward=forward))
    return found


def connection_uuid(context, owner, name):
    """The version-8 UUID Go derives from the context, ownership ID and connection."""
    digest = bytearray(hashlib.sha256("\0".join((CONNECTION_DOMAIN, context, owner, name)).encode("ascii")).digest()[:16])
    digest[6] = digest[6] & 0x0F | 0x80
    digest[8] = digest[8] & 0x3F | 0x80
    value = digest.hex()
    return "-".join((value[0:8], value[8:12], value[12:16], value[16:20], value[20:32]))


def unique(values, what):
    if len(values) != len(set(values)):
        raise ValueError("two %s share one identity" % what)


def wanted(request):
    """Every connection the frozen request owns: the trunks first, then the legs, each with its definition.

    Each carries its keyfile sections and the properties nmcli reports for a
    profile that carries it.
    """
    if not request.get("trunks") and not request.get("legs"):
        return []
    context, provider = identity(request)
    trunks = trunks_of(request)
    legs = legs_of(request, trunks)
    if bool(trunks) != bool(legs) or {leg["trunk"] for leg in legs} != {trunk["bridge"] for trunk in trunks}:
        raise ValueError("every trunk carries a leg and every leg a frozen trunk")
    owner = context_owner(request)
    found = [trunk_connection(context, provider, owner, trunk) for trunk in trunks]
    found.extend(leg_connection(context, provider, owner, leg) for leg in legs)
    unique([entry["name"] for entry in found], "connections")
    unique([entry["uuid"] for entry in found], "connections")
    unique([entry["device"] for entry in found], "connections")
    return found


def user_data(context, provider, owner, network, role):
    return {"bootwright.io.context": context, "bootwright.io.ownership-id": owner, "bootwright.io.network": network,
            "bootwright.io.provider": provider, "bootwright.io.role": role}


def trunk_connection(context, provider, owner, trunk):
    bridge, mac = trunk["bridge"], trunk["mac"].upper()
    return {
        "name": trunk["name"], "uuid": trunk["uuid"], "role": "trunk", "device": bridge, "type": "bridge", "bridge": bridge,
        "sections": [
            ("connection", [("id", trunk["name"]), ("uuid", trunk["uuid"]), ("type", "bridge"), ("interface-name", bridge),
                            ("autoconnect", "true"), ("zone", ZONE)]),
            ("bridge", [("mac-address", mac), ("stp", "false"), ("vlan-filtering", "false")]),
            ("ipv4", [("method", "disabled")]),
            ("ipv6", [("method", "disabled")]),
            ("user", sorted(user_data(context, provider, owner, bridge, "trunk").items())),
        ],
        "properties": {
            "connection.id": trunk["name"], "connection.uuid": trunk["uuid"], "connection.type": "bridge",
            "connection.interface-name": bridge, "connection.autoconnect": "yes", "connection.zone": ZONE,
            "bridge.stp": "no", "bridge.mac-address": mac, "bridge.vlan-filtering": "no",
            "ipv4.method": "disabled", "ipv6.method": "disabled",
        },
        "fields": "connection,bridge,ipv4,ipv6",
    }


def leg_connection(context, provider, owner, leg):
    address = leg["address"]
    entry = {
        "name": leg["name"], "uuid": leg["uuid"], "role": "leg", "device": leg["device"], "type": "vlan", "bridge": leg["trunk"],
        "vlan": leg["vlan"], "network": leg["network"], "address": address, "cidr": leg["cidr"], "forward": leg["forward"],
        "sections": [
            ("connection", [("id", leg["name"]), ("uuid", leg["uuid"]), ("type", "vlan"), ("interface-name", leg["device"]),
                            ("autoconnect", "true"), ("zone", ZONE)]),
            ("vlan", [("id", str(leg["vlan"])), ("parent", leg["trunk"])]),
            ("ipv4", [("address1", leg["address"]), ("method", "manual"), ("never-default", "true")]),
            ("ipv6", [("method", "disabled")]),
            ("user", sorted(user_data(context, provider, owner, leg["network"], "leg").items())),
        ],
        "properties": {
            "connection.id": leg["name"], "connection.uuid": leg["uuid"], "connection.type": "vlan",
            "connection.interface-name": leg["device"], "connection.autoconnect": "yes", "connection.zone": ZONE,
            "vlan.parent": leg["trunk"], "vlan.id": str(leg["vlan"]), "ipv4.method": "manual",
            "ipv4.addresses": leg["address"], "ipv4.never-default": "yes", "ipv4.gateway": "", "ipv6.method": "disabled",
        },
        "fields": "connection,vlan,ipv4,ipv6",
    }
    if not address:
        entry["sections"][2] = ("ipv4", [("method", "disabled")])
        for key in ("ipv4.addresses", "ipv4.never-default", "ipv4.gateway"):
            entry["properties"].pop(key)
        entry["properties"]["ipv4.method"] = "disabled"
    return entry


def keyfile(entry):
    """The keyfile NetworkManager loads the connection from, exactly as it is written."""
    lines = []
    for section, values in entry["sections"]:
        lines.append("[%s]" % section)
        lines += ["%s=%s" % pair for pair in values]
        lines.append("")
    return "\n".join(lines).encode()


def parse_keyfile(content):
    """The groups of one keyfile as a dict of dicts, or None when it is not one.

    GKeyFile admits comments, blank lines, groups and key=value lines only.
    """
    try:
        text = content.decode("utf-8")
    except UnicodeDecodeError:
        return None
    groups, current = {}, None
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("[") and line.endswith("]"):
            current = groups.setdefault(line[1:-1], {})
            continue
        key, separator, value = line.partition("=")
        if current is None or not separator:
            return None
        current[key.strip()] = value.strip()
    return groups


def carries(groups, entry):
    """Whether parsed keyfile groups set every value the definition sets, and exactly its user data."""
    if groups is None:
        return False
    for section, values in entry["sections"]:
        found = groups.get(section, {})
        if section == "user" and found != dict(values):
            return False
        if any(found.get(key) != value for key, value in values):
            return False
    return True


def marked(groups, entry):
    """Whether parsed keyfile groups name this connection and carry exactly its user data."""
    if groups is None:
        return False
    connection, user = groups.get("connection", {}), groups.get("user", {})
    expected = dict(entry["sections"][0][1])
    return (user == dict(entry["sections"][-1][1]) and connection.get("uuid") == entry["uuid"]
            and connection.get("id") == entry["name"] and connection.get("type") == expected["type"])


def keyfile_path(root, entry):
    return os.path.join(root, entry["name"] + SUFFIX)


def safe_root(root, owner):
    """Whether the connection directory exists; one another user could write is refused."""
    if not os.path.lexists(root):
        return False
    info = os.lstat(root)
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != owner or stat.S_IMODE(info.st_mode) & 0o022:
        raise ValueError("unsafe NetworkManager connection directory")
    return True


def read_keyfile(root, entry, owner=0):
    """What lies at the connection's keyfile path: (exists, safe and parsed groups or None)."""
    safe_root(root, owner)
    return read_path(keyfile_path(root, entry), owner)


def read_path(path, owner):
    """What lies at one keyfile path: (exists, safe and parsed groups or None).

    A keyfile NetworkManager trusts is a regular root file of mode 0600; one
    that is not, or a symbolic link, is never read as this provider's.
    """
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    except FileNotFoundError:
        return False, None
    except OSError:
        return True, None
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != owner or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600:
            return True, None
        content = os.read(fd, MAX_KEYFILE + 1)
    finally:
        os.close(fd)
    if len(content) > MAX_KEYFILE:
        return True, None
    return True, parse_keyfile(content)


def keyfile_shape(groups, role):
    """The device, VLAN and parent a keyfile names, checked by grammar alone, or None when one is unreadable.

    A trunk has no VLAN and no parent.
    """
    device = groups.get("connection", {}).get("interface-name", "")
    if role == "trunk":
        return (device, 0, "") if BRIDGE.match(device) else None
    vlan = groups.get("vlan", {})
    number, parent = vlan.get("id", ""), vlan.get("parent", "")
    if not (DEVICE.match(device) and BRIDGE.match(parent) and VLAN_ID.match(number) and int(number) <= 4094):
        return None
    return device, int(number), parent


def owned_identity(groups, context, provider, context_id, name):
    """The trunk or leg a keyfile proves this context and provider own under that name, or None.

    Its `[user]` group is exactly the five keys naming this context, ownership ID and provider, and its name, UUID and type are
    the ones the frozen derivation gives a connection of that role. Its device, VLAN and parent are its shape: an unreadable
    one leaves `shape` False, which proves nothing gone.
    """
    if groups is None:
        return None
    user, connection = groups.get("user", {}), groups.get("connection", {})
    if (set(user) != USER_KEYS or user["bootwright.io.context"] != context or user["bootwright.io.provider"] != provider
            or user["bootwright.io.ownership-id"] != context_id):
        return None
    role, network = user["bootwright.io.role"], user["bootwright.io.network"]
    if connection.get("id") != name or connection.get("uuid") != connection_uuid(context, context_id, name):
        return None
    if role == "trunk":
        valid = BRIDGE.match(network) and name == "bootwright-%s-%s-trunk-%s" % (context, provider, network) and connection.get("type") == "bridge"
        kind = "bridge"
    elif role == "leg":
        valid = IDENTIFIER.match(network) and name == "bootwright-%s-%s" % (context, network) and connection.get("type") == "vlan"
        kind = "vlan"
    else:
        return None
    if not valid:
        return None
    shape = keyfile_shape(groups, role)
    device, vlan, parent = shape or ("", 0, "")
    return {"name": name, "uuid": connection["uuid"], "role": role, "device": device, "type": kind, "network": network,
            "vlan": vlan, "bridge": parent if role == "leg" else device, "shape": shape is not None}


def unfrozen_keyfiles(root, owner, context, provider, context_id, frozen):
    """Every keyfile of this context and provider whose connection the request does not freeze, with the identity it proves."""
    if not safe_root(root, owner):
        return []
    prefix = "bootwright-%s-" % context
    with os.scandir(root) as listing:
        names = sorted(item.name for item in listing if item.name.startswith(prefix) and item.name.endswith(SUFFIX))
    if len(names) > MAX_PROFILES:
        raise ValueError("too many NetworkManager keyfiles of this context")
    found = []
    for filename in names:
        name = filename[:-len(SUFFIX)]
        if name in frozen:
            continue
        entry = owned_identity(read_path(os.path.join(root, filename), owner)[1], context, provider, context_id, name)
        if entry is not None:
            found.append(entry)
    return found


def split_terse(line):
    """One `nmcli -t -e yes` tabular line, split on its unescaped colons and unescaped."""
    fields, current, escaped = [], [], False
    for character in line:
        if escaped:
            current.append(character)
            escaped = False
        elif character == "\\":
            escaped = True
        elif character == ":":
            fields.append("".join(current))
            current = []
        else:
            current.append(character)
    fields.append("".join(current))
    return fields


def executable(path):
    return os.path.isfile(path) and os.access(path, os.X_OK)


def service_state(runner):
    """NetworkManager's load and active state, or None when systemd did not answer."""
    code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=LoadState", "--property=ActiveState", SERVICE])
    values = dict(line.split("=", 1) for line in output.splitlines() if "=" in line)
    if code not in (0, 4) or values.get("LoadState") not in ("loaded", "not-found"):
        return None
    return values.get("LoadState"), values.get("ActiveState", "")


def profiles(runner):
    """Every profile NetworkManager holds, or None when nmcli did not answer in full."""
    code, output, _error = command(runner, [NMCLI, "-t", "-e", "yes", "-f", "NAME,UUID,TYPE,DEVICE,ACTIVE,FILENAME", "connection", "show"])
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    found = []
    for line in output.splitlines():
        if not line:
            continue
        fields = split_terse(line)
        if len(fields) != 6 or not fields[1]:
            return None
        found.append(dict(zip(("name", "uuid", "type", "device", "active", "filename"), fields)))
    if len(found) > MAX_PROFILES:
        return None
    return found


def details(runner, uuid, fields):
    """The named settings of one profile as nmcli reports them, or None when it did not answer.

    In multi-line terse output each line is one property, its name, a colon
    and its value unescaped.
    """
    code, output, _error = command(runner, [NMCLI, "-t", "-f", fields, "connection", "show", "uuid", uuid])
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    found = {}
    for line in output.splitlines():
        key, separator, value = line.partition(":")
        if separator:
            found[key] = value
    return found


def interface_names(runner, uuids):
    """{UUID: connection.interface-name} of every named profile from one nmcli call, or None when it did not answer for each."""
    if not uuids:
        return {}
    arguments = [NMCLI, "-t", "-f", "connection.uuid,connection.interface-name", "connection", "show"]
    for uuid in uuids:
        arguments += ["uuid", uuid]
    code, output, _error = command(runner, arguments)
    if code != 0 or len(output) >= MAX_OUTPUT:
        return None
    groups, current = [], {}
    for line in output.splitlines():
        key, separator, value = line.partition(":")
        if not separator:
            continue
        if key in current:
            groups.append(current)
            current = {}
        current[key] = value
    groups.append(current)
    names = {}
    for group in groups:
        if group and "connection.uuid" not in group:
            return None
        if group:
            names[group["connection.uuid"]] = group.get("connection.interface-name", "")
    return names if all(uuid in names for uuid in uuids) else None


def frozen_shape(entry):
    """The device, VLAN and parent a wanted connection freezes; a trunk has no VLAN and no parent."""
    if entry["role"] == "trunk":
        return entry["device"], 0, ""
    return entry["device"], entry["vlan"], entry["bridge"]


def observed_shape(record, shape, profile):
    """Record the shape the host holds: the device the profile is active on, else the keyfile's, and its VLAN and parent.

    `on` is the device the profile is active on, empty when it is not. A
    device outside NetworkManager's grammar proves nothing, so the record
    is unanswered.
    """
    on = profile["device"] if profile is not None and profile["active"] == "yes" else ""
    device = on or shape[0]
    record.update(on=on, observedDevice=device, observedVlan=shape[1], observedParent=shape[2])
    if not DEVICE.match(device):
        record.update(answered=False, on="", observedDevice="")
    return record


def judge(runner, entry, listing, root, owner):
    """One wanted connection as the host holds it, and what of it collides.

    An owned connection whose device, VLAN or parent differs from the frozen
    ones is owned and drifted: `drift` names each, and the apply redefines it
    in place once no domain uses its observed device.
    """
    frozen = frozen_shape(entry)
    record = dict(entry, answered=True, present=False, owned=False, active=False, definition=False, zone="",
                  stale=False, collisions=[], drift=[], on="", observedDevice=frozen[0], observedVlan=frozen[1], observedParent=frozen[2])
    path = keyfile_path(root, entry)
    exists, groups = read_keyfile(root, entry, owner)
    record["file"] = exists
    record["foreign_file"] = exists and not marked(groups, entry)
    for profile in listing:
        if profile["name"] == entry["name"] and profile["uuid"] != entry["uuid"]:
            record["collisions"].append("connection %s has UUID %s, not the frozen %s: delete or rename it" % (
                entry["name"], profile["uuid"], entry["uuid"]))
    held = [profile for profile in listing if profile["uuid"] == entry["uuid"]]
    if not held:
        if exists and not marked(groups, entry):
            record["collisions"].append("keyfile %s exists and is not this provider's connection %s" % (path, entry["name"]))
        record["stale"] = exists and marked(groups, entry)
        return record
    profile = held[0]
    shown = details(runner, entry["uuid"], entry["fields"])
    if shown is None:
        record["answered"] = False
        return record
    record["present"] = True
    record["zone"] = shown.get("connection.zone", "")
    owned = (profile["name"] == entry["name"] and profile["type"] == entry["type"] and profile["filename"] == path
             and marked(groups, entry))
    if not owned:
        record["collisions"].append("connection UUID %s is not this provider's %s %s: delete it or change the frozen identity" % (
            entry["uuid"], entry["role"], entry["name"]))
        return record
    record["owned"] = True
    shape = keyfile_shape(groups, entry["role"])
    if shape is None:
        record["answered"] = False
        record["collisions"].append("the keyfile of owned connection %s names an interface, VLAN or parent NetworkManager cannot hold: "
                                    "delete that keyfile and repeat" % entry["name"])
        return record
    observed_shape(record, shape, profile)
    observed = (record["observedDevice"], record["observedVlan"], record["observedParent"])
    record["drift"] = [name for name, index in (("device", 0), ("parent", 2), ("vlan", 1)) if observed[index] != frozen[index]]
    record["active"] = record["on"] == entry["device"]
    record["definition"] = carries(groups, entry) and all(shown.get(key) == value for key, value in entry["properties"].items())
    if record["active"] and not entry.get("address"):
        empty = addressless_device(runner, entry["device"])
        record["answered"] = record["answered"] and empty is not None
        record["definition"] = record["definition"] and empty is True
    return record


def addressless_device(runner, device):
    """No live address or route may contradict an owned addressless profile."""
    try:
        code, output, _error = command(runner, ["/usr/sbin/ip", "-json", "address", "show", "dev", device])
        if code or len(output) >= MAX_OUTPUT:
            return None
        links = json.loads(output)
        if not isinstance(links, list) or len(links) != 1 or links[0].get("ifname") != device:
            return None
        addresses = links[0].get("addr_info")
        if not isinstance(addresses, list):
            return None
        if addresses:
            return False
        for family in ("-4", "-6"):
            code, output, _error = command(runner, ["/usr/sbin/ip", family, "-json", "route", "show", "table", "all", "dev", device])
            if code or len(output) >= MAX_OUTPUT:
                return None
            routes = json.loads(output)
            if not isinstance(routes, list):
                return None
            if routes:
                return False
        return True
    except (ValueError, TypeError, AttributeError):
        return None


def judge_unfrozen(runner, entry, listing, root):
    """One owned keyfile the request no longer freezes as the host holds it, and what of it collides.

    Its observed device is the one its profile is active on, else the one
    its keyfile names, which a guest check and the proof of its removal read.
    """
    record = dict(entry, answered=entry["shape"], present=False, owned=False, active=False, file=True, collisions=[], drift=[],
                  on="", observedDevice=entry["device"], observedVlan=entry["vlan"], observedParent=entry["bridge"] if entry["role"] == "leg" else "")
    if not entry["shape"]:
        record["collisions"].append("the keyfile of owned connection %s, which the request no longer freezes, names an interface, VLAN "
                                    "or parent NetworkManager cannot hold: delete that keyfile and repeat" % entry["name"])
        return record
    held = [profile for profile in listing if profile["uuid"] == entry["uuid"]]
    if not held:
        return record
    profile = held[0]
    shown = details(runner, entry["uuid"], "connection.interface-name")
    if shown is None:
        record["answered"] = False
        return record
    record["present"] = True
    if not (profile["name"] == entry["name"] and profile["type"] == entry["type"] and profile["filename"] == keyfile_path(root, entry)
            and shown.get("connection.interface-name") == entry["device"]):
        record["collisions"].append("connection UUID %s is not this provider's %s %s, which the request no longer freezes: "
                                    "delete that profile and repeat" % (entry["uuid"], entry["role"], entry["name"]))
        return record
    record["owned"] = True
    observed_shape(record, (entry["device"], record["observedVlan"], record["observedParent"]), profile)
    record["active"] = record["on"] == entry["device"]
    return record


def unanswered(entry, **fields):
    shape = frozen_shape(entry) if "shape" not in entry else (entry["device"], entry["vlan"], entry["bridge"] if entry["role"] == "leg" else "")
    record = dict(entry, answered=False, present=False, owned=False, active=False, definition=False, zone="", stale=False,
                  file=False, foreign_file=False, collisions=[], drift=[], on="", observedDevice=shape[0], observedVlan=shape[1],
                  observedParent=shape[2])
    record.update(fields)
    return record


def foreign_devices(runner, listing, records, skipped=()):
    """Every other profile that binds a frozen device, by name, or None when nmcli did not answer.

    A profile this provider owns but no longer freezes is skipped: it is
    removed before any frozen connection changes.
    """
    ours = {record["uuid"] for record in records} | set(skipped)
    devices = {record["device"]: record for record in records}
    found = []
    others = [profile for profile in listing if profile["uuid"] not in ours]
    names = interface_names(runner, list(dict.fromkeys(profile["uuid"] for profile in others)))
    if names is None:
        return None
    for profile in others:
        for device in {names[profile["uuid"]], profile["device"]} & set(devices):
            found.append("connection %s (UUID %s) binds device %s of %s %s: delete it or change the trunk bridge" % (
                profile["name"], profile["uuid"], device, devices[device]["role"], devices[device]["name"]))
    return sorted(set(found))


def inspect(runner, request, root=None, owner=0, reuse=None):
    """What the host holds of every frozen connection and of every owned one it no longer freezes, read-only.

    `ready` is whether NetworkManager is active and nmcli is installed;
    `answered` whether every read answered. A host with neither the
    NetworkManager unit nor nmcli holds no profile, which is positive absence.
    `unfrozen` holds each owned keyfile the request does not freeze; NetworkManager
    is read only when one exists or a connection is frozen. `reuse` is an
    earlier inspection of the same settle: its foreign-device read stands, so
    the profiles bound to a frozen device are not read again.
    """
    root = CONNECTIONS if root is None else root
    seen = {"ready": False, "answered": True, "records": [], "unfrozen": [], "collisions": [], "foreign": []}
    entries = wanted(request)
    context, provider = identity(request)
    context_id = context_owner(request)
    seen["carrierPolicy"] = carrier.inspect(context, provider, context_id, [entry for entry in entries if entry["role"] == "leg"],
                                            CARRIER_CONFIG, owner)
    unfrozen = unfrozen_keyfiles(root, owner, context, provider, context_id, {entry["name"] for entry in entries})
    if not entries and not unfrozen:
        return seen
    state = service_state(runner)
    installed = executable(NMCLI)
    seen["ready"] = state is not None and state[1] == "active" and installed
    if state is not None and state[0] == "not-found" and not installed:
        listing = []
    else:
        listing = profiles(runner) if installed else None
    if listing is None:
        seen["answered"] = False
        seen["records"] = [unanswered(entry) for entry in entries]
        seen["unfrozen"] = [unanswered(entry, file=True) for entry in unfrozen]
        return seen
    seen["records"] = [judge(runner, entry, listing, root, owner) for entry in entries]
    seen["unfrozen"] = [judge_unfrozen(runner, entry, listing, root) for entry in unfrozen]
    seen["answered"] = all(record["answered"] for record in seen["records"] + seen["unfrozen"])
    if reuse is None:
        foreign = foreign_devices(runner, listing, seen["records"], [entry["uuid"] for entry in unfrozen])
    else:
        foreign = reuse["foreign"]
    seen["foreign"] = foreign
    if foreign is None:
        seen["answered"] = False
        foreign = []
    seen["collisions"] = sorted({item for record in seen["records"] + seen["unfrozen"] for item in record["collisions"]} | set(foreign))
    return seen


EVIDENCE = ("name", "role", "device", "answered", "present", "owned", "active", "definition", "zone", "drift", "observedDevice",
            "observedParent", "observedVlan")


def evidence(record):
    return {key: record[key] for key in EVIDENCE}


def held_devices(records):
    """The devices this provider's owned connections are active on, the ones a drifted connection still holds included."""
    return {record["on"] for record in records if record["owned"] and record["on"]}


def refusals(seen, requested):
    """Why the apply may not change any connection, before any effect."""
    found = []
    try:
        carrier.require_owned(seen["carrierPolicy"])
    except ValueError as failure:
        found.append(str(failure))
    if requested and not seen["ready"]:
        found.append("a tagged managed Network needs NetworkManager.service active and /usr/bin/nmcli installed; "
                     "Bootwright neither installs nor enables them: install NetworkManager, enable and start it, then repeat")
    if not seen["answered"]:
        found.append("NetworkManager did not answer nmcli connection show for every profile, so nothing proves a trunk or "
                     "VLAN leg free; restore it and repeat")
    return found + seen["collisions"]


def observe(runner, request, root=None, owner=0):
    """The evidence of every frozen connection, NetworkManager's readiness and why an apply would refuse.

    `connectionsAnswered` is whether every read answered, and
    `unfrozenConnections` names each owned connection the request no longer
    freezes, which the apply and the removal delete, so neither presence nor
    absence is proved while one remains. A read that fails reports each frozen
    connection unanswered, never absent.
    """
    try:
        seen = inspect(runner, request, root, owner)
    except (ValueError, KeyError, TypeError, OSError):
        try:
            entries = wanted(request)
        except (ValueError, KeyError, TypeError):
            entries = []
        return {"networkManager": False, "connections": [evidence(unanswered(entry)) for entry in entries],
                "connectionsAnswered": False, "unfrozenConnections": [],
                "carrierPolicy": {"answered": False, "definition": False, "name": "", "owned": False, "present": False},
                "refusals": ["the frozen trunks and legs could not be read"], "devices": [], "pseudo": [], "trunks": []}
    held = seen["records"] + [record for record in seen["unfrozen"] if record["owned"]]
    return {
        "networkManager": seen["ready"],
        "carrierPolicy": seen["carrierPolicy"],
        "connections": [evidence(record) for record in seen["records"]],
        "connectionsAnswered": seen["answered"],
        "unfrozenConnections": sorted(record["name"] for record in seen["unfrozen"]),
        "refusals": refusals(seen, bool(seen["records"])),
        "devices": sorted(held_devices(held)),
        "pseudo": host_networks(seen["records"]),
        "trunks": [{"name": record["name"], "bridge": record["device"], "present": record["present"] or link_present(record["device"]),
                    "drifted": record["owned"] and record["active"] and not record.get("definition", True)}
                   for record in seen["records"] + seen["unfrozen"] if record["role"] == "trunk"],
    }


def host_networks(records):
    """Each trunk and leg as the host collision check reads a managed network: its device as the bridge."""
    found = []
    for record in records:
        entry = {"name": record["name"], "bridge": record["device"], "managed": True}
        if record["role"] == "leg":
            entry.update(name=record["network"], address=record["address"] or record["cidr"])
        found.append(entry)
    return found


def require(runner, arguments, what):
    code, _output, error = command(runner, arguments)
    if code != 0:
        raise ValueError("nmcli could not %s: %s" % (what, error.strip()[:512] or "exit %d" % code))


def write_keyfile(root, entry):
    """Publish the keyfile atomically; NetworkManager ignores the hidden staging name."""
    os.makedirs(root, mode=0o700, exist_ok=True)
    atomic_publish.publish(root, os.path.basename(keyfile_path(root, entry)), keyfile(entry), 0o600)


def pending_name(record):
    return ".bootwright-pending-" + record["uuid"]


def pending_device(root, record):
    """The device a redefinition left to prove gone, kept until a run proves it."""
    try:
        with open(os.path.join(root, pending_name(record)), encoding="ascii") as stream:
            device = stream.read()
    except FileNotFoundError:
        return ""
    if not DEVICE.fullmatch(device):
        raise ValueError("the pending redefinition record of connection %s names no device" % record["name"])
    return device


def converge(runner, record, root, frozen, sleep=time.sleep):
    """Bring one owned connection to its frozen definition and activate it.

    A drifted one is redefined in place, its profile alone, and the device it
    held, when no frozen connection names it, is proved gone; that device is
    recorded first, so every later run proves it again until one does.
    """
    changed = False
    left = record["observedDevice"] if record["drift"] and record["observedDevice"] not in frozen else pending_device(root, record)
    if record["drift"] and left:
        atomic_publish.publish(root, pending_name(record), left.encode("ascii"), 0o600)
    if not record["definition"]:
        write_keyfile(root, record)
        require(runner, [NMCLI, "connection", "load", keyfile_path(root, record)], "load connection " + record["name"])
        changed = True
    if changed or not record["active"]:
        require(runner, [NMCLI, "-w", WAIT, "connection", "up", "uuid", record["uuid"]], "activate connection " + record["name"])
        changed = True
    if left and left not in frozen and not links_gone([left], sleep=sleep):
        raise ValueError("device %s that connection %s held remains after its redefinition; check ip link show and repeat" % (
            left, record["name"]))
    if left:
        os.unlink(os.path.join(root, pending_name(record)))
    return changed


def guarded_devices(record):
    """The devices whose domains a change of this connection could disconnect.

    A trunk carries its guests on its frozen bridge and on any other device
    it holds; a drifted or unfrozen leg on the device it holds.
    """
    if record["role"] == "trunk":
        return list(dict.fromkeys(device for device in (record["device"], record["observedDevice"]) if device))
    if record["drift"] or "shape" in record:
        return [record["observedDevice"]] if record["observedDevice"] else []
    return []


def guard(seen, guests, conflicts):
    """Refuse before any effect: a collision, a host link or route a connection would take, or a drifted connection in use."""
    found = refusals(seen, True)
    if found:
        raise ValueError("the trunks and VLAN legs refuse before any change: %s" % "; ".join(found))
    collided, _shadows, answered = conflicts(host_networks(seen["records"]), held_devices(seen["records"]))
    if not answered:
        raise ValueError("the host did not answer ip link show or ip route show table all, so nothing proves a VLAN leg free")
    if collided:
        raise ValueError("a trunk or VLAN leg would collide with the host: %s" % "; ".join(collided))
    for record in seen["records"]:
        if record["owned"] and (record["drift"] or record["role"] == "trunk" and record["active"] and not record["definition"]):
            for device in guarded_devices(record):
                quiet(device, guests(device))


class GuestsRefusal(ValueError):
    def __init__(self, device, guests):
        self.device = device
        self.guests = guests
        if guests is None:
            reason = "the hypervisor did not answer which domains run on device %s" % device
        else:
            reason = "device %s still carries active domains" % device
        super().__init__(reason)


def quiet(device, plugged):
    if plugged is None or plugged:
        raise GuestsRefusal(device, plugged)


def settle(runner, request, guests, conflicts, root, owner, sleep=time.sleep):
    seen = inspect(runner, request, root, owner)
    guard(seen, guests, conflicts)
    changed = reconcile_carrier(runner, request, legs_of(request), owner)
    frozen = {record["device"] for record in seen["records"]}
    for record in seen["records"]:
        if record["role"] == "trunk":
            changed = converge(runner, record, root, frozen, sleep) or changed
    # Reactivating a trunk takes its legs down with it, so the legs are read again.
    for record in inspect(runner, request, root, owner, reuse=seen)["records"]:
        if record["role"] == "leg":
            changed = converge(runner, record, root, frozen, sleep) or changed
    after = inspect(runner, request, root, owner, reuse=seen)
    missing = [record["name"] for record in after["records"]
               if not (record["answered"] and record["owned"] and record["active"] and record["definition"] and record["zone"] == ZONE)]
    if not after["answered"] or missing:
        raise ValueError("NetworkManager does not hold every trunk and VLAN leg active with its frozen definition in zone %s: %s" % (
            ZONE, ", ".join(missing) or "an nmcli read did not answer"))
    return changed


def link_present(device):
    return os.path.lexists(os.path.join(NET, device))


def links_gone(devices, sleep=time.sleep):
    """Whether NetworkManager removed each software device it created, polled within a bound."""
    for _attempt in range(LINK_POLLS):
        if not any(link_present(device) for device in devices):
            return True
        sleep(0.5)
    return False


def delete(runner, records, root):
    """Delete each connection's profile and keyfile, the legs before the trunks."""
    changed = False
    for role in ("leg", "trunk"):
        for record in records:
            if record["role"] != role:
                continue
            if record["present"]:
                require(runner, [NMCLI, "-w", WAIT, "connection", "delete", "uuid", record["uuid"]], "delete connection " + record["name"])
                changed = True
            path = keyfile_path(root, record)
            if (record["present"] or record.get("stale", True)) and os.path.lexists(path):
                os.unlink(path)
                changed = True
            if os.path.lexists(os.path.join(root, pending_name(record))):
                os.unlink(os.path.join(root, pending_name(record)))
    return changed


def removable(seen, records, what):
    """Refuse a removal before any change: an unanswered read, or a profile or keyfile of an owned identity that is not this provider's."""
    foreign = [record["name"] for record in records if record["present"] and not record["owned"]]
    files = [record["name"] for record in records if record.get("foreign_file")]
    if not seen["answered"]:
        raise ValueError("the %s refuse removal before any change: NetworkManager did not answer nmcli connection show for "
                         "every profile" % what)
    if foreign:
        raise ValueError("the %s refuse removal before any change: a profile holding the UUID of %s is not this provider's" % (
            what, ", ".join(foreign)))
    if files:
        raise ValueError("the %s refuse removal before any change: the keyfile of %s is not this provider's, so its absence "
                         "cannot be proved; remove or rename that file and repeat" % (what, ", ".join(files)))


def remove_all(runner, seen, records, guests, root, what, kept=()):
    """Remove the given connections once nothing runs on a device they hold, and prove each profile, keyfile and device gone."""
    removable(seen, records, what)
    for record in records:
        for device in guarded_devices(record):
            if record["present"] or link_present(device):
                quiet(device, guests(device))
    changed = delete(runner, records, root)
    devices = list(dict.fromkeys(record["observedDevice"] for record in records if record["observedDevice"] not in set(kept)))
    return changed, devices


def remove(runner, request, guests, root, owner, sleep=time.sleep):
    """Delete the legs, then the trunks, frozen or no longer frozen, once nothing runs on a trunk; prove each gone."""
    seen = inspect(runner, request, root, owner)
    changed, devices = remove_all(runner, seen, seen["records"] + seen["unfrozen"], guests, root, "trunks and VLAN legs")
    after = inspect(runner, request, root, owner, reuse=seen)
    left = [record["name"] for record in after["records"] if record["present"] or record["file"]] + [
        record["name"] for record in after["unfrozen"]]
    if not after["answered"] or left:
        raise ValueError("NetworkManager still holds a trunk or VLAN leg after removal: %s" % (", ".join(left) or "an nmcli read did not answer"))
    if not links_gone(devices, sleep=sleep):
        raise ValueError("a trunk or VLAN leg device remains after its connection was deleted; check ip link show and repeat")
    return reconcile_carrier(runner, request, [], owner) or changed


def reconcile_carrier(runner, request, legs, owner):
    """Reload only native configuration, never DNS or connection profiles."""
    context, provider = identity(request)

    def reload_config():
        state = service_state(runner)
        if state is None:
            raise ValueError("NetworkManager did not answer before reloading VLAN carrier policy")
        if state[1] == "inactive" or (state[0] == "not-found" and not executable(NMCLI)):
            return
        if state[1] != "active":
            raise ValueError("NetworkManager must be active or stopped before changing VLAN carrier policy")
        require(runner, [NMCLI, "general", "reload", "conf"], "reload native configuration for VLAN carrier policy")

    return carrier.reconcile(context, provider, context_owner(request), legs, reload_config, CARRIER_CONFIG, owner)


def prune(runner, request, guests, root, owner, sleep=time.sleep):
    """Delete each owned trunk and leg the request no longer freezes, the legs first, and prove each gone.

    It runs before the routing table is rewritten, so a dropped Network's leg
    never outlives the table that isolates it.
    """
    seen = inspect(runner, request, root, owner)
    if not seen["unfrozen"]:
        return False
    changed, devices = remove_all(runner, seen, seen["unfrozen"], guests, root, "trunks and VLAN legs no longer frozen",
                                  kept=[record["device"] for record in seen["records"]])
    after = inspect(runner, request, root, owner, reuse=seen)
    if not after["answered"] or after["unfrozen"]:
        raise ValueError("NetworkManager still holds a trunk or VLAN leg the request no longer freezes: %s" % (
            ", ".join(record["name"] for record in after["unfrozen"]) or "an nmcli read did not answer"))
    if not links_gone(devices, sleep=sleep):
        raise ValueError("a trunk or VLAN leg device remains after its connection was deleted; check ip link show and repeat")
    return changed


def manage(runner, request, state, guests, conflicts, root=None, owner=0, sleep=time.sleep):
    """Hold every frozen trunk and VLAN leg, prune or remove them, refusing what is not this provider's.

    `pruned` removes only the owned connections the request no longer
    freezes; `present` does that first too, then holds the frozen ones;
    `absent` removes both. `guests(device)` names the domains plugged into a
    trunk or leg device, or None when the hypervisor did not answer; `conflicts(networks,
    ours)` is the host's link and route collision check over the trunks and legs.
    """
    root = CONNECTIONS if root is None else root
    context, provider = identity(request)
    carrier.require_owned(carrier.inspect(context, provider, context_owner(request), legs_of(request), CARRIER_CONFIG, owner))
    if state == "absent":
        return remove(runner, request, guests, root, owner, sleep)
    changed = prune(runner, request, guests, root, owner, sleep)
    if state == "pruned":
        return changed
    if not wanted(request):
        return reconcile_carrier(runner, request, [], owner) or changed
    return settle(runner, request, guests, conflicts, root, owner, sleep) or changed
