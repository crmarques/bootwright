"""CephFS: one file system over two pools, its metadata servers and its groups of subvolumes."""

from bootwright.call import Failure
from lib import pools, shell
from lib.waiting import wait_for


def validate(call):
    name, spec, cluster = call.object["metadata"]["name"], call.spec, shell.cluster(call)

    def wrong(path, message):
        call.finding(path, message, "ceph.invalid")
    if not name[0].isalpha():
        wrong("metadata.name", "The name of a file system starts with a letter.")
    if not spec.get("metadataPoolRef"):
        wrong("spec.metadataPoolRef", "Ceph keeps the metadata apart. Name a pool of the role `fileMetadata`.")
    for field, role in ("metadataPoolRef", "fileMetadata"), ("defaultDataPoolRef", "file"):
        if spec.get(field):
            pools.fits(call, "spec." + field, spec[field], role)
    service = next((one for one in cluster["config"]["services"]
                    if (one["service_type"], one.get("service_id")) == ("mds", name)), None)
    if not service:
        return wrong("metadata.name", "The cluster has no service `mds.%s` with the metadata servers." % name)
    active, standby, replay = servers(spec)
    needed = max(active + standby, 2 * active if replay else 0)
    if placed(cluster, service) < needed:
        wrong("spec.config.mds", "It needs %d metadata servers, and `mds.%s` places %d." % (
            needed, name, placed(cluster, service)))


def servers(spec):
    declared = spec.get("config", {}).get("mds", {})
    return declared.get("activeCount", 1), declared.get("standbyCountWanted", 1), declared.get("standbyReplay", False)


def placed(cluster, service):
    """How many daemons cephadm starts. It puts several of this type on one member when `count` asks for them."""
    placement = service["placement"]
    hosts = placement.get("hosts") or [one for one in cluster["nodes"] if placement["label"] in one.get("labels", [])]
    return placement.get("count") or len(hosts) * placement.get("count_per_host", 1)


def find(call, ceph, ours):
    """The id of the file system, or `None`."""
    found = _read(call, ceph)[0]
    return found and found["id"]


def make(call, ceph, found, made):
    name, spec = call.object["metadata"]["name"], call.spec
    if found is None:
        both = spec["metadataPoolRef"], spec["defaultDataPoolRef"]
        try:
            # Never `--force`: so Ceph refuses a pool that holds data or belongs to another file system.
            result = ceph.run("ceph", "fs", "new", name, *both)
        except shell.Refused as refused:
            if "already contains some objects" in refused.detail:
                raise Failure("ceph.command", "A former file system left data in its pools. When nobody needs it, "
                              "destroy `%s` and `%s` too, then apply again." % both, refused.detail) from None
            raise
        if "already exists" in result.out + result.err:
            raise Failure("safety.foreign", "Someone else made the file system `%s` at the same time." % name)
        made(find(call, ceph, True))
    active, standby, replay = servers(spec)
    real = _read(call, ceph)[0]["mdsmap"]
    for option, now, wanted in (
            ("max_mds", real["max_mds"], active), ("standby_count_wanted", real["standby_count_wanted"], standby),
            # Not in the `set` list of `fs new`: there it ends the leading monitor.
            ("allow_standby_replay", real["flags_state"]["allow_standby_replay"], replay),
            # A removal that was interrupted left it failed.
            ("joinable", real["flags_state"]["joinable"], True)):
        if now != wanted:
            ceph.run("ceph", "fs", "set", name, option, str(wanted).lower())
    for group in sorted(_groups(spec) - _groups_there(call, ceph)):
        ceph.run("ceph", "fs", "subvolumegroup", "create", name, group)
    wait_for(call, "the metadata servers of `%s` are active" % name,
             lambda: _not_serving(call, *_read(call, ceph), servers(spec)), limit=900, ceph=ceph)


def state(call, ceph, found):
    """What is not finished, and the real values."""
    whole, standbys = _read(call, ceph)
    real, numbers = whole["mdsmap"], {pool["pool_id"]: name for name, pool in pools.every(ceph).items()}
    declared = {"FileSystem.spec.metadataPoolRef": numbers.get(real["metadata_pool"]),
                "FileSystem.spec.defaultDataPoolRef": numbers.get(real["data_pools"][0])}
    kept, fields = call.spec.get("config", {}).get("mds", {}), ("activeCount", "standbyCountWanted", "standbyReplay")
    values = real["max_mds"], real["standby_count_wanted"], real["flags_state"]["allow_standby_replay"]
    mds = {field: value for field, value, wanted in zip(fields, values, servers(call.spec))
           if field in kept or value != wanted}
    if mds:
        declared["FileSystem.spec.config.mds"] = mds
    there = _groups_there(call, ceph)
    if there or _groups(call.spec):
        declared["FileSystem.spec.config.subvolumeGroups"] = [{"name": group} for group in sorted(there)]
    return _not_serving(call, whole, standbys, values), declared


def delete(call, ceph, there):
    if there:
        name = call.object["metadata"]["name"]
        ceph.run("ceph", "fs", "fail", name)
        ceph.run("ceph", "fs", "rm", name, "--yes-i-really-mean-it")


def _read(call, ceph):
    """The file system, or `None`, and the metadata servers that wait."""
    dump = ceph.json("ceph", "fs", "dump")
    found = [one for one in dump["filesystems"] if one["mdsmap"]["fs_name"] == call.object["metadata"]["name"]]
    return (found[0] if found else None), dump["standbys"]


def _not_serving(call, found, standbys, numbers):
    """Which rank or standby is missing for these numbers of `servers`."""
    active, wanted, replay = numbers
    daemons = found["mdsmap"]["info"].values()
    missing = set(range(active)) - {one["rank"] for one in daemons if one["state"] == "up:active"}
    if missing:
        return ["rank %d has no active metadata server" % min(missing)]
    following = [one["rank"] for one in daemons if one["state"] == "up:standby-replay"]
    if replay and set(range(active)) - set(following):
        return ["an active metadata server has no follower"]
    # cephadm names a daemon after its service.
    own = [one for one in standbys if one["name"].startswith(call.object["metadata"]["name"] + ".")]
    if len(own) + len(following) < wanted:
        return ["%d of %d standby metadata servers are there" % (len(own) + len(following), wanted)]
    return []


def _groups(spec):
    return {one["name"] for one in spec.get("config", {}).get("subvolumeGroups", [])}


def _groups_there(call, ceph):
    return {one["name"] for one in ceph.json("ceph", "fs", "subvolumegroup", "ls", call.object["metadata"]["name"])}
