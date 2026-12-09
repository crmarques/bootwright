"""Every action plugin's run() is driven here with what surrounds it stubbed.

Each plugin's helpers have tests of their own, but run() is what ansible-core
calls: it reads the task's arguments, reaches the runner's channel, and turns
every refusal into a failed result rather than an exception. A helper renamed,
or an argument read by the wrong key, passes every helper test and shows up
only on a host. Each plugin is run with the one record every entry point hands
the runner first, or, for a plugin that hands none, with arguments it refuses,
and a plugin the table does not name fails, so a new one arrives with a stub
run of its own.
"""

from __future__ import annotations

import importlib
import pathlib
from types import SimpleNamespace

import pytest
from ansible.plugins.action import ActionBase

ACTIONS = pathlib.Path(__file__).resolve().parents[4] / "plugins" / "action"
PACKAGE = "ansible_collections.bootwright.core.plugins.action."

# The plugins that hand the runner its protocol records, each run with the
# loaded record every entry point hands first.
PROTOCOLS = {
    "containercluster_admin_protocol", "storage_ceph_admin_protocol",
    "ceph_cluster_protocol", "ceph_image_protocol", "ceph_smb_protocol", "ceph_replication_protocol", "ceph_export_protocol",
    "cluster_objects_protocol", "containercluster_install_protocol", "containercluster_media_protocol",
    "controller_protocol", "infra_service_protocol", "infrastructureservices_mirror_files_protocol", "infrastructureservices_mirror_images_protocol",
    "infrastructureservices_mirror_release_protocol",
    "machine_hardware_protocol", "machine_power_protocol", "machine_privilege_protocol",
    "managedos_firewall_protocol", "managedos_host_selinux_protocol", "managedos_install_protocol", "managedos_provided_hostname_protocol",
    "managedos_provided_update_protocol", "managedos_provided_registration_protocol", "managedos_provided_time_protocol",
    "managedos_tree_protocol", "managedos_disk_discovery_protocol",
    "substrate_host_protocol", "substrate_libvirt_machine_protocol", "substrate_physical_protocol", "physical_erase_protocol",
    "substrate_kubevirt_protocol",
    "substrate_vsphere_protocol",
}

# The plugins that act on the controller, each with the helper that would act,
# run with arguments they refuse before reaching it.
EFFECTS = {
    "ceph_cluster": "apply",
    "controller_tool": "prepare_tools",
    "managedos_disk_discovery": "execute",
    "cluster_objects_read": "Engine",
    "cluster_objects_write": "Engine",
    "substrate_kubevirt_api": "connect",
    "substrate_vsphere_api": "connect",
    "substrate_kubevirt_access": "Client",
    "physical_erase_await": "wait",
}


def plugin_names():
    return sorted(path.stem for path in ACTIONS.glob("*.py") if path.stem != "__init__")


def running(name, arguments, monkeypatch):
    """One run of a plugin's ActionModule with the channel recorded and the
    base class's own run, which needs a live task executor, stubbed."""
    module = importlib.import_module(PACKAGE + name)
    records = []
    if hasattr(module, "emit"):
        monkeypatch.setattr(module, "emit", lambda record, acknowledge=False: records.append((record, acknowledge)))
    monkeypatch.setattr(ActionBase, "run", lambda self, tmp=None, task_vars=None: {})
    action = module.ActionModule.__new__(module.ActionModule)
    task_vars = {}
    if name == "ceph_cluster":
        arguments = {"request": {"action": "cluster"}, "operation": "apply", **arguments}
        action._connection = SimpleNamespace(transport="local", become=None)
        task_vars["bootwright_ceph_live_bootstrap_progress"] = True
    action._task = SimpleNamespace(args=arguments, check_mode=False, async_val=0, become=False)
    return module, action.run(task_vars=task_vars), records


def test_every_plugin_has_a_stub_run():
    assert set(plugin_names()) == PROTOCOLS | set(EFFECTS)


@pytest.mark.parametrize("uid", [0, 1000, False, "0"])
def test_privilege_completion_requires_an_observed_root_uid(uid, monkeypatch):
    _module, result, records = running(
        "machine_privilege_protocol", {"phase": "completed", "outcome": "unchanged", "uid": uid}, monkeypatch)
    if isinstance(uid, int) and not isinstance(uid, bool) and uid == 0:
        assert not result.get("failed")
        assert records == [({"phase": "completed", "outcome": "unchanged", "evidence": {"uid": 0}}, False)]
    else:
        assert result.get("failed") and not records


@pytest.mark.parametrize("arguments", [
    {"phase": "completed", "outcome": "changed", "uid": 0},
    {"phase": "completed", "outcome": "unchanged", "uid": 0, "extra": 1},
    {"phase": "loaded", "uid": 0},
    {"phase": "group", "group": "Network", "status": "ok"},
    {"phase": "refused", "reason": "x"},
])
def test_privilege_proof_hands_only_loaded_and_the_one_completion_it_names(arguments, monkeypatch):
    _module, result, records = running("machine_privilege_protocol", arguments, monkeypatch)
    assert result.get("failed") and not records


@pytest.mark.parametrize("name", sorted(PROTOCOLS))
def test_a_protocol_plugin_hands_the_runner_loaded_and_waits_for_its_acknowledgement(name, monkeypatch):
    arguments = {"phase": "loaded"}
    if name == "cluster_objects_protocol":
        arguments["budget"] = 600
    if name == "infra_service_protocol":
        arguments["kind"] = "managed-service"
    _module, result, records = running(name, arguments, monkeypatch)
    assert not result.get("failed"), result
    assert result.get("changed") is False
    assert records == [({"phase": "loaded"}, True)]


@pytest.mark.parametrize("name", sorted(PROTOCOLS))
def test_a_protocol_plugin_refuses_a_phase_it_does_not_know_and_hands_nothing(name, monkeypatch):
    _module, result, records = running(name, {"phase": "unloaded"}, monkeypatch)
    assert result.get("failed") is True and result.get("msg"), result
    assert records == []


@pytest.mark.parametrize("name", sorted(EFFECTS))
def test_an_effect_plugin_refuses_arguments_it_does_not_know_before_it_acts(name, monkeypatch):
    module = importlib.import_module(PACKAGE + name)
    acted = []
    monkeypatch.setattr(module, EFFECTS[name], lambda *arguments, **keywords: acted.append(arguments))
    _module, result, records = running(name, {"unknown": True}, monkeypatch)
    assert result.get("failed") is True and result.get("msg"), result
    assert result.get("_ansible_no_log") is True
    assert acted == [] and records == []


def test_the_published_release_carries_the_record_state_and_its_settings(monkeypatch):
    settings = [{"key": "firewalld.enabled", "class": "unit", "prior": False, "current": True}]
    _module, answer, records = running("managedos_firewall_protocol", {
        "phase": "completed", "outcome": "unchanged", "digest": "5" * 64, "services": [], "removed": True,
        "ledger": "released", "settings": settings}, monkeypatch)
    assert answer == {"changed": False}
    evidence = records[0][0]["evidence"]
    assert evidence["ledger"] == "released" and evidence["settings"] == settings and evidence["postcondition"] is True


def test_the_published_evidence_proves_a_restriction_only_when_ready_or_absent_on_removal():
    from ansible_collections.bootwright.core.plugins.action import managedos_firewall_protocol as protocol

    digest, name = "0123456789abcdef" * 4, "bw-0123456789ab"
    for state, removed, proved in (("ready", False, True), ("pending", False, False), ("absent", True, True), ("drifted", True, False)):
        restrictions = [{"name": name, "state": state}]
        evidence, _unreached = protocol.completion({"services": [], "digest": digest, "removed": removed, "restrictions": restrictions})
        assert evidence["restrictions"] == restrictions and evidence["postcondition"] is proved
    with pytest.raises(ValueError):
        protocol.completion({"services": [], "digest": digest, "restrictions": [{"name": name, "state": "loaded"}]})
    assert "restrictions" not in protocol.completion({"services": [], "digest": digest})[0]
