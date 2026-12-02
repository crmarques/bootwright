"""A libvirt Machine removal reads its domain again before each delete.

The first read proves the domain shut off before any effect, and the removal
then stops the emulated controller. Someone outside Bootwright can still start
the domain afterwards, so the removal reads it again by UUID right before it
undefines the domain and right before it deletes the disk directory, and
refuses with nothing more deleted when the domain runs or the hypervisor does
not answer.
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


def observation(state, answered=True):
    defined = state != "absent"
    return {"answered": answered, "domain": REQUEST["domain"] if defined else "", "owned": defined,
            "state": state if defined else "", "unit": "active", "uuid": REQUEST["uuid"] if defined else ""}


def removal(states):
    """Run destroy.yml with the domain answering `states` to successive reads; every effect it reached."""
    reads, effects = list(states), []

    def execute(task, templar):
        if INSPECT in task:
            return {"changed": False, "observation": reads.pop(0)}
        if "ansible.builtin.command" in task:
            argv = templar.template(task["ansible.builtin.command"]["argv"])
            effects.append(" ".join(argv[:1] + argv[3:5] if argv[0] == "/usr/bin/virsh" else argv[:2]))
            return {"changed": True, "rc": 0, "stdout": "", "stderr": ""}
        if "ansible.builtin.file" in task:
            effects.append("delete " + templar.template(task["ansible.builtin.file"]["path"]))
            return {"changed": True}
        if any(key.startswith("bootwright.") for key in task):
            return {"changed": False}
        return None

    variables = {**role_tasks.role_defaults(ROLE), "bootwright_substrate_machine_request": REQUEST,
                 "bootwright_substrate_machine_digest": "d" * 64}
    interpreter = role_tasks.Interpreter(ROLE, variables, execute)
    try:
        interpreter.run("destroy.yml")
    except role_tasks.TaskFailed as failure:
        return effects, failure.task["name"]
    return effects, None


def test_a_removal_of_a_machine_that_stays_shut_off_deletes_everything():
    effects, refused = removal([observation("shut off")] * 3 + [observation("absent")])
    assert refused is None
    assert "/usr/bin/virsh undefine --nvram" in effects and "delete " + DIRECTORY in effects


@pytest.mark.parametrize("started", [observation("running"), observation("paused"), observation("absent", answered=False)])
def test_a_machine_started_before_its_undefine_refuses_with_nothing_more_deleted(started):
    effects, refused = removal([observation("shut off"), started])
    assert refused == "Refuse to undefine a machine that is no longer shut off or gone"
    assert not any(effect.startswith("/usr/bin/virsh") for effect in effects)
    assert "delete " + DIRECTORY not in effects
    assert effects[0] == "/usr/bin/systemctl stop", effects


def test_a_machine_started_after_its_undefine_keeps_its_disks():
    effects, refused = removal([observation("shut off"), observation("shut off"), observation("running")])
    assert refused == "Refuse to delete the disks of a machine that is no longer shut off or gone"
    assert "/usr/bin/virsh undefine --nvram" in effects and "delete " + DIRECTORY not in effects


def test_a_read_by_uuid_precedes_the_undefine_and_each_recursive_disk_delete():
    tasks = role_tasks.flatten(yaml.safe_load((ROLE / "tasks" / "destroy.yml").read_text()))
    guarded = [index for index, task in enumerate(tasks)
               if "undefine" in (task.get("ansible.builtin.command") or {}).get("argv", [])
               or (task.get("ansible.builtin.file") or {}).get("path") == "{{ bootwright_substrate_machine_request.directory }}"]
    assert len(guarded) == 2
    stop = next(index for index, task in enumerate(tasks) if "stop" in (task.get("ansible.builtin.command") or {}).get("argv", []))
    for index in guarded:
        effects = [task for task in tasks[stop:index] if not any(key.endswith("_protocol") for key in task)]
        read, refusal = effects[-2:]
        assert read["name"].startswith(READ) and read[INSPECT]["power_only"] is True, read
        assert refusal["ansible.builtin.assert"]["that"][0] == read["register"] + ".observation.answered", refusal
