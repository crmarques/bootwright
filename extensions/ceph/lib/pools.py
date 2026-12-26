"""Pools: those of a `StoragePool`, and the ones that a gateway needs."""

from bootwright.call import Failure
from lib import shell

APPLICATIONS = {"block": "rbd", "fileMetadata": "cephfs", "file": "cephfs", "object": "rgw"}
STRETCH = (4, 2, "stretch_rule")
ERANGE = 34


def validate(call):
    cluster, declared = shell.cluster(call), call.spec.get("replicated")
    if cluster.get("stretch"):
        if declared is not None:
            call.finding("spec.replicated", "In a stretch cluster every pool has 4 replicas and a minimum of 2. "
                         "Leave it out.", "ceph.invalid")
        return
    size, least, _ = protection(call)
    if least > size:
        call.finding("spec.replicated.minSize", "%d is above `size`, which is %d." % (least, size), "ceph.invalid")
    hosts = {host for one in cluster["config"]["services"] if one["service_type"] == "osd"
             for host in one["placement"]["hosts"]}
    if len(hosts) < size:
        call.finding("spec.replicated.size" if declared and "size" in declared else "spec.clusterRef",
                     "%d replicas need as many members with OSDs, and the cluster has %d." % (size, len(hosts)),
                     "ceph.invalid")


def fits(call, path, name, role):
    """Whether a pool that the object names is in its cluster and has the role of its use."""
    pool = call.objects["StoragePool/" + name]["spec"]
    if pool["clusterRef"] != call.spec["clusterRef"]:
        call.finding(path, "The pool `%s` is in another cluster." % name, "ceph.invalid")
    if pool["role"] != role:
        call.finding(path, "The pool `%s` has the role `%s` instead of `%s`." % (name, pool["role"], role),
                     "ceph.invalid")


def find(call, ceph, ours):
    """The number of the pool, or `None`."""
    pool = every(ceph).get(call.object["metadata"]["name"])
    return pool and pool["pool_id"]


def make(call, ceph, found, made):
    name, role, bulk = call.object["metadata"]["name"], call.spec["role"], is_bulk(call.spec)
    if found is None:
        new(ceph, name, protection(call)[2], bulk)
        made(find(call, ceph, True))
    pool = every(ceph)[name]
    if bulk != has_bulk(pool):
        ceph.run("ceph", "osd", "pool", "set", name, "bulk", str(bulk).lower())
    protect(ceph, name, protection(call))
    if role == "block":
        ceph.run("rbd", "pool", "init", name)
    else:
        enable(ceph, pool, APPLICATIONS[role])
    return {"nativeName": name}


def state(call, ceph, found):
    """What is not finished, and the real values."""
    pool, spec, wanted = every(ceph)[call.object["metadata"]["name"]], call.spec, protection(call)
    # The input of a stretch cluster has no field for the replicas, so they never go into `declared` there. Ceph can lower
    # them itself while a site is lost.
    wrong, declared = unprotected(ceph, pool, wanted) if wanted == STRETCH else [], {}
    if APPLICATIONS[spec["role"]] not in pool["application_metadata"]:
        wrong.append("it is not enabled for `%s`" % APPLICATIONS[spec["role"]])
    if is_bulk(spec) != has_bulk(pool) or "bulk" in spec.get("config", {}).get("autoscale", {}):
        declared["StoragePool.spec.config.autoscale.bulk"] = has_bulk(pool)
    # Only what the input holds, or what is not what `create` sets (CALLS-4).
    kept, (size, least, _) = spec.get("replicated", {}), wanted
    sizes = ("size", pool["size"], size), ("minSize", pool["min_size"], least)
    real = {field: value for field, value, usual in sizes if field in kept or value != usual}
    if real and wanted != STRETCH:
        declared["StoragePool.spec.replicated"] = real
    return wrong, declared


def delete(call, ceph, there):
    remove(ceph, [call.object["metadata"]["name"]] if there else [])


# Also for the pools of a gateway.

def every(ceph):
    """All pools by name."""
    return {pool["pool_name"]: pool for pool in ceph.json("ceph", "osd", "pool", "ls", "detail")}


def protection(call):
    """The replicas, the least of them for a write, and the rule. Without a rule, Ceph takes its default."""
    if shell.cluster(call).get("stretch"):
        return STRETCH
    declared = call.spec.get("replicated", {})
    return declared.get("size", 3), declared.get("minSize", 2), ""


def is_bulk(spec):
    return spec.get("config", {}).get("autoscale", {}).get("bulk", False)


def has_bulk(pool):
    return "bulk" in pool["flags_names"].split(",")


def new(ceph, name, rule, bulk=False):
    more = ([rule] if rule else []) + ["--autoscale_mode", "on"] + (["--bulk"] if bulk else [])
    # Without this option, Ceph says success for such a name and makes nothing.
    more += ["--yes-i-really-mean-it"] if name.startswith(".") else []
    result = _change(ceph, "ceph", "osd", "pool", "create", name, "32", "32", "replicated", *more)
    if "already exists" in result.out + result.err:
        # Ceph says this with the exit code 0.
        raise Failure("safety.foreign", "Someone else made the pool `%s` at the same time." % name)


def protect(ceph, name, wanted):
    """Gives a pool its rule and its replicas, where it has others."""
    size, least, rule = wanted
    if unprotected(ceph, every(ceph)[name], wanted):
        # A new size can change the minimum too, so that one comes last.
        for option, value in ("crush_rule", rule), ("size", size), ("min_size", least):
            if value:
                _change(ceph, "ceph", "osd", "pool", "set", name, option, str(value))


def unprotected(ceph, pool, wanted):
    """What differs from `protect`."""
    size, least, rule = wanted
    wrong = []
    if (pool["size"], pool["min_size"]) != (size, least):
        wrong.append("the pool `%s` has %d replicas and a minimum of %d instead of %d and %d" % (
            pool["pool_name"], pool["size"], pool["min_size"], size, least))
    if rule and pool["crush_rule"] != _number(ceph, rule):
        wrong.append("the pool `%s` is not on `%s`" % (pool["pool_name"], rule))
    return wrong


def enable(ceph, pool, application):
    if application not in pool["application_metadata"]:
        ceph.run("ceph", "osd", "pool", "application", "enable", pool["pool_name"], application)


def remove(ceph, names):
    """Deletes pools with their data. Right before it, the caller proved whose they are.

    Only the memory of each monitor allows it, so what the cluster stores stays as it is. An earlier call can have
    ended before it took this back. So this happens also without a pool.
    """
    def tell(*change):
        for name in ceph.json("ceph", "quorum_status")["quorum_names"]:
            ceph.run("ceph", "tell", "mon." + name, "config", change[0], "mon_allow_pool_delete", *change[1:])
    try:
        if names:
            tell("set", "true")
        for name in names:
            ceph.run("ceph", "osd", "pool", "rm", name, name, "--yes-i-really-really-mean-it")
    finally:
        tell("unset")


def _number(ceph, rule):
    return ceph.json("ceph", "osd", "crush", "rule", "dump", rule)["rule_id"]


def _change(ceph, *argv):
    """A command that can ask for more placement groups than an OSD may have (CEPH-RESOURCES-83)."""
    try:
        return ceph.run(*argv)
    except shell.Refused as refused:
        if refused.exit != ERANGE:
            raise
        bulk = ["`%s`" % name for name, pool in sorted(every(ceph).items()) if has_bulk(pool)]
        reason = "Pools with `bulk` start with their full share. These have it: %s." % (", ".join(bulk) or "none")
        raise Failure("ceph.command", "An OSD would get too many placement groups. %s %s" % (reason, refused.message),
                      refused.detail) from None
