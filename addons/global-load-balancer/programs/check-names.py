"""Checks the addresses and the names of the applications before anything is installed (CLUSTER-ADDONS-34). It changes nothing."""

import ipaddress
import socket

from bootwright.call import Failure

BELOW = "balancer-check."
NAMES = """
wrong=
for name in \\
  %(names)s
do
  found=$(getent ahosts "$name" | cut -d ' ' -f 1 | sort -u | tr '\\n' ' ') || true
  [ "$found" = "%(address)s " ] ||
    { echo "$name leads to ${found:-no address}"; wrong=yes; }
done
[ -z "$wrong" ] ||
  stop "These names do not lead to %(address)s." \\
    'Correct the DNS records. "balancer-check" is a name that only a record for "*" answers.'
"""


def program(call):
    values = call.inputs["values"]
    call.step("Checking the addresses")
    problems = addresses(values, call.inputs["target"].partition("/")[2])
    if problems:
        raise Failure("input.invalid", " ".join(problems))

    call.step("Checking the names of the applications")
    for given, key in ("applications", "host"), ("domains", "domain"):
        there = [one[key] for one in values.get(given) or []]
        twice = sorted({name for name in there if there.count(name) > 1})
        if twice:
            raise Failure("input.invalid", "`%s` names %s more than once." % (given, ", ".join(twice)))
    wrong = ["%s leads to %s" % (name.replace(BELOW, "*."), ", ".join(sorted(found)) or "no address")
             for name in names(values) for found in [resolved(name)] if found != {values["address"]}]
    if wrong:
        raise Failure("input.invalid", "Every name of `applications` and below `domains` must lead to %s and to nothing else. Correct the DNS records: %s."
                      % (values["address"], "; ".join(wrong)))


def remove(call):
    """The check has no effect."""


def runbook(call):
    values = call.inputs["values"]
    words = {"address": values["address"], "names": " \\\n  ".join('"%s"' % name for name in names(values))}
    return {"programs": ["getent"], "instructions": [{
        "title": "Check the DNS records", "run": NAMES % words,
        "about": "Every name of an application, and every name below a domain, leads to the shared address and to nothing else."}]}


def names(values):
    """The names to look up. For a domain, it is one that nobody makes, so only a record for `*` answers."""
    return [one["host"] for one in values["applications"]] + [BELOW + one["domain"] for one in values.get("domains") or []]


def addresses(values, own):
    """What is wrong with the addresses, as sentences. The schema of the add-on cannot say this."""
    try:
        subnet = ipaddress.IPv4Network(values["subnet"])
        shared, gateway = (ipaddress.IPv4Address(values[name]) for name in ("address", "gateway"))
        # A gateway can stand behind the ingress of its cluster, and serve several domains.
        entries = {name: {ipaddress.IPv4Address(one["ingress"])} for name, one in values["clusters"].items()}
        for one in values.get("domains") or []:
            for name, address in one["gateways"].items():
                entries.setdefault(name, set()).add(ipaddress.IPv4Address(address))
        peers = {name: [ipaddress.IPv4Address(peer) for peer in one["peers"]] for name, one in values["clusters"].items()}
    except ValueError as error:
        return ["An address is wrong: %s." % error]
    problems = []
    if own not in peers:
        problems.append("`clusters` has no entry for `%s`, which gets this add-on." % own)
    problems += ["`domains` names `%s`, which is no entry of `clusters`." % name for name in sorted(set(entries) - set(peers))]
    inside = [shared, gateway] + [peer for some in peers.values() for peer in some]
    # The first and the last address of a network belong to no host.
    for one in inside:
        if one not in subnet or one in (subnet.network_address, subnet.broadcast_address):
            problems.append("%s is no address of a host in %s." % (one, subnet))
    everything = inside + [one for some in entries.values() for one in some]
    for one in sorted(set(everything)):
        if everything.count(one) > 1:
            problems.append("%s has more than one use." % one)
    return problems


def resolved(name):
    try:
        return {entry[4][0] for entry in socket.getaddrinfo(name, 443, type=socket.SOCK_STREAM)}
    except socket.gaierror:
        return set()
