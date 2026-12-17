"""The libvirt machine port module routes each entry point to its helper and names a port refusal by code."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.modules import libvirt_machine_port

BOUNDED = object()
ARGS = {"endpoint": "libvirt:bootwright-lab-node", "connection": "/run/uri", "pinned_uuid_base64": "dQ==", "pinned_serial_base64": "cw=="}


@pytest.fixture
def pinned(monkeypatch):
    port = libvirt_machine_port.port
    monkeypatch.setattr(libvirt_machine_port, "command_runner", lambda: BOUNDED)
    monkeypatch.setattr(port, "target", lambda endpoint, uuid, serial, connection: ({"domain": "bootwright-lab-node"}, "op-1"))
    return port


# Proves: MACHINES-70, MACHINES-71
def test_each_entry_point_reaches_its_helper(run_module, monkeypatch, pinned):
    seen = []
    monkeypatch.setattr(pinned, "state_read", lambda run, request, creator, identity, media: seen.append(("state_read", run, identity, media)) or {"power": "Off"})
    monkeypatch.setattr(pinned, "media_insert", lambda run, request, creator, image, identity: seen.append(("media_insert", image, identity)) or {"media_state": "own"})
    monkeypatch.setattr(pinned, "power", lambda run, request, creator, verb, force: seen.append(("power", verb, force)) or {"power": "On"})
    read = run_module(libvirt_machine_port, dict(ARGS, operation="state_read", media_identity="c" * 64))
    assert read["changed"] is False and read["power"] == "Off"
    inserted = run_module(libvirt_machine_port, dict(ARGS, operation="media_insert", image_path="/run/image.iso", media_identity="c" * 64))
    assert inserted["changed"] is True and inserted["media_state"] == "own"
    assert run_module(libvirt_machine_port, dict(ARGS, operation="power", power="on"))["power"] == "On"
    assert seen == [("state_read", BOUNDED, "c" * 64, True), ("media_insert", "/run/image.iso", "c" * 64), ("power", "on", False)]


def test_a_port_refusal_is_named_and_any_other_failure_hides_its_detail(run_module, monkeypatch, pinned):
    def refuse(*args):
        raise pinned.PortRefused("machine-running", "this machine is running")

    monkeypatch.setattr(pinned, "pre_boot", refuse)
    result = run_module(libvirt_machine_port, dict(ARGS, operation="pre_boot"))
    assert result["failed"] and result["refusal"] == "machine-running" and result["msg"] == "this machine is running"

    def broken(*args):
        raise KeyError("secret-looking-key")

    monkeypatch.setattr(pinned, "boot_media", broken)
    result = run_module(libvirt_machine_port, dict(ARGS, operation="boot_media"))
    assert result["failed"] and "secret-looking-key" not in result["msg"] and "refusal" not in result
