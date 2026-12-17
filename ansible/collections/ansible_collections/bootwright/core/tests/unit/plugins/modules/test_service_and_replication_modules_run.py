"""The guest agent read, managed service inspection and Ceph replication modules run main() with their helpers stubbed."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_native
from ansible_collections.bootwright.core.plugins.modules import ceph_replication, guest_agent_read, infra_service_inspect

BOUNDED = object()
MARKER = "/etc/bootwright/install-marker.json"


def test_a_guest_agent_read_answers_the_allowed_file_through_the_bounded_runner(run_module, monkeypatch):
    seen = []
    monkeypatch.setattr(guest_agent_read, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(guest_agent_read, "read_file", lambda run, uri, domain, path, limit: seen.append((run, uri, domain, path, limit)) or "{}")
    result = run_module(guest_agent_read, {"uri": "qemu:///system", "domain": "lab-node-0", "path": MARKER, "limit": 1 << 20})
    assert seen == [(BOUNDED, "qemu:///system", "lab-node-0", MARKER, guest_agent_read.MAX_LIMIT)]
    assert result == {"changed": False, "answered": True, "content": "{}", "reason": "", "invocation": result["invocation"]}


def test_a_guest_agent_read_refuses_a_path_off_its_list_and_reports_an_unanswered_agent(run_module, monkeypatch):
    result = run_module(guest_agent_read, {"uri": "qemu:///system", "domain": "lab-node-0", "path": "/etc/shadow"})
    assert result["failed"] and result["msg"] == "the identity operation may not read /etc/shadow"

    def unanswered(run, uri, domain, path, limit):
        raise guest_agent_read.Unanswered("the guest agent opened no handle")

    monkeypatch.setattr(guest_agent_read, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(guest_agent_read, "read_file", unanswered)
    result = run_module(guest_agent_read, {"uri": "qemu:///system", "domain": "lab-node-0", "path": MARKER})
    assert result["answered"] is False and result["content"] == "" and "failed" not in result


def test_a_service_inspection_answers_the_observation_through_the_bounded_runner(run_module, monkeypatch):
    seen = []
    request = {"kind": "Proxy", "port": 3128}
    monkeypatch.setattr(infra_service_inspect, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(infra_service_inspect, "observe", lambda run, wanted, runs_from: seen.append((run, wanted, runs_from)) or {"unit": "active"})
    result = run_module(infra_service_inspect, {"request": request, "runs_from": ["/usr/sbin/squid"]})
    assert seen == [(BOUNDED, request, ["/usr/sbin/squid"])]
    assert result["changed"] is False and result["observation"] == {"unit": "active"} and result["unproved"] == []


def test_a_service_inspection_that_cannot_observe_names_only_the_failure_type(run_module, monkeypatch):
    def fails(run, request, runs_from):
        raise OSError("/etc/secret")

    monkeypatch.setattr(infra_service_inspect, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(infra_service_inspect, "observe", fails)
    result = run_module(infra_service_inspect, {"request": {"kind": "Proxy", "port": 3128}})
    assert result["failed"] and result["msg"] == "the managed service could not be observed: OSError"


REPLICATION = {"primary": {"scope": {"hosts": ["a"]}}, "secondary": {"scope": {"hosts": ["b", "c"]}}}
MATERIAL = {"primaryKnownHosts": "kp", "primarySSHKey0": "p0", "secondaryKnownHosts": "ks", "secondarySSHKey0": "s0", "secondarySSHKey1": "s1"}


def test_each_replication_side_gets_its_own_keys_and_the_lifecycle_answer_is_returned(run_module, monkeypatch):
    built, executed = {}, []

    class Transport:
        def __init__(self, hosts, material, **keywords):
            built[len(hosts["hosts"])] = (material, keywords)

    monkeypatch.setattr(ceph_replication, "admitted", lambda params: REPLICATION)
    monkeypatch.setattr(ceph_replication.ceph_transport, "Transport", Transport)
    monkeypatch.setattr(ceph_replication.ceph_replication, "execute",
                        lambda request, operation, digest, transports: executed.append((operation, digest, sorted(transports)))
                        or {"changed": False, "evidence": {"ready": True}})
    result = run_module(ceph_replication, {"request": {}, "operation": "observe", "digest": "a" * 64, "material": MATERIAL})
    assert built == {1: ({"knownHosts": "kp", "sshKey0": "p0"}, {"scope": True}),
                     2: ({"knownHosts": "ks", "sshKey0": "s0", "sshKey1": "s1"}, {"scope": True})}
    assert executed == [("observe", "a" * 64, ["primary", "secondary"])]
    assert result["changed"] is False and result["evidence"] == {"ready": True} and "failed" not in result


@pytest.mark.parametrize("operation", ["apply", "destroy"])
def test_a_replication_change_is_refused_in_check_mode(run_module, operation):
    arguments = {"request": {}, "operation": operation, "digest": "a" * 64, "material": MATERIAL, "_ansible_check_mode": True}
    result = run_module(ceph_replication, arguments)
    assert result["failed"] and result["msg"] == "check mode permits only Ceph replication observation"


def test_a_refused_replication_names_a_closed_reason_and_never_a_value(run_module, monkeypatch):
    def refused(params):
        ceph_native.require(False, "material")

    monkeypatch.setattr(ceph_replication, "admitted", refused)
    result = run_module(ceph_replication, {"request": {}, "operation": "observe", "digest": "a" * 64, "material": MATERIAL})
    assert result["failed"] and result["msg"] == "Ceph replication operation refused"
    assert result["reason"] in ceph_replication.ceph_replication.REASONS
    assert "p0" not in str({key: value for key, value in result.items() if key != "invocation"})
