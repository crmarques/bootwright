"""The opening of one port in firewalld: a firewalld service whose description is the owner mark.

A new firewalld service takes effect only after `firewall-cmd --reload`. That would drop every rule that others added
without `--permanent`, such as the port forwards of containers. So the service is for the next start of firewalld, and
until then the port itself is opened in the same zones.
"""

import ipaddress
import json
import os
import shutil
import socket

from bootwright import run
from bootwright.call import NoAnswer

# Exit codes of firewall-cmd.
NOT_RUNNING, NO_SERVICE, NO_ZONE = 252, 101, 2


def runs():
    if not shutil.which("firewall-cmd"):
        return False
    result = run.command(["firewall-cmd", "--state"], check=False)
    if result.code not in (0, NOT_RUNNING):
        raise NoAnswer("firewalld does not say whether it runs.", result.err)
    return result.code == 0


def owner(name):
    """The owner mark of the firewalld service, or `None` when there is no such service."""
    if not shutil.which("firewall-offline-cmd"):
        return None
    result = run.command(permanent() + ["--service=" + name, "--get-description"], check=False)
    if result.code not in (0, NO_SERVICE):
        raise NoAnswer("firewalld does not say whether it has the service `%s`." % name, result.err)
    return result.out.strip() if result.code == 0 else None


def is_open(name, port, addresses):
    """Whether the port is open in the zones of these addresses, now and after the next start."""
    return ports(name) == ["%d/tcp" % port] and all(
        asked(permanent(), zone, "service", name) and open_now(name, port, zone) for zone in zones(addresses))


def open_port(call, name, port, addresses):
    """Opens it. The caller proved that a service with this name is ours."""
    if owner(name) is not None and ports(name) != ["%d/tcp" % port]:
        close(name)
    if owner(name) is None:
        # Port and mark arrive in one step, so there is never a service without the mark.
        file = os.path.join(call.work, "service.xml")
        with open(file, "w", encoding="ascii") as stream:
            stream.write(definition(call.mark, port))
        run.command(permanent() + ["--new-service-from-file=" + file, "--name=" + name])
    for zone in zones(addresses):
        if not asked(permanent(), zone, "service", name):
            run.command(permanent() + ["--zone=" + zone, "--add-service=" + name])
        if not open_now(name, port, zone):
            run.command(["firewall-cmd", "--zone=" + zone, "--add-port=%d/tcp" % port])


def definition(mark, port):
    return ('<?xml version="1.0" encoding="utf-8"?>\n<service>\n  <description>%s</description>\n'
            '  <port port="%s" protocol="tcp"/>\n</service>\n' % (mark, port))


def close(name):
    """Takes the service out of every zone and deletes it. The caller proved that it is ours."""
    running, base = runs(), permanent()
    # `firewall-offline-cmd` knows `--remove-service` too, but as an old option that fails together with `--zone`.
    remove = "--remove-service=" if running else "--remove-service-from-zone="
    for zone in run.command(base + ["--get-zones"]).out.split():
        if not asked(base, zone, "service", name):
            continue
        # The running rules first: the permanent entry is what a next try finds this zone by.
        if running and asked(["firewall-cmd"], zone, "service", name):
            run.command(["firewall-cmd", "--zone=" + zone, "--remove-service=" + name])
        for port in ports(name) if running else ():
            # A port that is also open permanently was opened by somebody else.
            if asked(["firewall-cmd"], zone, "port", port) and not asked(base, zone, "port", port):
                run.command(["firewall-cmd", "--zone=" + zone, "--remove-port=" + port])
        run.command(base + ["--zone=" + zone, remove + name])
    run.command(base + ["--delete-service=" + name])


def permanent():
    return ["firewall-cmd", "--permanent"] if runs() else ["firewall-offline-cmd"]


def ports(name):
    result = run.command(permanent() + ["--service=" + name, "--get-ports"], check=False)
    return result.out.split() if result.code == 0 else []


def open_now(name, port, zone):
    return (asked(["firewall-cmd"], zone, "service", name)
            or asked(["firewall-cmd"], zone, "port", "%d/tcp" % port))


def asked(base, zone, what, value):
    """Whether the zone has this service or port."""
    result = run.command(base + ["--zone=" + zone, "--query-%s=%s" % (what, value)], check=False)
    if result.code not in (0, 1, NO_SERVICE):
        raise NoAnswer("firewalld does not say what is open in the zone `%s`." % zone, result.err)
    return result.code == 0


def zones(addresses):
    """The zones of the interfaces that hold these addresses. The loopback interface is always open."""
    wanted, found = set(), set()
    for address in addresses:
        try:
            wanted.update(ipaddress.ip_address(entry[4][0].split("%")[0])
                          for entry in socket.getaddrinfo(address, None))
        except socket.gaierror:
            raise NoAnswer("The name `%s` of an endpoint cannot be resolved." % address) from None
    for link in json.loads(run.command(["ip", "-json", "address"], quiet=True).out):
        held = {ipaddress.ip_address(entry["local"]) for entry in link.get("addr_info", ()) if "local" in entry}
        if not held & wanted or "LOOPBACK" in link.get("flags", ()):
            continue
        result = run.command(["firewall-cmd", "--get-zone-of-interface=" + link["ifname"]], check=False)
        if result.code == NO_ZONE:
            result = run.command(["firewall-cmd", "--get-default-zone"])
        if result.code != 0:
            raise NoAnswer("firewalld does not name the zone of the interface `%s`." % link["ifname"], result.err)
        found.add(result.out.strip())
    return sorted(found)
