#!/usr/bin/python
"""Realize, read or take back host firewalld services on an installed machine through a fixed guest worker.

The module runs on the controller. It runs the fixed root worker over the
installation's pinned SSH session, the one the update worker uses, with only the
operation, the ownership mark and the services on its standard input. It returns
closed reasons, states and the evidence of each service only; no native output
reaches its result.
"""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_firewall
short_description: Realize host firewalld services on an installed machine
version_added: "0.1.0"
description:
  - Runs one fixed worker as root through C(sudo -n) on the installed machine
    over the installation's pinned SSH session, built option for option as the
    update worker's is, with host-key algorithms the placement host's SSH
    policy permits.
  - C(apply) writes each service file the caller rendered to
    /etc/firewalld/services atomically, reloads firewalld, adds the service to
    the permanent configuration of the zone of every interface that carries an
    network contains the address of the service's first network (the virtual
    address as a single-host prefix), or, when none does, whose own network is
    one of its later networks, and reloads again. It refuses before
    any change when a file of that name is not the caller's, marked by
    C(mark) inside its description, or the service has no such interface.
  - C(remove) takes the service out of every permanent zone, deletes an owned
    file and reloads. C(inspect) reads and changes nothing.
  - With C(restrictions), C(apply) writes each listener source restriction's
    marked firewalld policy and IPv4 and IPv6 ipsets after the same ownership
    proof, refuses one that names a port sshd listens on or a firewalld without
    policies, reloads and reads them back from firewalld; C(remove) deletes only
    marked files and reloads.
  - With C(ssh_sources), C(apply) loads only the SSH source chain, under a
    timer that puts the earlier chain back, and a second, fresh session
    confirms it from this controller and publishes its file and unit. Without
    that confirmation the module waits for the withdrawal and returns
    C(host-firewall-failed) with C(ssh-admission).
  - Returns closed reasons only.
  - C(host-firewall-foreign) a service file of that name is not owned; C(detail)
    names the service and nothing was changed.
  - C(host-firewall-no-interface) the service has no interface;
    C(detail) names the service and nothing was changed.
  - C(host-firewall-inactive) firewalld is not running.
  - C(host-firewall-failed) a tool, the reload, a zone change, a file write or the
    machine's addresses failed, C(tooling), C(reload), C(zone), C(write) or C(address);
    or a restriction was not read back, firewalld has no policies or names an SSH port,
    C(restriction), C(policies) or C(ssh-port).
  - C(transport) the session failed.
options:
  operation:
    description: What the worker does.
    type: str
    required: true
    choices:
      - apply
      - inspect
      - remove
  address:
    description: The installed machine's address.
    type: str
    required: true
  user:
    description: The fleet account on the installed machine.
    type: str
    required: true
  identity:
    description: The lent fleet private key file.
    type: path
    required: true
  ssh_config:
    description: The reduced placement-host policy configuration file the role wrote.
    type: path
    required: true
  known_hosts:
    description: The pinned known_hosts file the role wrote.
    type: path
    required: true
  host_key_algorithms:
    description: The host-key algorithms the pinned key is accepted under.
    type: str
    required: true
  policy_host_key_algorithms:
    description: The host-key algorithms the placement host's SSH policy permits.
    type: str
    required: true
  mark:
    description: The ownership mark inside every service file's description, printable ASCII without markup characters, at most 256 bytes.
    type: str
    required: true
  services:
    description: The services, from 1 to 64, in request order.
    type: list
    elements: dict
    required: true
    suboptions:
      name:
        description: The firewalld service name.
        type: str
        required: true
      networks:
        description:
          - The CIDR networks the service is served on, from 1 to 16.
          - The first is the virtual address as a single-host prefix and selects the interfaces whose network contains it.
          - The later ones select interfaces only when none does.
        type: list
        elements: str
        required: true
      addresses:
        description: Exact listener addresses or hostnames, used instead of networks.
        type: list
        elements: str
        required: false
      content:
        description: The exact bytes of the service file, ASCII starting with an XML declaration, at most 16384 bytes.
        type: str
        required: true
  restrictions:
    description: The listener source restrictions, at most 64, in request order.
    type: list
    elements: dict
    default: []
    suboptions:
      name:
        description: The derived restriction name, C(bw-) and 12 hexadecimal digits.
        type: str
        required: true
      policy:
        description: The exact bytes of its firewalld policy file.
        type: str
        required: true
      ipv4:
        description: The exact bytes of its IPv4 ipset file.
        type: str
        required: true
      ipv6:
        description: The exact bytes of its IPv6 ipset file.
        type: str
        required: true
  ssh_sources:
    description: Canonical source prefixes for the SSH ingress filter.
    type: list
    elements: str
    default: []
  timeout:
    description: Seconds the whole session may take, from 1 to 900.
    type: int
    default: 300
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Realize the host firewall services on the installed machine
  bootwright.core.managedos_firewall:
    operation: apply
    address: 192.0.2.10
    user: fleet
    identity: "{{ scratch }}/identity"
    ssh_config: "{{ scratch }}/ssh_config"
    known_hosts: "{{ scratch }}/known_hosts"
    host_key_algorithms: ssh-ed25519
    policy_host_key_algorithms: ssh-ed25519,ecdsa-sha2-nistp256
    mark: owner context=lab block=os-firewall-ceph-01 apply=op-0123
    services:
      - name: lab-ceph-ingress-rgw
        networks:
          - 192.0.2.60/32
          - 192.0.2.0/24
        content: "<?xml version=\"1.0\" encoding=\"utf-8\"?>..."
"""

RETURN = r"""
ok:
  description: Whether the worker answered with a result rather than a refusal.
  returned: always
  type: bool
reason:
  description: The closed refusal reason.
  returned: when ok is false
  type: str
  choices:
    - host-firewall-foreign
    - host-firewall-no-interface
    - host-firewall-inactive
    - host-firewall-failed
    - transport
cause:
  description: The closed cause of host-firewall-failed or a transport refusal.
  returned: when the reason has one
  type: str
  choices:
    - tooling
    - reload
    - zone
    - write
    - address
    - timeout
    - session
    - host-key
    - exit
    - answer
    - unreachable
    - ssh-admission
    - restriction
    - policies
    - ssh-port
detail:
  description: The service name of a foreign or interfaceless service; or fixed text naming a refused session check.
  returned: for host-firewall-foreign, host-firewall-no-interface and a refused session
  type: str
evidence:
  description: The services as the machine holds them after the operation.
  returned: when ok is true
  type: dict
  contains:
    services:
      description:
        - One entry per requested service in request order, each with C(name), C(state) (C(owned), C(absent) or C(foreign)),
          C(digest) of the file on disk, C(covered), and C(memberships) of C(interface) and C(zone) sorted by zone and interface.
      type: list
      elements: dict
    restrictions:
      description: With restrictions, one C(name) and C(state) (C(ready), C(pending), C(drifted) or C(absent)) per restriction in request order.
      type: list
      elements: dict
"""

import inspect
import json
import time

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker, managedos_guest_ssh, remote_command
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

MAX_TIMEOUT = 900
REMOVE_READY_SECONDS = 120
REMOVE_PROBE_SECONDS = 12
REMOVE_PROBE_INTERVAL = 2


class ArgumentError(ValueError):
    """An argument the module refuses; its text names the option, never a value."""


def worker_source():
    return inspect.getsource(worker) + "\nraise SystemExit(main())\n"


def check_service(service):
    if isinstance(service, dict) and service.get("addresses") is None:
        service = {key: value for key, value in service.items() if key != "addresses"}
    if not isinstance(service, dict) or not worker.SERVICE_KEYS <= set(service) <= worker.SERVICE_KEYS | {"addresses"}:
        raise ArgumentError("a service is not a name, networks and content")
    if not worker.valid_name(service["name"]):
        raise ArgumentError("a service name is not a firewalld service name")
    if not (worker.valid_addresses(service["addresses"]) and not service["networks"] if "addresses" in service else worker.valid_networks(service["networks"])):
        raise ArgumentError("a service has no network or a network is not a CIDR with its host bits clear")
    if not worker.valid_content(service["content"]):
        raise ArgumentError("a service file is not ASCII XML of at most %d bytes" % worker.MAX_CONTENT)


def check_arguments(params):
    if not worker.valid_mark(params["mark"]):
        raise ArgumentError("mark is not printable ASCII without markup characters of at most 256 bytes")
    services = params["services"]
    sources = params.get("ssh_sources", [])
    restrictions = params.get("restrictions") or []
    if sources and not worker.valid_ssh_sources(sources):
        raise ArgumentError("invalid SSH source prefixes")
    if not worker.valid_restrictions(restrictions, params["mark"]):
        raise ArgumentError("a restriction is not a derived name and three marked files")
    if not isinstance(services, list) or len(services) > worker.MAX_SERVICES or not (services or sources or restrictions):
        raise ArgumentError("services is not from 1 to 64 services")
    for service in services:
        check_service(service)
    if len({service["name"] for service in services}) != len(services):
        raise ArgumentError("a service name is repeated")
    if type(params["timeout"]) is not int or not 1 <= params["timeout"] <= MAX_TIMEOUT:  # pylint: disable=unidiomatic-typecheck
        raise ArgumentError("timeout is not between 1 and 900 seconds")


def refusal(reason, cause=None, detail=None):
    outcome = {"changed": False, "ok": False, "reason": reason}
    if cause is not None:
        outcome["cause"] = cause
    if detail is not None:
        outcome["detail"] = detail
    return outcome


def valid_result(operation, names, value, restricted=None):
    keys = {"changed", "services"}
    if not isinstance(value, dict) or not keys <= set(value) <= keys | {"sshPolicy", "restrictions"}:
        return False
    if ("restrictions" in value) != (restricted is not None):
        return False
    if restricted is not None and not worker.valid_restriction_evidence(value["restrictions"], restricted):
        return False
    if type(value["changed"]) is not bool:  # pylint: disable=unidiomatic-typecheck
        return False
    if "sshPolicy" in value and value["sshPolicy"] not in worker.SSH_STATES:
        return False
    return (operation != "inspect" or value["changed"] is False) and worker.valid_evidence(value["services"], names)


def valid_refusal(value, names):
    if not {"ok", "reason"} <= set(value) <= {"ok", "reason", "cause", "detail"} or value["reason"] not in worker.REASONS:
        return False
    causes = worker.CAUSES.get(value["reason"], ())
    if ("cause" in value) != bool(causes) or ("cause" in value and value["cause"] not in causes):
        return False
    if "detail" in value:
        return value["reason"] in worker.DETAILED and value["detail"] in names
    return value["reason"] not in worker.DETAILED


def parse_answer(operation, names, stdout, restricted=None):
    """The worker's one closed answer, or None."""
    if not isinstance(stdout, bytes) or b"\n" in stdout.rstrip(b"\n"):
        return None
    try:
        value = json.loads(stdout.decode("utf-8"))
    except (ValueError, UnicodeError):
        return None
    if not isinstance(value, dict) or type(value.get("ok")) is not bool:  # pylint: disable=unidiomatic-typecheck
        return None
    if value["ok"]:
        return value if set(value) == {"ok", "result"} and valid_result(operation, names, value["result"], restricted) else None
    return value if valid_refusal(value, names) else None


def transport_refusal(outcome):
    if outcome.timed_out:
        return refusal("transport", "timeout")
    if outcome.cause is not None:
        return refusal("transport", outcome.cause)
    if outcome.code == 255:
        return refusal("transport", "host-key" if outcome.host_key else "unreachable")
    if outcome.code != 0:
        return refusal("transport", "exit")
    return None


def interpret(operation, names, outcome, restricted=None):
    problem = transport_refusal(outcome)
    if problem is not None:
        return problem
    value = parse_answer(operation, names, outcome.stdout, restricted)
    if value is None:
        return refusal("transport", "answer")
    if value["ok"]:
        evidence = {"services": value["result"]["services"]}
        for key in ("sshPolicy", "restrictions"):
            if key in value["result"]:
                evidence[key] = value["result"][key]
        return {"changed": value["result"]["changed"], "evidence": evidence, "ok": True}
    if value["reason"] == "transport":
        return refusal("transport", "answer")
    return refusal(value["reason"], value.get("cause"), value.get("detail"))


def await_remove_session(argv, timeout, run, now, sleep):
    """Before a mutating removal, wait on the same pinned SSH destination with a fixed no-op."""
    started = now()
    deadline = started + min(REMOVE_READY_SECONDS, timeout / 2)
    probe = managedos_guest_ssh.readiness_argv(argv)
    refused = refusal("transport", "timeout")
    while (remaining := deadline - now()) > 0:
        outcome = run(probe, b"", min(REMOVE_PROBE_SECONDS, remaining))
        refused = transport_refusal(outcome)
        if refused is None:
            if outcome.stdout != b"":
                return 0, refusal("transport", "answer")
            remaining = started + timeout - now()
            return (remaining, None) if remaining > 0 else (0, refusal("transport", "timeout"))
        if refused["cause"] == "unreachable" and outcome.auth_rejected:
            return 0, refusal("transport", "authentication")
        if refused["cause"] not in ("unreachable", "timeout"):
            break
        remaining = deadline - now()
        if remaining > 0:
            sleep(min(REMOVE_PROBE_INTERVAL, remaining))
    return 0, refused


def execute(params, run=managedos_guest_ssh.run, now=time.monotonic, sleep=time.sleep):
    """The module result; only the operation, the mark and the services reach the worker.

    An apply with SSH sources loads only the new chain under the worker's armed
    withdrawal; a second, fresh session proves the policy from this controller
    and publishes it. Without that confirmation the result waits until the
    withdrawal has put the earlier chain back, then refuses ssh-admission."""
    check_arguments(params)
    names = [service["name"] for service in params["services"]]
    services = [dict({key: value for key, value in service.items() if key != "addresses" or value is not None}, networks=list(service["networks"] or []))
                for service in params["services"]]
    payload = {"mark": params["mark"], "operation": params["operation"], "services": services}
    restricted = [restriction["name"] for restriction in params.get("restrictions") or []] or None
    if restricted:
        payload["restrictions"] = [dict(restriction) for restriction in params["restrictions"]]
    sources = params.get("ssh_sources", [])
    if sources:
        payload["sshSources"] = sources
        if params["operation"] == "apply":
            payload["confirm"] = True
    remote_argv = remote_command.fixed_worker_argv(worker_source())
    try:
        argv = managedos_guest_ssh.guest_argv(
            ssh_config=params["ssh_config"], known_hosts=params["known_hosts"],
            host_key_algorithms=params["host_key_algorithms"], policy_host_key_algorithms=params["policy_host_key_algorithms"],
            identity=params["identity"], user=params["user"], address=params["address"], remote_argv=remote_argv)
    except managedos_guest_ssh.SessionError as error:
        return refusal("transport", "session", str(error))
    timeout = params["timeout"]
    if params["operation"] == "remove":
        timeout, refused = await_remove_session(argv, timeout, run, now, sleep)
        if refused is not None:
            return refused
    arming = bool(sources) and params["operation"] == "apply"
    armed = now()

    def withdrawn():
        """Wait until any withdrawal this apply armed has fired: from before the call that may have armed it."""
        remaining = armed + worker.WITHDRAW_SECONDS + worker.WITHDRAW_MARGIN - now()
        if remaining > 0:
            sleep(remaining)

    outcome = interpret(params["operation"], names, run(argv, canonical(payload), timeout), restricted)
    if not arming:
        if outcome["ok"] and outcome["evidence"].get("sshPolicy") == "pending":
            return refusal("transport", "answer")
        return outcome
    if not outcome["ok"]:
        # A lost answer may hide a loaded candidate under its armed withdrawal.
        withdrawn()
        return outcome
    inspection = canonical(dict({key: value for key, value in payload.items() if key != "confirm"}, operation="inspect"))
    if outcome["evidence"].get("sshPolicy") != "pending":
        verified = interpret("inspect", names, run(argv, inspection, params["timeout"]), restricted)
        if verified["ok"] and verified["evidence"].get("sshPolicy") == "ready":
            return outcome
        return refusal("host-firewall-failed", "ssh-admission")
    confirmation = canonical(dict({key: value for key, value in payload.items() if key != "confirm"}, operation="confirm"))
    verified = interpret("confirm", names, run(argv, confirmation, min(params["timeout"], worker.WITHDRAW_SECONDS)), restricted)
    if not (verified["ok"] and verified["evidence"].get("sshPolicy") == "ready"):
        withdrawn()
        if verified.get("reason") != "transport":
            return refusal("host-firewall-failed", "ssh-admission")
        # The confirmation's answer was lost: only a later reading proves whether it published.
        verified = interpret("inspect", names, run(argv, inspection, params["timeout"]), restricted)
        if not (verified["ok"] and verified["evidence"].get("sshPolicy") == "ready"):
            return refusal("host-firewall-failed", "ssh-admission")
    outcome["evidence"]["sshPolicy"] = "ready"
    return outcome


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "inspect", "remove"]},
            "address": {"type": "str", "required": True},
            "user": {"type": "str", "required": True},
            "identity": {"type": "path", "required": True},
            "ssh_config": {"type": "path", "required": True},
            "known_hosts": {"type": "path", "required": True},
            "host_key_algorithms": {"type": "str", "required": True, "no_log": False},
            "policy_host_key_algorithms": {"type": "str", "required": True, "no_log": False},
            "mark": {"type": "str", "required": True, "no_log": False},
            "services": {"type": "list", "elements": "dict", "required": True, "options": {
                "name": {"type": "str", "required": True},
                "networks": {"type": "list", "elements": "str", "required": True},
                "content": {"type": "str", "required": True},
                "addresses": {"type": "list", "elements": "str"},
            }},
            "restrictions": {"type": "list", "elements": "dict", "default": [], "options": {
                "name": {"type": "str", "required": True},
                "policy": {"type": "str", "required": True},
                "ipv4": {"type": "str", "required": True},
                "ipv6": {"type": "str", "required": True},
            }},
            "ssh_sources": {"type": "list", "elements": "str", "default": []},
            "timeout": {"type": "int", "default": 300},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "inspect":
        module.fail_json(msg="check mode permits only guest firewall inspection")
    try:
        outcome = execute(module.params)
    except ArgumentError as error:
        module.fail_json(msg=str(error))
    module.exit_json(**outcome)


if __name__ == "__main__":
    main()
