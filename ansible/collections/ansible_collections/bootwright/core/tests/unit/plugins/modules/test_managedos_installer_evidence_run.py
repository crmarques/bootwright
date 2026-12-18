"""The managedos_installer_evidence module's main() prepares, starts, probes and withdraws through its helper, as a task would run it."""

from __future__ import annotations

from ansible_collections.bootwright.core.plugins.module_utils import installer_evidence
from ansible_collections.bootwright.core.plugins.modules import managedos_installer_evidence as module

WORK = "/var/lib/bootwright-hosted/lab/machines/metal-01/install"
PUBLIC = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBExample="


# Proves: OS-75
def test_prepare_returns_the_public_key_and_changes_only_when_it_made_one(monkeypatch, run_module):
    monkeypatch.setattr(installer_evidence, "prepare", lambda work, machine: (PUBLIC, "") if work == WORK and machine == "metal-01" else ("", "x"))
    result = run_module(module, {"phase": "prepare", "work": WORK, "machine": "metal-01"})
    assert result["public_key"] == PUBLIC and result["cause"] == "" and result["changed"] is True
    monkeypatch.setattr(installer_evidence, "prepare", lambda work, machine: ("", "policy"))
    result = run_module(module, {"phase": "prepare", "work": WORK, "machine": "metal-01"})
    assert result["public_key"] == "" and result["cause"] == "policy" and result["changed"] is False


# Proves: OS-76
def test_probe_returns_the_endpoint_answer_and_changes_nothing(monkeypatch, run_module):
    seen = []
    monkeypatch.setattr(installer_evidence, "probe", lambda work, address, machine, deadline, source, pause: seen.append((work, address, machine, deadline, source, pause)) or {
        "state": "stopped", "kind": "refused", "cause": "refused", "report": ["=== refusal", "refused"], "remaining": 30})
    probe = {"phase": "probe", "work": WORK, "machine": "metal-01", "address": "192.0.2.10", "source": "192.0.2.5", "deadline": 1234.5, "pause": 5}
    result = run_module(module, probe)
    assert seen == [(WORK, "192.0.2.10", "metal-01", 1234.5, "192.0.2.5", 5)]
    assert result["state"] == "stopped" and result["kind"] == "refused" and result["remaining"] == 30 and result["changed"] is False
    monkeypatch.setattr(installer_evidence, "probe", lambda work, address, machine, deadline, source, pause: {"state": "running", "remaining": 0})
    assert run_module(module, probe)["cause"] == ""
    del probe["deadline"]
    assert run_module(module, probe)["failed"] is True


# Proves: OS-76
def test_start_returns_the_wait_deadline(monkeypatch, run_module):
    monkeypatch.setattr(installer_evidence, "start", lambda seconds: {"deadline": 10.0 + seconds, "remaining": seconds})
    result = run_module(module, {"phase": "start", "work": WORK, "machine": "metal-01", "seconds": 3600})
    assert result["deadline"] == 3610.0 and result["remaining"] == 3600 and result["changed"] is False
    assert run_module(module, {"phase": "start", "work": WORK, "machine": "metal-01"})["failed"] is True
    monkeypatch.undo()
    assert run_module(module, {"phase": "start", "work": WORK, "machine": "metal-01", "seconds": 0})["failed"] is True


# Proves: OS-77
def test_withdraw_removes_the_key_or_fails(monkeypatch, run_module):
    seen = []
    monkeypatch.setattr(installer_evidence, "withdraw", lambda work: seen.append(work) or True)
    assert run_module(module, {"phase": "withdraw", "work": WORK, "machine": "metal-01"})["changed"] is True and seen == [WORK]
    monkeypatch.setattr(installer_evidence, "withdraw", lambda work: False)
    result = run_module(module, {"phase": "withdraw", "work": WORK, "machine": "metal-01"})
    assert result["failed"] is True and result["msg"] == "the attempt's collection key could not be removed"


def test_a_work_area_outside_an_installation_is_refused(run_module):
    result = run_module(module, {"phase": "probe", "work": "/tmp/install", "machine": "metal-01", "address": "192.0.2.10", "deadline": 1.0})
    assert result["failed"] is True and result["msg"] == "the work area is not an installation's own"
