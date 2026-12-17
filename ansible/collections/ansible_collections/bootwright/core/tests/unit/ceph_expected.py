"""The grants, page counts and budgets that the Go planner derives for a Ceph request, restated for the tests that need them."""

from __future__ import annotations


def expected_export_caps(request):
    """The grants of the five Ceph CSI principals an export creates, as the export worker derived them (caps_for)."""
    health = "profile rbd-read-only"
    if "gateway" in request:
        gateway = request["gateway"]
        zone = gateway["zone"]
        health += (", allow rwx pool=" + zone + ".rgw.meta, allow r pool=.rgw.root, allow rw pool=" + zone
                   + ".rgw.control, allow rx pool=" + zone + ".rgw.log, allow x pool=" + gateway["indexPool"])
    return {
        "health": {"mon": "allow r, allow command quorum_status, allow command version", "mgr": "allow command config", "osd": health, "mds": "allow *"},
        "rbd-node": {"mon": "profile rbd, allow command 'osd blocklist'", "osd": "profile rbd pool=" + request["pool"]},
        "rbd-prov": {"mon": "profile rbd, allow command 'osd blocklist'", "mgr": "allow rw", "osd": "profile rbd pool=" + request["pool"]},
        "fs-node": {"mon": "allow r, allow command 'osd blocklist'", "mgr": "allow rw",
                    "osd": "allow rw tag cephfs *=" + request["filesystem"], "mds": "allow rw"},
        "fs-prov": {"mon": "allow r, allow command 'osd blocklist'", "mgr": "allow rw",
                    "osd": "allow rw tag cephfs metadata=" + request["filesystem"], "mds": "allow *"},
    }


def expected_pg_num(autoscale):
    pgs = 32
    if autoscale["minPGs"] and pgs < autoscale["minPGs"]:
        pgs = autoscale["minPGs"]
    if autoscale["maxPGs"] and pgs > autoscale["maxPGs"]:
        pgs = autoscale["maxPGs"]
    return pgs


def expected_nvmeof_budgets(frozen):
    """60 seconds per CLI command, 30 per held image probe, plus local work; the controller bound adds an observation and a retry window."""
    gateways, namespaces = len(frozen["gateways"]), len(frozen["namespaces"])
    listeners, hosts = len(frozen["listeners"]), len(frozen["hosts"])
    data_pools = sum(bool(n["image"]["dataPool"]) for n in frozen["namespaces"])
    scope = 5 + gateways + 3 * namespaces + data_pools
    apply = 60 * (scope + 10 + namespaces + listeners + hosts) + 30 * (2 + namespaces + listeners + hosts) + 60
    observe = 60 * (scope + 4 + gateways) + 2 * listeners + 60
    observation = 660 + observe + 20
    return {"apply": 660 + apply + 20 + observation + 900 + 60, "nvmeof": apply, "nvmeofObserve": observe, "observation": observation}
