"""The managed SELinux protocol only publishes proof of enforcing targeted SELinux."""

import pytest

from ansible_collections.bootwright.core.tests.unit.plugins.action.test_every_action_runs import running

PLUGIN = "managedos_host_selinux_protocol"
DIGEST = "c" * 64
PRIOR = {"mode": "disabled", "policy": "targeted", "runtime": "disabled", "kernelArguments": ["selinux=0"]}


def arguments(state, changed=False, rebooted=False, observed=False, prior=None):
    answer = {"ok": True, "state": state, "changed": changed, "rebooted": rebooted, "postcondition": state == "complete"}
    if not observed:
        answer["prior"] = PRIOR if prior is None else prior
    return {"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "observed": observed, "answer": answer}


@pytest.mark.parametrize(("changed", "rebooted"), [(False, False), (True, False), (True, True)])
def test_completion_publishes_the_proved_state(changed, rebooted, monkeypatch):
    _module, answer, records = running(PLUGIN, arguments("complete", changed, rebooted), monkeypatch)
    assert answer == {"changed": False}
    assert records[0][0]["evidence"] == {"version": "host-selinux-evidence-v1", "request": DIGEST, "state": "complete",
                                         "postcondition": True, "changed": changed, "rebooted": rebooted, "prior": PRIOR}


@pytest.mark.parametrize("state", ["absent", "partial", "unknown"])
def test_observation_can_report_an_unproved_state(state, monkeypatch):
    _module, answer, records = running(PLUGIN, arguments(state, observed=True), monkeypatch)
    assert answer == {"changed": False} and records[0][0]["evidence"]["state"] == state


@pytest.mark.parametrize("invalid", [
    arguments("reboot", True),
    arguments("partial"),
    arguments("complete", False, True),
    arguments("complete", True, observed=True),
    arguments("complete", 1),
    dict(arguments("complete"), answer=None),
    dict(arguments("complete"), digest="short"),
    arguments("complete", prior=dict(PRIOR, runtime="other")),
    arguments("complete", prior=dict(PRIOR, kernelArguments=["quiet"])),
    arguments("complete", prior={"mode": "disabled"}),
    dict(arguments("complete"), answer={key: value for key, value in arguments("complete")["answer"].items() if key != "prior"}),
])
def test_invalid_evidence_is_never_published(invalid, monkeypatch):
    _module, answer, records = running(PLUGIN, invalid, monkeypatch)
    assert answer["failed"] is True and records == []


def test_a_refusal_is_published_only_by_its_closed_reason(monkeypatch):
    _module, answer, records = running(PLUGIN, {"phase": "refused", "reason": "selinux-unproved", "detail": "runtime"}, monkeypatch)
    assert answer == {"changed": False} and records[0][0]["reason"] == "selinux-unproved"
    _module, answer, records = running(PLUGIN, {"phase": "refused", "reason": "time-unproved", "detail": ""}, monkeypatch)
    assert answer["failed"] is True and records == []
