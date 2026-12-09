"""A libvirt Machine removal reads its domain again before each delete.

The first read proves the domain shut off before any effect, and the removal
then stops the emulated controller. Someone outside Bootwright can still start
the domain afterwards, so the removal reads it again by UUID right before it
removes the controller and undefines the domain, and right before it deletes
the disk directory, and refuses with nothing more deleted when the domain
runs, a domain of another name took its UUID, or the hypervisor does not
answer. A refusal while the controller is only stopped starts it again, so the
machine stop the refusal names can run. A disk attached, missing or changed
outside the apply is custody drift, which refuses the removal before any
effect; a definition that drifted alone does not.
"""

from __future__ import annotations

import pathlib

import pytest
import yaml

from ansible_collections.bootwright.core.tests.unit import role_tasks

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "substrate_libvirt_machine"
DIRECTORY = "/var/lib/libvirt/images/bootwright/lab/machines/node-1"
REQUEST = {
    "version": "machine-libvirt-v1", "uri": "qemu:///system", "domain": "bootwright-lab-node-1",
    "uuid": "4c0a4300-aa43-458c-86d7-ac2256d1fc01", "directory": DIRECTORY,
    "identity": {"context": "lab", "object": "node-1"}, "controller": {"unit": "bootwright-lab-node-1-bmc"},
}
INSPECT = "bootwright.core.libvirt_domain_inspect"
READ = "Read the machine again by UUID before "


def observation(state, answered=True, holder=""):
    defined = state != "absent"
    return {"absent": not defined and answered, "answered": answered, "domain": REQUEST["domain"] if defined else "", "owned": defined,
            "state": state if defined else "", "unit": "active", "uuid": REQUEST["uuid"] if defined else "",
            "uuidHolder": holder}


def removal(states):
    """Run destroy.yml with the domain answering `states` to successive reads; every effect it reached, the refusal and its message."""
    reads, effects, reasons = list(states), [], []

    def execute(task, templar):
        if INSPECT in task:
            return {"changed": False, "observation": reads.pop(0)}
        if "bootwright.core.infra_service_ownership" in task:
            state = task["bootwright.core.infra_service_ownership"]["state"]
            recorded = {"stopped": "/usr/bin/systemctl stop", "removed-unit": "delete controller unit",
                        "removed-directory": "delete controller directory"}
            if state in recorded:
                effects.append(recorded[state])
            return {"changed": state in recorded, "held": True, "owned": True}
        if task.get("bootwright.core.libvirt_disk_ownership", {}).get("state") == "absent":
            effects.append("delete " + DIRECTORY)
            return {"changed": True}
        if "ansible.builtin.command" in task:
            argv = templar.template(task["ansible.builtin.command"]["argv"])
            effects.append(" ".join(argv[:1] + argv[3:5] if argv[0] == "/usr/bin/virsh" else argv[:2]))
            return {"changed": True, "rc": 0, "stdout": "", "stderr": ""}
        if "ansible.builtin.file" in task:
            effects.append("delete " + templar.template(task["ansible.builtin.file"]["path"]))
            return {"changed": True}
        if "bootwright.core.hosted_area" in task and task["bootwright.core.hosted_area"]["state"] == "absent":
            effects.append("delete hosted area")
            return {"changed": True}
        protocol = task.get("bootwright.core.substrate_libvirt_machine_protocol", {})
        if protocol.get("phase") == "refused":
            reasons.append(templar.template(protocol["reason"]))
        if any(key.startswith("bootwright.") for key in task):
            return {"changed": False}
        return None

    variables = {**role_tasks.role_defaults(ROLE), "bootwright_substrate_machine_request": REQUEST,
                 "bootwright_substrate_machine_digest": "d" * 64}
    interpreter = role_tasks.Interpreter(ROLE, variables, execute)
    try:
        interpreter.run("destroy.yml")
    except role_tasks.TaskFailed as failure:
        return effects, failure.task["name"], reasons[-1] if reasons else failure.result.get("msg", "")
    return effects, None, ""


def controller_kept(effects):
    return not any(effect.startswith("delete ") and effect != "delete " + DIRECTORY for effect in effects) \
        and "/usr/bin/podman rm" not in effects


def test_a_removal_of_a_machine_that_stays_shut_off_deletes_everything():
    effects, refused, _message = removal([observation("shut off")] * 2 + [observation("absent")] * 2)
    assert refused is None
    assert "/usr/bin/virsh undefine --tpm" in effects and "delete " + DIRECTORY in effects
    assert not controller_kept(effects)


@pytest.mark.parametrize("started", [observation("running"), observation("paused"), observation(""), observation("absent", answered=False),
                                     observation("absent", holder="renamed-by-hand")])
def test_a_machine_changed_before_its_undefine_refuses_with_its_controller_running_again(started):
    effects, refused, message = removal([observation("shut off"), started])
    assert effects == ["/usr/bin/systemctl stop", "/usr/bin/systemctl start"], effects
    if started["uuidHolder"]:
        assert refused == "Refuse to remove a machine that changed during its removal"
        assert "destroy renamed-by-hand, rename it back with virsh domrename renamed-by-hand" in " ".join(message.split())
    else:
        assert refused == "Stop after publishing the libvirt Machine refusal"
        assert message == ("machine-not-shut-off" if started["answered"] and started["state"] else "machine-shutdown-unproved")


@pytest.mark.parametrize("appeared", [observation("running"), observation("absent", holder="renamed-by-hand")])
def test_a_machine_that_appears_after_its_undefine_keeps_its_disks_and_names_the_hypervisor_remedy(appeared):
    effects, refused, message = removal([observation("shut off"), observation("shut off"), appeared])
    assert refused.startswith("Refuse to delete the disks")
    assert "/usr/bin/virsh undefine --tpm" in effects and "delete " + DIRECTORY not in effects
    if appeared["uuidHolder"]:
        assert "virsh --connect qemu:///system destroy " + appeared["uuidHolder"] in " ".join(message.split()), message
    else:
        assert "did not prove the Machine domain gone" in message


def test_each_read_by_uuid_names_a_uuid_holder_and_precedes_what_it_guards():
    tasks = role_tasks.flatten(yaml.safe_load((ROLE / "tasks" / "destroy.yml").read_text()))
    reads = [index for index, task in enumerate(tasks) if task.get("name", "").startswith(READ)]
    assert len(reads) == 2
    for index in reads:
        assert tasks[index][INSPECT]["power_only"] is True and tasks[index][INSPECT]["uuid_holder"] is True, tasks[index]
    removals = [index for index, task in enumerate(tasks)
                if "undefine" in (task.get("ansible.builtin.command") or {}).get("argv", [])
                or "rm" in (task.get("ansible.builtin.command") or {}).get("argv", [])
                or (task.get("bootwright.core.infra_service_ownership") or {}).get("state") in ("removed-unit", "removed-directory")
                or (task.get("bootwright.core.libvirt_disk_ownership") or {}).get("state") == "absent"
                or (task.get("bootwright.core.hosted_area") or {}).get("state") == "absent"]
    disks = next(index for index in removals
                 if (tasks[index].get("bootwright.core.libvirt_disk_ownership") or {}).get("state") == "absent")
    stop = next(index for index, task in enumerate(tasks)
                if (task.get("bootwright.core.infra_service_ownership") or {}).get("state") == "stopped")
    undefine = next(task["ansible.builtin.command"]["argv"] for task in tasks
                    if "undefine" in task.get("ansible.builtin.command", {}).get("argv", []))
    assert undefine[-1] == "{{ bootwright_substrate_machine_request.uuid }}"
    assert stop < reads[0] < min(removals) and reads[1] < disks
    between = tasks[reads[1] + 1:disks]
    assert all("ansible.builtin.assert" in task for task in between), between
    assert all(removal < reads[1] or removal >= disks for removal in removals)


def test_a_removal_refused_for_a_renamed_domain_is_admitted_once_it_is_stopped_and_renamed_back():
    effects, refused, message = removal([observation("absent", holder="renamed-by-hand")])
    assert refused == "Refuse to remove a machine whose UUID a domain of another name holds" and effects == []
    remedy = " ".join(message.split())
    stop = "virsh --connect qemu:///system destroy renamed-by-hand"
    rename = "virsh domrename renamed-by-hand " + REQUEST["domain"]
    assert stop in remedy and rename in remedy and remedy.index(stop) < remedy.index(rename), remedy

    effects, refused, _message = removal([observation("shut off")] * 2 + [observation("absent")] * 2)
    assert refused is None and "/usr/bin/virsh undefine --tpm" in effects and "delete " + DIRECTORY in effects


def test_a_domain_with_changed_disk_custody_refuses_its_removal_before_any_effect():
    effects, refused, _message = removal([dict(observation("shut off"), custodyDrift=True)])
    assert refused == "Refuse to remove a domain with changed disk custody" and effects == []


def test_disk_custody_changed_before_the_undefine_refuses_with_the_disks_and_domain_kept():
    effects, refused, message = removal([observation("shut off"), dict(observation("shut off"), custodyDrift=True)])
    assert refused == "Stop after publishing the libvirt Machine refusal", (refused, message)
    assert effects == ["/usr/bin/systemctl stop", "/usr/bin/systemctl start"], effects


def test_a_domain_whose_definition_alone_drifted_is_removed():
    drifted = dict(observation("shut off"), custodyDrift=False, definition={"memoryBytes": 1 << 30, "vcpu": 1})
    effects, refused, _message = removal([drifted] * 2 + [observation("absent")] * 2)
    assert refused is None
    assert "/usr/bin/virsh undefine --tpm" in effects and "delete " + DIRECTORY in effects
