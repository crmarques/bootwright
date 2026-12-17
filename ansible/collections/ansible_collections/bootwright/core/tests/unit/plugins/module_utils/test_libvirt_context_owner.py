"""The native XML owner proof must bind the entire context incarnation."""

from xml.etree import ElementTree

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt


OWNER = "ctx-" + "1" * 32
FOREIGN = "ctx-" + "2" * 32
UUID = "923271b2-3270-8744-9425-432b6d3cca25"
CREATOR = "op-" + "3" * 32


def domain(mark):
    return (
        f'<domain><uuid>{UUID}</uuid><metadata><bw:owner xmlns:bw="{substrate_libvirt.OWNERSHIP}">'
        f"<bw:context>alpha</bw:context><bw:machine>guest</bw:machine><bw:creator>{CREATOR}</bw:creator>{mark}"
        "</bw:owner></metadata></domain>"
    )


@pytest.mark.parametrize("mark, owned", [
    (f"<bw:ownershipId>{OWNER}</bw:ownershipId>", True),
    (f"<bw:ownershipId>{FOREIGN}</bw:ownershipId>", False),
    ("", False),
])
def test_domain_proof_compares_the_full_owner_even_when_name_and_uuid_match(mark, owned):
    def runner(argv, **unused):
        assert argv[-2:] == ["dumpxml", "bootwright-alpha-guest"]
        return 0, domain(mark), ""

    evidence = substrate_libvirt.domain_metadata(runner, "qemu:///system", "bootwright-alpha-guest", "alpha", "guest", UUID,
                                                 ownership_id=OWNER, creator=CREATOR)
    assert evidence["answered"] and evidence["present"]
    assert evidence["owned"] is owned


def test_a_prior_apply_in_the_same_context_does_not_own_this_domain():
    def runner(argv, **unused):
        assert argv[-2:] == ["dumpxml", "bootwright-alpha-guest"]
        return 0, domain(f"<bw:ownershipId>{OWNER}</bw:ownershipId>"), ""

    evidence = substrate_libvirt.domain_metadata(runner, "qemu:///system", "bootwright-alpha-guest", "alpha", "guest", UUID,
                                                 ownership_id=OWNER, creator="op-" + "4" * 32)
    assert evidence["present"] and not evidence["owned"]


def test_a_network_attachment_also_names_its_provider():
    xml = ('<network><metadata><bw:owner xmlns:bw="%s"><bw:context>alpha</bw:context>'
           '<bw:ownershipId>%s</bw:ownershipId><bw:attachment>network</bw:attachment>'
           '<bw:provider>hypervisor</bw:provider></bw:owner></metadata></network>') % (substrate_libvirt.OWNERSHIP, OWNER)
    root = ElementTree.fromstring(xml)
    assert substrate_libvirt.names_owner(root, "alpha", "attachment", "network", ownership_id=OWNER, provider="hypervisor")
    assert not substrate_libvirt.names_owner(root, "alpha", "attachment", "network", ownership_id=OWNER, provider="other")


@pytest.mark.parametrize("inactive_source, extra_disk, custody", [
    ("/frozen/root.qcow2", "", True),
    ("/outside/root.qcow2", "", False),
    ("/frozen/root.qcow2", '<disk type="block" device="disk"><target dev="sdb" bus="scsi"/></disk>', False),
])
def test_an_owned_domain_preserves_its_identity_when_disk_custody_drifts(inactive_source, extra_disk, custody):
    marked = domain(f"<bw:ownershipId>{OWNER}</bw:ownershipId>")
    name = "bootwright-alpha-guest"
    request = {
        "identity": {"context": "alpha", "object": "guest", "ownershipId": OWNER},
        "uri": "qemu:///system", "domain": name, "uuid": UUID,
        "disks": [{"name": "root", "path": "/frozen/root.qcow2", "target": "vda", "sizeGiB": 40}],
    }

    def with_devices(source, extra):
        devices = ('<devices><disk type="file" device="disk"><driver name="qemu" type="qcow2"/><backingStore/>'
                   f'<source file="{source}"/><target dev="vda" bus="virtio"/></disk>'
                   '<disk type="file" device="cdrom"><driver name="qemu" type="raw"/><target dev="sdz" bus="sata"/><readonly/>'
                   f'<address type="drive" controller="0" bus="0" target="0" unit="0"/></disk>{extra}</devices>')
        return marked.replace("</domain>", devices + "</domain>")

    def runner(argv, **unused):
        if argv[-3:] == ["dumpxml", "--inactive", name]:
            return 0, with_devices(inactive_source, extra_disk), ""
        assert argv[-2:] == ["dumpxml", name]
        return 0, with_devices("/frozen/root.qcow2", ""), ""

    evidence = substrate_libvirt.domain_metadata(
        runner, request["uri"], name, "alpha", "guest", UUID, request["disks"], ownership_id=OWNER, creator=CREATOR)
    assert evidence["owned"] and evidence["diskBindings"]
    assert substrate_libvirt.machine_custody(runner, request, evidence, CREATOR) is custody


@pytest.mark.parametrize("extra, owned", [
    ("", True),
    ("<os><nvram>/foreign/vars</nvram></os>", False),
    ('<devices><tpm model="tpm-crb"><backend type="emulator" version="2.0"/></tpm></devices>', True),
    ('<devices><tpm model="tpm-crb"><backend type="emulator" version="2.0"><source path="/foreign/vtpm"/></backend></tpm></devices>', False),
])
def test_undefine_custody_excludes_foreign_firmware_and_tpm_paths(extra, owned):
    assert substrate_libvirt.domain_auxiliary_custody(ElementTree.fromstring(f"<domain>{extra}</domain>")) is owned
