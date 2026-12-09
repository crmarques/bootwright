"""Every installed Machine converges to its declared network, and is then proved.

The convergence runs fixed commands on the installed machine over the fleet
connection pinned to the key its identity channel reported: nmstatectl applies
the declaration under a checkpoint NetworkManager rolls back by itself unless
it is committed (nmstatectl(8)), the machine is powered off and its installed
disk booted through the substrate, and the network it starts with is compared
with the declaration. An observation only reads.

Rendering the role's files needs Ansible's controller (DataLoader and Templar),
which ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import pathlib
import re
import shutil
import subprocess
from types import SimpleNamespace

import pytest

from ansible.errors import AnsibleUndefinedVariable
from ansible.template import Templar, trust_as_template

from ansible_collections.bootwright.core.plugins.action import managedos_install_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils.managedos_network import guest_state
from ansible_collections.bootwright.core.plugins.modules.managedos_network_compare import result as compare_network
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER, SKIP, Interpreter, TaskFailed

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda"
ROLES = ROLE.parent
PROTOCOL = "bootwright.core.managedos_install_protocol"
FAIL = "ansible.builtin.fail"
INCLUDE = "ansible.builtin.include_tasks"
GUEST = "managedos_install_anaconda_guest_command"
DIGEST = "0123456789abcdef" * 4
DRIFT = {"object": "interface/bond0", "attribute": "state", "observed": "down", "declared": "up"}
BOOT_ID = "6f1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
CHECKPOINT = "/org/freedesktop/NetworkManager/Checkpoint/7"
EARLIER_CHECKPOINT = "/org/freedesktop/NetworkManager/Checkpoint/6"
SENTINEL = "sentinel-0f6e2a-network-document"
REPLAN = "plan the installation again with this release"
MACHINE = "rhel-01"
ADDRESS = "198.51.100.11"
# The document itself, not the path it is written to.
DOCUMENT_REFERENCE = re.compile(r"network\.document(?!Path)")
DOCUMENT = {"interfaces": [{"name": "bond0", "type": "bond", "state": "up", "description": SENTINEL}]}


# The one restart network convergence shares with the update within the
# release; its tasks are read where network.yml includes them.
SHARED = ("reboot.yml",)


# A request requiring none of the proofs Go freezes in its requires block.
NO_PROOFS = {"fips": False, "registration": False, "rootEncryption": False, "rootWWN": False, "selinux": False, "update": False}


def flattened(name):
    """A task file's tasks in the order a play reaches them, each block and shared include opened."""
    return role_tasks.flatten(role_tasks.role_tasks(ROLE, name), role_tasks.opens(ROLE, only=SHARED))


def defaults():
    return role_tasks.role_defaults(ROLE)


def commands():
    """The fixed guest command lists the defaults name."""
    return {name: value for name, value in defaults().items()
            if name.startswith("managedos_install_anaconda_network_") and isinstance(value, list)}


def index_of(tasks, predicate, description):
    found = [index for index, task in enumerate(tasks) if predicate(task)]
    assert len(found) == 1, "%d tasks %s" % (len(found), description)
    return found[0]


def runs(command):
    """Whether a task includes guest.yml with the named network command."""
    return lambda task: task.get(INCLUDE) in ("guest.yml", "guest_read.yml") and (task.get("vars") or {}).get(GUEST) == (
        "{{ managedos_install_anaconda_network_%s }}" % command)


def named(name):
    return lambda task: task.get("name") == name


def scripts():
    """Every /usr/bin/sh -c script the defaults name, by command."""
    found = {}
    for name, words in commands().items():
        for position, word in enumerate(words[:-1]):
            if word == "/usr/bin/sh" and words[position + 1] == "-c":
                found[name] = words[position + 2]
    return found


def test_network_task_order():
    tasks = flattened("network.yml")
    g0 = index_of(tasks, named("Stop at a machine that cannot apply a declared network"), "G0")
    prepare = index_of(tasks, runs("prepare"), "prepare")
    commit = index_of(tasks, runs("commit"), "commit")
    mark = index_of(tasks, runs("mark"), "mark")
    poweroff = index_of(tasks, runs("poweroff"), "poweroff")
    off = index_of(tasks, named("Stop at a machine that did not power off within its budget"), "the Off check")
    disk = min(index for index, task in enumerate(tasks)
               if (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "boot_disk")
    boot_id = index_of(tasks, runs("boot_id"), "boot id")
    compare = index_of(tasks, lambda task: "bootwright.core.managedos_network_compare" in task, "compare")
    assert g0 < prepare < commit < mark < poweroff < off < disk < boot_id < compare

    applied = flattened("apply.yml")
    verify = index_of(applied, lambda task: task.get(INCLUDE) == "verify.yml", "verify")
    withdraw = index_of(applied, named("Withdraw the private material now that the machine has it"), "withdraw")
    network = index_of(applied, lambda task: task.get(INCLUDE) == "network.yml", "network")
    inspect = index_of(applied, named("Prove everything this installation publishes is in place"), "inspect")

    def reported(group, status):
        return index_of(applied, lambda task: (task.get(PROTOCOL) or {}).get("group") == group
                        and task[PROTOCOL].get("status") == status, "%s %s" % (group, status))
    verified = reported("verify-installation", "ok")
    converging, converged = reported("converge-network", "running"), reported("converge-network", "ok")
    assert verify < withdraw < verified < converging < network < converged < inspect
    # One code path: the include has no predicate on the network's content.
    assert "when" not in applied[network]

    observed = role_tasks.role_tasks(ROLE, "observe.yml")
    block = next(task for task in observed if "block" in task)["block"]
    reachable = index_of(block, lambda task: task.get(INCLUDE) == "reachable.yml", "reachable")
    reading = index_of(block, lambda task: task.get(INCLUDE) == "network_observe.yml", "network observe")
    assert reachable < reading
    assert block[reading]["when"] == "managedos_install_anaconda_reachable.rc | default(1) == 0"


def test_restart_boots_the_installed_disk_through_the_substrate():
    tasks = flattened("network.yml")
    index_of(tasks, runs("poweroff"), "poweroff")
    listed = commands()
    assert "poweroff" in listed["managedos_install_anaconda_network_poweroff"]
    for name, words in listed.items():
        assert not any("reboot" in str(word) for word in words), name
    disks = [index for index, task in enumerate(tasks)
             if (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "boot_disk"]
    assert len(disks) == 1
    include = tasks[disks[0]]
    assert "'power_on': true" in include["vars"]["bootwright_machine_port"]
    assert include["ansible.builtin.include_role"]["name"] == "bootwright.core.substrate_machine"
    assert "when" not in include
    for arm in ("libvirt", "baremetal"):
        variables = dict(defaults(), bootwright_os_install_request={"target": {"substrate": arm}})
        assert Templar(loader=LOADER, variables=variables).template(include["vars"]["bootwright_machine_arm"]) == arm


def failing_scope(**overrides):
    """Every variable a network refusal reads, for a Machine that failed there."""
    state = {"valid": True, "reason": "", "nmstatectl": True, "bootId": BOOT_ID, "unit": "inactive",
             "running": False, "rc": 1, "checkpoint": CHECKPOINT, "listed": [CHECKPOINT], "marker": {},
             "error": "NmstateVerificationError: the bond is not up"}
    scope = {
        "bootwright_os_install_digest": DIGEST,
        "bootwright_os_install_request": {
            "identity": {"object": MACHINE}, "address": ADDRESS, "installerArguments": [], "placement": {"machine": "controller"},
            "requires": NO_PROOFS,
            "target": {"substrate": "libvirt", "physical": False},
            "network": {"checkpointSeconds": 300, "document": DOCUMENT, "documentPath": "/etc/bootwright/network.yml",
                        "markerPath": "/etc/bootwright/network-marker.json"},
            "budgets": {name: {"attempts": 12, "delaySeconds": 5} for name in ("networkApply", "networkReconnect", "reboot")},
        },
        "managedos_install_anaconda_guest": {"rc": 1, "stdout": "", "stderr": "nmstatectl: refused\n"},
        "managedos_install_anaconda_network_state": dict(state, nmstatectl=False),
        "managedos_install_anaconda_network_applied": state,
        "managedos_install_anaconda_network_step": "apply",
        "managedos_install_anaconda_network_waited": 255,
        "managedos_install_anaconda_network_lost": True,
        "managedos_install_anaconda_network_compared": {"matched": False, "differences": [DRIFT]},
    }
    scope.update(overrides)
    return scope


def ssh_task(name, register):
    return next(task for task in flattened(name) if task.get("register") == register)


RUN = "bootwright.core.managedos_guest_command"


# Both pinned connections are the session the collection's builder opens: the
# same directory, address and reported key, the argv handed over as words the
# module joins, and each attempt bounded by its own named seconds.
def test_guest_commands_pin_the_host_key():
    guest = role_tasks.guest_session(role_tasks.role_tasks(ROLE, "guest.yml"), RUN)
    reachable = role_tasks.guest_session(role_tasks.role_tasks(ROLE, "reachable.yml"), RUN)
    assert guest[0][role_tasks.GUEST_SESSION] == reachable[0][role_tasks.GUEST_SESSION] == {
        "state": "present", "directory": "{{ managedos_install_anaconda_scratch }}",
        "address": "{{ bootwright_os_install_request.address }}", "host_key": "{{ managedos_install_anaconda_host_key }}"}
    run, probe = guest[1], reachable[1]
    assert run[RUN]["argv"] == "{{ %s }}" % GUEST and probe[RUN]["argv"] == ["/usr/bin/true"]
    assert run[RUN]["stdin"] == "{{ managedos_install_anaconda_guest_stdin | default(omit) }}" and "stdin" not in probe[RUN]
    for task in (run, probe):
        assert task["no_log"] is True and task["failed_when"] is False
        assert {key: task[RUN][key] for key in ("address", "user", "identity")} == {
            "address": "{{ bootwright_os_install_request.address }}", "user": "{{ bootwright_os_install_request.user }}",
            "identity": "{{ bootwright_os_install_material.fleetIdentity }}"}
    scope = defaults()
    templar = Templar(loader=LOADER, variables=scope)
    assert templar.template(trust_as_template(run[RUN]["timeout"])) == 120
    assert Templar(loader=LOADER, variables=dict(scope, managedos_install_anaconda_guest_timeout=240)).template(
        trust_as_template(run[RUN]["timeout"])) == 240
    assert templar.template(trust_as_template(probe[RUN]["timeout"])) == 60
    for path in sorted(ROLES.glob("*/tasks/*.yml")) + sorted(ROLES.glob("*/defaults/*.yml")):
        text = path.read_text()
        assert "StrictHostKeyChecking=no" not in text and "accept-new" not in text, path


def test_a_checkpoint_rollback_or_commit_is_bounded_by_the_checkpoint():
    tasks = flattened("network.yml")
    scope = dict(defaults(), **failing_scope())
    templar = Templar(loader=LOADER, variables=scope)
    for command in ("rollback", "commit"):
        task = tasks[index_of(tasks, runs(command), command)]
        assert templar.template(task["vars"]["managedos_install_anaconda_guest_timeout"]) == \
            int(scope["bootwright_os_install_request"]["network"]["checkpointSeconds"])
    others = [task for task in tasks if task.get(INCLUDE) == "guest.yml" and not runs("rollback")(task) and not runs("commit")(task)]
    attempt = "{{ bootwright_os_install_request.budgets.reboot.attemptSeconds | int }}"
    assert others and all((task.get("vars") or {}).get("managedos_install_anaconda_guest_timeout", attempt) == attempt for task in others)


def test_document_reaches_the_guest_on_stdin_only():
    tasks = flattened("network.yml")
    prepare = tasks[index_of(tasks, runs("prepare"), "prepare")]
    scope = dict(defaults(), **failing_scope())
    templar = Templar(loader=LOADER, variables=scope)
    stdin = templar.template(prepare["vars"]["managedos_install_anaconda_guest_stdin"])
    command = templar.template(prepare["vars"][GUEST])
    assert SENTINEL in stdin and isinstance(stdin, str)
    assert SENTINEL not in " ".join(str(word) for word in command)
    guest = ssh_task("guest.yml", "managedos_install_anaconda_guest")
    assert guest[RUN]["argv"] == "{{ %s }}" % GUEST
    assert guest[RUN]["stdin"] == "{{ managedos_install_anaconda_guest_stdin | default(omit) }}"
    for name, words in commands().items():
        assert not DOCUMENT_REFERENCE.search(repr(words)), name
    for task in tasks:
        assert not DOCUMENT_REFERENCE.search(repr({key: value for key, value in (task.get("vars") or {}).items()
                                                   if key != "managedos_install_anaconda_guest_stdin"})), task.get("name")
    mark = tasks[index_of(tasks, runs("mark"), "mark")]
    marker = Templar(loader=LOADER, variables=dict(scope, managedos_install_anaconda_network_applied={"bootId": BOOT_ID})
                     ).template(mark["vars"]["managedos_install_anaconda_guest_stdin"])
    assert marker == '{"bootId":"%s","request":"%s"}' % (BOOT_ID, DIGEST)


def test_the_declared_network_applies_under_a_checkpoint_it_does_not_commit():
    scope = dict(defaults(), **failing_scope())
    argv = [str(word) for word in Templar(loader=LOADER, variables=scope).template(
        trust_as_template("{{ managedos_install_anaconda_network_start }}"))]
    shell = argv.index("/usr/bin/sh")
    assert argv[:shell] == ["/usr/bin/sudo", "-n", "/usr/bin/systemd-run", "--no-block", "--quiet", "--collect",
                            "--unit=bootwright-network-apply.service", "-p", "Type=exec"]
    assert argv[shell + 1] == "-c"
    script = argv[shell + 2]
    assert script.startswith('/usr/bin/nmstatectl apply --no-commit --timeout="$1" "$2" ')
    assert "--memory-only" not in script and "/etc/nmstate" not in script
    assert argv[shell + 3:] == ["bootwright-network", "300", "/etc/bootwright/network.yml", "/run/bootwright"]


def install(**fields):
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST,
                 "observation": {"image": True, "tree": True}, "marker": '{"context":"lab"}',
                 "hostKey": "ssh-ed25519 AAAA", "address": ADDRESS, "media": "", "power": "On", "reachable": True,
                 "network": True, "networkReboot": True, "requires": NO_PROOFS}
    arguments.update(fields)
    return arguments


def published(arguments):
    emitted = []
    module = protocol.ActionModule.__new__(protocol.ActionModule)
    module._task = SimpleNamespace(args=arguments)
    original = protocol.emit
    protocol.emit = lambda message, **kwargs: emitted.append(message)
    try:
        return module.run(task_vars={}), emitted
    finally:
        protocol.emit = original


def test_protocol_bounds_network_evidence():
    most = [dict(DRIFT, observed="d" * 200, declared="e" * 200)] * 16
    evidence, unmet = protocol.completion(install(networkDifferences=most, observed=True))
    assert unmet is None and evidence["networkDifferences"] == most
    withheld = [dict(DRIFT, observed="<withheld: 4096 bytes>")]
    assert protocol.completion(install(networkDifferences=withheld, observed=True))[0]["networkDifferences"] == withheld
    hostile = (
        [DRIFT] * 17, [dict(DRIFT, observed="d" * 201)], [dict(DRIFT, declared="bond0\x07")], [dict(DRIFT, attribute="bond.speed")],
        [dict(DRIFT, object="interface/bond0 ")], [dict(DRIFT, object="interface/bond0/option/Miimon")], [dict(DRIFT, extra="x")],
        [dict(DRIFT, observed=3)], ["bond0 is down, declared up"], "bond0", [3],
    )
    for differences in hostile:
        with pytest.raises(ValueError):
            protocol.completion(install(networkDifferences=differences))
        result, emitted = published(install(networkDifferences=differences, observed=True))
        assert result["failed"] is True and not emitted, differences
        assert result["msg"] == "the installation capability result could not be published"
    assert protocol.presence(install(), DIGEST)["postcondition"] is True
    for unproved in ({"network": False}, {"networkReboot": False}):
        evidence = protocol.presence(install(**unproved), DIGEST)
        assert evidence["postcondition"] is False, unproved
        assert protocol.unproved(evidence) == list(unproved), unproved
    assert protocol.presence(install(networkDifferences=None), DIGEST)["networkDifferences"] == []
    for reading in ("", "compared", "unreadable"):
        assert protocol.presence(install(networkReading=reading), DIGEST)["networkReading"] == reading
    with pytest.raises(ValueError):
        protocol.presence(install(networkReading="read"), DIGEST)
    absent = protocol.absence({"observation": {}, "requires": install()["requires"]}, DIGEST)
    assert (absent["network"], absent["networkDifferences"], absent["networkReading"], absent["networkReboot"]) == (False, [], "", False)


FORBIDDEN = ("nmstatectl apply", "commit", "rollback", "systemd-run", "poweroff", "reboot", "rm -", "mv -",
             "install -", "cat >", "chmod")


def test_observe_reads_network_read_only():
    tasks = flattened("network_observe.yml")
    included = [task["vars"][GUEST] for task in tasks if task.get(INCLUDE)]
    assert all(task.get(INCLUDE) in (None, "guest_read.yml") for task in tasks)
    assert included == ["{{ managedos_install_anaconda_network_read }}", "{{ managedos_install_anaconda_network_show }}"]
    listed = commands()
    for name in ("managedos_install_anaconda_network_read", "managedos_install_anaconda_network_show"):
        text = " ".join(listed[name])
        assert not any(word in text for word in FORBIDDEN), name
    for task in tasks:
        modules = [key for key in task if "." in key]
        assert not any(module.startswith("bootwright.core.redfish_") for module in modules), task["name"]
        assert not any(module in modules for module in (
            "ansible.builtin.include_role", FAIL, "ansible.builtin.assert", "ansible.builtin.pause", "ansible.builtin.command")), task["name"]


def test_the_guest_scripts_parse():
    found = scripts()
    assert set(found) == {"managedos_install_anaconda_network_%s" % name
                          for name in ("read", "wait", "prepare", "start", "rollback", "mark")}
    for name, script in found.items():
        assert "{{" not in script and "{%" not in script and "{#" not in script, name
        checked = subprocess.run(["/bin/sh", "-n", "-c", script], capture_output=True, text=True, check=False)
        assert checked.returncode == 0, (name, checked.stderr)


def stub(directory, name, output, sentinel):
    path = directory / name
    path.write_text("#!/bin/sh\n: > '%s'\nprintf '%%s\\n' '%s'\n" % (sentinel, output))
    path.chmod(0o755)


# nmstatectl 2.x prints only the applied diff as YAML on standard output and
# names the checkpoint in env_logger INFO lines on standard error
# (rust/src/cli/apply.rs apply_state and rust/src/cli/result.rs; "Created
# checkpoint" and "Skipping commit for checkpoint" in
# rust/src/lib/query_apply/net_state.rs, base branch of
# https://github.com/nmstate/nmstate).
APPLY_STDOUT = "---\ninterfaces:\n- name: bond0\n  type: bond\n  state: up\n"
APPLY_STDERR = (
    "[2026-10-15T10:00:00Z INFO  nmstatectl] Nmstate version: 2.2.62\n"
    "[2026-10-15T10:00:01Z INFO  nmstate::query_apply::net_state] Created checkpoint %s\n"
    "[2026-10-15T10:00:04Z INFO  nmstate::query_apply::net_state] Skipping commit for checkpoint %s\n"
) % (CHECKPOINT, CHECKPOINT)


def test_the_read_script_output_parses(tmp_path):
    tools = {name: shutil.which(name) for name in ("grep", "head", "tail", "tr")}
    assert all(tools.values()), tools
    stubs = tmp_path / "bin"
    stubs.mkdir()
    for name, target in tools.items():
        (stubs / name).symlink_to(target)
    stub(stubs, "systemctl", "inactive", tmp_path / "systemctl-ran")
    stub(stubs, "busctl", 'ao 1 "%s"' % CHECKPOINT, tmp_path / "busctl-ran")
    run = tmp_path / "run"
    run.mkdir()
    (run / "network-apply.rc").write_text("0\n")
    (run / "network-apply.log").write_text(APPLY_STDOUT)
    (run / "network-apply.err").write_text(APPLY_STDERR)
    marker = tmp_path / "network-marker.json"
    marker.write_text('{"bootId":"%s","request":"%s"}\n' % (BOOT_ID, DIGEST))
    script = scripts()["managedos_install_anaconda_network_read"]
    read = subprocess.run(["/bin/sh", "-c", script, "bootwright-network", "bootwright-network-apply.service",
                           str(run), str(marker)], capture_output=True, text=True, check=False,
                          env={"PATH": str(stubs)})
    assert read.returncode == 0, read.stderr
    assert (tmp_path / "systemctl-ran").exists() and (tmp_path / "busctl-ran").exists()
    state = guest_state(read.stdout)
    assert state["valid"] is True, (state, read.stdout)
    assert state["unit"] == "inactive" and state["running"] is False
    assert state["rc"] == 0 and state["checkpoint"] == CHECKPOINT and state["listed"] == [CHECKPOINT]
    assert state["marker"] == {"bootId": BOOT_ID, "request": DIGEST}
    assert state["error"].endswith("Skipping commit for checkpoint %s " % CHECKPOINT)


NEW_BOOT_ID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4e"
EARLIER_BOOT_ID = "1a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4f"
SET_FACT = "ansible.builtin.set_fact"
COMPARE = "bootwright.core.managedos_network_compare"
REDFISH = "bootwright.core.redfish_system_read"
NETWORK = {"checkpointSeconds": 300, "document": DOCUMENT, "documentPath": "/etc/bootwright/network.yml",
           "markerPath": "/etc/bootwright/network-marker.json"}


def guest_read(boot=BOOT_ID, rc="", checkpoint="", listed=(), marker="", unit="inactive", nmstatectl="yes"):
    """The READ script's output, one key=value line each."""
    return "".join("%s=%s\n" % pair for pair in (
        ("nmstatectl", nmstatectl), ("bootId", boot), ("unit", unit), ("rc", rc), ("checkpoint", checkpoint),
        ("listed", "ao %d%s" % (len(listed), "".join(' "%s"' % path for path in listed))),
        ("marker", marker), ("error", "")))


def marker_of(boot):
    return '{"bootId":"%s","request":"%s"}' % (boot, DIGEST)


def answered(stdout="", rc=0):
    return {"rc": rc, "stdout": stdout, "stderr": ""}


class Guest:
    """Network task files run in order over one guest, each command answered
    from a queue, with the frozen budgets; the first fail or assert that fires
    stops the run, as ansible-core stops the attempt, and is recorded."""

    def __init__(self, answers, matched=True, power="Off", compare_running=False, comparable=True):
        self.answers = {name: list(queue) for name, queue in answers.items()}
        self.matched = matched
        self.comparable = comparable
        self.power = power
        self.compare_running = compare_running
        self.ran = []
        self.argv = {}
        self.budgets = []
        self.fired = []
        self.refusal_site = None
        self.published = []
        self.scope = dict(defaults(), **{
            "bootwright_os_install_digest": DIGEST,
            "bootwright_os_install_request": {
                "identity": {"object": MACHINE}, "address": ADDRESS, "placement": {"machine": "controller"},
                "target": {"substrate": "libvirt", "physical": False}, "network": NETWORK, "requires": NO_PROOFS,
                "budgets": {"networkApply": {"attempts": 24, "delaySeconds": 5},
                            "networkReconnect": {"attempts": 12, "delaySeconds": 5},
                            "reboot": {"attempts": 60, "delaySeconds": 10}},
            },
        })

    def run(self, name):
        return self.run_tasks(role_tasks.role_tasks(ROLE, name))

    def run_tasks(self, tasks):
        interpreter = Interpreter(ROLE, self.scope, self.step, include=lambda task: role_tasks.included_file(task) in (*SHARED, "refuse.yml"))
        try:
            interpreter.run_tasks(tasks)
        except TaskFailed as failure:
            self.fired.append(self.refusal_site or failure.task["name"])
            return self
        assert not any(self.answers.values()), ("commands never ran", self.answers)
        return self

    def step(self, task, templar):
        if task.get(INCLUDE) == "refuse.yml":
            self.refusal_site = task["name"]
            return None
        if task.get(INCLUDE) in SHARED:
            return None
        if task.get(INCLUDE) in ("guest.yml", "guest_read.yml"):
            command = task["vars"][GUEST].rsplit("managedos_install_anaconda_network_", 1)[-1].strip(" }")
            self.ran.append(command)
            self.argv.setdefault(command, []).append([str(word) for word in templar.template(task["vars"][GUEST])])
            if "managedos_install_anaconda_guest_retries" in task["vars"]:
                self.budgets.append((command, str(templar.template(task["vars"]["managedos_install_anaconda_guest_retries"]))))
            self.scope["managedos_install_anaconda_guest"] = self.answers[command].pop(0)
            return {"changed": False}
        if FAIL in task or "ansible.builtin.assert" in task or SET_FACT in task:
            return None
        if COMPARE in task:
            if self.compare_running:
                return compare_network(**{key: templar.template(value) for key, value in task[COMPARE].items()})
            if not self.comparable:
                return {"comparable": False, "matched": False, "count": 0, "differences": []}
            return {"comparable": True, "matched": self.matched, "count": 0 if self.matched else 1,
                    "differences": [] if self.matched else [DRIFT]}
        if (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "state_read":
            assert task["ansible.builtin.include_role"]["name"] == "bootwright.core.substrate_machine"
            self.scope["substrate_machine_port_result"] = {"power": self.power}
        elif "ansible.builtin.pause" in task:
            self.ran.append("pause")
        elif PROTOCOL in task:
            arguments = {key: templar.template(value) for key, value in task[PROTOCOL].items()}
            result, records = published(arguments)
            self.published.extend(records)
            return result
        else:
            assert "ansible.builtin.include_role" in task, task["name"]
        return SKIP


def converging(first, *after):
    """Answers for a guest whose network converges after the first read."""
    answers = {"wait": [answered()], "read": [answered(first)], "boot_id": [answered(NEW_BOOT_ID + "\n")],
               "show": [answered("{}")]}
    for name in after:
        answers.setdefault(name, []).append(answered())
    return answers


APPLIED = guest_read(rc="0", checkpoint=CHECKPOINT, listed=[CHECKPOINT])


@pytest.mark.parametrize("first, after, expected", [
    (guest_read(), ("prepare", "start", "wait", "commit", "mark", "poweroff"),
     ["wait", "read", "prepare", "start", "wait", "read", "commit", "mark", "poweroff", "boot_id", "show"]),
    (guest_read(rc="", checkpoint=EARLIER_CHECKPOINT, listed=[EARLIER_CHECKPOINT]),
     ("rollback", "prepare", "start", "wait", "commit", "mark", "poweroff"),
     ["wait", "read", "rollback", "prepare", "start", "wait", "read", "commit", "mark", "poweroff", "boot_id", "show"]),
    (guest_read(marker=marker_of(BOOT_ID)), ("poweroff",), ["wait", "read", "poweroff", "boot_id", "show"]),
    (guest_read(marker=marker_of(EARLIER_BOOT_ID)), (), ["wait", "read", "show"]),
], ids=["apply", "rollback", "reboot", "inspect"])
def test_a_converging_network_fires_no_refusal(first, after, expected):
    answers = converging(first, *after)
    if "commit" in after:
        answers["read"].append(answered(APPLIED))
    if "poweroff" not in after:
        answers.pop("boot_id")
    guest = Guest(answers).run("network.yml")
    assert guest.fired == [] and guest.ran == expected
    # The proved installation was recorded before network convergence (Q66).
    assert guest.published == []
    assert guest.scope["managedos_install_anaconda_network_result"] == {
        "network": True, "networkReboot": True, "networkDifferences": [], "networkReading": "compared",
        "changed": expected != ["wait", "read", "show"]}
    if "rollback" in after:
        rollback = guest.argv["rollback"][0]
        assert rollback[rollback.index("bootwright-network") + 1] == EARLIER_CHECKPOINT
    if "commit" in after:
        assert guest.argv["commit"] == [["/usr/bin/sudo", "-n", "/usr/bin/nmstatectl", "commit", CHECKPOINT]]


ROLLED_BACK = guest_read(rc="0", checkpoint=CHECKPOINT, listed=[])
APPLY_PATH = ["wait", "read", "prepare", "start", "wait", "read", "commit", "mark", "poweroff", "boot_id", "show"]
LOST_PATH = ["wait", "read", "prepare", "start", "wait", "wait", "pause", "read"]
LOST_BUDGETS = [("wait", "24"), ("wait", "24"), ("wait", "12")]


def applying(**changed):
    """Answers for the whole apply path, any command's queue replaced."""
    answers = {"wait": [answered(), answered()], "read": [answered(guest_read()), answered(APPLIED)],
               "prepare": [answered()], "start": [answered()], "commit": [answered()], "mark": [answered()],
               "poweroff": [answered()], "boot_id": [answered(NEW_BOOT_ID + "\n")], "show": [answered("{}")]}
    answers.update(changed)
    return answers


def lost(second):
    """Answers for a connection the apply dropped and did not return within both waits."""
    return applying(wait=[answered(), answered(rc=255), answered(rc=255)], read=[answered(guest_read()), second])


REFUSED = [
    ("unanswered-read", applying(read=[answered(rc=255)]), "Stop at a network state read the connection did not complete",
     ["wait", "read"], ("network-unreadable", "before-change")),
    ("unreadable-read", applying(read=[answered("state: unknown\n")]), "Stop at a network state Bootwright cannot read",
     ["wait", "read"], ("network-unreadable", "state")),
    ("no-nmstatectl", applying(read=[answered(guest_read(nmstatectl="no"))]),
     "Stop at a machine that cannot apply a declared network", ["wait", "read"], ("network-not-applicable", "")),
    ("running", applying(read=[answered(guest_read(unit="active"))]), "Stop at a network change that is still running",
     ["wait", "read"], ("network-still-running", "before-change")),
    ("rollback-refused", applying(read=[answered(guest_read(checkpoint=EARLIER_CHECKPOINT, listed=[EARLIER_CHECKPOINT]))],
                                  rollback=[answered(rc=1)]),
     "Stop at a rollback NetworkManager refused", ["wait", "read", "rollback"], ("network-rollback-refused", "")),
    ("prepare-refused", applying(prepare=[answered(rc=1)]), "Stop at a declared network the machine did not take",
     ["wait", "read", "prepare"], ("network-refused", "write")),
    ("start-refused", applying(start=[answered(rc=1)]), "Stop at a network apply that did not start",
     ["wait", "read", "prepare", "start"], ("network-refused", "start")),
    ("still-running", applying(wait=[answered(), answered(rc=3), answered(rc=3)]),
     "Stop at a network apply that is still running", LOST_PATH[:6], ("network-still-running", "after-reconnect")),
    ("lost-unanswered", lost(answered(rc=255)), "Stop at a machine that did not answer after its network changed",
     LOST_PATH, ("network-unanswered", "after-change")),
    ("lost-unreadable", lost(answered("state: unknown\n")), "Stop at an applied network state Bootwright cannot read",
     LOST_PATH, ("network-unreadable", "after-change")),
    ("lost-uncommitted", lost(answered(APPLIED)), "Stop at a network change still uncommitted after the connection returned",
     LOST_PATH, ("network-uncommitted", "")),
    ("lost-rolled-back", lost(answered(ROLLED_BACK)), "Stop at a declared network that cut the controller off",
     LOST_PATH, ("network-cut-off", "")),
    ("nm-refused", applying(read=[answered(guest_read()), answered(guest_read(rc="1", checkpoint=CHECKPOINT))]),
     "Stop at a declared network NetworkManager refused", APPLY_PATH[:6], ("network-refused", "apply")),
    ("rolled-back-unseen", applying(read=[answered(guest_read()), answered(ROLLED_BACK)]),
     "Stop at a declared network that cut the controller off", APPLY_PATH[:6],
     ("network-cut-off", "")),
    ("no-checkpoint", applying(read=[answered(guest_read()), answered(guest_read(rc="0"))]),
     "Stop at an apply that reported no checkpoint", APPLY_PATH[:6], ("network-no-checkpoint", "")),
    ("commit-refused", applying(commit=[answered(rc=1)]), "Stop at a commit NetworkManager did not take",
     APPLY_PATH[:7], ("network-commit-refused", "")),
    ("mark-refused", applying(mark=[answered(rc=1)]), "Stop at a network marker the machine did not take",
     APPLY_PATH[:8], ("network-marker-refused", "")),
    ("poweroff-refused", applying(poweroff=[answered(rc=1)]), "Stop at a machine that refused to power off",
     APPLY_PATH[:9], ("restart-unanswered", "request-off")),
    ("restart-unanswered", applying(boot_id=[answered(rc=255)]), "Stop at a restarted machine that did not answer",
     APPLY_PATH[:10], ("restart-unanswered", "wait-ssh")),
    ("not-restarted", applying(boot_id=[answered(BOOT_ID + "\n")]), "Stop at a machine that did not restart",
     APPLY_PATH[:10], ("restart-unproved", "same-boot")),
    ("show-unanswered", applying(show=[answered(rc=255)]), "Stop at a running network the machine did not report",
     APPLY_PATH, ("network-unanswered", "after-restart")),
]


def refusal_record(reason, detail=""):
    record = {"phase": "refused", "reason": reason}
    if detail:
        record["detail"] = detail
    return record


@pytest.mark.parametrize("answers, name, ran, refusal", [case[1:] for case in REFUSED], ids=[case[0] for case in REFUSED])
def test_network_convergence_publishes_each_reason(answers, name, ran, refusal):
    guest = Guest(answers).run("network.yml")
    assert guest.fired == [name] and guest.ran == ran
    assert "managedos_install_anaconda_network_result" not in guest.scope
    if ran[:6] == LOST_PATH[:6]:
        assert guest.budgets[:3] == LOST_BUDGETS
    reason, detail = refusal
    assert guest.published == [refusal_record(reason, detail)]
    if name.endswith("cut the controller off"):
        assert "commit" not in guest.ran


def test_a_restart_the_controller_never_reports_off_stops_before_the_disk_boot():
    guest = Guest(applying(), power="On").run("network.yml")
    assert guest.fired == ["Stop at a machine that did not power off within its budget"]
    assert guest.ran == APPLY_PATH[:9] and "managedos_install_anaconda_network_result" not in guest.scope
    assert guest.published == [refusal_record("restart-unanswered", "wait-off")]


def test_a_declaration_that_differs_after_the_restart_is_refused():
    guest = Guest(applying(), matched=False).run("network.yml")
    assert guest.fired == ["Stop at a running network that differs from its declaration"]
    assert guest.ran == APPLY_PATH and "managedos_install_anaconda_network_result" not in guest.scope
    assert guest.published == [refusal_record("network-differs", "1")]


def test_a_difference_the_inspect_step_finds_publishes_network_drift():
    guest = Guest(converging(guest_read(marker=marker_of(EARLIER_BOOT_ID))), matched=False).run("network.yml")
    assert guest.fired == ["Stop at a running network that drifted from its declaration"]
    assert guest.ran == ["wait", "read", "show"]
    assert guest.published == [refusal_record("network-drifted", "1")]


@pytest.mark.parametrize("running", ["{malformed", "{}", '{"interfaces":[{}]}', " " * ((1 << 20) + 1)])
@pytest.mark.parametrize("restarted", [True, False], ids=["after-restart", "inspect"])
def test_an_unreadable_network_publishes_the_read_refusal(running, restarted):
    if restarted:
        answers = applying(show=[answered(running)])
    else:
        answers = converging(guest_read(marker=marker_of(EARLIER_BOOT_ID)))
        answers["show"] = [answered(running)]
    guest = Guest(answers, compare_running=True).run("network.yml")
    assert guest.fired == ["Stop at an unreadable running network"]
    assert guest.published == [refusal_record("network-unreadable", "running-read")]
    assert "managedos_install_anaconda_network_result" not in guest.scope


def task_at(file, name):
    tasks = flattened(file)
    return tasks[index_of(tasks, named(name), name)]


@pytest.mark.parametrize("file, name, detail", [
    ("apply.yml", "Prove the installed marker matches this frozen installation", "installed"),
    ("apply.yml", "Refuse to register a machine that does not hold this installation's marker", "registration"),
    ("update.yml", "Refuse to update a machine that does not hold this installation's marker", "update"),
    ("update.yml", "Refuse a restarted machine that does not prove this installation's marker on its key", "updated"),
    ("proved_boot.yml", "Refuse a booted disk that does not hold this installation", "booted"),
])
def test_marker_refusals_publish_their_reason(file, name, detail):
    task = task_at(file, name)
    assert task["no_log"] is True
    for admitted in (True, False):
        guest = Guest({})
        guest.scope["bootwright_os_install_request"]["registration"] = {}
        guest.scope["bootwright_os_install_values"] = {"marker": SENTINEL}
        guest.scope["managedos_install_anaconda_update_host_key"] = "fixture-host-key"
        guest.scope["managedos_install_anaconda_host_key"] = "fixture-host-key"
        guest.scope["managedos_install_anaconda_marker"] = SENTINEL
        if not admitted:
            if detail == "updated":
                guest.scope["managedos_install_anaconda_host_key"] = "other-host-key"
            else:
                guest.scope["managedos_install_anaconda_marker"] = ""
        guest.run_tasks([task])
        assert guest.published == ([] if admitted else [refusal_record("marker-absent", detail)])
        assert guest.fired == ([] if admitted else [name])


def test_a_proved_machine_without_a_power_off_proof_publishes_a_refusal():
    name = "Refuse to boot a proved machine that is not powered off"
    guest = Guest({})
    guest.scope["managedos_install_anaconda_proved_power"] = {"power": "On", "msg": SENTINEL}
    guest.run_tasks([task_at("proved_boot.yml", name)])
    assert guest.fired == [name]
    assert guest.published == [refusal_record("restart-unproved", "proved-power")]


def test_a_boot_read_failure_before_an_update_restart_publishes_a_refusal():
    name = "Stop at a boot the machine did not report before its update's reboot"
    guest = Guest({})
    guest.scope["managedos_install_anaconda_guest"] = answered(rc=255)
    guest.run_tasks([task_at("update.yml", name)])
    assert guest.fired == [name]
    assert guest.published == [refusal_record("update-boot-unread")]


def test_an_unanswered_update_restart_uses_its_own_reason():
    guest = Guest({"poweroff": [answered()], "boot_id": [answered(rc=255)]})
    guest.scope["managedos_install_anaconda_update_boot_before"] = BOOT_ID
    guest.run_tasks([task_at("update.yml", "Restart the machine on what its update installed")])
    assert guest.fired == ["Stop at a restarted machine that did not answer"]
    assert guest.published == [refusal_record("update-restart-unanswered", "wait-ssh")]


def test_missing_installation_tooling_publishes_the_fixed_tool_name():
    name = "Refuse an installation whose image-building tooling was never installed"
    guest = Guest({})
    guest.scope["managedos_install_anaconda_tooling_present"] = {
        "results": [
            {"item": "/usr/bin/mkksiso", "stat": {"exists": True}},
            {"item": "/usr/bin/xorriso", "stat": {"exists": False}},
        ],
    }
    guest.run_tasks([task_at("apply.yml", name)])
    assert guest.fired == [name]
    assert guest.published == [refusal_record("tooling-not-installed", "xorriso")]


@pytest.mark.parametrize("answers, ran", [
    (applying(wait=[answered(), answered(rc=255), answered()]), APPLY_PATH[:5] + ["wait"] + APPLY_PATH[5:]),
    (applying(poweroff=[answered(rc=255)]), APPLY_PATH),
], ids=["reconnected", "poweroff-closed-the-connection"])
def test_a_dropped_connection_that_returns_converges(answers, ran):
    guest = Guest(answers).run("network.yml")
    assert guest.fired == [] and guest.ran == ran and "pause" not in guest.ran
    assert guest.scope["managedos_install_anaconda_network_result"]["network"] is True


def test_the_guest_command_stops_retrying_at_its_first_success():
    guest = ssh_task("guest.yml", "managedos_install_anaconda_guest")
    assert guest["retries"] == "{{ managedos_install_anaconda_guest_retries | default(0) | int }}"
    assert guest["delay"] == "{{ managedos_install_anaconda_guest_pause | default(1) | int }}"
    for result, retries, done in (({"rc": 0, "attempts": 1}, 12, True), ({"rc": 1, "attempts": 1}, 12, False),
                                  ({"rc": 1, "attempts": 12}, 12, False), ({"rc": 1, "attempts": 13}, 12, True),
                                  ({"rc": 255, "attempts": 1}, 0, True), ({}, 12, False)):
        templar = Templar(loader=LOADER, variables={"managedos_install_anaconda_guest": result,
                                                    "managedos_install_anaconda_guest_retries": retries})
        assert templar.evaluate_conditional(guest["until"]) is done, (result, retries)


@pytest.mark.parametrize("first, matched, network, reboot", [
    (guest_read(marker=marker_of(EARLIER_BOOT_ID)), True, True, True),
    (guest_read(marker=marker_of(EARLIER_BOOT_ID)), False, False, True),
    (guest_read(marker=marker_of(BOOT_ID)), True, True, False),
    (guest_read(), True, False, False),
    (None, True, False, False),
], ids=["settled", "drifted", "this-boot", "unmarked", "unreadable"])
def test_an_observation_proves_the_network_only_from_its_own_marker(first, matched, network, reboot):
    if first is None:
        answers = {"read": [answered(rc=255)]}
    else:
        answers = {"read": [answered(first)], "show": [answered("{}")]}
    guest = Guest(answers, matched=matched).run("network_observe.yml")
    assert guest.fired == []
    assert guest.scope["managedos_install_anaconda_network_result"] == {
        "network": network, "networkReboot": reboot,
        "networkDifferences": [] if matched or first is None else [DRIFT], "networkReading": "unreadable" if first is None else "compared",
        "changed": False}


@pytest.mark.parametrize("answers, reading", [
    ({"read": [answered(guest_read(marker=marker_of(EARLIER_BOOT_ID)))], "show": [answered("", rc=1)]}, "unreadable"),
    ({"read": [answered("not a state read")]}, "unreadable"),
    ({"read": [answered(guest_read(marker=marker_of(EARLIER_BOOT_ID), nmstatectl="no"))]}, ""),
], ids=["show-failed", "state-invalid", "no-nmstatectl"])
def test_a_failed_network_read_is_published_as_unreadable_and_a_missing_tool_as_unread(answers, reading):
    guest = Guest(answers).run("network_observe.yml")
    assert guest.fired == []
    assert guest.scope["managedos_install_anaconda_network_result"]["networkReading"] == reading
    assert guest.scope["managedos_install_anaconda_network_result"]["networkDifferences"] == []


def test_an_unreadable_running_network_is_published_as_unread_never_as_a_difference():
    answers = {"read": [answered(guest_read(marker=marker_of(EARLIER_BOOT_ID)))], "show": [answered("{}")]}
    guest = Guest(answers, matched=False, comparable=False).run("network_observe.yml")
    assert guest.fired == []
    assert guest.scope["managedos_install_anaconda_network_result"] == {
        "network": False, "networkReboot": True, "networkDifferences": [], "networkReading": "unreadable", "changed": False}


def publication(name, **scope):
    task = next(task for task in flattened(name) if (task.get(PROTOCOL) or {}).get("phase") == "completed")
    variables = dict(defaults(), **{
        "bootwright_os_install_digest": DIGEST,
        "bootwright_os_install_request": {"address": ADDRESS, "installerArguments": [], "requires": NO_PROOFS},
        "managedos_install_anaconda_was_installed": True,
        "managedos_install_anaconda_after": {"observation": {"image": True, "tree": True}},
        "managedos_install_anaconda_observed": {"observation": {"image": True, "tree": True}},
        "managedos_install_anaconda_marker": '{"context":"lab"}',
        "managedos_install_anaconda_host_key": "ssh-ed25519 AAAA",
        "managedos_install_anaconda_reachable": {"rc": 0},
        "managedos_install_anaconda_ejected": {"media": "", "power": "On"},
        "managedos_install_anaconda_controller": {"media": "", "power": "On"},
        "managedos_install_anaconda_delivers_private": False,
    })
    variables.update(scope)
    return protocol.completion(Templar(loader=LOADER, variables=variables).template(task[PROTOCOL]))


@pytest.mark.parametrize("name", ["apply.yml", "observe.yml"])
def test_a_completion_publishes_the_network_the_role_proved(name):
    proved = {"network": True, "networkReboot": True, "networkDifferences": [], "networkReading": "compared", "changed": False}
    evidence, unmet = publication(name, managedos_install_anaconda_network_result=proved)
    assert unmet is None and evidence["postcondition"] is True
    assert (evidence["network"], evidence["networkReboot"], evidence["networkDifferences"]) == (True, True, [])
    drifted = dict(proved, network=False, networkDifferences=[DRIFT])
    evidence = publication(name, managedos_install_anaconda_network_result=drifted)[0]
    assert (evidence["network"], evidence["networkDifferences"]) == (False, [DRIFT])
    evidence, unmet = publication(name)
    assert (evidence["network"], evidence["networkReboot"], evidence["networkDifferences"]) == (False, False, [])
    assert evidence["postcondition"] is False and protocol.unproved(evidence) == ["network", "networkReboot"]
    if name == "apply.yml":
        assert unmet is not None


NETWORK_CONDITIONS = [
    "bootwright_os_install_request.network.documentPath == '/etc/bootwright/network.yml'",
    "bootwright_os_install_request.network.markerPath == '/etc/bootwright/network-marker.json'",
    "bootwright_os_install_request.network.checkpointSeconds | int > 0",
    "bootwright_os_install_request.network.document is mapping",
]


def refuses(conditions, request):
    templar = Templar(loader=LOADER, variables={"bootwright_os_install_request": request})
    try:
        return not all(templar.evaluate_conditional(condition) for condition in conditions)
    except AnsibleUndefinedVariable:
        return True


@pytest.mark.parametrize("name", ["apply.yml", "observe.yml"])
def test_a_request_without_its_network_refuses_before_any_effect(name):
    first = LOADER.load_from_file(str(ROLE / "tasks" / name), trusted_as_template=True)[0]
    assert first["name"] == "Validate the frozen installation request"
    that = first["ansible.builtin.assert"]["that"]
    conditions = [condition for condition in that if "request.network" in condition]
    assert conditions == NETWORK_CONDITIONS
    assert not refuses(conditions, {"network": NETWORK})
    for request in ({}, {"network": dict(NETWORK, documentPath="/etc/nmstate/network.yml")},
                    {"network": dict(NETWORK, markerPath="/etc/bootwright/install-marker.json")},
                    {"network": dict(NETWORK, checkpointSeconds=0)},
                    {"network": dict(NETWORK, document=[DOCUMENT])},
                    {"network": {key: value for key, value in NETWORK.items() if key != "document"}}):
        assert refuses(conditions, request), request
