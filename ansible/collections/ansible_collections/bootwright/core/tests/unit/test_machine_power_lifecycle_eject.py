"""A lifecycle start of a Machine found off ejects its media before it boots.

The engine's power session starts a Machine an interrupted installation may
have left with its installer media inserted. The start ejects whatever the
device presents, reads the device again, and only then proves the device
empty, so it never boots the installer and never dead-ends on media a later
eject in the same step would have removed.
"""

from __future__ import annotations

import pathlib

from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

POWER = pathlib.Path(__file__).resolve().parents[2] / "roles" / "machine_power" / "tasks" / "power.yml"


def tasks():
    return [task for task in LOADER.load_from_file(str(POWER), trusted_as_template=True) if isinstance(task, dict)]


def index(name):
    found = [position for position, task in enumerate(tasks()) if task.get("name") == name]
    assert len(found) == 1, "%d tasks named %r" % (len(found), name)
    return found[0]


def test_the_eject_and_the_second_read_precede_the_empty_device_proof():
    eject = index("Eject the media a Machine found off presents before its lifecycle start")
    reread = index("Read the media again after the eject")
    retained = index("Retain the answer read after the eject")
    proof = index("Prove a lifecycle power request can safely use the installed guest")
    start = index("Start the machine and poll it to on")
    assert eject < reread < retained < proof < start


def test_only_a_lifecycle_start_of_a_machine_found_off_with_media_ejects():
    task = tasks()[index("Eject the media a Machine found off presents before its lifecycle start")]
    assert task["ansible.builtin.include_tasks"] == "eject.yml"
    when = " ".join(task["when"])
    assert "machine_power_check_boot_media" in when
    assert "machine_power_before.power | default('') == 'Off'" in when
    assert "media_state | default('unknown') != 'none'" in when


def test_the_second_read_asks_for_the_media_state():
    task = tasks()[index("Read the media again after the eject")]
    assert task["ansible.builtin.include_role"]["tasks_from"] == "state_read"
    assert "'media': true" in task["vars"]["bootwright_machine_port"]
    assert task["when"] == "machine_power_ejected is defined"


def test_a_transport_failure_of_the_second_read_is_named_before_the_proof():
    retained = index("Retain the answer read after the eject")
    named = index("Report a transport failure during the read after the eject")
    proof = index("Prove a lifecycle power request can safely use the installed guest")
    task = tasks()[named]
    assert retained < named < proof
    assert task["ansible.builtin.import_tasks"] == "transport_refusal.yml"
    assert task["vars"]["machine_power_transport_result"] == "{{ machine_power_before | default({}) }}"
    assert "when" not in task, "the classified result alone decides whether to publish the refusal"


def test_an_unanswered_read_after_the_eject_refuses_before_the_power_proof():
    named = index("Report a transport failure during the read after the eject")
    refused = index("Stop at a media read the management controller did not answer")
    proof = index("Prove a lifecycle power request can safely use the installed guest")
    task = tasks()[refused]
    assert named < refused < proof
    assert "when" not in task
    assert task["ansible.builtin.assert"]["that"] == ["machine_power_before.msg is not defined"]
    assert "bootwright.core.printable)[:512]" in task["ansible.builtin.assert"]["fail_msg"]
