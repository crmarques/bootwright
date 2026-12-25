"""Stretch mode: two data sites with the same weight, and an arbiter that only votes (CEPH-23, CEPH-190)."""

from bootwright.call import Failure
from lib import layout
from lib.waiting import wait_for

RULE = "stretch_rule"
SIZE, LEAST = 4, 2
CONNECTIVITY = 3  # the number of this election strategy in the map of the monitors
STEPS = ["take default", "choose_firstn 0 datacenter", "chooseleaf_firstn 2 host", "emit"]
TEXT = """
rule stretch_rule {
  id %d
  type replicated
  step take default
  step choose firstn 0 type datacenter
  step chooseleaf firstn 2 type host
  step emit
}
"""
# Only the image has `crushtool`, and its files go with the container. Ceph refuses the new map when the old one is no
# longer of version `$0`.
ADD_RULE = ('cd "$(mktemp -d)"; ceph osd getcrushmap -o old; crushtool -d old -o text; cat >>text; '
            'crushtool -c text -o new; ceph osd setcrushmap "$0" -i new')


def enable(call, ceph):
    """Step 8 of the build. The last command cannot be taken back, so everything that it needs is read back first."""
    arbiter = layout.arbiter(call)
    known = [one["name"] for one in ceph.json("ceph", "osd", "crush", "dump")["buckets"]]
    for one in layout.members(call):
        place = ["root=default", "datacenter=" + one.site]
        if one != arbiter:
            action = ["move", one.short] if one.short in known else ["add-bucket", one.short, "host"]
            ceph.run("ceph", "osd", "crush", *action, *place)
        if one in layout.running(call, "mon"):
            ceph.run("ceph", "mon", "set_location", one.short, place[1])
    ceph.run("ceph", "mon", "set", "election_strategy", "connectivity")
    number = 1 + max(one["rule_id"] for one in ceph.json("ceph", "osd", "crush", "dump")["rules"])
    ceph.run("bash", "-euc", ADD_RULE, ceph.json("ceph", "osd", "dump")["crush_version"], input=TEXT % number)
    wrong = unready(call, ceph)
    if wrong:
        raise Failure("ceph.command", "Stretch mode cannot start: %s." % "; ".join(wrong))
    ceph.run("ceph", "mon", "enable_stretch_mode", arbiter.short, RULE, "datacenter")
    wait_for(call, "stretch mode is on", lambda: missing(ceph) + unclean(ceph), limit=600)


def unready(call, ceph):
    """What does not hold of CEPH-23."""
    crush, monitors = ceph.json("ceph", "osd", "crush", "dump"), ceph.json("ceph", "mon", "dump")
    # A name with `~` is the copy of a bucket for one class of disks.
    buckets = {one["id"]: one for one in crush["buckets"] if "~" not in one["name"]}
    weights = {one["name"]: one["weight"] for one in buckets.values() if one["type_name"] == "datacenter"}
    sites = {buckets[item["id"]]["name"]: one["name"] for one in buckets.values() if one["type_name"] == "datacenter"
             for item in one["items"]}
    votes = {one["name"]: location(one["crush_location"]) for one in monitors["mons"]}
    arbiter, found = layout.arbiter(call), []
    for one in layout.members(call):
        if one != arbiter and sites.get(one.short) != one.site:
            found.append("the data of `%s` is not below the site `%s`" % (one.short, one.site))
        if one in layout.running(call, "mon") and votes.get(one.short) != one.site:
            found.append("the monitor of `%s` is not at the site `%s`" % (one.short, one.site))
    if arbiter and arbiter.short in [one["name"] for one in buckets.values()]:
        found.append("the arbiter `%s` has a place for data" % arbiter.short)
    if (sorted(weights) != sorted(call.spec["stretch"]["siteRefs"]) or len(set(weights.values())) != 1
            or 0 in weights.values()):
        found.append("the sites have the weights %s" % ", ".join("%s: %d" % one for one in sorted(weights.items())))
    rule = [one for one in crush["rules"] if one["rule_name"] == RULE and one["type"] == 1]
    if [plain(step) for one in rule for step in one["steps"]] != STEPS:
        found.append("the rule `%s` does not put two copies on two hosts of each site" % RULE)
    if monitors["election_strategy"] != CONNECTIVITY:
        found.append("the election strategy is not `connectivity`")
    return found


def missing(ceph):
    """What of stretch mode is not on (CEPH-190)."""
    osds, rules = ceph.json("ceph", "osd", "dump"), ceph.json("ceph", "osd", "crush", "dump")["rules"]
    found = [] if osds.get("stretch_mode", {}).get("stretch_mode_enabled") else ["stretch mode is off"]
    wanted = [one["rule_id"] for one in rules if one["rule_name"] == RULE], SIZE, LEAST
    return found + ["the pool `%s` is not on `%s` with size %d and minimum %d" % (one["pool_name"], RULE, SIZE, LEAST)
                    for one in osds["pools"] if ([one["crush_rule"]], one["size"], one["min_size"]) != wanted]


def unclean(ceph):
    states = ceph.json("ceph", "status")["pgmap"]["pgs_by_state"]
    return ["%d placement groups are `%s`" % (one["count"], one["state_name"])
            for one in states if one["state_name"] != "active+clean"]


def location(value):
    """The site of a monitor. Some releases print a list and some a text."""
    if isinstance(value, list):
        return next((one["val"] for one in value if one["key"] == "datacenter"), None)
    return value.strip("{}").partition("datacenter=")[2].split(",")[0]


def plain(step):
    return " ".join(str(step[name]) for name in ("op", "item_name", "num", "type") if name in step)
