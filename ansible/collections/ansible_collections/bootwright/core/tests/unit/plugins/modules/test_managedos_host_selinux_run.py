"""Drive the host SELinux module's native Ansible entrypoint offline."""

from __future__ import annotations

from ansible_collections.bootwright.core.plugins.modules import managedos_host_selinux as module

INPUT = {"operation": "apply", "request": "3" * 64}


def test_the_module_passes_the_operation_and_the_frozen_request(monkeypatch, run_module):
    seen = []

    def execute(*args):
        seen.append(args)
        return {"changed": True, "state": "complete", "postcondition": True}

    monkeypatch.setattr(module.worker, "execute", execute)
    result = run_module(module, INPUT)

    assert seen == [("apply", INPUT["request"])]
    assert result["ok"] and result["changed"] and result["state"] == "complete"


def test_native_refusals_carry_their_closed_detail_and_unexpected_errors_are_hidden(monkeypatch, run_module):
    def stop(*args):
        raise module.worker.Refused("selinux-unproved", "relabel")

    monkeypatch.setattr(module.worker, "execute", stop)
    result = run_module(module, INPUT)
    assert (result["reason"], result["detail"], result["ok"], result["changed"]) == ("selinux-unproved", "relabel", False, False)

    def other(*args):
        raise module.worker.Refused("surprise")

    monkeypatch.setattr(module.worker, "execute", other)
    assert run_module(module, INPUT)["reason"] == "selinux-unavailable"

    def fail(*args):
        raise ValueError("private native diagnostics")

    monkeypatch.setattr(module.worker, "execute", fail)
    result = run_module(module, INPUT)
    assert result["reason"] == "selinux-unavailable" and not result["ok"]
    assert "private native diagnostics" not in repr(result)


def test_check_mode_permits_only_an_observation(run_module):
    result = run_module(module, dict(INPUT, _ansible_check_mode=True))
    assert result["failed"] and result["msg"] == "check mode permits only SELinux observation"
