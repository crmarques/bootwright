"""The hypervisor closure a libvirt provider installs on a host reached over SSH, with the set it added recorded.

The transaction is one dnf install of the frozen names, without weak
dependencies, run through host_packages.record_added under the host-wide
host-packages lock, so two contexts' package steps on one host serialize and
each records exactly what its own transaction added. The record is a
root-only file per ownership identity and provider; a removal answers it and
removes it, while the packages stay as shared host software. A removal also
releases the record of the forwarding value the host held before this
provider's routing table first set it, and answers that value: the setting
stays, since another consumer may rely on it.
"""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_lock, host_packages, libvirt_routing
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import context_owner, identity

DIRECTORY = "/var/lib/bootwright/host-packages"
DNF = "/usr/bin/dnf"
DNF_TIMEOUT = 1800
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.+-]{0,127}")
MAX_NAMES = 64


def frozen(request):
    """The frozen package names, or an empty list when this block installs nothing itself."""
    names = request.get("packages")
    if not isinstance(names, list) or len(names) > MAX_NAMES or not all(isinstance(name, str) and NAME.fullmatch(name) for name in names):
        raise ValueError("invalid frozen packages")
    return names if request.get("provisioned") is True else []


def journal(request, directory=DIRECTORY, owner=0):
    _context, provider = identity(request)
    return host_packages.FileJournal(directory, "%s-%s.json" % (context_owner(request), provider), owner)


def holder(request):
    """The lock's advisory label: the context and its ownership identity, which a busy refusal may name."""
    context, _provider = identity(request)
    return "%s.%s" % (context, context_owner(request))


def dnf_install(names):
    def transaction():
        try:
            result = bounded_process.run([DNF, "--assumeyes", "--setopt=install_weak_deps=False", "install", "--", *names],
                                         timeout=DNF_TIMEOUT, environment=host_packages.ENVIRONMENT)
        except bounded_process.Failure:
            raise host_packages.Unknown("transaction") from None
        if result.code != 0:
            raise host_packages.Unknown("transaction")
    return transaction


def missing(names, inventory):
    present = {entry.split(" ", 1)[0].rsplit(".", 1)[0] for entry in inventory()}
    return [name for name in names if name not in present]


def manage(request, state, inventory=host_packages.installed, transaction=dnf_install, directory=DIRECTORY, owner=0,
           wait=host_packages.WAIT, lock_root=host_lock.ROOT, settings=libvirt_routing.SETTINGS):
    """Install the missing frozen names and record what that added, or release the record; answers changed and the added set.

    An apply whose names are all present and whose record holds no pending
    attempt changes nothing. A pending attempt is completed even then, so a
    cut-off transaction is recorded by the next apply."""
    record = journal(request, directory, owner)
    if state == "absent":
        row = record.remove()
        prior = libvirt_routing.release_prior_forwarding(request, settings, owner)
        return {"changed": row is not None or prior != "", "added": row["added"] if row else [], "priorForwarding": prior}
    names = frozen(request)
    row = record.read()
    pending = row is not None and row["state"] == "pending"
    if not names or (not pending and not missing(names, inventory)):
        return {"changed": False, "added": row["added"] if row else []}
    settled = host_packages.record_added(record, holder(request), transaction(names), inventory, wait, lock_root)
    return {"changed": True, "added": settled["added"]}
