"""Users of a gateway, with the key pair that Ceph makes."""

import json

from bootwright.call import Failure
from lib import gateways, shell

EXISTS = 17


def validate(call):
    makes = {"dashboard": "Ceph itself", "rgw-admin-ops-user": "Data Foundation"}.get(call.object["metadata"]["name"])
    if makes:
        call.finding("metadata.name", "%s makes a user with this name." % makes, "ceph.invalid")
    same_cluster(call)


def same_cluster(call):
    name = call.spec["objectGatewayRef"]
    if gateways.of(call)["clusterRef"] != call.spec["clusterRef"]:
        call.finding("spec.objectGatewayRef", "The gateway `%s` is in another cluster." % name, "ceph.invalid")


def find(call, ceph, ours):
    """"" when the user is there, or `None`. Ceph gives a user no id."""
    there = gateways.has_content(call, ceph) and call.object["metadata"]["name"] in ceph.json(
        "radosgw-admin", "user", "list", *gateways.flags(gateways.of(call)))
    return "" if there else None


def make(call, ceph, found, made):
    name, zone = call.object["metadata"]["name"], gateways.flags(gateways.of(call))
    if found is None:
        try:
            shown = ceph.run("radosgw-admin", "user", "create", "--uid=" + name, "--display-name=" + name, *zone,
                             secret=True)
        except shell.Refused as refused:
            if refused.exit != EXISTS:
                raise
            raise Failure("safety.foreign", "Someone else made the user `%s` at the same time." % name) from None
        keys = _pairs(json.loads(shown.out))
    else:
        keys = _keys(call, ceph)
    if len(keys) != 1:
        raise Failure("ceph.command", "The user `%s` has %d key pairs instead of one." % (name, len(keys)))
    call.output_secret("access-key", keys[0])


def state(call, ceph, found):
    """The core gives back only the key pair that `create` gave, and knows itself when it has none (SECRETS-111)."""
    keys, saved = _keys(call, ceph), {}
    for part, path in (call.record.get("access-key") or {}).items():
        with open(path, encoding="utf-8", newline="") as stream:
            saved[part] = stream.read()
    if not keys or saved and saved not in keys:
        return ["none of its key pairs is the saved one" if keys else "it has no key pair"], {}
    return [], {}


def delete(call, ceph, there):
    if not there:
        return
    name, zone = call.object["metadata"]["name"], gateways.flags(gateways.of(call))
    buckets = ceph.json("radosgw-admin", "bucket", "list", "--uid=" + name, *zone)
    if buckets:
        raise Failure("ceph.in-use", "The user `%s` still owns the buckets %s." % (name, gateways.listed(buckets)))
    # Without `--purge-data`, Ceph refuses a user that got a bucket meanwhile.
    ceph.run("radosgw-admin", "user", "rm", "--uid=" + name, *zone)


def _keys(call, ceph):
    return _pairs(ceph.json("radosgw-admin", "user", "info", "--uid=" + call.object["metadata"]["name"],
                            *gateways.flags(gateways.of(call)), secret=True))


def _pairs(shown):
    """The key pairs of a user, in the parts of the output."""
    return [{"username": key["access_key"], "password": key["secret_key"]} for key in shown["keys"]]
