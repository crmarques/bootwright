"""Pools, file systems, object gateways, object users and buckets in a Ceph cluster.

Each kind has one module in `lib/` with the same functions: `validate`, `find`, `make`, `state` and `delete`. `make`
completes what is there, and gives the facts that others read. What is the same for all is here: whose a thing is. The
cluster keeps that in the entry `owner/<Kind>/<name>` of `ceph config-key`.
"""

import contextlib
import json

from bootwright.call import Failure, NoAnswer
from lib import buckets, byhand_objects, filesystems, gateways, health, pools, shell, users

KINDS = {"StoragePool": pools, "FileSystem": filesystems, "ObjectGateway": gateways, "ObjectUser": users,
         "Bucket": buckets}
THINGS = {"StoragePool": "the pool `%s`", "FileSystem": "the file system `%s`", "ObjectUser": "the user `%s`",
          "Bucket": "the bucket `%s`", "ObjectGateway": "a service, realm, zone group, zone or pool where `%s` goes"}


def validate(call):
    KINDS[call.object["kind"]].validate(call)


def read(call):
    ceph = shell.Shell(call)
    try:
        return _read(call, ceph)
    except Failure as failure:
        # What asks for data waits, while Ceph still settles. The monitors know that (CEPH-209).
        if type(failure) is NoAnswer or failure.code == "ceph.not-ready":
            with contextlib.suppress(Failure):
                failure.message += health.settles(ceph.health(limit=20))
        raise


def _read(call, ceph):
    found, ours, entry = _look(call, ceph)
    if found is None:
        return call.answer("absent")
    if not ours:
        return call.answer("foreign", _foreign(call))
    if "removing" in entry:
        return call.answer("partial", "Its removal has begun.")
    wrong, declared = KINDS[call.object["kind"]].state(call, ceph, found)
    return call.answer("partial" if wrong else "present", "; ".join(wrong), declared=declared)


def create(call):
    if call.object["kind"] == "ObjectGateway":
        gateways.check_secrets(call)
    ceph = shell.Shell(call)
    found, ours, entry = _look(call, ceph)
    if found is not None and not ours:
        raise Failure("safety.foreign", _foreign(call))
    if "removing" in entry:
        remove(call)
        found = None
    if found is None:
        # The entry comes first, also over one of a former thing. So what a broken call leaves is known as ours.
        entry = _keep(call, ceph, {"mark": call.mark})

    def made(number):
        entry.update(id=number)
        _keep(call, ceph, entry)
    if found and "id" not in entry:
        made(found)
    try:
        return KINDS[call.object["kind"]].make(call, ceph, found, made)
    except Failure as failure:
        if found is None and "id" not in entry and (
                failure.code == "safety.foreign" or failure.code == "ceph.command" and _look(call, ceph)[0] is None):
            # Someone else was faster, or Ceph refused it. So a thing that gets this name later is not ours.
            ceph.run("ceph", "config-key", "rm", shell.entry(call))
        raise


def remove(call):
    ceph = shell.Shell(call)
    found, ours, entry = _look(call, ceph)
    if found is not None and not ours:
        raise Failure("safety.foreign", _foreign(call))
    if not entry:
        return
    if found is not None and call.object["kind"] == "Bucket":
        # Its deletion goes on when this call ends early. So `create` must not take the bucket for a whole one.
        _keep(call, ceph, {**entry, "removing": True})
    KINDS[call.object["kind"]].delete(call, ceph, found is not None)
    if _look(call, ceph)[0] is not None:
        raise Failure("ceph.command", "Ceph still has %s after its removal." % _thing(call))
    ceph.run("ceph", "config-key", "rm", shell.entry(call))


def runbook(call):
    return byhand_objects.runbook(call)


def _look(call, ceph):
    """The native id of the thing, whether it is ours, and its entry when that has our mark.

    The id is `None` when the thing is not there, and "" when it is there without one: a user, or a part of a gateway.
    """
    entry = json.loads(ceph.owners().get(shell.entry(call), "{}"))
    entry = entry if entry.get("mark") == call.mark else {}
    found = KINDS[call.object["kind"]].find(call, ceph, bool(entry))
    return found, bool(entry) and ("id" not in entry or found in ("", entry["id"])), entry


def _keep(call, ceph, entry):
    ceph.run("ceph", "config-key", "set", shell.entry(call), "-i", "-", input=json.dumps(entry))
    return entry


def _thing(call):
    return THINGS[call.object["kind"]] % call.object["metadata"]["name"]


def _foreign(call):
    return "The cluster has %s, and its owner list does not show this as made by this context." % _thing(call)
