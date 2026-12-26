"""What `read` says about a cluster that stands, and about one that only looks like it."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from lib import member  # noqa: E402

SETTLES = "After a change, Ceph needs some minutes to settle"
FIRST, SECOND, THIRD = (given.fqdn(number) for number in (1, 2, 3))


def drop(kind, host):
    def change(world, cluster):
        world.hosts[host]["containers"] = [one for one in world.hosts[host]["containers"] if one["type"] != kind]
    return change


def fault(name, value=True):
    return lambda world, cluster: world.faults.update({name: value})


def settling(*states, **warnings):
    """One placement group in each of these states, and what the health says."""
    return lambda world, cluster: world.faults.update(health=warnings, groups=states)


class Read(Case):
    def test_whatever_is_missing_makes_it_partial(self):
        # Proves: CEPH-40, CEPH-189, CEPH-192, CEPH-209
        self.standing()

        def bad_hosts(world, cluster):
            drop("mon", "ceph-03")(world, cluster)
            world.faults["no-login@ceph-01"] = True

        def no_manager(world, cluster):
            for host in world.hosts:
                drop("mgr", host)(world, cluster)

        def bad_volumes(world, cluster):
            world.hosts["ceph-01"]["volumes"].pop()
            world.hosts["ceph-02"]["volumes"][0].update(encrypted=False)
        cases = [
            (bad_hosts, ["2 of 3 monitors are in the quorum", "`%s` is offline" % FIRST]),
            # It says so at once, and does not wait for an answer of cephadm.
            (no_manager, ["The cluster is not ready: no manager is active."]),
            (drop("osd", "ceph-02"), ["3 of 4 OSDs are up and in"]),
            (bad_volumes, ["nvme-eui.000000000001c001` on `%s` has 0 OSDs" % FIRST,
                           "2b002` on `%s` is not encrypted as declared" % SECOND]),
            (drop("mgmt-gateway", "ceph-03"), ["`mgmt-gateway` runs 2 of 3 daemons"]),
            (settling("active+clean", "active+undersized+degraded", PG_DEGRADED="Degraded data redundancy"),
             ["PG_DEGRADED: Degraded data redundancy. " + SETTLES]),
            (settling("active+recovering+degraded", "peering", PG_AVAILABILITY="1 pg peering", PG_DEGRADED="1 pg degraded"),
             ["PG_AVAILABILITY: 1 pg peering; PG_DEGRADED: 1 pg degraded. " + SETTLES]),
            (settling("active+recovering+degraded", PG_DEGRADED="1 pg degraded", OSD_NEARFULL="1 nearfull osd(s)"),
             ["OSD_NEARFULL: 1 nearfull osd(s); PG_DEGRADED: 1 pg degraded"]),
            (lambda world, cluster: cluster["keys"].clear(), ["it has no owner mark"]),
            (fault("hangs osd dump"), ["Ceph gave no usable answer to `ceph osd dump"]),
            (fault("refuses quorum_status"), ["Ceph refused `ceph quorum_status"])]

        def check(case):
            change, reasons = case
            hosts = self.standing()
            with hosts.world as world:
                world.faults["manager-stands"] = True
                change(world, hosts.cluster)
            found = hosts.read()
            return ("partial", [], {}), (found.name, [one for one in reasons if one not in found.reason],
                                         found.outputs)
        self.together(check, cases)

    def test_what_somebody_changed_is_a_difference_and_not_half_made(self):
        # Proves: CEPH-40, CEPH-192, CEPH-193, CEPH-209, CALLS-4
        self.standing()
        nodes = given.platform()["StorageCluster/ceph"]["spec"]["nodes"]

        def without_a_member(world, cluster):
            cluster["hosts"].pop(THIRD)
            cluster["specs"].pop("osd.data-3")
            cluster["osds"].pop(next(number for number, one in cluster["osds"].items() if one["host"] == "ceph-03"))
            world.hosts["ceph-03"].update(containers=[], volumes=[])
            world.hosts["ceph-03"]["packages"]["cephadm"] = "20.1.0-0.el9"

        def of_others_since(world, cluster):
            """Somebody took this one out of the cluster and cleaned it, and another context has it."""
            without_a_member(world, cluster)
            world.hosts["ceph-03"]["units"].clear()
            for place in (*member.PLACES, *member.FILES, "/etc/systemd/system/ceph-*"):
                world.remove(place, "ceph-03")
            world.write(member.MARK, '{"owner": "feedfeedfeedfeed/StorageCluster/ceph"}', "ceph-03")

        def other_label(world, cluster):
            cluster["hosts"][SECOND]["labels"] = ["mon", "mgr"]
            drop("mgmt-gateway", "ceph-02")(world, cluster)

        def other_disk(world, cluster):
            """The old disk is still in the machine, and no service names it."""
            new = "/dev/disk/by-id/wwn-0x5000000000009999"
            cluster["specs"]["osd.data-2"]["spec"]["data_devices"] = {"paths": [new]}
            world.hosts["ceph-02"]["volumes"][0]["disk"] = "sdz"

        def no_gateway(world, cluster):
            cluster["specs"].pop("mgmt-gateway")
            for host in world.hosts:
                drop("mgmt-gateway", host)(world, cluster)

        def by_number(world, cluster):
            cluster["specs"]["mgr"]["placement"] = {"count": 2}
            drop("mgr", "ceph-03")(world, cluster)
            # Somebody has this one, and takes care of it alone.
            cluster["specs"]["node-exporter"] = {"service_type": "node-exporter", "service_name": "node-exporter",
                                                 "placement": {"label": "web"}, "unmanaged": True}

        def by_hand(world, cluster):
            """Services of somebody with their own images."""
            for kind, name in ("nfs", "nfs.others"), ("oauth2-proxy", "oauth2-proxy"):
                cluster["specs"][name] = {"service_type": kind, "service_name": name, "placement": {"label": "web"},
                                          "unmanaged": True}
            cluster["config"].update({"client.nfs.others/container_image": "registry.example.com/others/ceph:v19",
                                      "mgr/mgr/cephadm/container_image_oauth2_proxy": "registry.example.com/others/login:v7"})

        def services(found):
            return {one["service_type"] + one.get("service_id", ""): one for one in found["config.services"]}
        cases = [
            (without_a_member, lambda found: set(found) == {"nodes", "config.services"}
             and found["nodes"] == nodes[:2] and "osddata-3" not in services(found)),
            (of_others_since, lambda found: found["nodes"] == nodes[:2]),
            (other_label, lambda found: found["nodes"][1] == {**nodes[1], "labels": ["mon", "mgr"]}),
            (other_disk, lambda found: "9999" in str(services(found)["osddata-2"]["spec"]["data_devices"])),
            (no_gateway, lambda found: "mgmt-gateway" not in services(found)
             and found.get("config.auxiliaryImages") == {}),  # else no service would need the one of the input
            (by_number, lambda found: services(found)["mgr"]["placement"] == {"count": 2}
             and "node-exporter" not in services(found)),
            (by_hand, lambda found: not found),
            # Ceph makes the copies that lack. It takes a while after each change.
            (settling("active+clean", "active+recovery_wait+degraded", "active+undersized+remapped+backfilling",
                      PG_DEGRADED="Degraded data redundancy"), lambda found: not found)]

        def check(case):
            change, seen = case
            hosts = self.standing()
            with hosts.world as world:
                world.faults["manager-stands"] = True
                change(world, hosts.cluster)
            found = hosts.read()
            return ("present", "", True), (found.name, found.reason, found.name == "present"
                                           and seen(hosts.changed(found)))
        self.together(check, cases)

    def test_osds_that_only_a_tpm_opens(self):
        # Proves: CEPH-206, CAPTURE-4
        """Somebody changed two services with `ceph orch`. `capture` refuses a value that the input cannot have."""
        def without(objects):
            next(one for one in objects["StorageCluster/ceph"]["spec"]["config"]["services"]
                 if one.get("service_id") == "data-2")["spec"].update(tpm2=False)
            return objects
        hosts = self.standing(without)
        self.assertEqual(({}, []), (hosts.changed(hosts.read()), hosts.calls[-1].notes))
        with hosts.world:
            for name in "osd.data-1", "osd.data-2":
                hosts.cluster["specs"][name]["spec"]["tpm2"] = True
        self.assertEqual({}, hosts.changed(hosts.read()))
        notes = [one["message"] for one in hosts.calls[-1].notes]
        self.assertEqual(["osd.data-1", "osd.data-2"], [one.split("`")[1] for one in notes])
        self.assertIn("nobody else has a key. Before that, give them a second one", notes[0])

    def test_what_somebody_changed_must_work(self):
        # Proves: CEPH-40, CEPH-189
        """A service that Ceph has otherwise now needs its daemons, and a disk that a service still names its OSD."""
        self.standing()

        def one_more(world, cluster):
            cluster["specs"]["mgmt-gateway"]["placement"] = {"hosts": [FIRST, SECOND]}
            for host in "ceph-02", "ceph-03":
                drop("mgmt-gateway", host)(world, cluster)

        def by_number(world, cluster):
            cluster["specs"]["mgmt-gateway"]["placement"] = {"count": 2}
            for host in "ceph-02", "ceph-03":
                drop("mgmt-gateway", host)(world, cluster)

        def together(world, cluster):
            """One document for two members now. A disk of the second one has no OSD."""
            first, second = (cluster["specs"].pop("osd.data-%d" % number) for number in (1, 2))
            first["placement"]["hosts"] += second["placement"]["hosts"]
            first["spec"]["data_devices"]["paths"] += second["spec"]["data_devices"]["paths"]
            cluster["specs"]["osd.data-1"] = first
            world.hosts["ceph-02"]["volumes"].clear()
        cases = [(change, "`mgmt-gateway` runs 1 of 2 daemons") for change in (one_more, by_number)]
        cases.append((together, "2b002` on `%s` has 0 OSDs" % SECOND))

        def check(case):
            change, reason = case
            hosts = self.standing()
            with hosts.world as world:
                world.faults["manager-stands"] = True
                change(world, hosts.cluster)
            found = hosts.read()
            return ("partial", reason), (found.name, reason if reason in found.reason else found.reason)
        self.together(check, cases)

    def test_what_belongs_to_others(self):
        # Proves: CEPH-192, SAFETY-83
        self.standing()
        other = "0a0a0a0a-0000-4000-8000-0b0b0b0b0b0b"

        def on_hosts(hosts):
            (hosts.folder / "ceph-02/var/lib/ceph" / other).mkdir()
            self.unit(hosts, "ceph-%s@osd.7.service" % other)
        cases = [
            (on_hosts, ["`/var/lib/ceph/%s` on `%s`" % (other, SECOND),
                        "`ceph-%s@osd.7.service` on `%s`" % (other, THIRD)]),
            (self.owner, ["belongs to `feedfeedfeedfeed/StorageCluster/ceph`"]),
            # Without an FSID in the record, only the mark on a member could say that it is ours.
            (lambda hosts: (hosts.record.clear(), self.no_mark(hosts, "ceph-01")), [
                "another cluster: `ceph-", "on `%s`" % FIRST])]

        def check(case):
            change, reasons = case
            hosts = self.standing()
            change(hosts)
            found = hosts.read()
            return ("foreign", [], []), (found.name, [one for one in reasons if one not in found.reason],
                                         hosts.effects())
        self.together(check, cases)

    def test_a_build_over_a_cluster(self):
        # Proves: CEPH-28, SAFETY-83
        """Without a record but with our mark it is `partial`. The core knows that it has no record, and says so."""
        hosts = self.standing()
        self.assertIn("`%s`: It still has `ceph-" % FIRST, self.fails("safety.disk-not-empty", hosts.create))
        hosts.record.clear()
        found = hosts.read()
        self.assertEqual(("partial", {}, []), (found.name, found.outputs, hosts.effects()))
        # Neither a removal nor a build touches it then.
        hosts.remove()
        message = self.fails("safety.foreign", hosts.create)
        self.assertEqual([], hosts.effects())
        self.assertIn("of another cluster", message)

    def no_mark(self, hosts, name):
        (hosts.folder / name / "etc/bootwright/storage-cluster.json").unlink()

    def unit(self, hosts, name):
        with hosts.world as world:
            world.hosts["ceph-03"]["units"][name] = "active"

    def owner(self, hosts):
        with hosts.world:
            hosts.cluster["keys"]["owner/StorageCluster/ceph"] = "feedfeedfeedfeed/StorageCluster/ceph"

    def test_no_answer_says_nothing(self):
        # Proves: CEPH-192, SAFETY-6
        self.standing()

        def silent(hosts):
            (hosts.folder / "ceph-03/off").touch()

        def another_machine(hosts):
            (hosts.folder / "ceph-02/sys/class/net/eno2/address").write_text("02:00:00:00:99:99\n")
        cases = {"safety.unknown": silent, "safety.identity": another_machine}

        def check(code):
            hosts = self.standing()
            cases[code](hosts)
            try:
                found = hosts.read().name
            except Failure as failure:
                found = failure.code
            return (code, []), (found, hosts.effects())
        self.together(check, cases)


if __name__ == "__main__":
    unittest.main()
