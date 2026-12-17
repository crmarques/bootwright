"""The preflight's local repository holds exactly the frozen closure, so a by-name install can only pick the frozen version."""

import gzip
import hashlib
import xml.etree.ElementTree as ET

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_local_repository, ceph_native

PLAN = "a" * 64
KEYS = b"-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n-----END PGP PUBLIC KEY BLOCK-----\n"
COMMON, RPM, FILELISTS = ceph_local_repository.COMMON, ceph_local_repository.RPM, ceph_local_repository.FILELISTS


def payload(name, version):
    return (name + "-" + version).encode() * 3


def entry(name, version, data):
    return ('<package type="rpm"><name>%s</name><arch>x86_64</arch><version epoch="0" ver="%s" rel="1.el9"/>'
            '<checksum type="sha256" pkgid="YES">%s</checksum><location xml:base="https://origin/" href="Packages/%s.rpm"/>'
            '<format><rpm:provides><rpm:entry name="%s"/></rpm:provides></format></package>'
            % (name, version, hashlib.sha256(data).hexdigest(), name, name))


def acquired(tmp_path, versions):
    root = tmp_path / "acquired"
    (root / "repodata").mkdir(parents=True)
    packages = [(name, version, payload(name, version)) for name, version in versions]
    primary = '<metadata xmlns="%s" xmlns:rpm="%s" packages="%d">%s</metadata>' % (
        COMMON, RPM, len(packages), "".join(entry(*item) for item in packages))
    files = '<filelists xmlns="%s" packages="%d">%s</filelists>' % (FILELISTS, len(packages), "".join(
        '<package pkgid="%s" name="%s" arch="x86_64"><file>/usr/bin/%s</file></package>' % (hashlib.sha256(data).hexdigest(), name, name)
        for name, version, data in packages))
    with gzip.open(root / "repodata" / "p-primary.xml.gz", "wb") as stream:
        stream.write(primary.encode())
    (root / "repodata" / "f-filelists.xml").write_text(files)
    (root / "repodata" / "repomd.xml").write_text(
        '<repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary"><location href="repodata/p-primary.xml.gz"/></data>'
        '<data type="filelists"><location href="repodata/f-filelists.xml"/></data></repomd>')
    return {"localPath": str(root)}


def closure(tmp_path, items):
    records, payloads = [], {}
    for name, version in items:
        data = payload(name, version)
        identifier = "native-" + name
        path = tmp_path / (identifier + ".rpm")
        path.write_bytes(data)
        payloads[identifier] = str(path)
        records.append({"name": name, "epoch": "0", "version": version, "release": "1.el9", "architecture": "x86_64",
                        "source": {"id": identifier, "sha256": hashlib.sha256(data).hexdigest()}})
    return records, payloads


def test_the_repository_holds_only_the_frozen_versions_with_their_payloads_and_signers(tmp_path):
    repositories = [acquired(tmp_path, [("cephadm", "19.2.1"), ("cephadm", "19.2.3"), ("podman", "5.4.0")])]
    records, payloads = closure(tmp_path, [("cephadm", "19.2.1"), ("podman", "5.4.0")])
    target = tmp_path / ("repo-" + PLAN)
    result = ceph_local_repository.publish(str(target), PLAN, records, repositories, payloads, KEYS)
    primary = ET.parse(target / "repodata" / "primary.xml").getroot()
    entries = primary.findall("{%s}package" % COMMON)
    assert primary.get("packages") == "2" and result["packages"] == 2
    assert sorted((e.findtext("{%s}name" % COMMON), e.find("{%s}version" % COMMON).get("ver")) for e in entries) == [
        ("cephadm", "19.2.1"), ("podman", "5.4.0")]
    assert {e.find("{%s}location" % COMMON).attrib["href"] for e in entries} == {
        "packages/cephadm-19.2.1-1.el9.x86_64.rpm", "packages/podman-5.4.0-1.el9.x86_64.rpm"}
    assert all("base" not in "".join(e.find("{%s}location" % COMMON).attrib) for e in entries)
    assert len(ET.parse(target / "repodata" / "filelists.xml").getroot()) == 2
    text = (target / "repodata" / "primary.xml").read_text()
    assert '<metadata xmlns="%s"' % COMMON in text and "<rpm:entry" in text and "ns0" not in text
    index = ET.parse(target / "repodata" / "repomd.xml").getroot()
    for data in index.findall("{%s}data" % ceph_local_repository.REPO):
        href = data.find("{%s}location" % ceph_local_repository.REPO).get("href")
        assert data.findtext("{%s}checksum" % ceph_local_repository.REPO) == hashlib.sha256((target / href).read_bytes()).hexdigest()
    assert (target / "packages" / "cephadm-19.2.1-1.el9.x86_64.rpm").read_bytes() == payload("cephadm", "19.2.1")
    assert (target / "signers.asc").read_bytes() == KEYS
    assert ceph_local_repository.publish(str(target), PLAN, records, repositories, payloads, KEYS) == result


def refused(reason, *args):
    with pytest.raises(ceph_native.Refusal) as caught:
        ceph_local_repository.publish(*args)
    assert str(caught.value) == reason


def test_a_closure_package_the_metadata_lacks_refuses(tmp_path):
    repositories = [acquired(tmp_path, [("cephadm", "19.2.3")])]
    records, payloads = closure(tmp_path, [("cephadm", "19.2.1")])
    refused("packages", str(tmp_path / "repo"), PLAN, records, repositories, payloads, KEYS)


def test_a_payload_other_than_the_frozen_digest_refuses(tmp_path):
    repositories = [acquired(tmp_path, [("cephadm", "19.2.1")])]
    records, payloads = closure(tmp_path, [("cephadm", "19.2.1")])
    with open(payloads["native-cephadm"], "ab") as stream:
        stream.write(b"tampered")
    refused("package-artifact", str(tmp_path / "repo"), PLAN, records, repositories, payloads, KEYS)


def test_signers_must_be_declared_keys(tmp_path):
    repositories = [acquired(tmp_path, [("cephadm", "19.2.1")])]
    records, payloads = closure(tmp_path, [("cephadm", "19.2.1")])
    refused("package-signature", str(tmp_path / "repo"), PLAN, records, repositories, payloads, b"")
