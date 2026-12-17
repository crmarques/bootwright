"""The libvirt storage module passes the exact owner to each native proof."""

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import libvirt_disks, libvirt_pool_directory
from ansible_collections.bootwright.core.plugins.modules import libvirt_disk_ownership

CREATOR = "op-" + "d" * 32


def test_ownership_main_selects_the_frozen_native_resource(monkeypatch, run_module):
    called = []

    def proved(request, creator, state):
        called.append((request["version"], creator, state))
        return {"changed": False, "held": False}

    monkeypatch.setattr(libvirt_disks, "run", proved)
    monkeypatch.setattr(libvirt_pool_directory, "run", proved)
    for version, state in (("machine-libvirt-v1", "proved"), ("substrate-host-libvirt-v1", "empty")):
        result = run_module(libvirt_disk_ownership, {"request": {"version": version}, "creator": CREATOR, "state": state})
        assert result["changed"] is False and result["held"] is False
        assert called[-1] == (version, CREATOR, state)
    result = run_module(libvirt_disk_ownership, {"request": {"version": "foreign"}, "creator": CREATOR, "state": "absent"})
    assert result["failed"] is True and len(called) == 2


def test_only_image_mutations_receive_the_fresh_native_inventory(monkeypatch, run_module):
    called = []
    native = object()
    monkeypatch.setattr(libvirt_disk_ownership.substrate_libvirt, "inventory_runner", lambda: native)

    def inventory(runner, request, *, retiring):
        assert runner is native
        called.append(retiring)
        return True

    def realize(request, creator, state, *, verify_retirement, verify_staging):
        verify = verify_retirement if state == "absent" else verify_staging
        assert verify()
        return {"changed": True}

    monkeypatch.setattr(libvirt_disks, "run", realize)
    monkeypatch.setattr(libvirt_disk_ownership.substrate_libvirt, "unused_images", inventory)
    for state in ("present", "absent"):
        result = run_module(libvirt_disk_ownership, {"request": {"version": "machine-libvirt-v1"}, "creator": CREATOR, "state": state})
        assert result["changed"] is True
    assert called == [False, True]


# Proves: MACHINES-75
def test_media_states_reach_only_the_domain_media(monkeypatch, run_module):
    called = []
    native = object()
    monkeypatch.setattr(libvirt_disk_ownership.substrate_libvirt, "inventory_runner", lambda: native)

    def media(runner, request, *, remove):
        assert runner is native
        called.append(remove)
        return ["bootwright-lab-guest-" + "a" * 32 + ".iso"]

    monkeypatch.setattr(libvirt_disk_ownership.substrate_libvirt, "domain_media", media)
    monkeypatch.setattr(libvirt_disks, "run", lambda *args, **kwargs: pytest.fail("touched the disks"))
    for state, changed in (("media", False), ("media_absent", True)):
        result = run_module(libvirt_disk_ownership, {"request": {"version": "machine-libvirt-v1"}, "creator": CREATOR, "state": state})
        assert result["changed"] is changed and len(result["media"]) == 1
    assert called == [False, True]
