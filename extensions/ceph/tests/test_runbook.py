"""A person who follows the runbook gets the same cluster as `create`, and stops where `create` would."""

import contextlib
import copy
import json
import os
import pathlib
import re
import subprocess
import sys
import time
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_fake  # noqa: E402
import cluster_input as given  # noqa: E402
from cluster_case import differences  # noqa: E402
from runbook_case import PageCase  # noqa: E402
from test_cluster_build import OTHERS  # noqa: E402
from test_cluster_hosts import FILES, OTHER, fault, filled, partition, write  # noqa: E402
from test_cluster_remove import KEYS, of_others  # noqa: E402

PREPARE, BOOTSTRAP, HOSTS, OSDS, SITES, STRETCH = range(6)
CHECK = -1
LINKS = "/dev/disk/by-id/wwn-0x5000000000"


def everything(objects):
    return given.give_away(given.with_fips(given.signed_on(objects)), "ceph-05")


def cleared_first(objects):
    """The first data disk of two members may be cleared."""
    for name in "ceph-01", "ceph-02":
        objects["Machine/" + name]["spec"]["hardware"]["dataDisks"][0]["onInstall"] = "overwrite"
    return given.small(objects)


def quick(world):
    """The manager looks for a blank disk again as soon as a program has cleared one."""
    if "zap" in world.calls[-1]:
        for cluster in world.clusters.values():
            cluster["sleeps"] = 0


def silent(name):
    """This question to Ceph gets an empty answer while the fault `silent <name>` is there."""
    function = cluster_fake.READS[name]
    return lambda world, *more: "" if world.fault("silent " + name) else function(world, *more)


def picture(hosts):
    """What there is. On a page, a certificate and a key lose their last newline, and a block that somebody pastes
    again gives its documents again."""
    found = json.loads("\n".join(hosts.picture()))
    for cluster in [one for name, one in found.items() if name == "FSID"]:
        cluster["applied"] = [one for at, one in enumerate(cluster["applied"]) if one not in cluster["applied"][:at]]
    return re.sub(r'(-----END [A-Z ]+-----)\\n"', r'\1"', json.dumps(found, indent=1)).splitlines()


class Follow(PageCase):
    def present(self, hosts, whole):
        found = hosts.read()
        self.assertEqual(("present", "", {}), (found.name, found.reason, hosts.changed(found)))
        self.assertEqual("", differences(picture(whole), picture(hosts)))
        self.assertEqual([], self.seen(hosts))

    def test_the_same_cluster(self):
        # Proves: RUNBOOK-7, RUNBOOK-12, RUNBOOK-14, CEPH-207
        """Each block is pasted twice, and each time into a new shell. `destroy` takes the end for its own. One host
        has a log and a container of others before, and the account with a key of others and an old one of ours."""
        hosts, whole = self.pages(), self.standing()
        log = hosts.folder / "ceph-02/var/log/ceph/cephadm.log"
        log.parent.mkdir(0o755)
        write("ceph-02/var/log/ceph/cephadm.log", "of an earlier cluster\n")(hosts)
        account, keys = (whole.folder / "ceph-02" / name for name in ("etc/passwd", KEYS))
        write("ceph-02/etc/passwd", account.read_text())(hosts)
        write("ceph-02/" + KEYS, "ssh-ed25519 OLD %s\n%s" % (given.MARK, OTHERS))(hosts)
        keys.write_text(OTHERS + keys.read_text())
        for one in hosts, whole:
            with one.world as world:
                world.hosts["ceph-02"]["containers"].append(of_others("runner_" + OTHER))
        self.assertEqual([], hosts.follow(times=2, shells=True))
        self.present(hosts, whole)
        self.assertEqual([0o750, 0o600, "of an earlier cluster"], [
            *[path.stat().st_mode & 0o777 for path in (log.parent, log)], log.read_text().splitlines()[0]])
        for one in hosts, whole:
            one.remove()
        self.assertEqual(("absent", ""), (hosts.read().name, differences(picture(whole), picture(hosts))))

    def test_every_service(self):
        # Proves: RUNBOOK-7, RUNBOOK-12, RUNBOOK-14
        """Two sites with an arbiter of others, FIPS and a sign-on. After the last page, all are pasted again."""
        hosts = self.pages(everything(given.platform(True)))
        hosts.book.blocks *= 2
        self.assertEqual([], hosts.follow(shells=True))
        self.present(hosts, self.standing(everything, True))

    def test_the_power_goes(self):
        # Proves: RUNBOOK-14, RUNBOOK-40
        """The connection breaks each time. The person pastes the block again, unless it waits for something."""
        hosts = self.pages()
        cuts = {PREPARE: ["ceph-01: dnf install", "ceph-02: firewall-cmd --permanent", "ceph-03: podman pull"],
                BOOTSTRAP: ["bootstrap: folders", "bootstrap: monitor", "bootstrap: manager", "bootstrap: files",
                            "config set global", "config-key set owner"]}
        waits = ["orch apply ceph-02", "orch apply mgr", "orch apply osd.data-2", "orch apply mgmt-gateway"]
        (hosts.folder / "cut").write_text("\n".join([*sum(cuts.values(), []), *waits]))
        failed = hosts.follow(PREPARE, PREPARE, PREPARE, PREPARE, *[BOOTSTRAP] * 7, *range(HOSTS, 6), shells=True)
        titles = [hosts.book.blocks[number][0] for number, some in cuts.items() for _ in some]
        self.assertEqual((titles, ""), ([title for title, _ in failed], (hosts.folder / "cut").read_text()))
        self.assertEqual([], [text for _, text in failed if "The connection to ceph-0" not in text])
        with hosts.world as world:
            # The containers without a unit end with the power, and podman forgets them.
            here = world.hosts["ceph-01"]
            here["containers"] = [one for one in here["containers"] if one["unit"]]
        self.present(hosts, self.standing())

    def test_a_connection_breaks_while_dnf_works(self):
        # Proves: RUNBOOK-14
        """`dnf` is a unit, so it comes to its end. The same page then goes on."""
        hosts, slow = self.pages(), "slow --assumeyes"
        hosts.world.faults[slow] = 1
        (hosts.folder / "breaks").write_text("dnf --assumeyes")
        self.assertIn("The connection to ceph-01 failed.", hosts.follow(PREPARE)[0][1])
        packages, end = hosts.world.hosts["ceph-01"]["packages"], time.monotonic() + 60
        self.assertEqual({}, packages)
        del hosts.world.faults[slow]
        while "cephadm" not in packages and time.monotonic() < end:
            time.sleep(0.02)
        self.assertIn("cephadm", packages)
        self.assertEqual([], hosts.follow())
        self.present(hosts, self.standing())

    def test_a_connection_breaks_while_cephadm_works(self):
        # Proves: RUNBOOK-14, RUNBOOK-41
        """cephadm goes on alone, with a private key in its folder. So the block ends it, or the next one does when
        there is no connection for that either."""
        hosts, slow = self.pages(), "slow bootstrap --fsid"
        units = hosts.folder / "ceph-01/run/units"
        self.assertEqual([], hosts.follow(PREPARE))
        hosts.book.values.update(CEPH_FSID=given.FSID, CEPH_PREPARED="yes")
        for breaks, left in ("", 0), ("\nno systemctl stop\nno rm -rf", 1):
            hosts.world.faults[slow] = 1
            (hosts.folder / "breaks").write_text("--unit=ceph-bootstrap" + breaks)
            # The block itself first ends one of before. This is not the command that has no connection.
            self.assertIn("The connection to ceph-01 failed.", hosts.follow(BOOTSTRAP)[0][1])
            self.assertEqual((left, left), (
                len([*units.iterdir()]), len([*hosts.folder.glob("ceph-01/run/ceph-bootstrap/key")])))
        self.assertEqual([], hosts.follow(*range(BOOTSTRAP, len(hosts.steps))))
        self.assertEqual(1, len([line for line in hosts.effects() if "bootstrap: files" in line]))
        self.present(hosts, self.standing())

    def test_other_values_give_the_same_pages(self):
        # Proves: RUNBOOK-37, RUNBOOK-38
        """`Runbook.ask` refuses a page that shows a value. Here no value changes what a page says."""
        text = json.dumps(everything(given.platform(True)))
        for old, new in (("192.0.2.", "198.18.7."), ("203.0.113.", "198.19.8."), ("20.2.1", "21.3.4"),
                         (".machines.example.com", ".hosts.example.net"), ("example.com", "example.org"),
                         ("DATA-", "DISK-"), ("02:00:00:00", "06:00:00:0a"), ("0x50000000000", "0x60000000000"),
                         ('"web"', '"front"'), (str(4 << 30), str(9 << 30)), ('"port": 443', '"port": 9443'),
                         ("mirror/ceph", "other"), ("ceph-console", "another-client"), ("30d", "1y")):
            self.assertIn(old, text)
            text = text.replace(old, new)
        one, other = self.pages(everything(given.platform(True))), self.pages(json.loads(text))
        self.assertEqual((one.steps, one.book.blocks), (other.steps, other.book.blocks))
        self.assertNotEqual(one.book.values, other.book.values)


class Stops(PageCase):
    def pages(self, objects=None, **more):
        """Here a person pastes one block after the other, and each one needs the FSID that the first one makes."""
        hosts = super().pages(objects, **more)
        hosts.book.values.update(CEPH_FSID=given.FSID, CEPH_PREPARED="yes")
        return hosts

    def stops(self, hosts, numbers, *reasons, changes=False, limit=5):
        """The last of these blocks stops, and says each reason. Before it, nothing changed. Gives what it said."""
        self.assertEqual([], hosts.follow(*numbers[:-1]) if numbers[:-1] else [])
        done = hosts.effects(), hosts.picture()
        failed = hosts.follow(numbers[-1], limit=limit)
        said = "\n".join(text for _, text in failed)
        self.assertEqual(([hosts.book.blocks[numbers[-1]][0]], []), (
            [title for title, _ in failed], [one for one in reasons if one not in said]), said)
        self.assertEqual([], self.seen(hosts))
        if not changes:
            self.assertEqual(done, (hosts.effects(), hosts.picture()))
        return said

    @contextlib.contextmanager
    def meanwhile(self, hosts):
        """What the test changes in the world does not stay."""
        with hosts.world as world:
            before = copy.deepcopy(world.state)
        yield world
        with world:
            for name in "hosts", "clusters", "faults":
                world.state[name].clear()
                world.state[name].update(before[name])

    def test_a_host_that_cannot_join(self):
        # Proves: RUNBOOK-43
        """The same reasons as in `test_cluster_hosts`."""
        hosts, mark = self.pages(given.with_fips(given.small(given.platform()))), "it has /etc/bootwright/storage-"
        with hosts.world as world:
            world.faults["no-time@ceph-02"] = True
            world.hosts["ceph-02"]["ports"].append(9283)
            world.hosts["ceph-02"]["units"]["ceph-%s@mon.x.service" % OTHER] = "inactive"
            world.hosts["ceph-03"]["packages"]["ceph-osd"] = "18.2.4-1.el9"
        subprocess.run(["nsenter", "--target", (hosts.folder / "ceph-03/pid").read_text(), "--user", "--uts",
                        "--preserve-credentials", "hostname", "old"], check=True)
        names = "192.0.2.11 %s\n192.0.2.99 %s\n" % (given.fqdn(1), given.fqdn(2))
        foreign = json.dumps({"owner": "feedfeedfeedfeed/StorageCluster/ceph"})
        for path, text in (
                ("ceph-01/etc/hosts", names), ("ceph-01/etc/ceph/ceph.conf", "[global]\n"), ("ceph-03/fips", "0\n"),
                ("ceph-02/etc/bootwright/storage-cluster.json", foreign),
                ("ceph-03/var/lib/ceph/%s/config" % OTHER, "")):
            write(path, text)(hosts)
        words = {"one": given.fqdn(2), "two": given.fqdn(3), "other": OTHER}
        self.stops(hosts, [PREPARE], *[line % words for line in (
            "ceph-01: it resolves %(one)s to 192.0.2.99 and not to 192.0.2.12",
            "ceph-01: it resolves %(two)s to no address and not to 192.0.2.13",
            "ceph-01: it has /etc/ceph/ceph.conf, and nothing says that this comes from you",
            "ceph-02: its clock is not synchronized", "ceph-02: another program listens on the port 9283",
            "ceph-02: it has ceph-%(other)s@mon.x.service of another cluster",
            "ceph-03: its host name is old and not %(two)s", "ceph-03: FIPS mode is off",
            "ceph-03: these packages have daemons of their own: ceph-osd",
            "ceph-03: it has /var/lib/ceph/%(other)s of another cluster", "Nothing was changed.")],
            "ceph-02: " + mark)

    def test_a_host_that_is_ready(self):
        # Proves: CEPH-28, CEPH-32, RUNBOOK-43
        """The clock of a machine that just started comes a little late. A host with our mark can get the files of
        another cluster."""
        hosts = self.pages()
        fault("no-time@ceph-02", 3)(hosts)
        self.assertEqual([], hosts.follow(PREPARE))
        write("ceph-02/etc/ceph/ceph.conf", "[global]\n\tfsid = %s\n" % OTHER)(hosts)
        self.stops(hosts, [PREPARE], "ceph-02: it has /etc/ceph/ceph.conf:%s of another cluster" % OTHER)

    def test_secrets_that_do_not_fit(self):
        # Proves: RUNBOOK-43
        """`apply` refuses them before its first effect too."""
        hosts = self.pages(given.with_fips(given.small(given.platform())))
        for name, value, reason in (
                ("LOGIN_SSH_PUBLICKEY", given.text("old.pub"), "FIPS mode does not allow an ed25519 key."),
                ("ADMIN_PASSWORD", "Seven-7", "The password of the dashboard needs at least 8 characters.")):
            with mock.patch.dict(hosts.book.secrets, {name: value}):
                self.stops(hosts, [PREPARE], reason)

    def test_an_image_that_needs_md5(self):
        # Proves: CEPH-208, RUNBOOK-40
        hosts = self.pages(given.with_fips(given.small(given.platform())))
        fault("needs-md5")(hosts)
        self.stops(hosts, [PREPARE], "ValueError: [digital envelope routines] unsupported",
                   "In FIPS mode, the manager of this image fails as soon as a gateway has TLS.", changes=True)
        del hosts.world.faults["needs-md5"]
        self.assertEqual([], hosts.follow(PREPARE))

    def test_a_disk_that_is_not_the_declared_one(self):
        # Proves: RUNBOOK-43, SAFETY-6
        """Also when it changes after the first block. Nobody learns how to clear it."""
        def another(hosts):
            write("ceph-01/sys/class/block/sdb/size", "8388607\n")(hosts)
            (hosts.folder / ("ceph-01" + given.link(given.disk(1, "c")))).unlink()
            hosts.serial_number("ceph-02", "sdb", "OTHER")
            write("ceph-02/sys/class/net/eno2/address", "02:00:00:00:07:07\n")(hosts)
            partition("ceph-03", "sdb1")(hosts)
            (hosts.folder / ("ceph-03" + LINKS + "03b003")).unlink()
            (hosts.folder / ("ceph-03" + LINKS + "03b003")).symlink_to("../../sdb1")
        reasons = [
            "ceph-01: %s01b001 has 4294966784 bytes and not 4294967296" % LINKS, "ceph-01: /dev/disk/by-id/nvme-eui",
            "ceph-02: it has the MAC addresses 02:00:00:00:02:01 02:00:00:00:07:07 and not 02:00:00:00:02:01 02:0",
            "ceph-02: %s02b002 has the serial number OTHER and not DATA-2b" % LINKS,
            "ceph-03: %s03b003 leads to sdb1, which is no disk" % LINKS]

        def check(block):
            hosts = self.pages(cleared_first(given.platform()))
            self.assertEqual([], hosts.follow(*range(block)) if block else [])
            another(hosts)
            # The second block names only those of the first host.
            said = self.stops(hosts, [block], *reasons[:2 if block == BOOTSTRAP else None])
            return ([], False), ([line for line in hosts.effects() if "zap" in line], "wipefs" in said)
        self.together(check, (PREPARE, BOOTSTRAP, OSDS))

    def test_a_disk_that_is_not_blank(self):
        # Proves: RUNBOOK-43, SAFETY-6
        def unreadable(hosts):
            (hosts.folder / "ceph-03/bin/wipefs").unlink()
            hosts.program(hosts.folder / "ceph-03/bin/wipefs", "#!/bin/sh\nexit 1\n")

        def mounted(hosts):
            filled("ceph-02")(hosts)
            with hosts.world as world:
                world.hosts["ceph-02"]["mounts"] = {"dm-1": "/srv"}
        full = "%s02b002 " % LINKS
        cases = [
            (given.small, PREPARE, [
                partition("ceph-01", "sdb1", FILES), filled("ceph-02", cluster_fsid=OTHER), unreadable],
             ["ceph-01: %s01b001 is not blank: it is /dev/sdb" % LINKS, "ceph-02: %sis not blank" % full,
              "ceph-03: %s03b003 is not blank" % LINKS, "vgremove --force GROUP and wipefs --all DISK remove it"]),
            # The input lets this disk go, but the system uses it, another disk has a part of the same group, it has
            # an OSD of a cluster that nobody finds, or nobody can say. Then no host loses anything. Only the first
            # block installs the programs of LVM.
            (cleared_first, BOOTSTRAP, [filled("ceph-01", cluster_fsid=OTHER), mounted],
             ["ceph-02: %sis mounted or swap: /srv" % full]),
            (cleared_first, BOOTSTRAP, [filled("ceph-02"), filled("ceph-02", "sda")],
             ["ceph-02: %sshares a volume group with /dev/sda" % full]),
            (cleared_first, BOOTSTRAP, [filled("ceph-02", cluster_fsid=given.FSID)],
             ["ceph-02: %shas an OSD of this cluster" % full]),
            (cleared_first, BOOTSTRAP, [filled("ceph-01"), lambda hosts: (hosts.folder / "ceph-01/bin/pvs").unlink()],
             ["pvs: command not found"]),
            # As soon as the cluster runs, a person decides about each disk.
            (cleared_first, OSDS, [filled("ceph-02")], ["ceph-02: %sis not blank: it is /dev/sdb" % full])]

        def check(case):
            change, block, changes, reasons = case
            hosts = self.pages(change(given.platform()))
            self.assertEqual([], hosts.follow(*range(block)) if block else [])
            for one in [fault("pvs shows links", {"sdb": "osd-b"}), *changes]:
                one(hosts)
            self.stops(hosts, [block], *reasons)
            return [], [line for line in hosts.effects() if "zap" in line]
        self.together(check, cases)

    def test_a_disk_that_may_be_cleared(self):
        # Proves: RUNBOOK-13, RUNBOOK-14, RUNBOOK-43, CEPH-39, DISKS-15
        """It holds an OSD of another cluster. This disk and the one of the system change their names whenever no
        program holds them open. The connection breaks at the first try."""
        hosts, swap, held = self.pages(cleared_first(given.platform())), cluster_fake.swap_disks, []
        filled("ceph-02", cluster_fsid=OTHER)(hosts)
        hosts.disk("ceph-02", "ROOT-ceph-02").write_bytes(FILES)
        fault("disks-swap@ceph-02", ["sda", "sdb"])(hosts)

        def looked(world):
            if "zap" in world.calls[-1]:
                held.append(world.holds(world.calls[-1][-1]))
            swap(world)
        self.assertEqual([], hosts.follow(PREPARE))
        self.assertEqual([], [line for line in hosts.effects() if "zap" in line])
        (hosts.folder / "cut").write_text("ceph-02: zap")
        with mock.patch.object(cluster_fake, "swap_disks", looked):
            self.assertIn("The connection to ceph-02 failed.", hosts.follow(BOOTSTRAP)[0][1])
            self.assertEqual({}, hosts.world.clusters)
            self.assertEqual([], hosts.follow(BOOTSTRAP, HOSTS, OSDS))
        self.assertEqual([True, True], held)
        self.assertGreater(hosts.world.state["swaps"], 5)
        self.assertEqual(1, len([line for line in hosts.effects() if "zap" in line]))
        self.assertEqual(FILES, hosts.disk("ceph-02", "ROOT-ceph-02").read_bytes())
        self.assertEqual([BOOTSTRAP], [number for number, one in enumerate(hosts.steps) if (
            "loses all data" in one.get("loses", ""))])
        self.assertNotIn("loses", self.pages().steps[BOOTSTRAP])

    def test_a_cluster_comes_while_a_disk_gets_clear(self):
        # Proves: RUNBOOK-43, CEPH-39, SAFETY-6
        """The connection broke. The person went on, and the first try still works on the host. Or it is the cluster of
        somebody else."""
        def check(fsid):
            hosts, swap = self.pages(cleared_first(given.platform())), cluster_fake.swap_disks
            filled("ceph-02", cluster_fsid=OTHER)(hosts)

            def comes(world):
                swap(world)
                if world.calls[-1][:2] == ["ceph-02", "lsblk"] and [one for one in world.calls if "zap" in one] and (
                        not world.here["volumes"]):
                    cluster_fake.volume(world, "ceph-02", "sdb", "ceph-0000", "0000", {})
                    world.write("/var/lib/ceph/%s/cephadm.deadbeef" % fsid, "")
            self.assertEqual([], hosts.follow(PREPARE))
            with mock.patch.object(cluster_fake, "swap_disks", comes):
                self.stops(hosts, [BOOTSTRAP], "ceph-02: a cluster has reached this host", changes=True)
            self.assertEqual((1, 1), (len([one for one in hosts.world.calls if "zap" in one]),
                                      len(hosts.world.hosts["ceph-02"]["volumes"])))
        for fsid in given.FSID, OTHER:  # one after the other, because each one changes the fake
            with self.subTest(fsid):
                check(fsid)

    def test_another_cluster_takes_a_disk_meanwhile(self):
        # Proves: RUNBOOK-43, CEPH-39, SAFETY-6
        """The first block found no other cluster. Before the second one, that of somebody else gets a disk whose content
        could go."""
        hosts = self.pages(cleared_first(given.platform()))
        self.assertEqual([], hosts.follow(PREPARE))
        filled("ceph-02", cluster_fsid=OTHER)(hosts)
        write("ceph-02/var/lib/ceph/%s/osd.0/whoami" % OTHER, "0\n")(hosts)
        reason = "ceph-02: %s02b002 is /dev/sdb. It is not cleared, because another cluster has reached this host" % LINKS
        self.stops(hosts, [BOOTSTRAP], reason)
        self.assertEqual([], [line for line in hosts.world.calls if "zap" in line])

    def test_the_folder_of_ceph_is_a_link(self):
        # Proves: RUNBOOK-14
        """Somebody keeps it on another disk. The page still sees that the cluster is there."""
        hosts = self.pages()
        self.assertEqual([], hosts.follow(PREPARE, BOOTSTRAP))
        folder = hosts.folder / "ceph-01/var/lib/ceph"
        folder.rename(folder.with_name("another-disk"))
        folder.symlink_to("another-disk")
        self.assertEqual([], hosts.follow(BOOTSTRAP))
        self.assertEqual(1, len([line for line in hosts.world.calls if "bootstrap" in line and "cephadm" in line]))

    def test_the_disks_a_second_time(self):
        # Proves: RUNBOOK-14, RUNBOOK-43, SAFETY-6
        """Ceph took only the first document. Before the person pastes the block again, somebody changes a disk."""
        hosts = self.pages()
        fault("not-taken osd.data-2", 1)(hosts)
        reason = "cephadm refused the document of osd.data-2."
        self.stops(hosts, [PREPARE, BOOTSTRAP, HOSTS, OSDS], reason, changes=True)
        hosts.serial_number("ceph-02", "sdb", "OTHER")
        reason = "ceph-02: %s02b002 has the serial number OTHER and not DATA-2b" % LINKS
        self.stops(hosts, [OSDS], reason, changes=True)
        self.assertEqual([], hosts.world.hosts["ceph-02"]["volumes"])
        hosts.serial_number("ceph-02", "sdb", "DATA-2b")
        self.assertEqual([], hosts.follow(*range(OSDS, len(hosts.book.blocks))))

    def test_an_osd_whose_disk_has_another_name(self):
        # Proves: RUNBOOK-14, RUNBOOK-43, CEPH-39, SAFETY-6
        """The content of the disk may go, but the cluster runs. LVM shows a link of udev in place of `/dev/sdb`."""
        hosts = self.pages(cleared_first(given.platform()))
        self.assertEqual([], hosts.follow(PREPARE, BOOTSTRAP, HOSTS, OSDS))
        fault("pvs shows links@ceph-01", {"sdb": "osd-b"})(hosts)
        self.assertEqual([], hosts.follow(OSDS))
        self.assertEqual([], [line for line in hosts.world.calls if "zap" in line])

    def test_an_osd_that_comes_meanwhile(self):
        # Proves: RUNBOOK-14, RUNBOOK-43, CEPH-39, SAFETY-6
        """Somebody pastes the block again while the manager makes an OSD. The volume appears between any two
        questions about the disk, and it names the cluster only two answers later. The disk may be cleared, but not
        now."""
        hosts, swap, questions = self.pages(cleared_first(given.platform())), cluster_fake.swap_disks, []
        self.assertEqual([], hosts.follow(PREPARE, BOOTSTRAP, HOSTS, OSDS))
        here, disk = hosts.world.hosts["ceph-01"], hosts.disk("ceph-01", "DATA-1b")
        full, ours = disk.read_bytes(), [one for one in here["volumes"] if one["disk"] == "sdb"]
        holder, = (hosts.folder / "ceph-01/sys/class/block/sdb/holders").iterdir()

        def comes(world):
            questions.extend([1] * (world.calls[-1][0] == "ceph-01" and world.calls[-1][1] in ("lsblk", "pvs")))
            if ours[0] not in here["volumes"] and len(questions) == moment:
                disk.write_bytes(full)
                holder.touch()
                here["volumes"].extend(ours)
                world.faults["still-works@ceph-01"] = 2
                del world.faults["manager-stands"]
            swap(world)
        moment = 0
        with mock.patch.object(cluster_fake, "swap_disks", comes):
            self.assertEqual([], hosts.follow(OSDS))
            self.assertGreater(len(questions), 2)
            for moment in range(1, len(questions) + 1):
                with hosts.world as world:
                    world.faults["manager-stands"] = True  # else it makes a second OSD there
                    here["volumes"].remove(ours[0])
                    holder.unlink()
                    disk.write_bytes(bytes(len(full)))
                questions.clear()
                self.assertEqual([], hosts.follow(OSDS), moment)
        fault("still-works@ceph-01", 1000)(hosts)  # the manager needs longer than the block looks
        self.stops(hosts, [OSDS], "ceph-01: %s01b001 is not blank: it is /dev/sdb" % LINKS)
        self.assertEqual([], [line for line in hosts.world.calls if "zap" in line])

    def test_half_of_an_osd(self):
        # Proves: RUNBOOK-13, RUNBOOK-14, RUNBOOK-43, CEPH-39
        """The power goes while the manager makes an OSD, and the block waits in vain. The page never clears the disk,
        also when it may lose its content: the manager takes it again at once. It says how a person finds and clears
        it."""
        def check(change):
            hosts = self.pages(change(given.platform()))
            self.assertEqual([], hosts.follow(PREPARE, BOOTSTRAP, HOSTS))
            (hosts.folder / "cut").write_text("ceph-01: osd on sdb")
            self.assertIn("3 of 4 OSDs are up and in.", hosts.follow(OSDS, limit=5)[0][1])
            reason = "ceph-01: %s01b001 is not blank: it is /dev/sdb" % LINKS
            self.stops(hosts, [OSDS], reason, changes=True)
            for text in "a disk can keep half of an OSD", "ceph device ls", "vgremove --force":
                self.assertIn(text, hosts.steps[OSDS]["about"])
            with hosts.world as world:
                cluster_fake.wipe(world, "ceph-01", "sdb")
            failed = hosts.follow(*range(OSDS, len(hosts.steps)), CHECK)
            return ([], "present"), (failed, hosts.read().name)
        with mock.patch.object(cluster_fake, "swap_disks", quick):
            self.together(check, [cleared_first, given.small])

    def test_a_cluster_that_gives_no_answer(self):
        # Proves: RUNBOOK-14, RUNBOOK-43
        """A bootstrap that failed is thrown away. A cluster with more hosts is not, whatever it answers."""
        hosts = self.pages(cleared_first(given.platform()))
        hosts.world.faults["bootstrap-fails"] = 1
        self.stops(hosts, [PREPARE, BOOTSTRAP], "cephadm.log on the host ceph-01 says why.", changes=True)
        filled("ceph-01", cluster_fsid=OTHER)(hosts)  # its content may go, as long as there is no cluster
        self.assertEqual([], hosts.follow(BOOTSTRAP, HOSTS))
        hosts.world.faults["refuses config-key get"] = True
        removed = [line for line in hosts.effects() if "rm-cluster" in line]
        self.stops(hosts, [BOOTSTRAP], "The cluster reached the host ceph-02 already")
        self.assertEqual((2, removed), (len(removed), [one for one in hosts.effects() if "rm-cluster" in one]))

    def test_a_host_that_the_first_one_cannot_reach(self):
        # Proves: CEPH-179
        """The manager would stand there later. So no disk is cleared, and cephadm does not even start. Or another
        member has the address, and it knows this key too."""
        def swapped(hosts):
            write("ceph-03/etc/ssh/ssh_host_ecdsa_key", given.text("cluster"))(hosts)
            with hosts.world as world:
                second, third = world.hosts["ceph-02"], world.hosts["ceph-03"]
                second["address"], third["address"] = third["address"], second["address"]

        def check(case):
            change, *reasons = case
            hosts = self.pages(cleared_first(given.platform()))
            filled("ceph-01", cluster_fsid=OTHER)(hosts)
            self.assertEqual([], hosts.follow(PREPARE))
            change(hosts)
            self.stops(hosts, [BOOTSTRAP], *reasons,
                       "With the key of the cluster, the first host cannot log in to the hosts above.")
            return {}, hosts.world.clusters
        self.together(check, [
            (fault("no-login@ceph-02"), "ceph-02: ceph-admin@ceph-02: Permission denied (publickey)."),
            (swapped, "ceph-02: Host key verification failed.", "ceph-03: Host key verification failed.")])

    def test_a_cluster_of_somebody_else(self):
        # Proves: RUNBOOK-43, SAFETY-2
        hosts = self.pages()
        self.assertEqual([], hosts.follow())
        # A person who begins anew has another FSID.
        hosts.book.values["CEPH_FSID"] = OTHER
        self.stops(hosts, [PREPARE], "ceph-03: it has /var/lib/ceph/%s of another cluster" % given.FSID)
        hosts.book.values["CEPH_FSID"] = given.FSID
        with hosts.world:
            hosts.cluster["keys"]["owner/StorageCluster/ceph"] = "feedfeedfeedfeed/StorageCluster/ceph"
        self.stops(hosts, [BOOTSTRAP], "This cluster belongs to somebody else: feedfeedfeedfeed/StorageCluster/ceph")
        for number in HOSTS, OSDS, CHECK:
            self.stops(hosts, [number], "This cluster belongs to somebody else: feedfeedfeedfeed/StorageCluster/ceph")

    def test_a_block_that_did_not_end(self):
        # Proves: RUNBOOK-14, RUNBOOK-43
        """The person overlooks it, and pastes the next one. First, a host has its mark and is not ready, also when it
        was ready once. Then, somebody else took one that was ready."""
        hosts, swap = self.pages(), cluster_fake.swap_disks

        def ready_once(world):
            if world.calls[-1][:3] == ["ceph-03", "podman", "run"]:
                world.faults["no-container@ceph-02"] = 2
            swap(world)
        fault("no-container@ceph-02", 2)(hosts)
        for before in [], [PREPARE]:
            with mock.patch.object(cluster_fake, "swap_disks", ready_once):
                said = [text for _, text in hosts.follow(*before, PREPARE, BOOTSTRAP, shells=True)]
            self.assertEqual(2, len(said), said)
            self.assertIn("No container of the Ceph image runs on ceph-02", said[0])
            self.assertIn("Paste that one again first.", said[1])
        self.assertEqual([], hosts.follow(PREPARE))
        mark = hosts.folder / "ceph-03/etc/bootwright/storage-cluster.json"
        ours = mark.read_text()
        mark.write_text(json.dumps({"owner": "feedfeedfeedfeed/StorageCluster/ceph"}))
        self.stops(hosts, [PREPARE], "ceph-03: it has /etc/bootwright/storage-cluster.json, and nothing says")
        self.stops(hosts, [BOOTSTRAP], "Paste that one again first.")
        mark.write_text(ours)
        (hosts.folder / "cut").write_text("config-key set owner")
        self.assertEqual(1, len(hosts.follow(BOOTSTRAP)))
        self.stops(hosts, [HOSTS], "Paste that one again first.")
        self.assertEqual([], hosts.follow(*range(BOOTSTRAP, len(hosts.steps)), shells=True))

    def test_an_empty_answer(self):
        # Proves: RUNBOOK-40
        """Ceph ends with 0 and says nothing. That is no "no", and not the answer of a healthy cluster."""
        def check(case):
            block, question, reason = case
            hosts = self.pages()
            self.assertEqual([], hosts.follow(*range(block)))
            fault("silent " + question)(hosts)
            self.stops(hosts, [block], reason, changes=block == OSDS)
            return True, True
        late, questions = "This did not succeed in 5 seconds: ", ("config-key dump", "orch ls", "osd dump", "health")
        with mock.patch.dict(cluster_fake.READS, {question: silent(question) for question in questions}):
            self.together(check, [(HOSTS, "config-key dump", late), (OSDS, "osd dump", late), *[
                (CHECK, question, late) for question in questions]])

    def test_what_a_host_or_ceph_refuses(self):
        # Proves: RUNBOOK-40, CEPH-207
        """Also with the exit code 0."""
        def newer(hosts):
            with hosts.world as world:
                world.hosts["ceph-02"]["packages"]["cephadm"] = "20.3.0-0.el9"

        def link(path):
            return lambda hosts: (hosts.folder / path).symlink_to("/root")

        def pipe(hosts):
            (hosts.folder / "ceph-02/var/log/ceph").mkdir()
            os.mkfifo(hosts.folder / "ceph-02/var/log/ceph/cephadm.log")
        services = 4
        cases = [
            (PREPARE, [newer], "dnf would lower the version of a package on ceph-02."),
            (PREPARE, [newer, fault("dnf-skips@ceph-02")], "cephadm has another version on ceph-02: 20.3.0-0.el9"),
            (PREPARE, [fault("firewall-forgets@ceph-03")], "firewalld does not have the rule rule port port="),
            (PREPARE, [fault("no-container@ceph-03")], "No container of the Ceph image runs on ceph-03"),
            (PREPARE, [link("ceph-02/var/log/ceph")], "/var/log/ceph is a link"),
            (PREPARE, [pipe], "/var/log/ceph/cephadm.log is no file"),
            (PREPARE, [fault("other-content@ceph-03", "f" * 64)], "Two hosts got different contents of the image"),
            (HOSTS, [fault("not-taken mgr")], "cephadm refused the document of mgr. To see why: less "),
            (HOSTS, [fault("no-login@ceph-02")], "cephadm does not take the documents. To see why: less "),
            (HOSTS, [fault("stands mon")], "1 of 3 monitors vote"),
            (OSDS, [fault("not-taken osd.data-2")], "cephadm refused the document of osd.data-2."),
            (OSDS, [fault("stands osd.data-2")], "3 of 4 OSDs are up and in."),
            (BOOTSTRAP, [filled("ceph-02", cluster_fsid=OTHER), fault("zap-lies@ceph-02")],
             "sdb is still not blank."),
            (services, [fault("stands mgmt-gateway")], "mgmt-gateway runs 0 of 3 daemons"),
            (CHECK, [fault("health", {"PG_DAMAGED": "Possible data damage"})], "PG_DAMAGED: Possible data damage")]

        def check(case):
            number, changes, reason = case
            hosts = self.pages(cleared_first(given.platform()))
            if number != PREPARE:
                self.assertEqual([], hosts.follow(*range(number % len(hosts.book.blocks))))
            for change in changes:
                change(hosts)
            self.stops(hosts, [number], reason, changes=True)
            return True, True
        self.together(check, cases)

    def test_a_monitor_on_a_host_of_others(self):
        # Proves: CEPH-210
        whole = given.small(given.platform(True))
        for objects, there in (whole, False), (given.give_away(copy.deepcopy(whole), "ceph-05"), True):
            about = self.pages(objects).steps[PREPARE]["about"]
            self.assertEqual(there, "Others installed `ceph-05`, and its monitor keeps the keys" in about, about)

    def test_sites_that_are_not_ready(self):
        # Proves: CEPH-23, RUNBOOK-43
        """Nobody can take stretch mode back, and Ceph itself would take most of these states."""
        hosts = self.pages(given.small(given.platform(True)))
        self.assertEqual([], hosts.follow(*range(STRETCH)))
        same = "the sites do not have the same weight: dc1 %d, dc2 %d"
        for reason, change in (
                ("the data of ceph-02 is not below the site dc1",
                 lambda one: one["crush"].update({"ceph-02": "dc2"})),
                ("the monitor of ceph-04 is not at the site dc2",
                 lambda one: one["locations"].update({"ceph-04": "dc1"})),
                ("the monitor of ceph-05 is not at the site dc3", lambda one: one["locations"].pop("ceph-05")),
                ("the arbiter ceph-05 has a place for data", lambda one: one["crush"].update({"ceph-05": None})),
                (same % (0, 0), lambda one: one["osds"].clear()),
                (same % (256, 512), lambda one: one["osds"].pop("0")),
                ("the rule stretch_rule does not put two copies on two hosts of each site",
                 lambda one: one["rules"][0]["steps"][2].update(num=1)),
                ("the election strategy is not connectivity", lambda one: one.update(strategy=1))):
            with self.subTest(reason), self.meanwhile(hosts):
                change(hosts.cluster)
                self.stops(hosts, [STRETCH], reason)
        with self.meanwhile(hosts):
            fault("forgets mon enable_stretch_mode")(hosts)
            self.stops(hosts, [STRETCH], "stretch mode is off", changes=True)
        self.assertEqual([], hosts.follow(*range(STRETCH, len(hosts.book.blocks))))

    def test_the_last_page(self):
        # Proves: RUNBOOK-7, RUNBOOK-40, CEPH-170, CEPH-190
        """It finds what a person overlooked before."""
        def label(hosts):
            hosts.cluster["hosts"][given.fqdn(2)]["labels"].remove("_admin")

        def firewall(hosts):
            rules = hosts.world.hosts["ceph-01"]["firewall"]
            rules.remove(next(one for one in rules if '"8443"' in one))
        hosts = self.pages(everything(given.platform(True)))
        self.assertEqual([], hosts.follow())
        for reason, change in (
                ("not online, or with other labels: " + given.fqdn(3), fault("no-login@ceph-03")),
                ("not online, or with other labels: " + given.fqdn(2), label),
                ("does not have the setting mgr mgr/cephadm/host_check_interval 60",
                 lambda hosts: hosts.cluster["config"].update({"mgr/mgr/cephadm/host_check_interval": "600"})),
                ("the rule stretch_rule does not put", lambda hosts: hosts.cluster["rules"].clear()),
                ("stretch mode is off", lambda hosts: hosts.cluster.update(stretch=None)),
                ("the pool .mgr does not have its four copies on both sites",
                 lambda hosts: hosts.cluster["pools"][".mgr"].update(rule=0)),
                ("the sign-on is off", lambda hosts: hosts.cluster["config"].pop("mgr/mgr/dashboard/sso_oauth2")),
                ("ceph-01: firewalld does not have the rule", firewall),
                ("the gateway of ceph-01 does not lead to the provider", fault("astray"))):
            with self.subTest(reason), self.meanwhile(hosts):
                change(hosts)
                self.stops(hosts, [CHECK], reason, limit=1)
        self.assertEqual([], hosts.follow(CHECK))

    def test_a_kernel_that_needs_cgroupfs(self):
        # Proves: RUNBOOK-7
        hosts = self.pages()
        fault("needs-cgroupfs@ceph-02")(hosts)
        self.assertEqual([], hosts.follow(PREPARE))
        self.assertEqual([False, True, False], ["cgroupfs" in (
            hosts.folder / name / "etc/containers/containers.conf.d/90-ceph-cluster.conf").read_text()
            for name in ("ceph-01", "ceph-02", "ceph-03")])

    def test_the_sign_on(self):
        # Proves: RUNBOOK-43, CEPH-170
        """The dashboard believes the gateway only after the gateway was proved."""
        def unknown(hosts):
            hosts.world.state["template"] = hosts.world.state["template"].replace("X-Access-Token", "X-Other")

        def open_port(hosts):
            with hosts.world as world:
                rules = world.hosts["ceph-01"]["firewall"]
                rules.remove(next(one for one in rules if "8443" in str(one)))
        cases = [(unknown, "This Ceph image has an unknown template."),
                 (fault("gateway-stands"), "the gateway does not use the corrected template yet"),
                 (open_port, "firewalld does not have the rule"),
                 (fault("astray"), "the gateway of ceph-01 does not lead to the provider")]

        def check(case):
            change, reason = case
            hosts = self.pages(given.signed_on(given.small(given.platform())))
            sign_on = len(hosts.steps) - 1
            self.assertEqual([], hosts.follow(*range(sign_on)))
            change(hosts)
            self.stops(hosts, [sign_on], reason, changes=True)
            enabled = any("dashboard sso enable" in line for line in hosts.effects())
            return "gateway of" in reason, enabled
        self.together(check, cases)


if __name__ == "__main__":
    unittest.main()
