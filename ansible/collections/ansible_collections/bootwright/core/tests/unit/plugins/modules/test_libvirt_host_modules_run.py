"""The libvirt host modules hand the bounded runner and the task's arguments to their helper and fail closed on a refusal."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.modules import (
    libvirt_domain_inspect, libvirt_firewall_ready, libvirt_host_inspect, libvirt_nm_connections, libvirt_routing,
    libvirt_vlan_refusal,
)

BOUNDED = object()
REQUEST = {"identity": {"context": "lab"}, "uri": "qemu:///system", "domain": "lab-node-0",
           "uuid": "00000000-0000-4000-8000-000000000001"}
MANAGED = [
    (libvirt_firewall_ready, "the owned firewall readiness barrier could not be changed safely"),
    (libvirt_routing, "the owned routing table could not be changed safely"),
    (libvirt_vlan_refusal, "the owned VLAN refusal routes could not be changed safely"),
]


@pytest.mark.parametrize("module, closed", MANAGED, ids=lambda value: getattr(value, "__name__", "closed"))
@pytest.mark.parametrize("state", ["present", "absent"])
def test_a_managed_host_change_reports_the_helper_answer(run_module, monkeypatch, module, closed, state):
    seen = []
    monkeypatch.setattr(module, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(module, "manage", lambda run, request, wanted: seen.append((run, request, wanted)) or True)
    result = run_module(module, {"request": REQUEST, "state": state})
    assert seen == [(BOUNDED, REQUEST, state)] and result["changed"] is True and "failed" not in result


@pytest.mark.parametrize("module, closed", MANAGED, ids=lambda value: getattr(value, "__name__", "closed"))
def test_a_managed_host_refusal_names_a_value_error_and_hides_any_other(run_module, monkeypatch, module, closed):
    def refuse(failure):
        def manage(run, request, state):
            raise failure
        return manage

    monkeypatch.setattr(module, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(module, "manage", refuse(ValueError("the owned unit differs")))
    assert run_module(module, {"request": REQUEST})["msg"] == "the owned unit differs"
    monkeypatch.setattr(module, "manage", refuse(KeyError("secret-looking-key")))
    result = run_module(module, {"request": REQUEST})
    assert result["failed"] and result["msg"] == closed


def test_the_trunk_connections_answer_and_a_plugged_trunk_is_a_closed_refusal(run_module, monkeypatch):
    seen = []

    def manage(run, request, state, guests, conflicts):
        seen.append((run, request, state, callable(guests), callable(conflicts)))
        return False

    monkeypatch.setattr(libvirt_nm_connections, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(libvirt_nm_connections, "manage", manage)
    result = run_module(libvirt_nm_connections, {"request": REQUEST, "state": "pruned"})
    assert seen == [(BOUNDED, REQUEST, "pruned", True, True)] and result["changed"] is False

    def plugged(run, request, state, guests, conflicts):
        raise libvirt_nm_connections.GuestsRefusal("br-trunk", ["lab-node-0"])

    monkeypatch.setattr(libvirt_nm_connections, "manage", plugged)
    result = run_module(libvirt_nm_connections, {"request": REQUEST})
    assert result["failed"] and result["refusal"] == "trunk-plugged" and result["resource"] == "br-trunk"
    assert result["guests"] == ["lab-node-0"]


def test_the_host_inspection_answers_the_observation_and_names_only_the_failure_type(run_module, monkeypatch):
    seen = []

    def observe(run, request, check_apply, presence, creator):
        seen.append((run, request, check_apply, presence, creator))
        return {"answered": True}

    monkeypatch.setattr(libvirt_host_inspect, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(libvirt_host_inspect, "observe_host", observe)
    result = run_module(libvirt_host_inspect, {"request": REQUEST, "creator": "op-1", "check_routing_apply": True})
    assert seen == [(BOUNDED, REQUEST, True, True, "op-1")]
    assert result["changed"] is False and result["observation"] == {"answered": True}

    def fails(*arguments, **keywords):
        raise OSError("/etc/secret")

    monkeypatch.setattr(libvirt_host_inspect, "observe_host", fails)
    result = run_module(libvirt_host_inspect, {"request": REQUEST, "creator": "op-1"})
    assert result["failed"] and result["msg"] == "the provider host could not be observed: OSError"


def test_the_domain_inspection_joins_the_uuid_holder_and_the_definition(run_module, monkeypatch):
    monkeypatch.setattr(libvirt_domain_inspect, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(libvirt_domain_inspect, "observe_machine",
                        lambda run, request, creator: {"answered": True, "domain": request["domain"], "owned": True})
    monkeypatch.setattr(libvirt_domain_inspect, "uuid_holder", lambda run, uri, uuid, domain: None)
    monkeypatch.setattr(libvirt_domain_inspect, "definition_fields", lambda run, uri, domain, identity, uuid, creator: ({"vcpu": 2}, True))
    monkeypatch.setattr(libvirt_domain_inspect, "matches_domain", lambda request, observation: observation["definition"] == {"vcpu": 2})
    result = run_module(libvirt_domain_inspect, {"request": REQUEST, "creator": "op-1", "uuid_holder": True, "definition": True})
    assert result["observation"]["answered"] is False and result["observation"]["uuidHolder"] == ""
    assert result["definition"] == {"vcpu": 2} and result["definitionOwned"] is True and result["matches"] is True


def test_the_domain_inspection_names_only_the_failure_type(run_module, monkeypatch):
    def fails(run, request, creator):
        raise KeyError("uuid")

    monkeypatch.setattr(libvirt_domain_inspect, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(libvirt_domain_inspect, "observe_machine", fails)
    result = run_module(libvirt_domain_inspect, {"request": REQUEST, "creator": "op-1"})
    assert result["failed"] and result["msg"] == "the machine could not be observed: KeyError"
