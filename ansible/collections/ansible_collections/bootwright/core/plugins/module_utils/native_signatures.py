"""Verify RPM payloads using only the publisher keys a request declares for each signer role.

No key or fingerprint is embedded here: every key comes from the operator's
TrustedSigner blocks the request binds, and each fingerprint is derived from
that key data by the native DNF key reader.
"""

from __future__ import annotations

import os
from pathlib import Path
import tempfile

MAX_ROLE_SIGNERS = 8
MAX_KEY_BYTES = 64 << 10
ARMOR_BEGIN = "-----BEGIN PGP PUBLIC KEY BLOCK-----"


class UndeclaredSigner(ValueError):
    """A signer role the transaction needs has no declared key."""

    def __init__(self, role):
        super().__init__("no TrustedSigner is declared for the " + role + " package signer role")
        self.role = role


def file_identity(info):
    return (
        info.st_dev,
        info.st_ino,
        info.st_mode,
        info.st_uid,
        info.st_gid,
        info.st_nlink,
        info.st_size,
        info.st_mtime_ns,
        info.st_ctime_ns,
    )


def valid_signer(value):
    return (isinstance(value, dict) and set(value) == {"name", "keyData"} and isinstance(value["name"], str)
            and 0 < len(value["name"]) <= 253 and isinstance(value["keyData"], str)
            and 0 < len(value["keyData"]) <= MAX_KEY_BYTES and value["keyData"].isascii()
            and value["keyData"].count(ARMOR_BEGIN) == 1)


def role_blocks(request, role):
    """The armored key blocks the request declares for one role; an absent or empty role refuses."""
    signers = request.get("signers")
    if not isinstance(signers, dict):
        raise UndeclaredSigner(role)
    declared = signers.get(role)
    if not isinstance(declared, list) or not declared:
        raise UndeclaredSigner(role)
    if len(declared) > MAX_ROLE_SIGNERS or not all(valid_signer(value) for value in declared):
        raise ValueError("native publisher signers " + role)
    if len({value["name"] for value in declared}) != len(declared):
        raise ValueError("native publisher signers " + role)
    return [value["keyData"].encode("ascii") for value in declared]


def declared_keys(request, role):
    """Every key the role's blocks hold, by the fingerprint DNF derives from the block itself."""
    import dnf.crypto

    keys = {}
    for block in role_blocks(request, role):
        # DNF 4.19+ reads a key through its descriptor, so the declared bytes get a real one.
        with tempfile.TemporaryFile() as stream:
            stream.write(block)
            stream.seek(0)
            infos = dnf.crypto.rawkey2infos(stream)
        if not infos:
            raise ValueError("native publisher key " + role)
        for info in infos:
            keys.setdefault(info.fingerprint.lower(), info)
    return keys


def plan_roles(plan):
    roles = sorted({package["signer"] for package in plan["packages"]})
    if not 0 < len(roles) <= MAX_ROLE_SIGNERS:
        raise ValueError("native publisher closure")
    return roles


def import_keys(transaction, keys, failure):
    import dnf.yum.misc

    for fingerprint in sorted(keys):
        if transaction.pgpImportPubkey(dnf.yum.misc.procgpgkey(keys[fingerprint].raw_key)) != 0:
            raise ValueError(failure)


def import_ceph_keys(request):
    """The frozen Ceph prerequisite grant retains each declared key of the roles its plan names.

    Isolated verification of the entire downloaded closure must precede this
    call. Generic controller transactions never acquire this additional trust.
    An already present key is kept: RPM reports its import as success.
    """
    import rpm

    from ansible_collections.bootwright.core.plugins.module_utils import native_resolution

    native_resolution.selected_roots(request)
    if request.get("policy") != "ceph-package-transaction-v1" or os.geteuid() != 0:
        raise ValueError("Ceph publisher import authority")
    keys = [declared_keys(request, role) for role in plan_roles(request["plan"])]
    for role_keys in keys:
        transaction = rpm.TransactionSet("/")
        try:
            import_keys(transaction, role_keys, "Ceph publisher key import")
        finally:
            transaction.closeDB()


def verify(request, scratch, payloads):
    """Each role's packages verify in a scratch RPM database that holds only that role's declared keys."""
    from ansible_collections.bootwright.core.plugins.module_utils import (
        native_resolution,
    )

    plan = request["plan"]
    if plan["solver"] != "dnf4":
        raise ValueError("native publisher solver")
    roles = plan_roles(plan)
    declared = {role: declared_keys(request, role) for role in roles}
    for role in roles:
        keys = declared[role]
        with tempfile.TemporaryDirectory(prefix="publisher-", dir=scratch) as directory:
            root = Path(directory, "root")
            root.mkdir(mode=0o700)
            import rpm

            transaction = rpm.TransactionSet(str(root))
            transaction.initDB()
            import_keys(transaction, keys, "native publisher key import")
            transaction.closeDB()
            base = native_resolution.setup_dnf4(
                request, directory, repositories=False, installroot=str(root)
            )
            try:
                sources = [
                    payloads[package["source"]["id"]]
                    for package in plan["packages"]
                    if package["signer"] == role
                ]
                for package in base.add_remote_rpms(sources, strict=True):
                    if base.package_signature_check(package)[0] != 0:
                        raise ValueError("native approved publisher signature")
            finally:
                base.close()
