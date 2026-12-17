"""One substrate-owned dispatcher answers every consumer of the machine port.

Consumers include bootwright.core.substrate_machine by an entry point key and
hand it the arm Go froze into their request; only the dispatcher's table names
an arm's role (specs/architecture.md, Roles). An arm the table does not list
ends in a named refusal before any lookup by it, and an arm added to the table
reaches every consumer, machine power included, through its own entry points.
Rendering needs Ansible's controller (DataLoader and Templar), which
ansible-test does not offer to unit tests under tests/unit/plugins, so these
checks live here.
"""

from __future__ import annotations

import pathlib
import re

import pytest
from ansible.plugins.loader import init_plugin_loader
from ansible.template import Templar
from ansible.utils.collection_loader import AnsibleCollectionConfig
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

COLLECTION = pathlib.Path(__file__).resolve().parents[2]
ROLES = COLLECTION / "roles"
DISPATCHER = ROLES / "substrate_machine"

ARM_ROLE = re.compile(r"\bsubstrate_[a-z0-9]+_machine\b")
DIRECT_BACKEND = re.compile(r"\bbootwright\.core\.(?:redfish|libvirt)_\w+\b|(?<![\w.-])(?:virsh|qemu-img)(?![\w.-])")
WORKLOAD_PREFIXES = ("managedos_", "containercluster_", "storage_")
PORT = ("pre_boot", "boot_media", "boot_disk", "identity_read", "state_read", "media_insert", "media_eject", "power")
INCLUDE = "ansible.builtin.include_role"
FAIL = "ansible.builtin.fail"
SET_FACT = "ansible.builtin.set_fact"
SYNTHETIC = "synthetic"


@pytest.fixture(name="plugins")
def plugins_fixture():
    """The plugin loader a rendered collection filter needs."""
    if AnsibleCollectionConfig.collection_finder is None:
        init_plugin_loader()


def loaded(path):
    return [task for task in LOADER.load_from_file(str(path), trusted_as_template=True) if isinstance(task, dict)]


def table():
    return dict(LOADER.load_from_file(str(DISPATCHER / "defaults" / "main.yml"))["substrate_machine_arms"])


def specs(role):
    return LOADER.load_from_file(str(ROLES / role / "meta" / "argument_specs.yml"))["argument_specs"]


def test_no_role_outside_the_substrate_names_an_arms_machine_role():
    found = []
    for path in sorted(ROLES.glob("*/**/*.yml")):
        role = path.relative_to(ROLES).parts[0]
        if role.startswith("substrate_"):
            continue
        found.extend("%s names %s" % (path.relative_to(ROLES), name) for name in ARM_ROLE.findall(path.read_text()))
    for path in sorted((COLLECTION / "playbooks").glob("**/*.yml")):
        if path.relative_to(COLLECTION / "playbooks").parts[0] != "substrate":
            found.extend("%s names %s" % (path.relative_to(COLLECTION), name) for name in ARM_ROLE.findall(path.read_text()))
    assert not found, "\n".join(found)


def test_the_rule_sees_a_seeded_arm_role():
    assert ARM_ROLE.findall("name: bootwright.core.substrate_libvirt_machine") == ["substrate_libvirt_machine"]
    assert not ARM_ROLE.findall("name: bootwright.core.substrate_machine")


def test_workload_roles_cannot_call_the_redfish_or_libvirt_backend_directly():
    found = []
    for path in sorted(ROLES.glob("*/**/*")):
        role = path.relative_to(ROLES).parts[0]
        if path.suffix not in (".yml", ".j2") or not role.startswith(WORKLOAD_PREFIXES):
            continue
        found.extend("%s names %s" % (path.relative_to(ROLES), name) for name in DIRECT_BACKEND.findall(path.read_text()))
    assert not found, "\n".join(found)


def test_direct_backend_rule_sees_an_action_and_a_native_executable():
    assert DIRECT_BACKEND.findall("bootwright.core.redfish_boot: {}") == ["bootwright.core.redfish_boot"]
    assert DIRECT_BACKEND.findall("argv: [/usr/bin/virsh, domstate, fixture]") == ["virsh"]
    assert not DIRECT_BACKEND.findall("name: bootwright.core.substrate_machine")


def test_the_table_binds_each_arm_to_its_own_machine_role_and_every_port_entry_point():
    arms = table()
    assert arms, "the dispatcher binds no arm"
    for arm, role in arms.items():
        assert role == "bootwright.core.substrate_%s_machine" % arm
        declared = specs(role.split(".")[-1])
        assert set(PORT) <= set(declared), arm


def test_the_dispatchers_argument_specs_carry_no_arm_choices_so_its_named_fail_refuses():
    declared = specs("substrate_machine")
    assert set(PORT) | {"admit", "controller_restart", "seed_read", "seed_insert", "seed_eject"} == set(declared)
    for entry, spec in declared.items():
        arm = spec["options"]["bootwright_machine_arm"]
        assert arm["type"] == "str" and arm["required"] is True, entry
        assert "choices" not in arm, entry


def test_every_arm_choice_is_exactly_the_dispatch_table():
    arms = sorted(table())
    power = specs("machine_power")["power"]["options"]["bootwright_machine_power_request"]["options"]["arm"]
    assert sorted(power["choices"]) == arms and power["required"] is True
    read = specs("machine_power_read")["read"]["options"]["bootwright_machine_power_read_request"]["options"]
    target = read["targets"]["options"]["arm"]
    assert sorted(target["choices"]) == arms and target["required"] is True


@pytest.mark.parametrize("entry", PORT)
def test_each_entry_point_dispatches_under_its_own_key(entry):
    [task] = loaded(DISPATCHER / "tasks" / (entry + ".yml"))
    assert task["ansible.builtin.include_tasks"] == "dispatch.yml"
    assert task["vars"] == {"substrate_machine_entry": entry}


def dispatch():
    tasks = loaded(DISPATCHER / "tasks" / "dispatch.yml")
    refusal = next(index for index, task in enumerate(tasks) if FAIL in task)
    lookup = next(index for index, task in enumerate(tasks) if any(INCLUDE in child for child in role_tasks.flatten([task])))
    return tasks, refusal, lookup


def scope(arm, arms=None, entry="power"):
    return {"substrate_machine_arms": table() if arms is None else arms, "bootwright_machine_arm": arm,
            "substrate_machine_entry": entry}


def test_an_unlisted_arm_is_refused_by_name_before_any_lookup(plugins):
    tasks, refusal, lookup = dispatch()
    assert refusal < lookup
    task = tasks[refusal]
    assert not {"failed_when", "ignore_errors", "rescue"} & set(task)
    rendering = Templar(loader=LOADER, variables=scope(SYNTHETIC))
    assert rendering.evaluate_conditional(task["when"]) is True
    assert " ".join(rendering.template(task[FAIL]["msg"]).split()) == (
        "the substrate has no machine port for arm 'synthetic', so its power entry point did not run; "
        "plan the installation again with this release")
    for arm in table():
        assert Templar(loader=LOADER, variables=scope(arm)).evaluate_conditional(task["when"]) is False


def test_power_refuses_an_unlisted_arm_by_name_before_its_first_port_entry_point(plugins):
    power = loaded(ROLES / "machine_power" / "tasks" / "power.yml")
    entries = [(index, task[INCLUDE]) for index, task in enumerate(power) if INCLUDE in task]
    admit = [index for index, include in entries if include == {"name": "bootwright.core.substrate_machine", "tasks_from": "admit"}]
    port = [index for index, include in entries if include.get("tasks_from") in PORT]
    assert len(admit) == 1 and port and admit[0] < min(port)
    arm = power[admit[0]]["vars"]["bootwright_machine_arm"]
    request = {"bootwright_machine_power_request": {"arm": SYNTHETIC}}
    [refusal] = loaded(DISPATCHER / "tasks" / "admit.yml")
    rendering = Templar(loader=LOADER, variables=dict(request, substrate_machine_arms=table(),
                                                      bootwright_machine_arm=Templar(loader=LOADER, variables=request).template(arm)))
    assert rendering.evaluate_conditional(refusal["when"]) is True
    assert " ".join(rendering.template(refusal[FAIL]["msg"]).split()) == (
        "the substrate has no machine port for arm 'synthetic', so nothing was done; plan the installation again "
        "with this release")


# A synthetic arm added to the table alone, with no consumer edit, is reached
# by machine start and stop through its own power entry point and answers
# under the substrate's names.
@pytest.mark.parametrize("verb", ["start", "stop"])
def test_a_synthetic_arm_reaches_machine_power_through_its_own_entry_points(plugins, verb):
    driven = loaded(ROLES / "machine_power" / "tasks" / (verb + ".yml"))
    [include] = [task for task in driven if INCLUDE in task]
    assert include[INCLUDE] == {"name": "bootwright.core.substrate_machine", "tasks_from": "power"}
    request = {"bootwright_machine_power_request": {"arm": SYNTHETIC}}
    arm = Templar(loader=LOADER, variables=request).template(include["vars"]["bootwright_machine_arm"])
    arms = dict(table(), **{SYNTHETIC: "bootwright.core.substrate_synthetic_machine"})
    tasks, refusal, lookup = dispatch()
    rendering = Templar(loader=LOADER, variables=scope(arm, arms))
    assert rendering.evaluate_conditional(tasks[refusal]["when"]) is False
    [entered] = [task for task in role_tasks.flatten([tasks[lookup]]) if INCLUDE in task]
    assert rendering.template(entered[INCLUDE]["name"]) == "bootwright.core.substrate_synthetic_machine"
    assert rendering.template(entered[INCLUDE]["tasks_from"]) == "power"
    [published] = [task for task in role_tasks.flatten([tasks[lookup]]) if SET_FACT in task]
    assert rendering.template(published["vars"]["substrate_machine_prefix"]) == "substrate_synthetic_machine"
    answered = dict(scope(arm, arms), substrate_machine_prefix="substrate_synthetic_machine",
                    substrate_synthetic_machine_port_result={"power": "Off"})
    answer = Templar(loader=LOADER, variables=answered).template(published[SET_FACT]["substrate_machine_port_result"])
    assert answer == {"power": "Off"}


def epoch():
    import datetime
    return int(datetime.datetime.now(datetime.timezone.utc).timestamp())


# A caller's deadline (epoch seconds) ends an identity poll once no further
# read could start before it, whatever its retry count still allows; with no
# deadline the poll spends its count, as every read but a removal's probe does.
@pytest.mark.parametrize("path, register, inputs", [
    ("machine_ssh_identity/tasks/main.yml", "machine_ssh_identity_marker_read",
     lambda deadline: {"bootwright_machine_identity": {"retries": 20, "delay": 30, "deadline": deadline}}),
    ("substrate_libvirt_machine/tasks/identity_agent.yml", "substrate_libvirt_machine_marker_read",
     lambda deadline: {"substrate_libvirt_machine_identity_retries": 20, "substrate_libvirt_machine_identity_delay": 30,
                       "substrate_libvirt_machine_identity_deadline": deadline}),
], ids=["pinned-ssh", "libvirt-agent"])
def test_an_identity_poll_ends_at_its_callers_deadline(plugins, path, register, inputs):
    del plugins
    task = next(task for task in loaded(ROLES / path) if task.get("register") == register)
    unanswered = {register: {"rc": 255, "answered": False, "attempts": 1}}

    def stops(deadline):
        return Templar(loader=LOADER, variables=dict(inputs(deadline), **unanswered)).evaluate_conditional(task["until"])

    now = epoch()
    assert stops(now - 1) and stops(now + 20)
    assert not stops(now + 600) and not stops(0)


def test_shared_pinned_ssh_identity_accepts_the_complete_consumer_dictionary():
    from ansible.module_utils.common.arg_spec import ArgumentSpecValidator

    options = specs("machine_ssh_identity")["main"]["options"]
    identity = {"uri": "", "domain": "", "address": "192.0.2.11", "user": "bootwright", "file": "/private/fleet-key",
                "key": "ecdsa-sha2-nistp256 synthetic-key", "marker_path": "/private/marker", "host_key_path": "/private/host-key",
                "work": "/private/scratch", "retries": 0, "delay": 1}
    assert not ArgumentSpecValidator(options).validate({"bootwright_machine_identity": identity}).error_messages
    assert not ArgumentSpecValidator(options).validate({"bootwright_machine_identity": dict(identity, deadline=1796400000)}).error_messages
    for member in ("key", "file", "address", "work"):
        missing = {name: value for name, value in identity.items() if name != member}
        assert ArgumentSpecValidator(options).validate({"bootwright_machine_identity": missing}).error_messages
