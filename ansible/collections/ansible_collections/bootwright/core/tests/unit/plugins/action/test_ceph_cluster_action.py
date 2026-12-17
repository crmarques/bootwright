"""The controller uses its live relay only for cluster apply."""

from __future__ import annotations

import types

from ansible_collections.bootwright.core.plugins.action import ceph_cluster as action


LIVE = {"bootwright_ceph_live_bootstrap_progress": True}


def plugin_for(arguments, *, connection="local", connection_become=None, **options):
    plugin = action.ActionModule.__new__(action.ActionModule)
    task = dict(check_mode=False, async_val=0, become=False, args=arguments)
    task.update(options)
    plugin._task = types.SimpleNamespace(**task)  # pylint: disable=protected-access
    plugin._connection = types.SimpleNamespace(transport=connection, become=connection_become)  # pylint: disable=protected-access
    return plugin


def test_cluster_apply_forwards_bounded_progress_on_the_adapter_channel(monkeypatch):
    records = []
    monkeypatch.setattr(action, "emit_progress", records.append)

    def transport(request, material, bootstrap_progress):
        assert request == {"action": "cluster"}
        assert material == {"sshKey": "/private/key"}
        return bootstrap_progress

    def execute(request, operation, digest, progress, outputs, *, deadline):
        assert (request, operation, digest, deadline) == ({"action": "cluster"}, "apply", "digest", 1800)
        assert outputs == {"dashboard": "/private/output"}
        progress("creating-monitor")
        return {"changed": True, "evidence": {"ready": True}}

    monkeypatch.setattr(action.ceph_transport, "Transport", transport)
    monkeypatch.setattr(action.ceph_core, "execute", execute)
    arguments = {"request": {"action": "cluster"}, "operation": "apply", "digest": "digest",
                 "material": {"deadline": "1800", "sshKey": "/private/key"}, "outputs": {"dashboard": "/private/output"}}
    result = plugin_for(arguments).run(task_vars=LIVE)
    assert result == {"changed": True, "evidence": {"ready": True}, "_ansible_no_log": True}
    assert records == [{"phase": "group", "group": "cephadm", "status": "running", "detail": "creating-monitor"}]


def test_other_operations_keep_the_normal_ansible_module(monkeypatch):
    monkeypatch.setattr(action.ModuleAction, "run", lambda self, tmp, task_vars: {"unchanged": True})
    for operation, kind in (("observe", "cluster"), ("destroy", "cluster"), ("apply", "client")):
        assert plugin_for({"operation": operation, "request": {"action": kind}}).run(task_vars=LIVE) == {"unchanged": True}


def test_check_mode_async_and_nonlocal_execution_keep_normal_admission(monkeypatch):
    monkeypatch.setattr(action.ModuleAction, "run", lambda self, tmp, task_vars: {"unchanged": True})
    arguments = {"operation": "apply", "request": {"action": "cluster"}}
    for options in ({"check_mode": True}, {"async_val": 1}, {"become": True}, {"connection_become": object()}, {"connection": "ssh"}):
        assert plugin_for(arguments, **options).run(task_vars=LIVE) == {"unchanged": True}
    assert plugin_for(arguments).run() == {"unchanged": True}
