"""Buckets. An S3 request with the key of the owner makes one."""

from bootwright import wait
from bootwright.call import Failure
from lib import gateways, s3, users

LIMIT = 4 * 3600


def validate(call):
    if len(call.object["metadata"]["name"]) < 3:
        call.finding("metadata.name", "The name of a bucket has at least 3 characters.", "ceph.invalid")
    users.same_cluster(call)
    spec, owner = call.spec, call.objects["ObjectUser/" + call.spec["ownerRef"]]["spec"]
    if any(owner[field] != spec[field] for field in ("clusterRef", "objectGatewayRef")):
        call.finding("spec.ownerRef", "`%s` is a user of another gateway." % spec["ownerRef"], "ceph.invalid")


def find(call, ceph, ours):
    """The id of the bucket, or `None`."""
    there = gateways.has_content(call, ceph) and call.object["metadata"]["name"] in ceph.json(
        "radosgw-admin", "bucket", "list", *gateways.flags(gateways.of(call)))
    return _stats(call, ceph)["id"] if there else None


def make(call, ceph, found, made):
    if found is not None:
        return
    name, gateway = call.object["metadata"]["name"], gateways.of(call)
    service = gateway["config"]["serviceRef"]
    command = ceph.line(["radosgw-admin", "user", "info", "--uid=" + call.spec["ownerRef"], *gateways.flags(gateway)])

    def ask():
        running = gateways.daemons(ceph, service)
        if not running:
            raise wait.NotYet("`%s` runs nowhere" % service)
        status, reason = ceph.on_host(lambda host: host.program(s3.make_bucket, {
            "command": command, "host": running[0]["hostname"], "port": running[0]["ports"][0],
            "region": gateway["config"]["zoneGroup"], "bucket": name}, timeout=300))
        if status == 409:
            raise Failure("safety.foreign", "Someone else made the bucket `%s` at the same time." % name)
        if status == 0 or status >= 500:
            raise wait.NotYet(reason or "status %d" % status)
        if status != 200:
            raise Failure("ceph.command", "The gateway refused the bucket `%s`: status %d %s." % (
                name, status, reason))
        return True
    wait.until(call, "the gateway makes the bucket `%s`" % name, ask, limit=300, code="ceph.not-ready")
    made(find(call, ceph, True))


def state(call, ceph, found):
    return [], {"Bucket.spec.ownerRef": _stats(call, ceph)["owner"]}


def delete(call, ceph, there):
    if not there:
        return
    command = ceph.line(["radosgw-admin", "bucket", "rm", "--bucket=" + call.object["metadata"]["name"],
                         "--purge-objects", *gateways.flags(gateways.of(call))], LIMIT)

    def start(host):
        unit = host.unit("delete")
        # The bucket is still there, so one that ended did not delete it. It can be from a former bucket of this name.
        if unit.state() != "running":
            unit.start(s3.delete_bucket, {"command": command}, limit=LIMIT)
        return unit
    ceph.on_host(start).wait("the bucket and its objects are deleted")


def _stats(call, ceph):
    return ceph.json("radosgw-admin", "bucket", "stats", "--bucket=" + call.object["metadata"]["name"],
                     *gateways.flags(gateways.of(call)))
