#!/usr/bin/python
"""Run the shared firewall worker directly on an explicitly managed host."""
from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_host_firewall
short_description: Prepare an explicitly managed host firewall and its owned services
version_added: "0.1.0"
description:
  - Runs the shared host firewall worker on the selected lifecycle placement.
  - Apply enables and starts firewalld. Removal retains daemon enablement.
  - Refuses a reload that would discard unrelated runtime configuration.
  - Before starting firewalld locally, proves that every zone a connected
    interface uses admits every port a running sshd listens on.
  - On a remote placement, starts firewalld and loads an SSH source policy only under a timer that withdraws them; confirm,
    run from a fresh session, stops the timer, proves the withdrawal never ran, confirms the SSH source policy and only
    then enables firewalld; otherwise the timer puts the found state back.
  - A refusal after this operation started firewalld, or of a confirmation that held its start, stops firewalld itself
    before it answers.
  - With C(restrictions), apply writes each listener source restriction's marked firewalld policy and ipsets after the same
    ownership proof as a service, refuses one that names a port sshd listens on, reloads and reads them back from firewalld;
    remove deletes only marked files; a firewalld policy of that drop shape off the SSH ports never blocks a local or remote start.
  - For the daemon preparation, packages records the state found before installing missing firewalld and nftables packages.
    The transaction uses only repositories with package signature checking enabled and verifies every payload against the
    host's existing RPM trust. An apply, or the
    confirmation of a remote start, settles it with the values it left. release marks the record released and reports
    those values without changing a setting; read reports the record without writing it.
options:
  operation:
    description: The selected operation.
    type: str
    required: true
    choices:
      - apply
      - inspect
      - remove
      - confirm
      - record
      - packages
      - release
      - read
  mark:
    description: The frozen operation's ownership mark.
    type: str
    required: true
  services:
    description: The bounded services rendered by the caller.
    type: list
    elements: dict
    required: true
  restrictions:
    description: The listener source restrictions, each with its C(name) and the exact bytes of its C(policy) and C(ipv4) and C(ipv6) ipsets.
    type: list
    elements: dict
    default: []
  ssh_address:
    description: The address of this placement's SSH connection, empty for local execution.
    type: str
    default: ''
  ssh_sources:
    description: Canonical source prefixes for the SSH ingress filter.
    type: list
    elements: str
    default: []
  ssh_port:
    description: The SSH port which must remain admitted before starting a remote firewall.
    type: int
    default: 0
  firewalld_armed:
    description: For confirm, whether the apply started firewalld under its withdrawal timer.
    type: bool
    default: false
  ssh_pending:
    description: For confirm, whether the apply loaded the SSH source policy under its withdrawal timer.
    type: bool
    default: false
  read_packages:
    description: During daemon preparation inspection, read the two installed package versions and signer key IDs.
    type: bool
    default: false
  stamp:
    description: For the daemon preparation, the context name, ownership identity and original apply operation its provided-host record carries.
    type: dict
  block:
    description: For the daemon preparation, the block its provided-host record is keyed by.
    type: str
    default: ''
  request:
    description: For the daemon preparation, the frozen request digest its provided-host record names.
    type: str
    default: ''
  rollback:
    description: For record or packages, whether the operator's rollback authorization adopts another apply's record or moves an unreadable one aside.
    type: bool
    default: false
  destroy:
    description: For release, the destroy operation that releases the record.
    type: str
    default: ''
author:
  - Bootwright contributors (@crmarques)
"""
EXAMPLES = r"""
- name: Prepare the selected host's firewall
  bootwright.core.managedos_host_firewall:
    operation: apply
    mark: owner context=lab block=os-firewall-controller apply=op-0123
    services: []
"""
RETURN = r"""
ok:
  description: Whether the operation answered successfully.
  returned: always
  type: bool
ready:
  description: Whether firewalld is enabled and answering.
  returned: on success
  type: bool
armed:
  description: For apply, whether firewalld started and whether the SSH source policy loaded under a withdrawal timer a confirm must stop.
  returned: on success
  type: dict
evidence:
  description: The shared worker's bounded service evidence and, with restrictions, each restriction's state.
  returned: on success
  type: dict
reason:
  description: The shared worker's closed refusal reason.
  returned: on refusal
  type: str
cause:
  description: The closed cause of a failed host operation.
  returned: on refusal
  type: str
detail:
  description: The service name of an ownership or interface refusal.
  returned: on refusal
  type: str
recorded:
  description: For the daemon preparation, whether the host holds this apply's provided-host record.
  returned: on record, apply and confirm of the daemon preparation
  type: bool
state:
  description: For release and read, whether the record is released, held or absent.
  returned: on release and read
  type: str
settings:
  description: For release and read, the record's settings with the values found before the first change and the values left.
  returned: on release and read
  type: list
"""

import re

from ansible.module_utils.basic import AnsibleModule
from ansible.module_utils.common.respawn import has_respawned, probe_interpreters_for_module, respawn_module
from ansible_collections.bootwright.core.plugins.module_utils import host_lock, host_packages, managedos_firewall_packages, provided_ledger
from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker

SYSTEMCTL = "/usr/bin/systemctl"
OFFLINE = "/usr/bin/firewall-offline-cmd"
NMCLI = "/usr/bin/nmcli"
SSHD = "/usr/sbin/sshd"
FIREWALLD = "firewalld.service"
START_WITHDRAW = "bw-firewalld-start-withdraw"
START_TIMER = START_WITHDRAW + ".timer"
START_SERVICE = START_WITHDRAW + ".service"
LEDGER_DIRECTORY = provided_ledger.DIRECTORY
LOCK_ROOT = host_lock.ROOT
LEDGER_OWNER = 0
ZONE_HEADER = re.compile(worker.ZONE.pattern + r"(?: \((?:default|active)(?:, (?:default|active))?\))?")


RESTRICTION_RULE = re.compile(r'rule family="ipv[46]" source NOT ipset="bw-[0-9a-f]{12}-[46]" port port="([0-9]{1,5})" protocol="(?:tcp|udp)" drop')


def harmless_offline_policy(guest, name, ports=()):
    """A policy that cannot override an SSH grant: empty, IPv6 ICMP accepts, or source restrictions that drop no SSH port."""
    if not worker.ZONE.fullmatch(name):
        return False
    code, output = guest.run([OFFLINE, "--info-policy=" + name])
    if code != 0:
        return False
    fields = {}
    known = {"disable", "priority", "target", "ingress-zones", "egress-zones", "services", "ports", "protocols",
             "masquerade", "forward-ports", "source-ports", "icmp-blocks", "rich rules"}
    for line in output.decode("ascii").splitlines()[1:]:
        stripped = line.strip()
        if stripped.startswith("rule "):
            restricted = RESTRICTION_RULE.fullmatch(stripped)
            if restricted and int(restricted[1]) not in ports:
                continue
            if not re.fullmatch(r'rule family="ipv6" icmp-type name="[a-z0-9-]+" accept', stripped):
                return False
            continue
        key, separator, value = stripped.partition(":")
        if not separator or key not in known or key in fields:
            return False
        fields[key] = value.strip()
    return (fields.get("target") == "CONTINUE" and fields.get("masquerade") == "no"
            and all(key in fields and fields[key] == "" for key in
                    ("services", "ports", "protocols", "forward-ports", "source-ports", "icmp-blocks", "rich rules")))


def offline_ssh_shape(guest, carrying, interfaces, ports=(22,)):
    """A source anywhere, an SSH interface bound to another zone, or a rich rule where SSH arrives overrides a grant."""
    code, output = guest.run([OFFLINE, "--list-all-zones"])
    if code != 0:
        raise worker.failed("ssh-admission")
    try:
        lines = output.decode("ascii").splitlines()
    except UnicodeError:
        raise worker.failed("ssh-admission") from None
    zone, rich = None, False
    for line in lines:
        stripped = line.strip()
        if not stripped:
            zone, rich = None, False
            continue
        if not line[0].isspace():
            if not ZONE_HEADER.fullmatch(line):
                raise worker.failed("ssh-admission")
            zone, rich = line.split(" ", 1)[0], False
            continue
        if rich:
            if zone in carrying or not stripped.startswith("rule "):
                raise worker.failed("ssh-admission")
            continue
        # firewalld prints each rich rule on its own indented line after the
        # field, and a rule may itself contain a colon.
        key, separator, value = stripped.partition(":")
        bound = key == "interfaces" and zone not in carrying and bool(set(value.split()) & interfaces)
        if zone is None or not separator or bound or (key == "sources" and value.strip()) or (
                key == "rich rules" and value.strip() and zone in carrying):
            raise worker.failed("ssh-admission")
        rich = key == "rich rules"
    for flag in ("--get-all-rules", "--get-all-passthroughs", "--get-all-chains"):
        code, output = guest.run([OFFLINE, "--direct", flag])
        if code != 0 or output.strip():
            raise worker.failed("ssh-admission")
    code, output = guest.run([OFFLINE, "--get-policies"])
    if code != 0:
        raise worker.failed("ssh-admission")
    names = output.decode("ascii").split()
    if len(names) > 64 or not all(harmless_offline_policy(guest, name, ports) for name in names):
        raise worker.failed("ssh-admission")


def service_ssh_port(guest, port):
    code, output = guest.run([OFFLINE, "--info-service=ssh"])
    if code != 0:
        return False
    fields = {}
    for line in output.decode("ascii").splitlines()[1:]:
        key, separator, value = line.strip().partition(":")
        if not separator or key in fields:
            return False
        fields[key] = value.strip()
    if fields.get("destination") or fields.get("includes") or "ports" not in fields:
        return False
    return "%d/tcp" % port in fields["ports"].split()


def zone_of(guest, interface):
    """The firewalld zone an interface's NetworkManager connection configures."""
    code, output = guest.run([NMCLI, "--get-values", "GENERAL.CONNECTION", "device", "show", interface])
    connection = output.decode("utf-8").strip() if code == 0 else ""
    if not connection or "\n" in connection or len(connection) > 256:
        raise worker.failed("ssh-admission")
    code, output = guest.run([NMCLI, "--get-values", "connection.zone", "connection", "show", connection])
    if code != 0:
        raise worker.failed("ssh-admission")
    zone = output.strip()
    if not zone and shared(guest, connection):
        zone = b"nm-shared"
    if not zone:
        code, zone = guest.run([OFFLINE, "--get-default-zone"])
        if code != 0:
            raise worker.failed("ssh-admission")
    return worker.token(zone, worker.ZONE)


def shared(guest, connection):
    """NetworkManager puts a sharing connection that names no zone in nm-shared."""
    for field in ("ipv4.method", "ipv6.method"):
        code, output = guest.run([NMCLI, "--get-values", field, "connection", "show", connection])
        if code != 0:
            raise worker.failed("ssh-admission")
        if output.strip() == b"shared":
            return True
    return False


def admits(guest, zone, port):
    code, _output = guest.run([OFFLINE, "--zone=" + zone, "--query-port=%d/tcp" % port])
    if code == 0:
        return True
    if port == 22:
        code, _output = guest.run([OFFLINE, "--zone=" + zone, "--query-service=ssh"])
        return code == 0 and service_ssh_port(guest, port)
    return False


def ssh_admitted(guest, address, port):
    """Before remote startup, prove SSH in the interface's configured NM zone."""
    found = guest.addresses()
    interfaces, complete = guest.service_interfaces({"addresses": [address]}, found)
    if not complete:
        raise worker.failed("ssh-admission")
    zone = zone_of(guest, interfaces[0])
    offline_ssh_shape(guest, {zone}, {interfaces[0]}, (port,))
    if not admits(guest, zone, port):
        raise worker.failed("ssh-admission")


def listening_ports(guest):
    """The ports a running sshd listens on, as its effective configuration says."""
    code, _output = guest.run([SYSTEMCTL, "is-active", "sshd.service"])
    if code != 0:
        return []
    code, output = guest.run([SSHD, "-T"])
    if code != 0:
        raise worker.failed("ssh-admission")
    ports = set()
    for line in output.decode("ascii", "replace").splitlines():
        key, _separator, value = line.partition(" ")
        if key == "port":
            if not value.strip().isdigit() or not 0 < int(value) < 65536:
                raise worker.failed("ssh-admission")
            ports.add(int(value))
    if not ports:
        raise worker.failed("ssh-admission")
    return sorted(ports)


def local_ssh_admitted(guest):
    """Before a local startup, prove every port sshd listens on in every zone a connected interface uses."""
    ports = listening_ports(guest)
    if not ports:
        return
    code, output = guest.run([NMCLI, "--get-values", "DEVICE,STATE", "device"])
    if code != 0:
        raise worker.failed("ssh-admission")
    devices = []
    for line in output.decode("utf-8", "replace").splitlines():
        device, _separator, state = line.rpartition(":")
        if state == "connected" and device and device != "lo":
            devices.append(device)
    if not devices:
        raise worker.failed("ssh-admission")
    zones = {zone_of(guest, device) for device in devices}
    offline_ssh_shape(guest, zones, set(devices), ports)
    for zone in sorted(zones):
        if not all(admits(guest, zone, port) for port in ports):
            raise worker.failed("ssh-admission")


def withdraw_start(guest):
    """Before a remote apply, put back a firewalld start no fresh session confirmed, then clear its timer."""
    if guest.run([SYSTEMCTL, "is-active", START_TIMER])[0] == 0 and guest.run([SYSTEMCTL, "stop", FIREWALLD])[0] != 0:
        raise worker.failed("enable")
    guest.run([SYSTEMCTL, "stop", START_TIMER, START_SERVICE])
    guest.run([SYSTEMCTL, "reset-failed", START_TIMER, START_SERVICE])


def arm_start(guest):
    """Start firewalld without enabling it, after a timer that stops it again unless a fresh session confirms the start."""
    code, _output = guest.run([worker.SYSTEMD_RUN, "--unit=" + START_WITHDRAW, "--collect", "--on-active=" + str(worker.WITHDRAW_SECONDS),
                               "--timer-property=AccuracySec=1s", SYSTEMCTL, "stop", FIREWALLD])
    if code != 0:
        raise worker.failed("enable")
    if guest.run([SYSTEMCTL, "start", FIREWALLD])[0] != 0:
        if guest.run([SYSTEMCTL, "stop", FIREWALLD])[0] == 0:
            guest.run([SYSTEMCTL, "stop", START_TIMER])
        raise worker.failed("enable")


def running(guest):
    code, output = guest.command("--state")
    return code == 0 and output.strip() == b"running"


def enabled(guest):
    code, output = guest.run([SYSTEMCTL, "is-enabled", FIREWALLD])
    return code == 0 and output.strip() == b"enabled"


def hold_start(guest):
    """From a fresh session: stop the withdrawal and prove it never ran and firewalld still runs; else stop firewalld first.

    Enabling waits for the SSH confirmation, so a confirmation that refuses leaves nothing enabled."""
    guest.run([SYSTEMCTL, "stop", START_TIMER, START_SERVICE])
    code, started = guest.run([SYSTEMCTL, "show", "--property=ExecMainStartTimestampMonotonic", START_SERVICE])
    if (guest.run([SYSTEMCTL, "is-active", START_TIMER])[0] == 0 or code != 0
            or started.strip() != b"ExecMainStartTimestampMonotonic=0" or not running(guest)):
        guest.run([SYSTEMCTL, "stop", FIREWALLD])
        raise worker.failed("ssh-admission")


def keep_start(guest):
    """After the SSH confirmation: enable firewalld and prove it runs enabled; else stop it and undo this enablement."""
    before = enabled(guest)
    if guest.run([SYSTEMCTL, "enable", FIREWALLD])[0] == 0 and running(guest) and enabled(guest):
        return
    guest.run([SYSTEMCTL, "stop", FIREWALLD])
    if not before:
        guest.run([SYSTEMCTL, "disable", FIREWALLD])
    raise worker.failed("enable")


def withdraw_armed(guest):
    """Put back a start this apply armed, inline, before a refusal: stop firewalld, and only then its withdrawal timer."""
    if guest.run([SYSTEMCTL, "stop", FIREWALLD])[0] == 0:
        guest.run([SYSTEMCTL, "stop", START_TIMER, START_SERVICE])


def prepare(guest, params):
    """Start and enable firewalld when it is not; a remote start runs armed and returns True as its second value."""
    remote = bool(params["ssh_port"])
    if remote:
        withdraw_start(guest)
    active, kept = running(guest), enabled(guest)
    if not active:
        for unit in ("nftables.service", "iptables.service", "ip6tables.service", "ufw.service"):
            state, _output = guest.run([SYSTEMCTL, "is-active", unit])
            if state == 0:
                raise worker.failed("enable")
    changed = not active or not kept
    if changed and remote:
        ssh_admitted(guest, params["ssh_address"], params["ssh_port"])
    elif changed:
        local_ssh_admitted(guest)
    if changed and remote and not active:
        arm_start(guest)
        return True, True
    if changed:
        code, _output = guest.run([SYSTEMCTL, "enable", "--now", FIREWALLD])
        if code != 0:
            raise worker.failed("enable")
    return changed, False


def found(guest):
    """The daemon state the record keeps: each package, and firewalld's enablement and activity, read without firewall-cmd."""
    settings = {name: ("package", guest.run([managedos_firewall_packages.RPM, "-q", name])[0] == 0)
                for name in managedos_firewall_packages.PACKAGES}
    settings["firewalld.enabled"] = ("unit", enabled(guest))
    settings["firewalld.active"] = ("unit", guest.run([SYSTEMCTL, "is-active", FIREWALLD])[0] == 0)
    return settings


def ledger_of(params):
    return provided_ledger.Ledger("firewall", params["stamp"], params["block"], params["request"], params["rollback"],
                                  LEDGER_DIRECTORY, LOCK_ROOT, LEDGER_OWNER)


def record(guest, params, install=False):
    """Before the package install: write the record of the state found when this preparation would change it."""
    with ledger_of(params) as ledger:
        settings = found(guest)
        if ledger.own is None and (not all(value for _kind, value in settings.values()) or ledger.foreign):
            ledger.begin(settings, {})
        changed = managedos_firewall_packages.ensure(guest.run) if install else False
        return {"changed": changed, "ok": True, "recorded": ledger.own is not None}


def settle(guest, params):
    """After the daemon is kept: mark an outstanding record applied with the values this preparation left."""
    with ledger_of(params) as ledger:
        if ledger.own is not None and ledger.own["state"] == "pending":
            ledger.settle({key: value for key, (_kind, value) in found(guest).items()})
        return ledger.own is not None


def released(params):
    """Release, or with no destroy only read, the record; no setting on the host changes."""
    try:
        answer = provided_ledger.release("firewall", params["stamp"], params["block"], params["destroy"],
                                         LEDGER_DIRECTORY, LOCK_ROOT, LEDGER_OWNER)
    except ValueError:
        raise ValueError("invalid host firewall request") from None
    state = "released" if answer["released"] else "held" if answer["held"] else "absent"
    return {"changed": False, "ok": True, "state": state, "settings": answer["settings"]}


def ledgered(params):
    """The daemon preparation of a provided host keeps a record: it carries a stamp and a block, and no service."""
    stamp = params.get("stamp")
    if stamp is None:
        return None
    if not isinstance(stamp, dict) or params["services"] or params.get("ssh_sources") or params.get("restrictions"):
        raise ValueError("invalid host firewall request")
    try:
        stamped = provided_ledger.stamp_of(stamp.get("context"), stamp.get("ownership"), stamp.get("operation"))
    except ValueError:
        raise ValueError("invalid host firewall request") from None
    if not isinstance(params["block"], str) or not provided_ledger.BLOCK.fullmatch(params["block"]):
        raise ValueError("invalid host firewall request")
    return dict(params, stamp=stamped)


def ledger_operation(params, guest):
    operation = params["operation"]
    if operation == "record":
        return record(guest, params)
    if operation == "packages":
        holder = provided_ledger.named(params["stamp"])[:host_lock.HOLDER_BOUND]
        try:
            lock = host_lock.hold(host_packages.LOCK, holder, root=LOCK_ROOT)
        except host_lock.Busy as busy:
            raise provided_ledger.Refused("firewall-record-busy", provided_ledger.holder_of(busy)) from None
        except (host_lock.Unsafe, OSError):
            raise provided_ledger.Refused("firewall-record-unknown", "lock") from None
        try:
            return record(guest, params, install=True)
        finally:
            host_lock.release(lock)
    if (operation == "release") != bool(params["destroy"]):
        raise ValueError("invalid host firewall request")
    return released(params)


def execute(params, guest=None):
    guest = guest if guest is not None else worker.Guest(preserve_runtime=True)
    restrictions = params.get("restrictions") or []
    if not worker.valid_mark(params["mark"]) or not worker.valid_services(params["services"]) or not worker.valid_restrictions(restrictions, params["mark"]):
        raise ValueError("invalid host firewall request")
    stamped = ledgered(params)
    if params["operation"] in ("record", "packages", "release", "read"):
        if stamped is None:
            raise ValueError("invalid host firewall request")
        try:
            return ledger_operation(stamped, guest)
        except worker.Refused as refused:
            return dict(worker.refusal(refused), changed=False)
        except provided_ledger.Refused as refused:
            return {"changed": False, "ok": False, "reason": refused.reason, "detail": refused.detail or ""}
    operation, remote = params["operation"], bool(params["ssh_port"])
    reading_packages = params.get("read_packages", False)
    if reading_packages and (operation != "inspect" or params["services"] or restrictions or params.get("ssh_sources")):
        raise ValueError("a firewall package observation belongs to daemon preparation")
    if operation == "confirm" and not remote:
        raise ValueError("a confirmation runs only over a remote placement")
    payload = {"operation": operation, "mark": params["mark"], "services": params["services"]}
    if restrictions:
        payload["restrictions"] = restrictions
    sources = params.get("ssh_sources", [])
    if sources:
        if not worker.valid_ssh_sources(sources):
            raise ValueError("invalid SSH source prefixes")
        payload["sshSources"] = sources
        if operation == "apply" and remote:
            payload["confirm"] = True
    try:
        changed, started = False, False
        packages = None
        if reading_packages or stamped is not None and operation == "apply":
            packages = managedos_firewall_packages.installed(guest.run)
            if not reading_packages and len(packages) != len(managedos_firewall_packages.PACKAGES):
                raise worker.failed("package-proof")
        if operation == "apply":
            for service in params["services"]:
                if guest.ownership(service["name"], params["mark"])[0] == "foreign":
                    raise worker.Refused("host-firewall-foreign", detail=service["name"])
            worker.restriction_owned(guest, payload)
            changed, started = prepare(guest, params)
        held = operation == "confirm" and params["firewalld_armed"]
        if held:
            hold_start(guest)
        if operation == "confirm" and not (sources and params["ssh_pending"]):
            payload = dict(payload, operation="inspect")
        try:
            result = worker.converge(guest, payload, remote=remote)
        except worker.Refused:
            if started or held:
                withdraw_armed(guest)
            raise
        if held:
            keep_start(guest)
        ready = enabled(guest)
        evidence = {"services": result["services"]}
        if packages is not None:
            evidence["packages"] = packages
        for key in ("sshPolicy", "restrictions"):
            if key in result:
                evidence[key] = result[key]
        armed = {"firewalld": started, "ssh": result.get("sshPolicy") == "pending"}
        answer = {"changed": changed or result["changed"] or operation == "confirm", "ok": True, "ready": ready, "evidence": evidence, "armed": armed}
        if stamped is not None and operation in ("apply", "confirm"):
            answer["recorded"] = settle(guest, stamped) if not started else True
        return answer
    except worker.Refused as refused:
        return dict(worker.refusal(refused), changed=False)
    except provided_ledger.Refused as refused:
        return {"changed": False, "ok": False, "reason": refused.reason, "detail": refused.detail or ""}


def use_native_package_interpreter():
    if managedos_firewall_packages.native_dnf() is not None or has_respawned():
        return
    interpreters = ("/usr/libexec/platform-python", "/usr/bin/python3")
    for binding in ("dnf", "libdnf5"):
        interpreter = probe_interpreters_for_module(interpreters, binding)
        if interpreter:
            respawn_module(interpreter)


def main():
    module = AnsibleModule(argument_spec={
        "operation": {"type": "str", "required": True, "choices": ["apply", "inspect", "remove", "confirm", "record", "packages", "release", "read"]},
        "mark": {"type": "str", "required": True},
        "services": {"type": "list", "elements": "dict", "required": True},
        "restrictions": {"type": "list", "elements": "dict", "default": []},
        "ssh_address": {"type": "str", "default": ""},
        "ssh_port": {"type": "int", "default": 0},
        "ssh_sources": {"type": "list", "elements": "str", "default": []},
        "firewalld_armed": {"type": "bool", "default": False},
        "ssh_pending": {"type": "bool", "default": False},
        "read_packages": {"type": "bool", "default": False},
        "stamp": {"type": "dict"},
        "block": {"type": "str", "default": ""},
        "request": {"type": "str", "default": ""},
        "rollback": {"type": "bool", "default": False},
        "destroy": {"type": "str", "default": ""},
    }, supports_check_mode=True)
    if module.check_mode and module.params["operation"] not in ("inspect", "read"):
        module.fail_json(msg="check mode permits only host firewall inspection")
    if module.params["operation"] == "packages":
        use_native_package_interpreter()
    try:
        result = execute(module.params)
    except managedos_firewall_packages.TransactionUnknown:
        module.fail_json(msg="the signed firewall package transaction did not prove its outcome")
    except ValueError:
        module.fail_json(msg="invalid host firewall request")
    module.exit_json(**result)


if __name__ == "__main__":
    main()
