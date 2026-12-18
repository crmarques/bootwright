"""An interrupted installation records how far it got and continues from there.

roles/managedos_install_anaconda/tasks/boot.yml records the hand-off and the
digest of the private media token before it inserts the installer media, the
installer start right before it powers the machine on and the power-on once
the controller acknowledged it (OS-69). observe.yml reads them with the power
and the class of the inserted media and publishes them as the completion's
`resume` evidence, from which internal/providers/os_install.go chooses the
continuation (OS-70). apply.yml then never rebuilds the work area for any
continuation but `retry` and never boots an installer for `await` or
`answer`, and guard_handoff.yml takes the media back out, and proves it out,
before a `retry` rebuilds the work area.
"""

from __future__ import annotations

import pathlib

import pytest

from ansible.template import Templar, trust_as_template

from ansible_collections.bootwright.core.plugins.action import managedos_install_protocol as protocol
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

TASKS = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda" / "tasks"
RUNNING = "not (managedos_install_anaconda_resumes_running | bool)"
BUILT = "not (managedos_install_anaconda_resumes_built | bool)"


def flattened(name):
    return list(role_tasks.flatten([task for task in LOADER.load_from_file(str(TASKS / name)) if isinstance(task, dict)]))


def named(tasks, name):
    found = [task for task in tasks if task.get("name") == name]
    assert len(found) == 1, "%d tasks named %r" % (len(found), name)
    return found[0]


# Proves: OS-69
def test_the_start_is_recorded_after_the_insert_and_before_the_power_on():
    tasks = flattened("boot.yml")
    handoff = tasks.index(named(tasks, "Record that the guarded installer may be handed to the machine"))
    insert = tasks.index(named(tasks, "Insert the published installer image as virtual media"))
    started = tasks.index(named(tasks, "Record that the installer is about to start on the machine"))
    flushed = tasks.index(named(tasks, "Flush the installer start record before the machine powers on"))
    boot = tasks.index(named(tasks, "Boot a machine this substrate created from that media"))
    powered = tasks.index(named(tasks, "Record that the controller powered the machine on from the installer"))
    synced = tasks.index(named(tasks, "Flush the installer power-on record"))
    token = tasks.index(named(tasks, "Record the digest of the private media token handed to the machine"))
    assert token < handoff < insert < started < flushed < boot < powered < synced
    assert tasks[started]["bootwright.core.private_file"]["path"] == "{{ managedos_install_anaconda_boot_started }}"
    assert tasks[powered]["bootwright.core.private_file"]["path"] == "{{ managedos_install_anaconda_boot_powered_on }}"
    assert "hash(\"sha256\")" in tasks[token]["bootwright.core.private_file"]["content"] and tasks[token]["no_log"]
    for flush in (flushed, synced):
        assert tasks[flush]["ansible.builtin.command"]["argv"][:2] == ["/usr/bin/sync", "-f"]


# Proves: OS-70, OS-71
def test_a_continuation_that_boots_no_installer_is_never_rebuilt():
    tasks = flattened("apply.yml")
    build = named(tasks, "Build and verify the declared Anaconda image")
    boot = named(tasks, "Boot the machine from its own installer image")
    wait = named(tasks, "Wait for the installer to write the disk and boot what it installed")
    assert BUILT in build["when"] and RUNNING in boot["when"]
    assert "managedos_install_anaconda_resume != 'answer'" in wait["when"]
    defaults = (TASKS.parent / "defaults" / "main.yml").read_text()
    assert "managedos_install_anaconda_resumes_running: \"{{ managedos_install_anaconda_resume in ['await', 'answer'] }}\"" in defaults
    assert ("managedos_install_anaconda_resumes_built: \"{{ managedos_install_anaconda_resume in"
            " ['await', 'answer', 'installed', 'proved'] }}\"") in defaults


# Proves: OS-70
def test_a_retry_ejects_the_earlier_media_before_the_work_area_is_rebuilt():
    tasks = flattened("guard_handoff.yml")
    read = tasks.index(named(tasks, "Read that no installer power-on was recorded"))
    refuse = tasks.index(named(tasks, "Refuse a retry once an installer power-on was recorded"))
    eject = tasks.index(named(tasks, "Eject the earlier attempt's installer media"))
    ejected = tasks.index(named(tasks, "Stop at an eject the management controller did not complete"))
    guard = tasks.index(named(tasks, "Stop when a guarded installer may have touched storage"))
    assert read < refuse < eject < ejected < guard
    assert tasks[read]["ansible.builtin.stat"]["path"] == "{{ managedos_install_anaconda_boot_powered_on }}"
    assert tasks[eject]["ansible.builtin.include_role"]["tasks_from"] == "media_eject"
    proof = tasks[ejected]["ansible.builtin.assert"]["that"]
    assert any("mediaVolume is not defined" in line and "media_state" in line and "== 'none'" in line for line in proof)
    assert "managedos_install_anaconda_resume == 'retry'" in tasks[guard]["ansible.builtin.assert"]["that"][0]


TOKEN = "a" * 64
PRIVATE = "https://192.0.2.1:8443/private/os-install/machines/m-1/ctx-" + "c" * 32 + "/"


def classified(media, recorded=None, **request):
    import base64
    import hashlib

    task = named(flattened("observe.yml"), "Classify the media an interrupted attempt left inserted")
    expression = trust_as_template(task["ansible.builtin.set_fact"]["managedos_install_anaconda_resume_media"])
    base = {"target": {"machinePort": {}}, "private": {"url": PRIVATE[:-1]}}
    base.update(request)
    if "image" in request:
        del base["private"]
    variables = {"bootwright_os_install_request": base}
    variables.update({key: trust_as_template(value) for key, value in task["vars"].items()})
    if recorded is None:
        recorded = hashlib.sha256(TOKEN.encode()).hexdigest()
    if recorded:
        variables["managedos_install_anaconda_observed_media_token"] = {"content": base64.b64encode(recorded.encode()).decode()}
    else:
        variables["managedos_install_anaconda_observed_media_token"] = {"skipped": True}
    if media is not None:
        variables["managedos_install_anaconda_controller"] = media
    return Templar(loader=LOADER, variables=variables).template(expression).strip()


# Proves: OS-69, OS-70
def test_private_media_is_own_only_with_the_token_the_hand_off_recorded():
    import hashlib

    inserted = {"media": PRIVATE + TOKEN + "/install.iso"}
    assert classified(inserted) == "own"
    assert classified(inserted, recorded=hashlib.sha256(("b" * 64).encode()).hexdigest()) == "foreign"
    assert classified(inserted, recorded="") == "foreign"


# Proves: OS-70
@pytest.mark.parametrize("controller, request_fields, expected", [
    ({"media": PRIVATE + TOKEN + "/install.iso"}, {}, "own"),
    ({"media": "https://192.0.2.1:8443/private/os-install/machines/m-2/ctx-" + "c" * 32 + "/" + "a" * 64 + "/install.iso"}, {}, "foreign"),
    ({"media": "https://198.51.100.7/other.iso"}, {}, "foreign"),
    ({"media": "", "media_state": "none"}, {}, "none"),
    ({"media": "", "media_state": "foreign"}, {}, "foreign"),
    ({"media": "volume", "media_state": "own"}, {"target": {"machinePort": {"mediaVolume": "v"}}}, "own"),
    ({"msg": "unreachable", "media": ""}, {}, "unknown"),
    ({"media": None}, {}, "unknown"),
    (None, {}, "unknown"),
    ({"media": "https://192.0.2.1/public/install.iso"}, {"image": {"url": "https://192.0.2.1/public/install.iso"}}, "own"),
])
def test_only_this_installations_media_reads_as_its_own(controller, request_fields, expected):
    assert classified(controller, **request_fields) == expected


# Proves: OS-70
def test_observe_publishes_what_the_interrupted_attempt_left_and_settles_nothing_by_the_hand_off():
    tasks = flattened("observe.yml")
    assert not [task for task in tasks if task.get("name") == "Require the installed marker to settle the guarded handoff"]
    publish = named(tasks, "Publish bounded installation observation evidence")
    resume = publish["bootwright.core.managedos_install_protocol"]["resume"]
    assert "'handoff'" in resume and "'started'" in resume and "'poweredOn'" in resume and "managedos_install_anaconda_resume_media" in resume
    powered = named(tasks, "Read whether the controller powered the installer on without changing it")
    assert powered["ansible.builtin.stat"]["path"] == "{{ managedos_install_anaconda_boot_powered_on }}"
    assert "'failed': managedos_install_anaconda_observed_failed.stat.exists" in resume
    failed = named(tasks, "Read whether the installer failure was recorded without changing it")
    assert failed["ansible.builtin.stat"]["path"] == "{{ managedos_install_anaconda_boot_failed }}"


# Proves: OS-77, OS-70
def test_a_failed_installer_is_recorded_before_it_is_powered_off_and_withdrawn_before_it_fails():
    tasks = flattened("installer_failed.yml")
    order = [tasks.index(named(tasks, name)) for name in (
        "Record that the installer failed", "Flush the installer failure record", "Print the installer's report",
        "Power the failed installer off", "Wait for the failed installer to power off", "Retain the failed installer's power answer",
        "Eject the failed installer's media", "Retain the failed installer's eject answer", "Name the failed installer to the runner",
        "Withdraw the failed installer's private material", "Remove the failed installer's collection key", "Stop at the failed installer")]
    assert order == sorted(order)
    record, flush, printed, power, _wait, _power_answer, eject, _eject_answer, refusal, private, key, stop = (tasks[index] for index in order)
    assert record["bootwright.core.private_file"]["path"] == "{{ managedos_install_anaconda_boot_failed }}"
    assert flush["ansible.builtin.command"]["argv"][:2] == ["/usr/bin/sync", "-f"]
    assert "no_log" not in printed and printed["ansible.builtin.debug"]["msg"] == "{{ managedos_install_anaconda_evidence.report | default([]) }}"
    assert power["ansible.builtin.include_role"]["tasks_from"] == "power" and "'force': true" in power["vars"]["bootwright_machine_port"]
    assert eject["ansible.builtin.include_role"]["tasks_from"] == "media_eject"
    assert refusal["no_log"]
    assert private["bootwright.core.hosted_publication_owner"]["kind"] == "installer-private"
    assert private["bootwright.core.hosted_publication_owner"]["state"] == "absent"
    assert private["when"] == "managedos_install_anaconda_delivers_private | bool"
    assert key["bootwright.core.managedos_installer_evidence"]["phase"] == "withdraw"
    assert not [task for task in tasks if (task.get("bootwright.core.hosted_publication_owner") or {}).get("kind") == "installer-work"]
    assert stop["ansible.builtin.fail"]["msg"] == "{{ managedos_install_anaconda_evidence | bootwright.core.installer_failure }}"
    awaited = flattened("await.yml")
    rounds = awaited.index(named(awaited, "Wait for the installer to power the machine off when it is done"))
    stopped = awaited.index(named(awaited, "Stop at an installer that reported its failure"))
    unfinished = awaited.index(named(awaited, "Stop at an installer that did not finish within its budget"))
    assert rounds < stopped < unfinished
    assert awaited[stopped]["ansible.builtin.include_tasks"] == "installer_failed.yml"


# Proves: OS-77, OS-70
def test_a_retry_after_a_recorded_installer_failure_passes_the_power_on_guard():
    tasks = flattened("guard_handoff.yml")
    read = tasks.index(named(tasks, "Read whether the earlier installer's failure was recorded"))
    refuse = tasks.index(named(tasks, "Refuse a retry once an installer power-on was recorded"))
    assert read < refuse
    assert tasks[read]["ansible.builtin.stat"]["path"] == "{{ managedos_install_anaconda_boot_failed }}"
    assert tasks[refuse]["ansible.builtin.assert"]["that"] == [
        "not managedos_install_anaconda_retry_powered_on.stat.exists or managedos_install_anaconda_retry_failed.stat.exists"]


# Proves: OS-70
def test_the_resume_evidence_is_a_closed_record():
    assert protocol.interruption({"handoff": True, "started": "false", "poweredOn": "true", "failed": "false", "media": "own"}) == {
        "handoff": True, "started": False, "poweredOn": True, "failed": False, "media": "own"}
    assert protocol.interruption({}) is None and protocol.interruption(None) is None
    for bad in ({"handoff": True, "started": True, "poweredOn": True, "failed": False},
                {"handoff": True, "started": True, "poweredOn": True, "failed": False, "media": "https://x"},
                {"handoff": True, "started": True, "failed": False, "media": "own"},
                {"handoff": True, "started": True, "poweredOn": True, "media": "own"},
                {"handoff": True, "started": True, "poweredOn": True, "failed": False, "media": "own", "url": "x"}, "own"):
        with pytest.raises(ValueError):
            protocol.interruption(bad)


def failed_reason(power, eject, media_volume):
    task = named(flattened("installer_failed.yml"), "Name the failed installer to the runner")
    port = {"mediaVolume": "cd0"} if media_volume else {}
    scope = {"managedos_install_anaconda_failed_power": power, "managedos_install_anaconda_failed_eject": eject,
             "bootwright_os_install_request": {"target": {"machinePort": port}}}
    return Templar(loader=LOADER, variables=scope).template(trust_as_template(task["bootwright.core.managedos_install_protocol"]["reason"])).strip()


# Proves: OS-77
@pytest.mark.parametrize("power, eject, media_volume, reason", [
    ({"power": "Off"}, {"media_state": "none", "media": ""}, True, "installer-failed-off"),
    ({"power": "Off"}, {}, False, "installer-failed-off"),
    ({"power": "On"}, {"media_state": "none", "media": ""}, True, "installer-failed"),
    ({}, {"media_state": "none", "media": ""}, True, "installer-failed"),
    ({"power": "Off"}, {"msg": "the controller refused the eject"}, True, "installer-failed"),
    ({"power": "Off"}, {"media_state": "inserted", "media": "https://192.0.2.5/x.iso"}, True, "installer-failed"),
])
def test_the_failure_says_off_only_when_the_controller_read_it_off_and_ejected(power, eject, media_volume, reason):
    assert failed_reason(power, eject, media_volume) == reason
    assert reason in protocol.REFUSALS
