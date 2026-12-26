"""What a cluster lacks until it is `present` (CEPH-40), and what it really has, in the form of the input (CEPH-193).

Each of the first functions gives a list of sentences without a period. It is empty when nothing is missing.
"""

import copy

from lib import disks, layout, shell, signon, stretch

FIELD = "StorageCluster.spec."
# What the input can say about a service. All the rest is from Ceph, from Bootwright, or a secret.
FIELDS = {"osd": ("data_devices", "encrypted", "tpm2"), "rgw": ("rgw_frontend_port",),
          "mgmt-gateway": ("port", "virtual_ip"),
          "ingress": ("backend_service", "virtual_ip", "virtual_interface_networks", "first_virtual_router_id",
                      "frontend_port", "monitor_port", "keepalive_only", "ssl"),
          "prometheus": ("retention_time", "retention_size"), "grafana": ("anonymous_access",),
          "mon": (), "mgr": (), "mds": (), "alertmanager": (), "node-exporter": (), "ceph-exporter": ()}
USUAL = {"anonymous_access": True}  # what cephadm takes when a document says nothing. The others are then absent.
ONLY_TPM = ("The OSDs of `%s` have `tpm2: true`: after an update of the kernel, the TPM of their host does not open "
            "them, and nobody else has a key. Before that, give them a second one, as the README of the extension "
            "`ceph` says.")
SETTLES = " After a change, Ceph needs some minutes to settle: run the command again later."


def missing(call, ceph, fsid):
    """The whole check. The first part that lacks something ends it: the next ones depend on it."""
    parts = [lambda: hosts(call, ceph), lambda: osds(call, ceph, fsid),
             lambda: services(call, ceph, layout.started(call))]
    if "stretch" in call.spec:
        parts.append(lambda: stretch.unready(call, ceph) + stretch.missing(ceph))
    if layout.sign_on(call):
        parts.append(lambda: signon.missing(call, ceph, fsid))
    for part in parts + [lambda: warnings(call, ceph)]:
        found = part()
        if found:
            return found
    return []


def hosts(call, ceph):
    votes = ceph.json("ceph", "quorum_status")["quorum_names"]
    monitors = [one.short for one in layout.running(call, "mon") if one.short in votes]
    wanted = sum(layout.wanted(call, one) for one in layout.services(call, "mon"))
    found = ["%d of %d monitors are in the quorum" % (len(monitors), wanted)] if len(monitors) < wanted else []
    sleeps = asleep(ceph)
    if sleeps:
        return found + sleeps
    real = {one["hostname"]: one for one in ceph.json("ceph", "orch", "host", "ls")}
    for one in layout.members(call):
        host = real.get(one.fqdn)
        if not host or host["status"]:
            found.append("`%s` is %s" % (one.fqdn, host["status"].lower() if host else "no host of the cluster"))
        elif sorted(host["labels"]) != sorted(one.labels):
            found.append("`%s` has the labels %s" % (one.fqdn, ", ".join(host["labels"]) or "(none)"))
    return found


def asleep(ceph):
    """Without a manager, no command of cephadm has an answer."""
    return [] if ceph.json("ceph", "mgr", "dump")["available"] else ["no manager is active"]


def up(ceph):
    """The numbers of the OSDs that run and hold data."""
    return {str(one["osd"]) for one in ceph.json("ceph", "osd", "dump")["osds"] if one["up"] and one["in"]}


def osds(call, ceph, fsid):
    """CEPH-189."""
    members, ready = layout.running(call, "osd"), up(ceph)
    number = sum(len(layout.disks(call, one.machine)) for one in members)
    if len(ready) < number:
        return ["%d of %d OSDs are up and in" % (len(ready), number)]
    real = shell.everywhere(call, members, disks.osds, lambda one: {
        **layout.hardware(call, one.machine), "fsid": fsid})
    found = []
    for one, volumes in zip(members, real):
        for disk, there in zip(layout.disks(call, one.machine), volumes):
            where = "`%s` on `%s`" % (disk["path"], one.fqdn)
            if len(there) != 1 or there[0]["id"] not in ready:
                found.append("%s has %d OSDs, or its OSD is not up" % (where, len(there)))
            elif disk["encrypted"] > there[0]["encrypted"]:
                found.append("%s is not encrypted as declared" % where)
    return found


def services(call, ceph, wanted):
    """Ceph's own number of daemons that it wants does not say when a host was left out."""
    real, names = ceph.running(), [layout.name_of(one) for one in wanted]
    found = [(name, real.get(name, (0, 0))[0], layout.wanted(call, one)) for name, one in zip(names, wanted)]
    return ["`%s` runs %d of %d daemons" % one for one in found if one[1] < one[2]]


def warnings(call, ceph):
    return ["%s: %s" % one for one in ceph.health().items() if one[0] not in call.vendor.tolerated]


def for_read(ceph, found):
    """What of it counts for `read` (CEPH-209). While Ceph makes the copies that lack, every setting can be read."""
    if [one.partition(":")[0] for one in found] == ["PG_DEGRADED"]:
        groups = [one["state_name"].split("+") for one in ceph.json("ceph", "status")["pgmap"]["pgs_by_state"]]
        if all({"recovering", "recovery_wait", "backfilling", "backfill_wait"} & set(one) for one in groups
               if {"degraded", "undersized"} & set(one)):
            return []
    return found


def settles(warnings):
    """The end of a message when the data is what is not right."""
    return SETTLES if any(one.startswith(("PG_AVAILABILITY", "PG_DEGRADED")) for one in warnings) else ""


# --- What it really has (CEPH-193) ----------------------------------------------------------------

def as_it_is(call, ceph):
    """The same call with the members and services that Ceph has now. That others are declared is for the core to
    judge (CALLS-4). What no object describes stays out: nothing proves such a machine or disk."""
    found, spec, hosts = copy.copy(call), copy.deepcopy(call.spec), labels(ceph)
    found.object = {**call.object, "spec": spec}
    spec["nodes"] = [{"machineRef": one.machine, "labels": hosts[one.fqdn]} for one in layout.members(call)
                     if one.fqdn in hosts]
    services = spec["config"]["services"] = []
    for one in kept(call, ceph).values():
        services += provable(found, one) if one["service_type"] == "osd" else [one]
    return found


def provable(call, service):
    """An `osd` service as one for each member, with the disks that its Machine declares."""
    paths = service["spec"].get("data_devices", {}).get("paths", [])
    return [{**service, "placement": {"hosts": [one.fqdn]}, "spec": {**service["spec"], "data_devices": {
        "paths": [path for path in paths if path in layout.data_disks(call, one.machine)]}}}
            for one in layout.placed(call, service)]


def labels(ceph):
    return {one["hostname"]: one["labels"] for one in ceph.json("ceph", "orch", "host", "ls")}


def kept(call, ceph):
    """The services that the input can declare, by name, without one of others that cephadm leaves alone."""
    known = [layout.name_of(one) for one in call.spec["config"]["services"]]
    return {name: {"placement": {}, "spec": {}, **one} for name, one in ceph.services().items()
            if one["service_type"] in FIELDS and (name in known or not one.get("unmanaged"))}


def declared(call, ceph, members):
    """The fields that `reads` lists. `members` holds what `member.facts` said on each one."""
    config, prefix = call.spec["config"], shell.image(call, "") + "/"
    options, services = ceph.options(), documents(call, ceph)
    images, given = {}, config.get("auxiliaryImages", {})
    for name in layout.images(call, services):  # Ceph can have more of them, for a service that somebody added
        image = options.get("mgr/cephadm/container_image_" + name)
        if image or name in given:
            images[name] = without(prefix, image)
    image, version = options.get("container_image"), config["release"]["hostPackageVersion"]
    found = {
        "nodes": nodes(call, labels(ceph)), "ssh.user": ceph.run("ceph", "cephadm", "get-user").out.strip(),
        "security.fips.enabled": all(one["fips"] for one in members)
        and "KexAlgorithms" in ceph.run("ceph", "cephadm", "get-ssh-config").out,
        # cephadm puts the digest there in place of the tag.
        "config.release.daemonImage": without(
            prefix, ceph.image if any(image in one["digests"] for one in members) else image),
        "config.release.hostPackageVersion": next(
            (one["version"] for one in members if one["version"] != version), version),
        "config.auxiliaryImages": images, "config.services": services}
    if "stretch" in call.spec:
        arbiter = ceph.json("ceph", "mon", "dump")["tiebreaker_mon"]
        found["stretch.arbiterMachineRef"] = next(
            (one.machine for one in layout.members(call) if one.short == arbiter), arbiter)
    usual = {"ssh.user": layout.USER, "security.fips.enabled": False, "config.auxiliaryImages": {}}
    return {FIELD + name: value for name, value in found.items()
            if is_given(call.spec, name) or value != usual.get(name)}


def without(prefix, image):
    return image[len(prefix):] if image and image.startswith(prefix) else image


def is_given(spec, path):
    for name in path.split("."):
        if name not in spec:
            return False
        spec = spec[name]
    return True


def nodes(call, hosts):
    """In the order of the input. A host that it does not name comes last, with its own name."""
    known = [(one.fqdn, one.machine, one.labels) for one in layout.members(call) if one.fqdn in hosts]
    found = known + [(name, name, []) for name in sorted(set(hosts) - {name for name, _, _ in known})]
    return [{"machineRef": machine, **({"labels": in_order(labels, hosts[name])} if labels or hosts[name] else {})}
            for name, machine, labels in found]


def documents(call, ceph):
    """The services that the input can declare, in its order. One that waits for its gateway counts as declared."""
    known, real = {layout.name_of(one): one for one in call.spec["config"]["services"]}, kept(call, ceph)
    for name, one in real.items():
        # The input cannot have this (CEPH-206). As a difference, it would end each `capture`.
        if one["spec"].pop("tpm2", False):
            call.note(ONLY_TPM % name)
    names = [name for name in known if name in real or layout.waits(known[name])]
    return [document(real.get(name, known.get(name)), known.get(name, {}))
            for name in names + sorted(set(real) - set(known))]


def document(real, wanted):
    kind, options, asked = real["service_type"], {}, wanted.get("spec", {})
    for field in FIELDS[kind]:
        value = real.get("spec", {}).get(field, USUAL.get(field))
        if value is None and not asked.get(field, True):
            value = asked[field]  # cephadm leaves out what is false or empty
        if field in asked or value != USUAL.get(field):
            options[field] = value
    place = {name: value for name, value in real["placement"].items()
             if name in ("label", "hosts", "count", "count_per_host")}
    if "hosts" in place:
        place["hosts"] = in_order(wanted.get("placement", {}).get("hosts", []), place["hosts"])
    found = {"service_type": kind, "service_id": real.get("service_id"), "placement": place,
             "spec": options or asked or None}
    return {name: value for name, value in found.items() if value is not None}


def in_order(wanted, real):
    """The real values, those of the input first and in its order."""
    return [one for one in wanted if one in real] + sorted(set(real) - set(wanted))
