"""The local package repository the vendor preflight's custom origin installs from (D308, Q1a).

It holds exactly the frozen, verified closure: its metadata keeps only the closure's package entries, taken from the
acquired repositories' own primary and filelists metadata, so a by-name install can only pick the frozen version.
Each payload is copied with its frozen digest checked, and the declared signer keys are published beside it for
the tool's gpgcheck. The repository is rebuilt whole on every attempt; nothing in it is read back as authority.
"""

from __future__ import annotations

import bz2
import copy
import gzip
import hashlib
import os
import re
import shutil
import xml.etree.ElementTree as ET

from ansible_collections.bootwright.core.plugins.module_utils import ceph_native

COMMON = "http://linux.duke.edu/metadata/common"
RPM = "http://linux.duke.edu/metadata/rpm"
FILELISTS = "http://linux.duke.edu/metadata/filelists"
REPO = "http://linux.duke.edu/metadata/repo"
REPOMD_LIMIT = 1 << 20
MEMBER_LIMIT = 512 << 20
SIGNERS = "signers.asc"
KEY_HEADER = b"-----BEGIN PGP PUBLIC KEY BLOCK-----"
FILE_NAME = re.compile(r"[A-Za-z0-9_.+~^-]{1,255}\.rpm")

ET.register_namespace("rpm", RPM)


def read_member(path, limit):
    opener = gzip.open if path.endswith(".gz") else bz2.open if path.endswith(".bz2") else open
    with opener(path, "rb") as stream:
        data = stream.read(limit + 1)
    ceph_native.require(len(data) <= limit, "package-limit")
    upper = data[:4096].upper()
    ceph_native.require(b"<!DOCTYPE" not in upper and b"<!ENTITY" not in upper, "packages")
    return data


def members(local_path):
    """The primary and filelists member paths an acquired repository's own repomd names."""
    tree = ET.fromstring(read_member(os.path.join(local_path, "repodata", "repomd.xml"), REPOMD_LIMIT))
    ceph_native.require(tree.tag == "{%s}repomd" % REPO, "packages")
    found = {}
    for record in tree.findall("{%s}data" % REPO):
        kind = record.get("type")
        if kind in ("primary", "filelists"):
            location = record.find("{%s}location" % REPO)
            href = location.get("href") if location is not None else None
            ceph_native.require(kind not in found and isinstance(href, str) and re.fullmatch(r"repodata/[A-Za-z0-9_.-]{1,240}", href), "packages")
            found[kind] = os.path.join(local_path, href)
    ceph_native.require(set(found) == {"primary", "filelists"}, "packages")
    return found


def entry_key(package):
    version = package.find("{%s}version" % COMMON)
    checksum = package.find("{%s}checksum" % COMMON)
    if version is None or checksum is None or checksum.get("type") != "sha256":
        return None
    return (package.findtext("{%s}name" % COMMON), version.get("epoch") or "0", version.get("ver"), version.get("rel"),
            package.findtext("{%s}arch" % COMMON), (checksum.text or "").strip())


def closure_key(package):
    return (package["name"], str(package["epoch"]), package["version"], package["release"], package["architecture"], package["source"]["sha256"])


def file_name(package):
    name = "{name}-{version}-{release}.{architecture}.rpm".format(**package)
    ceph_native.require(FILE_NAME.fullmatch(name) is not None, "packages")
    return name


def select(closure, repositories):
    """Each closure package's own primary and filelists entry, found exactly once across the acquired repositories."""
    wanted = {closure_key(package): package for package in closure}
    ceph_native.require(len(wanted) == len(closure), "packages")
    primary, files = {}, {}
    for repository in repositories:
        paths = members(repository["localPath"])
        for package in ET.fromstring(read_member(paths["primary"], MEMBER_LIMIT)).findall("{%s}package" % COMMON):
            key = entry_key(package)
            if key in wanted:
                ceph_native.require(key not in primary, "packages")
                entry = copy.deepcopy(package)
                location = entry.find("{%s}location" % COMMON)
                ceph_native.require(location is not None, "packages")
                location.attrib.clear()
                location.set("href", "packages/" + file_name(wanted[key]))
                primary[key] = entry
        pkgids = {key[5]: key for key in primary}
        for package in ET.fromstring(read_member(paths["filelists"], MEMBER_LIMIT)).findall("{%s}package" % FILELISTS):
            key = pkgids.get(package.get("pkgid"))
            if key is not None and key not in files:
                files[key] = copy.deepcopy(package)
    ceph_native.require(set(primary) == set(wanted) and set(files) == set(wanted), "packages")
    order = sorted(wanted)
    return [primary[key] for key in order], [files[key] for key in order]


def serialize(root, namespace):
    """The metadata parsers match the unprefixed default namespace and the literal rpm prefix, so both are spelled exactly."""
    ET.register_namespace("", namespace)
    return b'<?xml version="1.0" encoding="UTF-8"?>\n' + ET.tostring(root)


def document(tag, namespace, entries):
    root = ET.Element("{%s}%s" % (namespace, tag), {"packages": str(len(entries))})
    root.extend(entries)
    return serialize(root, namespace)


def repomd(revision, written):
    root = ET.Element("{%s}repomd" % REPO)
    ET.SubElement(root, "{%s}revision" % REPO).text = revision
    for kind, (href, data) in sorted(written.items()):
        record = ET.SubElement(root, "{%s}data" % REPO, {"type": kind})
        digest = hashlib.sha256(data).hexdigest()
        for tag in ("checksum", "open-checksum"):
            ET.SubElement(record, "{%s}%s" % (REPO, tag), {"type": "sha256"}).text = digest
        ET.SubElement(record, "{%s}location" % REPO, {"href": href})
        ET.SubElement(record, "{%s}timestamp" % REPO).text = "0"
        for tag in ("size", "open-size"):
            ET.SubElement(record, "{%s}%s" % (REPO, tag)).text = str(len(data))
    return serialize(root, REPO)


def copy_payload(source, target, expected):
    digest = hashlib.sha256()
    with open(source, "rb") as reader, open(target, "xb") as writer:
        for block in iter(lambda: reader.read(1 << 20), b""):
            digest.update(block)
            writer.write(block)
        writer.flush()
        os.fsync(writer.fileno())
    ceph_native.require(digest.hexdigest() == expected, "package-artifact")


def write(path, data):
    with open(path, "xb") as stream:
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())


def publish(directory, plan_digest, closure, repositories, payloads, keys):
    """Rebuild the repository at directory for one frozen plan; the caller derives directory from the plan digest under its root."""
    ceph_native.require(ceph_native.digest(plan_digest) and isinstance(closure, list) and closure, "request")
    ceph_native.require(isinstance(keys, bytes) and keys.lstrip().startswith(KEY_HEADER) and len(keys) <= 1 << 20, "package-signature")
    primary, files = select(closure, repositories)
    if os.path.lexists(directory):
        ceph_native.require(os.path.isdir(directory) and not os.path.islink(directory), "package-journal")
        shutil.rmtree(directory)
    os.mkdir(directory, 0o700)
    for name in ("packages", "repodata"):
        os.mkdir(os.path.join(directory, name), 0o700)
    for package in closure:
        copy_payload(payloads[package["source"]["id"]], os.path.join(directory, "packages", file_name(package)), package["source"]["sha256"])
    written = {"primary": ("repodata/primary.xml", document("metadata", COMMON, primary)),
               "filelists": ("repodata/filelists.xml", document("filelists", FILELISTS, files))}
    for href, data in written.values():
        write(os.path.join(directory, href), data)
    index = repomd(plan_digest, written)
    write(os.path.join(directory, "repodata", "repomd.xml"), index)
    write(os.path.join(directory, SIGNERS), keys)
    return {"packages": len(closure), "repomdSHA256": hashlib.sha256(index).hexdigest()}
