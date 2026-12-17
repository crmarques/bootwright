"""The controller's observer lends only the selected read transport and seals refusal output."""

from __future__ import annotations

from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.action import cluster_objects_read


BASE = {"oc": "/fixture/oc", "kubeconfig": "/fixture/config", "deadline": 42}


def read_action(request):
    plugin = cluster_objects_read.ActionModule.__new__(cluster_objects_read.ActionModule)
    plugin._task = SimpleNamespace(args={"request": request})
    return plugin


@pytest.mark.parametrize("remove", [False, True])
def test_observation_uses_only_the_read_transport(monkeypatch, remove):
    request = dict(BASE, remove=remove, materials={"private": "synthetic"}, secretSources={"selected": {"token": "private"}})
    plugin = read_action(request)
    task_vars = {"test": True}

    def module(*, module_name, module_args, task_vars):
        assert module_name == "bootwright.core.cluster_objects_read"
        assert module_args == {"request": dict(BASE, object={"name": "example"}, fields=["metadata.uid"])}
        assert task_vars == {"test": True}
        return {"changed": False, "uid": "fixture"}

    def engine(resolved, read, write):
        assert write is None
        assert resolved["materials"] == {"selected": {"token": "synthetic"}}
        return SimpleNamespace(
            observe=lambda: read({"name": "example"}, ["metadata.uid"]),
            execute=lambda observe: read({"name": "example"}, ["metadata.uid"]) if observe else None,
        )

    monkeypatch.setattr(plugin, "_execute_module", module)
    monkeypatch.setattr(cluster_objects_read, "Engine", engine)
    monkeypatch.setattr(cluster_objects_read, "Remover", engine)
    assert plugin.run(task_vars=task_vars) == {"changed": False, "uid": "fixture", "_ansible_no_log": True}
    assert request["materials"] == {"private": "synthetic"}


@pytest.mark.parametrize(("error", "message"), [
    (cluster_objects_read.Refused("unproved object"), "unproved object"),
    (OSError("unpublished transport detail"), "cluster object request or answer is invalid"),
])
def test_observation_seals_a_refusal_and_omits_transport_detail(monkeypatch, error, message):
    def failed(*_args):
        raise error

    monkeypatch.setattr(cluster_objects_read, "Engine", failed)
    assert read_action(BASE).run() == {"changed": False, "failed": True, "msg": message, "_ansible_no_log": True}


def test_missing_request_members_are_refused_before_transport():
    assert read_action({}).run() == {
        "changed": False, "failed": True, "msg": "cluster object request or answer is invalid", "_ansible_no_log": True,
    }
