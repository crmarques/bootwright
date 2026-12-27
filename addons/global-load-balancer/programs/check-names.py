"""Checks the addresses and the names of the applications before anything is installed (CLUSTER-ADDONS-34). It changes nothing."""

import ipaddress
import socket

from bootwright.call import Failure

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
    'Correct the DNS records.'
"""


def program(call):
    values = call.inputs["values"]
    call.step("Checking the addresses")
    problems = addresses(values, call.inputs["target"].partition("/")[2])
    if problems:
        raise Failure("input.invalid", " ".join(problems))

    call.step("Checking the names of the applications")
    names = [one["host"] for one in values["applications"]]
    twice = sorted({name for name in names if names.count(name) > 1})
    if twice:
        raise Failure("input.invalid", "`applications` names %s more than once." % ", ".join(twice))
    wrong = ["%s leads to %s" % (one["host"], ", ".join(sorted(found)) or "no address")
             for one in values["applications"] for found in [resolved(one["host"])] if found != {values["address"]}]
    if wrong:
        raise Failure("input.invalid", "Every name of `applications` must lead to %s and to nothing else. Correct the DNS records: %s."
                      % (values["address"], "; ".join(wrong)))


def remove(call):
    """The check has no effect."""


def runbook(call):
    values = call.inputs["values"]
    words = {"address": values["address"], "names": " \\\n  ".join('"%s"' % one["host"] for one in values["applications"])}
    return {"programs": ["getent"], "instructions": [{
        "title": "Check the DNS records", "run": NAMES % words,
        "about": "Every name of an application leads to the shared address and to nothing else."}]}


def addresses(values, own):
    """What is wrong with the addresses, as sentences. The schema of the add-on cannot say this."""
    try:
        subnet = ipaddress.IPv4Network(values["subnet"])
        shared, gateway = (ipaddress.IPv4Address(values[name]) for name in ("address", "gateway"))
        ingress = {name: ipaddress.IPv4Address(one["ingress"]) for name, one in values["clusters"].items()}
        peers = {name: [ipaddress.IPv4Address(peer) for peer in one["peers"]] for name, one in values["clusters"].items()}
    except ValueError as error:
        return ["An address is wrong: %s." % error]
    problems = []
    if own not in peers:
        problems.append("`clusters` has no entry for `%s`, which gets this add-on." % own)
    inside = [shared, gateway] + [peer for some in peers.values() for peer in some]
    # The first and the last address of a network belong to no host.
    for one in inside:
        if one not in subnet or one in (subnet.network_address, subnet.broadcast_address):
            problems.append("%s is no address of a host in %s." % (one, subnet))
    everything = inside + list(ingress.values())
    for one in sorted(set(everything)):
        if everything.count(one) > 1:
            problems.append("%s has more than one use." % one)
    return problems


def resolved(name):
    try:
        return {entry[4][0] for entry in socket.getaddrinfo(name, 443, type=socket.SOCK_STREAM)}
    except socket.gaierror:
        return set()
