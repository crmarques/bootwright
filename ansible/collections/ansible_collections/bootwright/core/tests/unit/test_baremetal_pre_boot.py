"""A physical machine is erased only while it answers as the system this operation proved.

Both consumers of the bare-metal pre-boot proof (roles/substrate_baremetal_machine/
tasks/pre_boot.yml), the managed-OS installation and the cluster boot, repeat it
immediately before destructive media is inserted. It refuses a declaration with
no NIC, whose complete set would prove nothing, and compares the UUID and serial
the controller reports with the pin the Machine's bare-metal block proved
earlier in the same operation, exactly as a day-2 power operation does
(test_machine_power_pin.py, specs/substrates.md): the UUID other than in letter
case or surrounding space, the serial other than in surrounding space, a value
the proof recorded empty not at all, and no pin nothing.

Each consumer receives the pin base64-encoded in its material, which the runner
passes as --extra-vars @request.json with every string marked unsafe, so
ansible-core reads it as data and never renders it
(test_request_strings_are_data.py). These cases load the material trusted as a
template on purpose, as ansible-core would read it unmarked, so the encoding
alone keeps a raw value from being evaluated; they render the proof's variables
through each consumer's own include and evaluate the proof's real `that`
expressions.
Rendering needs Ansible's controller (DataLoader and Templar), which ansible-test
does not offer to unit tests under tests/unit/plugins, so these checks live here.
"""

from __future__ import annotations

import base64
import json
import pathlib

import pytest
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLES = pathlib.Path(__file__).resolve().parents[2] / "roles"
BAREMETAL = ROLES / "substrate_baremetal_machine"
MANAGED_OS = ROLES / "managedos_install_anaconda"
CLUSTER = ROLES / "containercluster_install_agent"

ASSERT = "ansible.builtin.assert"
INCLUDE = "ansible.builtin.include_role"
INSPECT = "bootwright.core.redfish_system_inspect"
OBSERVED = "substrate_baremetal_machine_target"
PINS = ("substrate_baremetal_machine_target_pinned_uuid_base64", "substrate_baremetal_machine_target_pinned_serial_base64")

ENDPOINT = "https://metal-bmc.lab.example.test/redfish/v1/Systems/1"
UUID = "4c4c4544-0042-3510-8052-b4c04f4d4e31"
SERIAL = "CZJ2440ABC"
TEMPLATE = "{{ 6 * 7 }}"
MACS = ["aa:bb:cc:dd:ee:02", "aa:bb:cc:dd:ee:01"]
DECLARED = {"interfaces": [{"macAddress": MACS[0], "name": "enp2s0"}, {"macAddress": MACS[1], "name": "enp1s0"}]}
REMEDY = ("correct spec.hardware.bmc.address, or destroy and apply this context so the machine is "
          "proved again")


def loaded(path):
    """A task file as a play loads it: its templates trusted."""
    return [task for task in LOADER.load_from_file(str(path), trusted_as_template=True) if isinstance(task, dict)]


def one(found, description):
    assert len(found) == 1, "%d tasks %s" % (len(found), description)
    return found[0]


def proof():
    """The target proof pre_boot.yml makes before the firmware step and, when
    that step changed anything, again after it."""
    return loaded(BAREMETAL / "tasks" / "target_proof.yml")


def asserting(needle, description):
    return one([task for task in proof() if ASSERT in task and needle in json.dumps(task[ASSERT])], description)


def pinned():
    return asserting(PINS[0], "compare the pin")


def declared():
    return asserting("substrate_baremetal_machine_target_expected", "compare the declared NICs")


def include(role):
    """A consumer's bare-metal pre-boot include, by its role and the tasks_from stem."""
    return one([task for task in role_tasks.flatten(loaded(role / "tasks" / "boot.yml"))
                if (task.get(INCLUDE) or {}).get("tasks_from") == "pre_boot"],
               "include the bare-metal pre-boot proof")


def encoded(value):
    return base64.b64encode(value.encode()).decode()


def written(tmp_path, variables):
    """Variables as the runner writes them and ansible-core loads them."""
    path = tmp_path / "request.json"
    path.write_text(json.dumps(variables))
    # The loader caches by path, and every case writes the same path.
    return LOADER.load_from_file(str(path), cache="none", trusted_as_template=True)


def machine_port(suffix):
    """The machine port Go freezes for a physical Machine whose material is under suffix."""
    return {"endpoint": ENDPOINT, "verify": True, "userVariable": "controllerUser" + suffix, "passwordVariable": "controllerPassword" + suffix,
            "pinnedUUIDVariable": "pinnedUUIDBase64" + suffix, "pinnedSerialVariable": "pinnedSerialBase64" + suffix}


def managed_os(tmp_path, pins, hardware):
    """The managed-OS installation of one physical Machine."""
    material = {"controllerUser": str(tmp_path / "bmc-user"), "controllerPassword": str(tmp_path / "bmc-password")}
    variables = dict(LOADER.load_from_file(str(MANAGED_OS / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(written(tmp_path, {
        "bootwright_os_install_material": material,
        "bootwright_os_install_values": pins,
        "bootwright_os_install_request": {"identity": {"object": "metal"}, "target": {
            "controller": {"endpoint": ENDPOINT, "tlsVerify": True}, "hardware": hardware,
            "machinePort": machine_port(""), "physical": True, "substrate": "baremetal"}},
    }))
    variables.update(include(MANAGED_OS)["vars"])
    return variables


def cluster(tmp_path, pins, hardware):
    """Node 1 of a cluster whose node 0 carries another machine's pin, so a
    proof that read node 0's shows."""
    material = {
        "controllerUserNode1": str(tmp_path / "bmc-user"), "controllerPasswordNode1": str(tmp_path / "bmc-password"),
    }
    values = {
        "pinnedUUIDBase64Node0": encoded("4c4c4544-0042-3510-8052-b4c04f4d4e30"),
        "pinnedSerialBase64Node0": encoded("CZJ2440AB0"),
    }
    values.update({key + "Node1": value for key, value in pins.items()})
    node = {"controller": {"endpoint": ENDPOINT, "tlsVerify": True}, "hardware": hardware, "machine": "metal",
            "machinePort": machine_port("Node1"), "name": "master-1", "physical": True, "substrate": "baremetal"}
    variables = dict(LOADER.load_from_file(str(CLUSTER / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(written(tmp_path, {"bootwright_cluster_install_material": material, "bootwright_cluster_install_values": values}))
    variables.update({"containercluster_install_agent_node": node, "containercluster_install_agent_index": 1})
    variables.update(include(CLUSTER)["vars"])
    return variables


CONSUMERS = {"managed OS": managed_os, "cluster": cluster}


def scope(tmp_path, consumer, observation, pin_uuid=None, pin_serial=None, hardware=None):
    """One consumer's proof of the machine, with what its controller reported."""
    pins = {}
    if pin_uuid is not None:
        pins["pinnedUUIDBase64"] = encoded(pin_uuid)
    if pin_serial is not None:
        pins["pinnedSerialBase64"] = encoded(pin_serial)
    variables = dict(LOADER.load_from_file(str(BAREMETAL / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(CONSUMERS[consumer](tmp_path, pins, DECLARED if hardware is None else hardware))
    variables[OBSERVED] = {"observation": observation}
    return variables


def reported(uuid=UUID, serial=SERIAL):
    """What redfish_system_inspect reports; every field is "" when the system read fails."""
    return {"addresses": list(MACS), "failures": [], "manufacturer": "Dell Inc.", "media": {},
            "model": "PowerEdge R740", "power": "Off", "serial": serial, "uuid": uuid}


def accepts(task, variables):
    """Whether an assertion holds, each item evaluated as the assert action does."""
    rendering = Templar(loader=LOADER, variables=variables)
    return all(rendering.evaluate_conditional(item) for item in task[ASSERT]["that"])


def test_the_pin_is_compared_after_the_inventory_and_before_the_power_state():
    tasks = proof()
    read = one([index for index, task in enumerate(tasks) if INSPECT in task], "read the machine")
    power = one([index for index, task in enumerate(tasks)
                 if ASSERT in task and "observation.power" in json.dumps(task[ASSERT])], "compare the power state")
    assert read < tasks.index(declared()) < tasks.index(pinned()) < power
    assert tasks[read]["register"] == OBSERVED and tasks[read]["no_log"] is True
    assert pinned()[ASSERT]["quiet"] is True
    assert not {"no_log", "when"} & set(pinned())
    for task in (declared(), pinned()):
        assert not {"failed_when", "ignore_errors"} & set(task)


INCLUDE_TASKS = "ansible.builtin.include_tasks"


def test_the_firmware_step_runs_between_two_target_proofs_and_before_the_tpm_check():
    tasks = loaded(BAREMETAL / "tasks" / "pre_boot.yml")
    included = [(index, task[INCLUDE_TASKS]) for index, task in enumerate(tasks) if INCLUDE_TASKS in task]
    assert [name for _index, name in included] == ["target_proof.yml", "firmware.yml", "target_proof.yml"]
    tpm = one([index for index, task in enumerate(tasks)
               if ASSERT in task and "tpm_usable" in json.dumps(task[ASSERT])], "require the TPM")
    assert included[-1][0] < tpm
    assert not any(INSPECT in task for task in tasks)
    again = tasks[included[-1][0]]
    assert "substrate_baremetal_machine_firmware.changed | default(false) | bool" in again["when"]
    firmware = loaded(BAREMETAL / "tasks" / "firmware.yml")
    assert not any(INSPECT in task or INCLUDE_TASKS in task for task in firmware)


def test_a_material_value_is_evaluated_when_it_is_read(tmp_path):
    variables = managed_os(tmp_path, {"raw": TEMPLATE}, DECLARED)
    rendering = Templar(loader=LOADER, variables=variables)
    assert rendering.evaluate_expression(trust_as_template("bootwright_os_install_values.raw")) == 42


COMPARED = {
    "the same system": (reported(), UUID, SERIAL, True),
    "another uuid": (reported(uuid="4c4c4544-0042-3510-8052-b4c04f4d4e32"), UUID, SERIAL, False),
    "another serial": (reported(serial="CZJ2440ABD"), UUID, SERIAL, False),
    "the uuid in other case and space": (reported(uuid=" " + UUID.upper() + "\n"), UUID, SERIAL, True),
    "a pin recorded in upper case": (reported(uuid=UUID.upper()), UUID.upper(), SERIAL, True),
    "a pin in upper case against a lower-case report": (reported(), UUID.upper(), SERIAL, True),
    "the serial in surrounding space": (reported(serial=" " + SERIAL + " "), UUID, SERIAL, True),
    "the serial in other case": (reported(serial=SERIAL.lower()), UUID, SERIAL, False),
    "no pinned serial": (reported(serial="another"), UUID, None, True),
    "no pinned uuid": (reported(uuid="another"), None, SERIAL, True),
    "a pinned uuid reported empty": (reported(uuid=""), UUID, SERIAL, False),
    "a pinned serial reported empty": (reported(serial=""), UUID, SERIAL, False),
    "an unreadable controller": (reported(uuid="", serial=""), UUID, SERIAL, False),
    "a template pin against its value": (reported(uuid="42", serial="42"), TEMPLATE, TEMPLATE, False),
    "a template pin against its text": (reported(uuid=TEMPLATE, serial=TEMPLATE), TEMPLATE, TEMPLATE, True),
}


@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
@pytest.mark.parametrize("observation, pin_uuid, pin_serial, same", COMPARED.values(), ids=COMPARED.keys())
def test_a_physical_target_is_compared_with_the_pin_its_machine_block_proved(
        tmp_path, consumer, observation, pin_uuid, pin_serial, same):
    assert accepts(pinned(), scope(tmp_path, consumer, observation, pin_uuid, pin_serial)) is same


@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_a_machine_with_no_pin_is_compared_with_nothing(tmp_path, consumer):
    assert accepts(pinned(), scope(tmp_path, consumer, reported(uuid="another", serial="another"))) is True


@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_a_declaration_with_no_nic_proves_nothing_and_is_refused(tmp_path, consumer):
    assert accepts(declared(), scope(tmp_path, consumer, reported())) is True
    assert accepts(declared(), scope(tmp_path, consumer, reported(), hardware={"interfaces": []})) is False


def test_a_managed_os_target_frozen_without_hardware_is_refused(tmp_path):
    assert accepts(declared(), scope(tmp_path, "managed OS", reported(), hardware={})) is False


@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_the_refusal_names_the_controller_and_the_remedy_and_no_identity(tmp_path, consumer):
    variables = scope(tmp_path, consumer, reported(uuid="4c4c4544-0042-3510-8052-b4c04f4d4e32", serial="CZJ2440ABD"),
                      UUID, SERIAL)
    assert accepts(pinned(), variables) is False
    message = Templar(loader=LOADER, variables=variables).template(pinned()[ASSERT]["fail_msg"])
    assert message == (
        "the machine answering at %s is not the system this operation proved for its Machine, so it must not be "
        "erased; %s" % (ENDPOINT, REMEDY))


def test_the_managed_os_hands_its_proof_the_pin_or_nothing(tmp_path):
    arguments = include(MANAGED_OS)["vars"]["bootwright_machine_port"]
    for pins, want in (
            ({"pinnedUUIDBase64": encoded(UUID), "pinnedSerialBase64": encoded(SERIAL)}, (encoded(UUID), encoded(SERIAL))),
            ({}, ("", ""))):
        rendering = Templar(loader=LOADER, variables=managed_os(tmp_path, pins, DECLARED))
        assert tuple(rendering.template(arguments)[name] for name in ("pinned_uuid_base64", "pinned_serial_base64")) == want


# The repeated proof names what it lacks from the declaration and the client's
# own positional lines: each declared address the inventory does not report,
# the number of reported addresses the declaration does not name and each
# member that proved nothing, never an address, UUID or serial the controller
# reported.
@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_the_hardware_refusal_names_the_unreported_addresses_and_the_failures(tmp_path, consumer):
    observation = dict(reported(), addresses=[MACS[1], "aa:bb:cc:dd:ee:09"],
                       failures=["member[2] reports no hardware address"])
    variables = scope(tmp_path, consumer, observation)
    assert accepts(declared(), variables) is False
    message = Templar(loader=LOADER, variables=variables).template(declared()[ASSERT]["fail_msg"])
    assert message.endswith("so it must not be erased; declared addresses not reported: %s; reported addresses not "
                            "declared: 1; inventory failures: member[2] reports no hardware address" % MACS[0])
    for value in (UUID, SERIAL, "aa:bb:cc:dd:ee:09"):
        assert value not in message


# The proof is set equality: a complete inventory that reports one address the
# Machine does not declare is another server, or one re-cabled since.
@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_an_extra_reported_address_refuses(tmp_path, consumer):
    observation = dict(reported(), addresses=MACS + ["aa:bb:cc:dd:ee:09"])
    assert accepts(declared(), scope(tmp_path, consumer, observation)) is False


@pytest.mark.parametrize("consumer", sorted(CONSUMERS))
def test_the_hardware_refusal_names_none_when_nothing_is_missing(tmp_path, consumer):
    observation = dict(reported(), uuid="", serial="")
    variables = scope(tmp_path, consumer, observation)
    message = Templar(loader=LOADER, variables=variables).template(declared()[ASSERT]["fail_msg"])
    assert message.endswith("declared addresses not reported: none; reported addresses not declared: 0; "
                            "inventory failures: none")


def test_guarded_installer_records_handoff_after_proof_and_before_insert():
    tasks = loaded(MANAGED_OS / "tasks" / "boot.yml")
    proof_task = tasks.index(include(MANAGED_OS))
    receipt = next(index for index, task in enumerate(tasks)
                   if "bootwright.core.private_file" in task and "boot_handoff" in str(task))
    insert = next(index for index, task in enumerate(tasks)
                  if task.get(INCLUDE, {}).get("tasks_from") == "media_insert")
    flushed = next(index for index, task in enumerate(tasks)
                   if "/usr/bin/sync" in task.get("ansible.builtin.command", {}).get("argv", []))
    assert proof_task < receipt < flushed < insert

    apply = role_tasks.flatten(loaded(MANAGED_OS / "tasks" / "apply.yml"))
    recover = next(index for index, task in enumerate(apply)
                   if task.get("ansible.builtin.include_tasks") == "guard_handoff.yml")
    clear = next(index for index, task in enumerate(apply)
                 if task.get("bootwright.core.hosted_publication_owner", {}).get("state") == "rebuilt"
                 and task["bootwright.core.hosted_publication_owner"]["kind"] == "installer-work")
    assert recover < clear


# Proves: OS-70
@pytest.mark.parametrize("exists,proved,resume,expected", [
    (False, False, "", True), (True, False, "", False), (True, True, "", True),
    (True, False, "retry", True), (True, False, "await", False)])
def test_guarded_installation_requires_positive_recovery_after_handoff(exists, proved, resume, expected):
    assertion = next(task for task in loaded(MANAGED_OS / "tasks" / "guard_handoff.yml") if ASSERT in task)
    variables = {
        "managedos_install_anaconda_handoff": {"stat": {"exists": exists}},
        "bootwright_os_install_material": {}, "bootwright_os_install_values": {"installationProved": proved},
        "managedos_install_anaconda_resume": resume,
    }
    rendering = Templar(loader=LOADER, variables=variables)
    assert all(rendering.evaluate_conditional(item) for item in assertion[ASSERT]["that"]) == expected
