"""The managedos_installer_evidence module's main() prepares and probes through its helper, as a task would run it."""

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
    monkeypatch.setattr(installer_evidence, "probe", lambda work, address, machine: seen.append((work, address, machine)) or {
        "state": "stopped", "kind": "refused", "cause": "refused", "report": ["=== refusal", "refused"]})
    result = run_module(module, {"phase": "probe", "work": WORK, "machine": "metal-01", "address": "192.0.2.10"})
    assert seen == [(WORK, "192.0.2.10", "metal-01")]
    assert result["state"] == "stopped" and result["kind"] == "refused" and result["changed"] is False
    monkeypatch.setattr(installer_evidence, "probe", lambda work, address, machine: {"state": "running"})
    assert run_module(module, {"phase": "probe", "work": WORK, "machine": "metal-01", "address": "192.0.2.10"})["cause"] == ""


def test_a_work_area_outside_an_installation_is_refused(run_module):
    result = run_module(module, {"phase": "probe", "work": "/tmp/install", "machine": "metal-01", "address": "192.0.2.10"})
    assert result["failed"] is True and result["msg"] == "the work area is not an installation's own"
