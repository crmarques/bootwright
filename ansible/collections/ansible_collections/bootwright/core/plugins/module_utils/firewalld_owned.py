"""Owned firewalld objects, changed only with firewalld's own tools and proved by the owner mark in their description.

A managed service opens its ports through one owned firewall service (service_firewall, SERVICES-10). A Ceph cluster narrows its
dashboard and monitoring listeners through one owned firewall service per source set, one owned IP set per address family that holds
the sources, and in every zone one rich rule per family that rejects the service from sources outside the set (CEPH-101). Firewalld
evaluates a zone's reject rules before what the zone accepts, so the narrowing holds over ports that cephadm opened itself, and
nothing here accepts traffic. While firewalld does not run nothing is opened or narrowed and nothing starts it; removal then goes
through firewall-offline-cmd. This module imports only the standard library, so the Ceph worker ships it to the hosts.
"""

from __future__ import annotations

import ipaddress
import re

FIREWALL_CMD = "/usr/bin/firewall-cmd"
OFFLINE_CMD = "/usr/bin/firewall-offline-cmd"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
# firewall-cmd exit codes: --state answers NOT_RUNNING, a service it does not know INVALID_SERVICE, an IP set it does not know
# INVALID_IPSET, --get-zone-of-interface for an interface without a zone NO_ZONE.
NOT_RUNNING = 252
INVALID_SERVICE = 101
INVALID_IPSET = 124
NO_ZONE = 2
ZONE = re.compile(r"[A-Za-z0-9_+-]{1,17}")
PORT = re.compile(r"[1-9][0-9]{0,4}/(?:tcp|udp)")
NAME = re.compile(r"[a-z][a-z0-9-]{0,20}[a-z0-9]")
MAX_ZONES = 256
MAX_PORTS = 64
MAX_SOURCES = 256
FAMILIES = (("4", "inet", "ipv4"), ("6", "inet6", "ipv6"))


class Unanswered(OSError):
    """A firewalld read or effect that proves nothing."""


class Foreign(Exception):
    """An object of an owned name that does not carry the owner mark."""


class Inactive(Exception):
    """firewalld does not run where a narrowing is required."""


def call(runner, argv):
    """One fixed firewalld command; None for the code when firewalld is not installed."""
    try:
        code, out, _err = runner(argv, check_rc=False, environ_update=ENVIRONMENT, handle_exceptions=False)
    except FileNotFoundError:
        return None, ""
    return code, out.strip()


def effect(runner, argv):
    code, _out = call(runner, argv)
    if code != 0:
        raise Unanswered(" ".join(argv[1:3]))


def query(runner, argv):
    code, _out = call(runner, argv)
    if code not in (0, 1):
        raise Unanswered(" ".join(argv[1:3]))
    return code == 0


def running(runner):
    """Whether firewalld runs; a host without firewalld has none running."""
    code, out = call(runner, [FIREWALL_CMD, "--state"])
    if code is None or code == NOT_RUNNING:
        return False
    if code == 0 and out == "running":
        return True
    raise Unanswered("firewall-cmd --state")


def permanent(active):
    return [FIREWALL_CMD, "--permanent"] if active else [OFFLINE_CMD]


def definition(runner, name, active):
    """(description, ports) of the permanent service, or None on a positive answer that it does not exist."""
    base = permanent(active)
    code, description = call(runner, base + ["--service=" + name, "--get-description"])
    if code is None or code == INVALID_SERVICE:
        return None
    if code != 0:
        raise Unanswered("firewall service description")
    code, ports = call(runner, base + ["--service=" + name, "--get-ports"])
    if code != 0:
        raise Unanswered("firewall service ports")
    return description, sorted(ports.split())


def zone_names(runner, base):
    code, out = call(runner, base + ["--get-zones"])
    names = out.split()
    if code != 0 or not names or len(names) > MAX_ZONES or any(ZONE.fullmatch(name) is None for name in names):
        raise Unanswered("firewall zones")
    return names


def runtime_ports(runner, name):
    code, out = call(runner, [FIREWALL_CMD, "--info-service=" + name])
    if code == INVALID_SERVICE:
        return None
    if code != 0:
        raise Unanswered("firewall runtime service")
    for line in out.splitlines():
        key, _separator, value = line.strip().partition(":")
        if key == "ports":
            return sorted(value.split())
    raise Unanswered("firewall runtime service")


def place(runner, base, name, wanted):
    """Make exactly the wanted zones name the service in this configuration; whether a zone changed."""
    changed = False
    for zone in zone_names(runner, base):
        named = query(runner, base + ["--zone=" + zone, "--query-service=" + name])
        if named != (zone in wanted):
            effect(runner, base + ["--zone=" + zone, ("--add-service=" if zone in wanted else "--remove-service=") + name])
            changed = True
    return changed


def service(runner, base, name, ports, mark, found):
    """Create or reconcile the owned service's ports; whether its definition changed."""
    changed = False
    if found is None:
        effect(runner, base + ["--new-service=" + name])
        effect(runner, base + ["--service=" + name, "--set-description=" + mark])
        found, changed = (mark, []), True
    if found[0] != mark:
        raise Foreign("firewall service " + name)
    for port in sorted(set(found[1]) - set(ports)):
        effect(runner, base + ["--service=" + name, "--remove-port=" + port])
        changed = True
    for port in sorted(set(ports) - set(found[1])):
        effect(runner, base + ["--service=" + name, "--add-port=" + port])
        changed = True
    return changed


def narrowing(listener):
    """A frozen narrowing: an owned name, its sorted ports, and its sources split by family, each sorted and canonical."""
    if not isinstance(listener, dict) or set(listener) != {"name", "ports", "sources"}:
        raise ValueError("listener")
    name, ports, sources = listener["name"], listener["ports"], listener["sources"]
    if not isinstance(name, str) or NAME.fullmatch(name) is None:
        raise ValueError("listener name")
    if (not isinstance(ports, list) or not 0 < len(ports) <= MAX_PORTS or ports != sorted(set(ports))
            or any(not isinstance(port, str) or PORT.fullmatch(port) is None or int(port.split("/")[0]) > 65535 for port in ports)):
        raise ValueError("listener ports")
    if not isinstance(sources, list) or not 0 < len(sources) <= MAX_SOURCES or sources != sorted(set(sources)):
        raise ValueError("listener sources")
    split = {"4": [], "6": []}
    for source in sources:
        if not isinstance(source, str):
            raise ValueError("listener sources")
        network = ipaddress.ip_network(source)
        if str(network) != source or network.prefixlen == 0:
            raise ValueError("listener sources")
        split[str(network.version)].append(source)
    return name, ports, split


def ipset_name(name, family):
    return name + "-" + family


def rule(name, family):
    """The rich rule that rejects the owned service from every source outside the family's owned IP set."""
    label = dict((short, rich) for short, _kind, rich in FAMILIES)[family]
    return 'rule family="%s" source NOT ipset="%s" service name="%s" reject' % (label, ipset_name(name, family), name)


def ipset_definition(runner, base, name):
    """(description, entries) of an IP set in this configuration, or None on a positive answer that it does not exist."""
    code, description = call(runner, base + ["--ipset=" + name, "--get-description"])
    if code is None or code == INVALID_IPSET:
        return None
    if code != 0:
        raise Unanswered("firewall ipset description")
    code, entries = call(runner, base + ["--ipset=" + name, "--get-entries"])
    if code != 0:
        raise Unanswered("firewall ipset entries")
    return description, sorted(entries.split())


def runtime_entries(runner, name):
    code, entries = call(runner, [FIREWALL_CMD, "--ipset=" + name, "--get-entries"])
    if code == INVALID_IPSET:
        return None
    if code != 0:
        raise Unanswered("firewall runtime ipset")
    return sorted(entries.split())


def ipset(runner, base, name, kind, entries, mark):
    """Create or reconcile one owned IP set of type hash:net and the given family; whether its definition changed."""
    found = ipset_definition(runner, base, name)
    changed = False
    if found is None:
        effect(runner, base + ["--new-ipset=" + name, "--type=hash:net", "--option=family=" + kind])
        effect(runner, base + ["--ipset=" + name, "--set-description=" + mark])
        found, changed = (mark, []), True
    if found[0] != mark:
        raise Foreign("firewall ipset " + name)
    for entry in sorted(set(found[1]) - set(entries)):
        effect(runner, base + ["--ipset=" + name, "--remove-entry=" + entry])
        changed = True
    for entry in sorted(set(entries) - set(found[1])):
        effect(runner, base + ["--ipset=" + name, "--add-entry=" + entry])
        changed = True
    return changed


def rules_placed(runner, base, name, present):
    """Whether every zone of this configuration holds both family rules, or with present False none of them."""
    texts = [rule(name, family) for family, _kind, _rich in FAMILIES]
    return all(query(runner, base + ["--zone=" + zone, "--query-rich-rule=" + text]) == present
               for zone in zone_names(runner, base) for text in texts)


def place_rules(runner, base, name, present):
    changed = False
    for zone in zone_names(runner, base):
        for family, _kind, _rich in FAMILIES:
            text = rule(name, family)
            if query(runner, base + ["--zone=" + zone, "--query-rich-rule=" + text]) != present:
                effect(runner, base + ["--zone=" + zone, ("--add-rich-rule=" if present else "--remove-rich-rule=") + text])
                changed = True
    return changed


def narrowed(runner, listener, mark):
    """Read-only: whether firewalld runs and holds the owned service, both IP sets and every zone's rules exactly as frozen."""
    name, ports, split = narrowing(listener)
    if not running(runner):
        return False
    base = permanent(True)
    found = definition(runner, name, True)
    if found is None or found != (mark, ports) or runtime_ports(runner, name) != ports:
        return False
    for family, _kind, _rich in FAMILIES:
        owned = ipset_definition(runner, base, ipset_name(name, family))
        if owned is None or owned != (mark, split[family]) or runtime_entries(runner, ipset_name(name, family)) != split[family]:
            return False
    return rules_placed(runner, base, name, True) and rules_placed(runner, [FIREWALL_CMD], name, True)


def owned_name(name):
    if not isinstance(name, str) or NAME.fullmatch(name) is None:
        raise ValueError("listener name")
    return name


def present(runner, name, mark):
    """Read-only: whether any owned object of the narrowing of this name remains; one of its name without the mark is foreign."""
    name = owned_name(name)
    active = running(runner)
    base = permanent(active)
    if call(runner, base + ["--get-zones"])[0] is None:
        return False
    owned = [definition(runner, name, active)] + [ipset_definition(runner, base, ipset_name(name, family)) for family, _kind, _rich in FAMILIES]
    if any(found is not None and found[0] != mark for found in owned):
        raise Foreign("firewall object " + name)
    return any(found is not None for found in owned) or not rules_placed(runner, base, name, False)


def narrow(runner, listener, mark):
    """Reject the frozen ports from every source outside the frozen set, in every zone, permanently and at runtime, and read it back."""
    name, ports, split = narrowing(listener)
    if not running(runner):
        raise Inactive(name)
    base = permanent(True)
    defined = service(runner, base, name, ports, mark, definition(runner, name, True))
    for family, kind, _rich in FAMILIES:
        defined = ipset(runner, base, ipset_name(name, family), kind, split[family], mark) or defined
    changed = place_rules(runner, base, name, True) or defined
    # Only a new or changed service or IP set needs the runtime to reload it; a reload also loads the permanent rules.
    if defined:
        effect(runner, [FIREWALL_CMD, "--reload"])
    changed = place_rules(runner, [FIREWALL_CMD], name, True) or changed
    if not narrowed(runner, listener, mark):
        raise Unanswered("the firewall did not read back the narrowing")
    return changed


def widen(runner, name, mark):
    """Take every rule of the narrowing of this name out of every zone, then delete its service and IP sets; whether anything was
    removed."""
    name = owned_name(name)
    active = running(runner)
    if not present(runner, name, mark):
        return False
    bases = [permanent(active)] + ([[FIREWALL_CMD]] if active else [])
    for base in bases:
        place_rules(runner, base, name, False)
    base = permanent(active)
    if definition(runner, name, active) is not None:
        effect(runner, base + ["--delete-service=" + name])
    for family, _kind, _rich in FAMILIES:
        if ipset_definition(runner, base, ipset_name(name, family)) is not None:
            effect(runner, base + ["--delete-ipset=" + ipset_name(name, family)])
    if present(runner, name, mark):
        raise Unanswered("the firewall still holds the narrowing")
    return True
