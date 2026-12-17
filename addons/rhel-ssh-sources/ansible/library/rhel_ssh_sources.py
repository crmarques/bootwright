#!/usr/bin/python
"""Limit SSH on one RHEL host to declared sources and to the session's own address with firewalld rich rules."""

import ipaddress
import json
import os
import re
import subprocess

FIREWALL_CMD = "/usr/bin/firewall-cmd"
IP = "/usr/sbin/ip"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
COMMAND_TIMEOUT = 60
MAX_SOURCES = 64
REJECT = 'rule priority="-100" service name="ssh" reject'
ACCEPT = re.compile(r'rule priority="-200" family="ipv[46]" source address="[^"]+" service name="ssh" accept')
ZONE = re.compile(r"[A-Za-z0-9_-]{1,64}")
DEVICE = re.compile(r"[A-Za-z0-9_.:@-]{1,32}")


class Refusal(Exception):
    """A safe diagnostic that never carries host output."""

    def __init__(self, message, check="ssh"):
        super().__init__(message)
        self.check = check


def require(condition, message, check="ssh"):
    if not condition:
        raise Refusal(message, check)


def networks(sources):
    """The canonical networks of the declared sources, or None when one is not an address or a CIDR."""
    if not isinstance(sources, list) or not 0 < len(sources) <= MAX_SOURCES or not all(isinstance(s, str) for s in sources):
        return None
    found = []
    for source in sources:
        if not source.isascii() or any(c.isspace() for c in source):
            return None
        try:
            found.append(ipaddress.ip_network(source, strict=True))
        except ValueError:
            return None
    return found


def session_address(connection):
    """The client address in an SSH_CONNECTION value: client address, client port, server address, server port."""
    words = connection.split() if isinstance(connection, str) else []
    require(len(words) == 4, "The SSH session address is unreadable", "session")
    try:
        address = ipaddress.ip_address(words[0].split("%")[0])
    except ValueError:
        raise Refusal("The SSH session address is unreadable", "session") from None
    if address.version == 6 and address.ipv4_mapped is not None:
        address = address.ipv4_mapped
    return address


def rule(network):
    family = "ipv6" if network.version == 6 else "ipv4"
    return 'rule priority="-200" family="%s" source address="%s" service name="ssh" accept' % (family, network)


def desired(sources, session):
    """The rules the zone must hold: one accept per source and for the session, then the reject."""
    found = set(sources) | {ipaddress.ip_network(session)}
    return sorted(rule(network) for network in found) + [REJECT]


def ours(listed):
    return {line for line in listed if line == REJECT or ACCEPT.fullmatch(line)}


def plan(listed, wanted):
    """The rules to add and the rules of the add-on's own shape to remove from one listing."""
    held = ours(listed)
    return [line for line in wanted if line not in held], sorted(held - set(wanted))


class Host:
    """The commands of one host; a test replaces `run`."""

    def run(self, argv):
        try:
            result = subprocess.run(argv, stdin=subprocess.DEVNULL, capture_output=True, timeout=COMMAND_TIMEOUT,
                                    env=dict(ENVIRONMENT), cwd="/", check=False)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise Refusal("A host command did not run", "command") from exc
        return result.returncode, result.stdout.decode("utf-8", "replace").strip()

    def firewall(self, *args):
        code, output = self.run([FIREWALL_CMD, *args])
        require(code == 0, "firewalld refused a command", "firewalld")
        return output

    def require_running(self):
        code, output = self.run([FIREWALL_CMD, "--state"])
        require(code == 0 and output == "running", "firewalld is not running", "firewalld-inactive")

    def zone(self, address):
        """The zone that carries the traffic from the session's address."""
        code, output = self.run([IP, "-json", "route", "get", str(address)])
        require(code == 0, "The route of the session is unreadable", "route")
        try:
            device = json.loads(output)[0]["dev"]
        except (ValueError, LookupError, TypeError):
            raise Refusal("The route of the session is unreadable", "route") from None
        require(isinstance(device, str) and DEVICE.fullmatch(device), "The route of the session is unreadable", "route")
        code, zone = self.run([FIREWALL_CMD, "--get-zone-of-interface=" + device])
        if code != 0 or not zone or zone == "no zone":
            zone = self.firewall("--get-default-zone")
        require(ZONE.fullmatch(zone), "The zone of the session is unreadable", "zone")
        return zone

    def listing(self, zone, permanent):
        scope = ["--permanent"] if permanent else []
        return [line.strip() for line in self.firewall(*scope, "--zone=" + zone, "--list-rich-rules").splitlines() if line.strip()]

    def change(self, zone, permanent, verb, line):
        scope = ["--permanent"] if permanent else []
        self.firewall(*scope, "--zone=" + zone, verb + "-rich-rule=" + line)


def observe(host, sources, session):
    host.require_running()
    wanted = desired(sources, session)
    zone = host.zone(session)
    held = [ours(host.listing(zone, permanent)) for permanent in (True, False)]
    if all(found == set(wanted) for found in held):
        return "present"
    return "absent" if not any(held) else "partial"


def apply(host, sources, session):
    host.require_running()
    wanted = desired(sources, session)
    zone = host.zone(session)
    changed = False
    for permanent in (True, False):
        add, remove = plan(host.listing(zone, permanent), wanted)
        for line in add:
            host.change(zone, permanent, "add", line)
        for line in remove:
            host.change(zone, permanent, "remove", line)
        changed = changed or bool(add or remove)
    for permanent in (True, False):
        require(ours(host.listing(zone, permanent)) == set(wanted), "firewalld does not report the SSH rules", "unproved")
    return changed


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["observe", "apply"]},
        "sources": {"required": True, "type": "list", "elements": "str"},
        "connection": {"required": True, "type": "str"},
    })
    operation = module.params["operation"]
    try:
        sources = networks(module.params["sources"])
        require(sources is not None, "Expected one to 64 distinct IP addresses or CIDRs without host bits", "sources")
        session = session_address(module.params["connection"])
        require(os.geteuid() == 0, "The add-on needs root", "authority")
        host = Host()
        if operation == "observe":
            module.exit_json(observation=observe(host, sources, session), changed=False)
        module.exit_json(changed=apply(host, sources, session))
    except Refusal as error:
        if operation == "observe":
            module.exit_json(observation="unknown:" + error.check, changed=False)
        module.fail_json(msg=str(error))
    except Exception:
        if operation == "observe":
            module.exit_json(observation="unknown:ssh", changed=False)
        module.fail_json(msg="Cannot verify the SSH rules of the host. Inspect firewall-cmd --list-rich-rules on it.")


if __name__ == "__main__":
    main()
