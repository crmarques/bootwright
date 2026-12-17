"""The one firewalld service a managed service owns, opened and closed with firewalld's own tools.

SERVICES-10: while firewalld runs, the ports of the frozen request are opened
through one firewall service named after the unit, whose description carries
the owner mark, in the zone of each interface that carries an endpoint
address, or the default zone for an interface that has none, permanently and
at runtime, and read back. No other firewall service or zone entry is
changed, so the SSH rule stays as the installer wrote it.

SERVICES-11: while firewalld does not run, nothing is opened and nothing
starts it. Removal (SERVICES-17) takes the owned service out of every zone
that names it, so no zone is left naming a deleted service, then deletes it;
while firewalld does not run it does so through firewall-offline-cmd.
"""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.plugins.module_utils import host_addresses, service_claims

FIREWALL_CMD = "/usr/bin/firewall-cmd"
OFFLINE_CMD = "/usr/bin/firewall-offline-cmd"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
# firewall-cmd exit codes: --state answers NOT_RUNNING, a service it does not
# know INVALID_SERVICE, --get-zone-of-interface for an interface without a zone NO_ZONE.
NOT_RUNNING = 252
INVALID_SERVICE = 101
NO_ZONE = 2
ZONE = re.compile(r"[A-Za-z0-9_+-]{1,17}")
PORT = re.compile(r"[1-9][0-9]{0,4}/(?:tcp|udp)")
MAX_ZONES = 256
MAX_PORTS = 64


class Unanswered(OSError):
    """A firewalld read or effect that proves nothing."""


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


def requested(request):
    """The frozen service name and ports Go sent."""
    firewall = request["firewall"]
    name, ports = firewall["service"], firewall["ports"]
    if (name != request["unit"] or not isinstance(ports, list) or not 0 < len(ports) <= MAX_PORTS
            or any(not isinstance(port, str) or PORT.fullmatch(port) is None or int(port.split("/")[0]) > 65535 for port in ports)
            or ports != sorted(set(ports))):
        raise ValueError("firewall request")
    return name, ports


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


def owner(runner, name, mark):
    """None when no firewall service of the name exists, else whether it carries the owner mark."""
    found = definition(runner, name, running(runner))
    return None if found is None else found[0] == mark


def zone_names(runner, base):
    code, out = call(runner, base + ["--get-zones"])
    names = out.split()
    if code != 0 or not names or len(names) > MAX_ZONES or any(ZONE.fullmatch(name) is None for name in names):
        raise Unanswered("firewall zones")
    return names


def default_zone(runner):
    code, zone = call(runner, [FIREWALL_CMD, "--get-default-zone"])
    if code != 0 or ZONE.fullmatch(zone) is None:
        raise Unanswered("firewall default zone")
    return zone


def zones(runner, request, interfaces):
    """The zone of each interface that carries an endpoint address, or the default zone for one without."""
    local = set(interfaces)
    found, default = set(), None
    for endpoint in request["endpoints"]:
        for address in host_addresses.local_endpoints(endpoint["address"], request["bindAddress"], local):
            ip = host_addresses.normalized(address)
            if ip.is_loopback:
                continue
            for interface in sorted(interfaces[ip]):
                code, zone = call(runner, [FIREWALL_CMD, "--get-zone-of-interface=" + interface])
                if code == 0 and ZONE.fullmatch(zone):
                    found.add(zone)
                elif code == NO_ZONE:
                    default = default or default_zone(runner)
                    found.add(default)
                else:
                    raise Unanswered("firewall zone of interface")
    return sorted(found)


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


def placed(runner, base, name, wanted):
    """Whether exactly the wanted zones name the service in this configuration."""
    return all(query(runner, base + ["--zone=" + zone, "--query-service=" + name]) == (zone in wanted)
               for zone in zone_names(runner, base))


def opened(runner, name, ports, wanted):
    """Read back the permanent and runtime service and the zones that name it."""
    found = definition(runner, name, True)
    return (found is not None and found[1] == ports and runtime_ports(runner, name) == ports
            and placed(runner, permanent(True), name, wanted) and placed(runner, [FIREWALL_CMD], name, wanted))


def place(runner, base, name, wanted):
    changed = False
    for zone in zone_names(runner, base):
        named = query(runner, base + ["--zone=" + zone, "--query-service=" + name])
        if named != (zone in wanted):
            effect(runner, base + ["--zone=" + zone, ("--add-service=" if zone in wanted else "--remove-service=") + name])
            changed = True
    return changed


def open_service(runner, request, mark, interfaces=None):
    """Open the frozen ports; the answer names whether firewalld runs and what it opened."""
    name, ports = requested(request)
    if not running(runner):
        return {"active": False, "changed": False, "opened": False, "zones": [], "ports": ports}
    wanted = zones(runner, request, host_addresses.assigned_interfaces() if interfaces is None else interfaces)
    base = permanent(True)
    found = definition(runner, name, True)
    defined = False
    if found is None:
        effect(runner, base + ["--new-service=" + name])
        effect(runner, base + ["--service=" + name, "--set-description=" + mark])
        found, defined = (mark, []), True
    if found[0] != mark:
        raise service_claims.Refused("the firewall service has an unmarked or foreign owner")
    for port in sorted(set(found[1]) - set(ports)):
        effect(runner, base + ["--service=" + name, "--remove-port=" + port])
        defined = True
    for port in sorted(set(ports) - set(found[1])):
        effect(runner, base + ["--service=" + name, "--add-port=" + port])
        defined = True
    changed = place(runner, base, name, wanted) or defined
    # Only a new or changed service definition needs the runtime to reload it.
    if defined:
        effect(runner, [FIREWALL_CMD, "--reload"])
    changed = place(runner, [FIREWALL_CMD], name, wanted) or changed
    if not opened(runner, name, ports, wanted):
        raise Unanswered("the firewall did not read back the opened service")
    return {"active": True, "changed": changed, "opened": True, "zones": wanted, "ports": ports}


def close_service(runner, request, mark):
    """Take the owned service out of every zone that names it, then delete it."""
    name, _ports = requested(request)
    active = running(runner)
    found = definition(runner, name, active)
    if found is None:
        return False
    if found[0] != mark:
        raise service_claims.Refused("the firewall service has an unmarked or foreign owner")
    bases = [permanent(active)] + ([[FIREWALL_CMD]] if active else [])
    for base in bases:
        place(runner, base, name, ())
    effect(runner, permanent(active) + ["--delete-service=" + name])
    if definition(runner, name, active) is not None:
        raise Unanswered("the firewall service is still defined")
    return True


def observe(runner, request, interfaces=None):
    """Read-only: whether firewalld runs, whether the service exists and whether it is opened as requested."""
    name, ports = requested(request)
    active = running(runner)
    found = definition(runner, name, active)
    result = {"active": active, "present": found is not None, "opened": False, "zones": []}
    if not active or found is None:
        return result
    try:
        wanted = zones(runner, request, host_addresses.assigned_interfaces() if interfaces is None else interfaces)
    except ValueError:
        return result
    result["zones"] = wanted
    result["opened"] = opened(runner, name, ports, wanted)
    return result
