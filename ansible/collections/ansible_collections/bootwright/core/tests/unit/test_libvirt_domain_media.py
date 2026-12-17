"""A removed libvirt domain takes only its own media files out of the pool."""

import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import libvirt_disks, substrate_libvirt

UUID = "6c3f1a52-6f0b-4c1e-9d4a-0a1b2c3d4e5f"
OTHER = "7d4e2b63-7a1c-4d2f-8e5b-1b2c3d4e5f60"
DOMAIN = "bootwright-lab-guest"
ISO = DOMAIN + "-" + "a" * 32 + ".iso"
LEFT = DOMAIN + "-" + "b" * 32 + ".iso"
SIBLING = DOMAIN + "-b-" + "c" * 32 + ".iso"


def other_domain(source):
    disk = "<source file='%s'/>" % source if source else ""
    return ("<domain><uuid>%s</uuid><devices><disk type='file' device='cdrom'><driver name='qemu' type='raw'/>%s</disk>"
            "</devices></domain>" % (OTHER, disk))


class Hypervisor:
    def __init__(self, guests, reads=""):
        self.guests, self.reads, self.calls = guests, reads, []

    def __call__(self, argv, **_kwargs):
        args = argv[3:]
        self.calls.append(args)
        if args == ["list", "--all", "--uuid"]:
            if self.guests is None:
                return 1, "", "failed to connect"
            return 0, "\n".join(self.guests) + "\n", ""
        if args[0] == "dumpxml" and args[-1] == OTHER:
            return 0, other_domain(self.reads), ""
        return 1, "", "unexpected"


@pytest.fixture
def pool(tmp_path, monkeypatch):
    monkeypatch.setattr(libvirt_disks, "IMAGES", str(tmp_path))
    folder = tmp_path / "lab" / "providers" / "local" / "vmedia"
    folder.mkdir(parents=True)
    for name in (ISO, LEFT, SIBLING, "other-" + "d" * 32 + ".iso"):
        (folder / name).write_bytes(b"iso")
    return folder


def request(folder):
    return {"identity": {"context": "lab", "object": "guest"}, "domain": DOMAIN, "uri": "qemu:///system", "uuid": UUID,
            "poolPath": str(folder)}


# Proves: MACHINES-75
def test_removal_deletes_only_the_media_named_for_the_domain(pool):
    assert substrate_libvirt.domain_media(Hypervisor([UUID, OTHER]), request(pool)) == [ISO, LEFT]
    assert len(os.listdir(pool)) == 4
    assert substrate_libvirt.domain_media(Hypervisor([OTHER]), request(pool), remove=True) == [ISO, LEFT]
    assert sorted(os.listdir(pool)) == sorted([SIBLING, "other-" + "d" * 32 + ".iso"])
    assert substrate_libvirt.domain_media(Hypervisor([OTHER]), request(pool), remove=True) == []


# Proves: MACHINES-75, SAFETY-1
def test_media_another_domain_reads_blocks_before_any_effect(pool):
    for remove in (False, True):
        with pytest.raises(libvirt_disks.Refused):
            substrate_libvirt.domain_media(Hypervisor([OTHER], reads=str(pool / LEFT)), request(pool), remove=remove)
    assert len(os.listdir(pool)) == 4


# Proves: MACHINES-75
def test_media_stays_while_the_domain_is_defined_or_unlisted(pool):
    for guests in ([UUID], None):
        with pytest.raises(libvirt_disks.Refused):
            substrate_libvirt.domain_media(Hypervisor(guests), request(pool), remove=True)
    assert len(os.listdir(pool)) == 4


# Proves: MACHINES-75, SAFETY-2
def test_media_pool_must_be_this_contexts_and_hold_regular_files(pool, tmp_path):
    for path in (str(tmp_path / "other" / "providers" / "local" / "vmedia"), str(pool) + "/../vmedia", str(tmp_path)):
        changed = dict(request(pool), poolPath=path)
        with pytest.raises(libvirt_disks.Refused):
            substrate_libvirt.domain_media(Hypervisor([]), changed, remove=True)
    (pool / LEFT).unlink()
    (pool / LEFT).symlink_to(tmp_path / "elsewhere")
    with pytest.raises(libvirt_disks.Refused):
        substrate_libvirt.domain_media(Hypervisor([]), request(pool), remove=True)
    assert (pool / ISO).exists()


def test_a_pool_without_media_needs_no_hypervisor(pool):
    for name in os.listdir(pool):
        if name.startswith(DOMAIN + "-") and name != SIBLING:
            (pool / name).unlink()
    seen = Hypervisor(None)
    assert substrate_libvirt.domain_media(seen, request(pool), remove=True) == [] and seen.calls == []
    gone = dict(request(pool), poolPath=str(pool.parent.parent / "absent" / "vmedia"))
    assert substrate_libvirt.domain_media(seen, gone, remove=True) == []
