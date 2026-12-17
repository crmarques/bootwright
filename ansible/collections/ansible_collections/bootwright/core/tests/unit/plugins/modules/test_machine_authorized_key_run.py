"""The machine_authorized_key module enrolls with the task's arguments and is changed only when it installed the key."""

from __future__ import annotations

import os

import pytest

from ansible_collections.bootwright.core.plugins.modules import machine_authorized_key

KEY = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA"


@pytest.mark.parametrize("status, changed", [("installed", True), ("present", False), ("identity", False), ("restricted", False)])
def test_the_enrollment_status_is_answered_and_only_an_install_changes(run_module, monkeypatch, status, changed):
    seen = []
    monkeypatch.setattr(machine_authorized_key, "enroll", lambda user, uid, key: seen.append((user, uid, key)) or status)
    result = run_module(machine_authorized_key, {"user": "core", "uid": 1000, "public_key": KEY})
    assert seen == [("core", 1000, KEY)]
    assert result["status"] == status and result["changed"] is changed and result["admin_uid"] == os.geteuid()
    assert "failed" not in result
