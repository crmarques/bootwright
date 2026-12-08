"""File identity is reconstructed on the held descriptors, never on a path."""

from __future__ import annotations

import ctypes
import struct
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime, ceph_native, file_identity


def test_the_cache_identity_survives_device_renumbering_but_not_a_replaced_inode(monkeypatch):
    child = SimpleNamespace(st_dev=14, st_ino=17)
    parent = SimpleNamespace(st_dev=14, st_ino=8)
    monkeypatch.setattr(file_identity, "os", SimpleNamespace(fstat={3: child, 4: parent}.__getitem__))
    monkeypatch.setattr(file_identity, "generation", lambda fd: "g71" if fd == 3 else None)
    initial = ceph_host_runtime.cache_directory_identity(3, 4)
    assert initial == {"inode": 17, "birth": "g71"}
    child.st_dev = parent.st_dev = 29
    assert ceph_host_runtime.cache_directory_identity(3, 4, initial) == initial
    child.st_ino = 18
    with pytest.raises(ceph_native.Refusal, match="^cache-unproved$"):
        ceph_host_runtime.cache_directory_identity(3, 4, initial)
    child.st_ino, child.st_dev = 17, 30
    with pytest.raises(ceph_native.Refusal, match="^cache-unproved$"):
        ceph_host_runtime.cache_directory_identity(3, 4, initial)
    child.st_dev = 29
    monkeypatch.setattr(file_identity, "generation", lambda unused: "g72")
    with pytest.raises(ceph_native.Refusal, match="^cache-unproved$"):
        ceph_host_runtime.cache_directory_identity(3, 4, initial)


def test_a_recorded_birth_time_keeps_its_source_even_if_generation_becomes_available(monkeypatch):
    monkeypatch.setattr(file_identity, "os", SimpleNamespace(fstat=lambda fd: SimpleNamespace(st_dev=14, st_ino=fd + 10)))
    monkeypatch.setattr(file_identity, "generation", lambda unused: None)
    monkeypatch.setattr(file_identity, "birth", lambda unused: "b19.000000003")
    expected = file_identity.read(3, 4)
    monkeypatch.setattr(file_identity, "generation", lambda unused: "g71")
    assert file_identity.read(3, 4, expected) == expected
    monkeypatch.setattr(file_identity, "birth", lambda unused: None)
    with pytest.raises(file_identity.Refused, match="^file identity$"):
        file_identity.read(3, 4, expected)


def test_statx_birth_uses_the_open_fd_and_checks_that_the_kernel_returned_the_field(monkeypatch):
    class Statx:
        mask = file_identity.STATX_BTIME

        def __call__(self, fd, path, flags, requested, output):
            assert (fd, path, flags, requested) == (3, b"", file_identity.AT_EMPTY_PATH, file_identity.STATX_BTIME)
            assert ctypes.sizeof(output) == 256
            struct.pack_into("=I", output, 0, self.mask)
            struct.pack_into("=qI", output, 0x50, 19, 3)
            return 0

    source = Statx()
    monkeypatch.setattr(file_identity.ctypes, "CDLL", lambda library, **kwargs: SimpleNamespace(statx=source))
    assert file_identity.birth(3) == "b19.000000003"
    source.mask = 0
    assert file_identity.birth(3) is None
