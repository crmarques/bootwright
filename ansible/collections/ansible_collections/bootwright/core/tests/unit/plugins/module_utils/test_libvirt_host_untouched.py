"""A host proves nothing of the provider exists only when no socket, pool definition or folder is there."""

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt

REQUEST = {"poolName": "bootwright-lab", "poolPath": "/var/lib/libvirt/images/lab"}


def place(root, path, directory=False):
    target = root / path.lstrip("/")
    target.parent.mkdir(parents=True, exist_ok=True)
    if directory:
        target.mkdir()
    else:
        target.write_text("")


# Proves: PLAN-20, SAFETY-3
def test_a_bare_host_is_untouched(tmp_path):
    assert substrate_libvirt.host_untouched(REQUEST, str(tmp_path)) is True


# Proves: PLAN-20, SAFETY-3
@pytest.mark.parametrize("path, directory", [
    ("/run/libvirt/libvirt-sock", False),
    ("/run/libvirt/virtqemud-sock-ro", False),
    ("/run/libvirt/virtstoraged-sock", False),
    ("/etc/libvirt/storage/bootwright-lab.xml", False),
    ("/etc/libvirt/storage/autostart/bootwright-lab.xml", False),
    ("/var/lib/libvirt/images/lab", True),
])
def test_any_trace_of_the_provider_leaves_the_host_unproved(tmp_path, path, directory):
    place(tmp_path, path, directory)
    assert substrate_libvirt.host_untouched(REQUEST, str(tmp_path)) is False


# Proves: SAFETY-3
def test_a_stat_that_fails_for_another_reason_leaves_the_host_unproved(tmp_path, monkeypatch):
    def refused(path):
        raise PermissionError(path)

    monkeypatch.setattr(substrate_libvirt.os, "lstat", refused)
    assert substrate_libvirt.host_untouched(REQUEST, str(tmp_path)) is False
