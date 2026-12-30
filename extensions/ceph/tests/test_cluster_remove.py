"""The removal: what lives on, what is left although a command ended well, and what must never be touched."""

import copy
import json
import os
import pathlib
import shutil
import stat
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, differences, write  # noqa: E402
from cluster_fake import SECRETS, volume  # noqa: E402
from cluster_input import FILES, FIRST, MOUNTED, OTHER, SECOND, THIRD  # noqa: E402

from bootwright import ssh  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from StorageCluster import main  # noqa: E402

THEIRS = "feedfeedfeedfeed/StorageCluster/ceph"
LOG = "var/log/ceph/cephadm.log"
KEYRING = "etc/ceph/ceph.client.admin.keyring"
KEYS = "home/ceph-admin/.ssh/authorized_keys"
SILENT = "The cluster `%s` gives no answer. A host that somebody added to it, and that no object describes, would " \
    "still have its daemons and its disks."


def of_others(name, *folders):
    """A container of somebody."""
    return {"name": name, "folders": list(folders), "image": "log-collector", "started": 0,
            **dict.fromkeys(("unit", "fsid", "type", "id", "service"), "")}


def monitors(hosts, *names):
    """The monitors run only on these hosts. Nothing on the others shows that they ever had one."""
    with hosts.world as world:
        for name in world.hosts.keys() - names:
            here = world.hosts[name]
            for unit in [one for one in here["units"] if "@mon." in one]:
                del here["units"][unit]
                here["containers"] = [one for one in here["containers"] if one["unit"] != unit]
                world.remove("/etc/systemd/system/*.wants/" + unit, name)


def without_key(hosts):
    """Somebody took the label `_admin` from the only administration host, and then cephadm took the key. The configuration
    stays there, and the monitors live."""
    with hosts.world:
        hosts.cluster["hosts"][FIRST]["labels"].remove("_admin")
        (hosts.folder / "ceph-01" / KEYRING).unlink()


def undeclared(hosts):
    """Somebody added a host by hand. Its manager would put everything back, and nobody clears its disks."""
    hosts.objects = copy.deepcopy(hosts.objects)
    spec = hosts.objects["StorageCluster/ceph"]["spec"]
    spec["nodes"] = [one for one in spec["nodes"] if one["machineRef"] != "ceph-03"]
    services = spec["config"]["services"]
    services.remove(next(one for one in services if given.name(one) == "osd.data-3"))
    hosts.record["disks"] = [one for one in hosts.record["disks"] if one["machine"] != "ceph-03"]


def taken_over(hosts):
    """The FSID alone would say that it is ours."""
    for name in hosts.world.hosts:
        (hosts.folder / name / "etc/bootwright/storage-cluster.json").unlink()
    with hosts.world:
        hosts.cluster["keys"]["owner/StorageCluster/ceph"] = THEIRS


def pull(hosts, number):
    """Somebody takes the disk of a member out."""
    (hosts.folder / ("ceph-%02d%s" % (number, given.link(given.disk(number))))).unlink()
    with hosts.world as world:
        world.hosts["ceph-%02d" % number]["volumes"].clear()


class Remove(Case):
    def test_nothing_is_left_although_each_command_lies_once(self):
        # Proves: CEPH-66, CEPH-195, CEPH-196, CEPH-197, CEPH-198
        plain, hosts = self.standing(), self.standing()
        # The first member is a client of another cluster too, and has files with almost our names.
        others = ["etc/ceph/remote.client.admin.keyring", "etc/sudoers.d/ceph-cluster-tools",
                  "etc/yum.repos.d/ceph-cluster.repo.saved"]
        for one, file in [(one, file) for one in (plain, hosts) for file in others]:
            write("ceph-01/" + file, "of others")(one)
        # What an interruption leaves beside the file that it was about to write.
        for file in "ceph-02/etc/sudoers.d/ceph-cluster.new", "ceph-03/etc/ceph/ceph.client.admin.keyring.new":
            write(file, "half")(hosts)
        # A member has a manager that starts only with its host.
        target = "ceph-03/etc/systemd/system/ceph-%s.target.wants" % plain.record["clusterID"]
        sleeping = "ceph-%s@mgr.x.service" % plain.record["clusterID"]
        (plain.folder / target / sleeping).touch()
        plain.remove()
        faults = {"hangs mgr module disable": 1, "container-ends": 1, "container-stays": 6, "manager-returns": 1,
                  "zap-lies": 2, "rm-cluster-fails": 1, "rm-cluster-leaves": 1}
        hosts.world.faults.update(faults)
        hosts.remove()
        self.assertEqual(dict.fromkeys(faults, 0), hosts.world.faults)
        # What `ceph-volume` prints when it does not clear a disk holds the key of an encrypted OSD.
        log = sys.stderr.getvalue()
        self.assertEqual((True, False), ("lvm zap --destroy" in log, SECRETS["lockbox"] in log))
        self.assertEqual("", differences(plain.picture(), hosts.picture()))
        self.assertEqual("absent", hosts.read().name)
        self.assertEqual(others, [file for file in others if (plain.folder / "ceph-01" / file).exists()])

        with self.subTest("the managers stop first, on every member"):
            done = plain.effects()
            self.assertEqual("ceph-01: mgr module disable cephadm", done[0])
            self.assertEqual({"ceph-01", "ceph-02", "ceph-03"},
                             {line.split(":")[0] for line in done[1:4] if "@mgr." in line})
            disabled = [line for line in plain.said("systemctl") if line[0] == "disable"]
            self.assertIn(sleeping, sum(disabled[:3], []))

        with self.subTest("a removal of nothing changes nothing"):
            plain.remove()
            self.assertEqual(done, plain.effects())

    def test_what_stays_is_named(self):
        # Proves: CEPH-66, CEPH-195, CEPH-196
        def undeclared(hosts):
            """Somebody gave the cluster a disk that neither the input nor the record names."""
            with hosts.world as world:
                volume(world, "ceph-03", "sda", "group-1", "0000", {})
                world.hosts["ceph-03"]["volumes"][-1]["tags"] = {"cluster_fsid": hosts.record["clusterID"]}

        with self.subTest("a disk of others"):
            hosts = self.standing()
            undeclared(hosts)
            self.assertIn("cluster `%s`: `/dev/group-1/osd-block-0000` on `%s`." % (hosts.record["clusterID"], THIRD),
                          self.fails("ceph.not-clean", hosts.remove))
            self.assertEqual([], [line for line in hosts.effects() if "zap sda" in line])
        cases = {
            "A manager of the cluster `FSID` starts again and again": {"manager-returns": True},
            "This is left of the cluster `FSID`: `/var/lib/ceph/FSID` on `%s`" % SECOND: {
                "rm-cluster-leaves@ceph-02": True},
            "`%s`: `ceph-volume lvm zap` does not clear `sdb`: it holds the signature `LVM2_member`" % THIRD: {
                "zap-lies@ceph-03": True}}

        def check(reason):
            hosts = self.standing()
            hosts.world.faults.update(cases[reason])
            message = self.fails("ceph.not-clean", hosts.remove)
            reason = reason.replace("FSID", hosts.record["clusterID"])
            return (reason, "partial"), (reason if reason in message else message, hosts.read().name)
        self.together(check, cases)

    def test_what_happens_between_two_removals(self):
        # Proves: CEPH-195, CEPH-196, CALLS-3, SAFETY-84
        """A folder of the cluster comes back on one member. A clean one is of others since, with its disk."""
        hosts = self.standing()
        folder, keyring = "/var/lib/ceph/" + hosts.record["clusterID"], "/etc/ceph/ceph.client.admin.keyring"

        def come_back(seconds):
            (hosts.folder / ("ceph-02" + folder)).mkdir()
            (hosts.folder / "ceph-03/dev/sdb").write_bytes(FILES)
            write("ceph-03/sys/class/block/sdb/dev", MOUNTED)(hosts)
            write("ceph-03" + keyring, "of others")(hosts)
        with mock.patch.object(main, "pause", come_back):
            message = self.fails("ceph.not-clean", hosts.remove)
        self.assertTrue(message.endswith("`: `%s` on `%s`." % (folder, SECOND)), message)
        cleared = self.cleared(hosts)
        self.assertIn("ceph-03: zap sdb", cleared)
        # `cephadm shell` makes a folder with the FSID. So nobody asks the administration host, which is clean.
        self.assertEqual(("partial", []), (hosts.read().name, list(hosts.folder.glob("ceph-01/var/log/*"))))
        hosts.remove()
        note = "`%s` has `%s` of others and nothing of the cluster `%s`. It stays as it is." % (
            THIRD, keyring, hosts.record["clusterID"])
        notes = [{"message": note, "code": "safety.foreign"}, {"message": SILENT % hosts.record["clusterID"]}]
        self.assertEqual((cleared, notes, "absent"),
                         (self.cleared(hosts), hosts.calls[-1].notes, hosts.read().name))
        self.assertEqual((FILES, "of others"), ((hosts.folder / "ceph-03/dev/sdb").read_bytes(),
                                                (hosts.folder / ("ceph-03" + keyring)).read_text()))

    def test_a_cluster_that_gives_no_answer(self):
        # Proves: CEPH-66, CEPH-192
        """A removal that was cut leaves it without a monitor. The operator sees what it waits for. Only the question
        that decides about the disks waits for long, and then nobody asks again."""
        hosts, asks = self.standing(), "Asks the cluster whose it is"
        monitors(hosts)
        hosts.world.state["waited"] = 0
        self.assertEqual(("partial", [asks], 20),
                         (hosts.read().name, hosts.calls[-1].steps, hosts.world.state["waited"]))
        hosts.remove()
        self.assertEqual((["Looks at every member", asks, "Stops the managers"], 80),
                         (hosts.calls[-1].steps[:3], hosts.world.state["waited"]))
        self.assertEqual(([{"message": SILENT % hosts.record["clusterID"]}], "absent"),
                         (hosts.calls[-1].notes, hosts.read().name))

    def test_a_removal_that_was_cut_after_the_login_was_gone(self):
        # Proves: CEPH-66, CEPH-RESOURCES-98
        """No monitor lives, and nobody has the key any more. That is no refusal, so the removal goes on. Where the
        configuration is gone too, nobody waits for a monitor."""
        def check(gone):
            hosts = self.standing()
            monitors(hosts)
            hosts.world.state["waited"] = 0
            for file in gone:
                (hosts.folder / "ceph-01" / file).unlink()
            hosts.remove()
            return ([{"message": SILENT % hosts.record["clusterID"]}], "absent", 0 if len(gone) > 1 else 60), (
                hosts.calls[-1].notes, hosts.read().name, hosts.world.state["waited"])
        self.together(check, [["etc/ceph/ceph.conf", KEYRING], [KEYRING]])
        with self.subTest("only the mark is left there, and cephadm is gone too"):
            hosts = self.standing()
            hosts.interrupt(hosts.remove, "ceph-01: os.remove /etc/bootwright/storage-cluster.json")
            (hosts.folder / "ceph-01/bin/cephadm").unlink()
            start = len(sys.stderr.getvalue())
            hosts.remove()
            self.assertIn("timeout: failed to run command", sys.stderr.getvalue()[start:])
            self.assertEqual(([{"message": SILENT % hosts.record["clusterID"]}], "absent"),
                             (hosts.calls[-1].notes, hosts.read().name))

    def test_a_failure_that_says_nothing_about_the_cluster(self):
        # Proves: CEPH-32, CEPH-66, SAFETY-3
        """The cluster lives, and it has a host that is not declared, or is of others. Every member just answered. Then
        the only host with the login fails once: at the look for the login, or at the question itself."""
        def two_admins(objects):
            objects["StorageCluster/ceph"]["spec"]["nodes"][1]["labels"].append("_admin")
            return given.small(objects)
        away, lost = ssh.NotConnected("ceph-01 does not answer."), ssh.Lost("The connection to ceph-01 broke.")
        fails = {
            "the look does not begin": [("login", away)], "the look breaks": [("login", lost)],
            "the look takes too long": [("login", Failure("calls.time-limit", "`ceph-01 login` did not end."))],
            "the question does not begin, and then no look": [("env", away), ("login", away)],
            "the question breaks": [("env", lost)]}
        coming, real = {}, ssh.Host._execute

        def execute(host, argv, input, timeout, label, *more, **options):
            rest = coming.get(host.login["keyFile"]) if host.name == "ceph-01" else None
            if rest and rest[0][0] == label:
                raise rest.pop(0)[1]
            return real(host, argv, input, timeout, label, *more, **options)

        def check(case):
            name, change, admins = case
            hosts = self.standing(admins)
            change(hosts)
            if admins is two_admins:  # the other one was installed again, so what it says proves nothing
                for gone in "bin/cephadm", "etc/ceph/ceph.conf", KEYRING:
                    (hosts.folder / "ceph-02" / gone).unlink()
            coming[str(hosts.folder / "key")] = list(fails[name])
            code = said = ""
            try:
                hosts.remove()
            except Failure as failure:
                code, said = failure.code, failure.message
            wanted = fails[name][0][1].code
            return (wanted, True, wanted == "safety.unknown", []), (
                code, "ceph-01" in said, "`bootwright forget --name StorageCluster/ceph`" in said, hosts.effects())
        with mock.patch.object(ssh.Host, "_execute", execute):
            self.together(check, [(name, change, admins) for name in fails for change in (undeclared, taken_over)
                                  for admins in (given.small, two_admins)])

    def test_what_others_put_on_a_free_disk(self):
        # Proves: CEPH-195, SAFETY-84
        """The first removal did not come to its end, so the member still shows the FSID. Days later the next one
        starts."""
        def files(hosts):
            (hosts.folder / "ceph-03/dev/sdb").write_bytes(FILES)

        def mounted(hosts):
            files(hosts)
            write("ceph-03/sys/class/block/sdb/dev", MOUNTED)(hosts)
            (hosts.folder / "ceph-03/sys/dev/block" / MOUNTED.strip()).symlink_to("../../class/block/sdb")

        def group(name, path, **tags):
            def change(hosts):
                with hosts.world as world:
                    volume(world, "ceph-03", "sdb", name, "0000", {})
                    world.hosts["ceph-03"]["volumes"][-1].update(path=path and "/dev/%s/%s" % (name, path), tags=tags)
            return change
        full, lvm = "it holds the signature `ext2`", "it holds the signature `LVM2_member`"
        cases = {"files": (files, full), "mounted": (mounted, full), "a group": (group("vms", "disk-1"), lvm),
                 "an empty group": (group("vms", ""), lvm), "a name like ours": (group("ceph-disks", "backup"), lvm),
                 "another cluster": (group("ceph-1", "osd-block-1", cluster_fsid=OTHER), lvm)}

        def check(name):
            change, reason = cases[name]
            hosts = self.standing()
            hosts.world.faults["rm-cluster-leaves@ceph-03"] = True
            self.fails("ceph.not-clean", hosts.remove)
            hosts.world.faults.clear()
            change(hosts)
            before = self.cleared(hosts), (hosts.folder / "ceph-03/dev/sdb").read_bytes()
            hosts.remove()
            note = "The disk `DATA-3b` (0x500000000003b003) of `%s` was not cleared: %s, and shows nothing of this " \
                "cluster." % (THIRD, reason)
            notes = [{"message": SILENT % hosts.record["clusterID"]},
                     {"message": note, "code": "destroy.not-cleared"}]
            return (*before, notes, "absent"), (
                self.cleared(hosts), (hosts.folder / "ceph-03/dev/sdb").read_bytes(), hosts.calls[-1].notes,
                hosts.read().name)
        self.together(check, cases)

    def test_a_disk_that_others_took_after_a_failed_try(self):
        # Proves: CEPH-39, CEPH-195
        """The removal inside `apply` leaves the disk as it is. The build takes it only when its Machine says so."""
        def check(content):
            objects = given.small(given.platform())
            disk, = objects["Machine/ceph-03"]["spec"]["hardware"]["dataDisks"]
            disk["onInstall"] = content
            hosts = self.hosts(objects)
            hosts.interrupt(hosts.create, "ceph-02: osd on sdb")
            (hosts.folder / "ceph-03/dev/sdb").write_bytes(FILES)
            if content == "overwrite":
                return ("present", 1), (hosts.apply().name, len(self.cleared(hosts, "ceph-03")))
            message = self.fails("safety.disk-not-empty", hosts.apply)
            self.assertIn("`%s` holds the signature `ext2`" % given.link(disk), message)
            return ([], FILES), (self.cleared(hosts, "ceph-03"), (hosts.folder / "ceph-03/dev/sdb").read_bytes())
        self.together(check, ("requireBlank", "overwrite"))
        with self.subTest("the cluster never had this disk, so nobody asks about it"):
            hosts = self.hosts()
            hosts.interrupt(hosts.create, "keep disks")
            (hosts.folder / "ceph-03/dev/sdb").write_bytes(FILES)
            hosts.remove()
            self.assertEqual(([], []), (self.cleared(hosts), hosts.calls[-1].notes))

    def test_what_neither_the_input_nor_a_mark_names(self):
        # Proves: CEPH-32, CEPH-66, CEPH-197
        """Somebody cleaned up `/etc` of one member, one has two keys of ours, and the Secret holds a third one."""
        hosts = self.standing()
        (hosts.folder / "ceph-02/etc/bootwright/storage-cluster.json").unlink()
        hosts.secrets["login"] = {"ssh-privatekey": given.text("old"), "ssh-publickey": given.text("old.pub")}
        with (hosts.folder / "ceph-03" / KEYS).open("a") as stream:
            stream.write("%s %s\n" % (" ".join(given.text("old.pub").split()[:2]), given.MARK))
        self.assertEqual("present", hosts.read().name)
        # A cluster that no longer lives cannot say whose it is, nor which hosts it has.
        monitors(hosts)
        hosts.remove()
        self.assertEqual([{"message": SILENT % hosts.record["clusterID"]}], hosts.calls[-1].notes)
        self.assertEqual("absent", hosts.read().name)
        self.assertEqual([""] * 3, [(hosts.folder / name / KEYS).read_text() for name in hosts.world.hosts])
        self.assertEqual([], [str(path) for path in hosts.folder.glob("*/etc/sudoers.d/*")])

    def test_what_it_refuses_before_it_changes_anything(self):
        # Proves: CEPH-32, CEPH-37, CEPH-66, CEPH-195, SAFETY-6
        def marked(*members):
            """The mark of another context is on these members, and all that runs there is ours."""
            return lambda hosts: [write(name + "/etc/bootwright/storage-cluster.json", json.dumps({"owner": THEIRS}))(
                hosts) for name in members]

        def client(hosts):
            """This host is a client of another cluster since. Its keyring is beside the file with that FSID."""
            write("ceph-02/etc/ceph/ceph.conf", "[global]\n\tfsid = %s\n" % OTHER)(hosts)

        def silent(hosts):
            hosts.world.faults["refuses config-key dump mgr/cephadm/inventory"] = "timed out"

        def denied(hosts):
            """Somebody gave the administrator another key."""
            hosts.world.faults["refuses config-key dump owner/"] = "the key"

        def shared(hosts):
            """Beside our OSD, the disk has a part of a mirror that somebody made. LVM gives it no path."""
            with hosts.world as world:
                here = world.hosts["ceph-03"]["volumes"]
                here.append({**here[0], "path": "/dev/%s/[backup_rimage_0]" % here[0]["group"], "tags": {}})

        def used(hosts):
            """Somebody put another disk into the group of an OSD, and a file system on another OSD."""
            with hosts.world as world:
                volume(world, "ceph-01", "sda", world.hosts["ceph-01"]["volumes"][0]["group"], "0000", {})
            write("ceph-02/sys/class/block/dm-1/dev", MOUNTED)(hosts)

        def broken(hosts):
            """This disk is there, so it is not one that the member no longer has."""
            (hosts.folder / "ceph-02/dev/sdb").unlink()
            os.mknod(hosts.folder / "ceph-02/dev/sdb", stat.S_IFSOCK)  # does not open, like a disk without a driver
        host = ["The cluster also has the host `%s`, and no object describes it." % THIRD]
        cases = {
            "a member does not answer": (
                "safety.unknown", lambda hosts: (hosts.folder / "ceph-03/off").touch(), ["ceph-03 does not answer"]),
            "a host is not declared": ("ceph.not-clean", undeclared, host),
            "the monitors run only there": (
                "ceph.not-clean", lambda hosts: [undeclared(hosts), monitors(hosts, "ceph-03")], host),
            "the only one runs on a member that is no administration host": (
                "ceph.not-clean", lambda hosts: [undeclared(hosts), monitors(hosts, "ceph-02")], host),
            "they start again, and answer after 50 seconds": (
                "ceph.not-clean", lambda hosts: [undeclared(hosts), hosts.world.faults.update(silent=50)], host),
            "the cluster is of others": ("safety.foreign", taken_over, ["belongs to `%s`" % THEIRS]),
            "it is of others, and does not name its hosts": (
                "safety.foreign", lambda hosts: [taken_over(hosts), silent(hosts)], ["belongs to `%s`" % THEIRS]),
            "another context marked one member": ("safety.foreign", marked("ceph-02"), [
                "This belongs to another cluster: `/etc/yum.repos.d/ceph-cluster.repo` on `%s`." % SECOND]),
            "another context marked them all": ("safety.foreign", marked("ceph-01", "ceph-02", "ceph-03"), [
                "`/etc/yum.repos.d/ceph-cluster.repo` on `%s`" % name for name in (FIRST, SECOND, THIRD)]),
            "it does not name its hosts": ("ceph.command", silent, ["timed out"]),
            "it does not say whose it is": ("ceph.command", denied, ["permission denied"]),
            "it refuses the question for another reason": (
                "ceph.command", lambda hosts: [undeclared(hosts), hosts.world.faults.update(
                    {"refuses config-key dump owner/": "no space left"})], ["no space left"]),
            "cephadm is gone from the only administration host": (
                "ceph.command", lambda hosts: [undeclared(hosts), (hosts.folder / "ceph-01/bin/cephadm").unlink()],
                ["exit code 127"]),
            "it does not answer in time": (
                "safety.unknown", lambda hosts: [undeclared(hosts), hosts.world.faults.update(
                    {"hangs config-key dump owner/": True})], ["no usable answer", "nobody knows whether"]),
            "no host has the key": ("ceph.command", without_key, ["permission denied"]),
            "the same, and the cluster is of others": (
                "ceph.command", lambda hosts: [taken_over(hosts), without_key(hosts)], ["permission denied"]),
            "the same, and a host is not declared": (
                "ceph.command", lambda hosts: [undeclared(hosts), without_key(hosts)], ["permission denied"]),
            "a member is a client of others": ("safety.foreign", client, ["`/etc/ceph/ceph.conf` on `%s`" % SECOND]),
            "the same, without its mark": (
                "safety.foreign", lambda hosts: [
                    client(hosts), (hosts.folder / "ceph-02/etc/bootwright/storage-cluster.json").unlink()],
                ["`/etc/ceph/ceph.conf` on `%s`" % SECOND]),
            "a member has another cluster": (
                "safety.foreign", lambda hosts: (hosts.folder / "ceph-02/var/lib/ceph" / OTHER).mkdir(),
                ["`/var/lib/ceph/%s` on `%s`" % (OTHER, SECOND)]),
            "a disk is another one": (
                "safety.identity", lambda hosts: [
                    shared(hosts), hosts.serial_number("ceph-01", "sdb", ""),
                    write("ceph-02/sys/class/block/sdb/size", "8\n")(hosts)],
                ["`%s` has the serial number `` and not `DATA-1b`." % given.link(given.disk(1)),
                 "`%s` has 4096 bytes and not 4294967296." % given.link(given.disk(2)),
                 "`%s`: It has disks that cannot be cleared: `sdb` also holds `/dev/ceph-" % THIRD,
                 "/[backup_rimage_0]`, and this is not of the cluster."]),
            "a disk does not open": ("safety.identity", broken, [
                "`%s` does not open: No such device or address." % given.link(given.disk(2))]),
            "a machine is another one, without these disks": (
                "safety.identity", lambda hosts: [
                    pull(hosts, 2), write("ceph-02/sys/class/net/eno2/address", "02:00:00:00:07:07\n")(hosts)],
                ["`%s`: It is not what its Machine declares: it has the MAC addresses" % SECOND]),
            "a disk is in use": ("safety.foreign", used, [
                "`%s`: It has disks that cannot be cleared: `sdb` shares a volume group with `sda`." % FIRST,
                "`%s`: It has disks that cannot be cleared: `sdb` is mounted or swap (`dm-1`)." % SECOND])}

        def check(name):
            code, change, reasons = cases[name]
            hosts = self.standing()
            change(hosts)
            with self.assertRaises(Failure) as raised:
                hosts.remove()
            said = raised.exception.message + raised.exception.detail
            return (code, [], []), (raised.exception.code, [one for one in reasons if one not in said],
                                    hosts.effects())
        self.together(check, cases)

    def test_which_disks_it_clears(self):
        # Proves: CEPH-195
        """The record names only the disks of the first member. That of the third one holds what a cut `ceph-volume`
        leaves, a volume without the FSID or only the label of LVM, and nobody can say whose it is."""
        def check(third):
            hosts = self.standing()
            hosts.objects = copy.deepcopy(hosts.objects)
            # The input no longer has the service of the first member.
            services = hosts.objects["StorageCluster/ceph"]["spec"]["config"]["services"]
            services.remove(next(one for one in services if given.name(one) == "osd.data-1"))
            hosts.record["disks"] = [one for one in hosts.record["disks"] if one["machine"] == "ceph-01"]
            with hosts.world as world:
                world.hosts["ceph-03"]["volumes"][0].update(third, tags={})
                # On the first member, it had just made the group of one disk, and another one has two volumes.
                first, second = world.hosts["ceph-01"]["volumes"]
                first.update(path="", tags={})
                world.hosts["ceph-01"]["volumes"].append({**second, "path": "/dev/%s/osd-db-1" % second["group"]})
            hosts.remove()
            return (["ceph-01: zap nvme0n1", "ceph-01: zap sdb", "ceph-02: zap sdb"], "absent"), (
                self.cleared(hosts), hosts.read().name)
        self.together(check, [{}, {"group": "", "path": ""}])

    def test_what_a_cut_leaves_of_a_disk(self):
        # Proves: CEPH-195
        """The power goes between two commands of `ceph-volume`, while it makes an OSD or clears one."""
        group = "ceph-1b2c3d4e-0000-4000-8000-00000000000a"
        cases = {"a volume without a tag": (group, "osd-block-x", {}), "a new group": (group, "", {}),
                 "a volume with the tag null": (group, "osd-block-x", {"cluster_fsid": "null"}),
                 "only the label of LVM": ("", "", {}), "a group that LVM cannot read": None}

        def check(name):
            hosts = self.standing()
            hosts.interrupt(hosts.remove, "ceph-03: zap sdb")
            with hosts.world as world:
                found = world.hosts["ceph-03"]["volumes"][0]
                if cases[name]:
                    of, path, tags = cases[name]
                    found.update(group=of, path=path and "/dev/%s/%s" % (of, path), tags=tags)
                else:
                    found.update(group="", path="", tags={}, used="used")
            hosts.remove()
            ours = bool(cases[name])
            notes = [one["code"] for one in hosts.calls[-1].notes if "code" in one]
            return (ours, [] if ours else ["destroy.not-cleared"], "absent"), (
                "ceph-03: zap sdb" in self.cleared(hosts), notes, hosts.read().name)
        self.together(check, cases)

    def test_hosts_without_images(self):
        # Proves: CEPH-66, CEPH-195, CEPH-196
        """Somebody cleaned them up. The question whose the cluster is needs one, and so does `ceph-volume`. It is too
        large for the memory, where `TMPDIR` is."""
        hosts = self.standing()
        with hosts.world as world:
            for host in world.hosts.values():
                host["images"] = {}
        hosts.remove()
        self.assertEqual(([], "absent"), (hosts.calls[-1].notes, hosts.read().name))

    def test_the_log_folder(self):
        # Proves: CEPH-207
        """It is for `root` only before cephadm changes a member, and it goes when nobody wrote anything there."""
        hosts = self.hosts()
        (hosts.folder / "ceph-03/var/log/ceph").mkdir()
        write("ceph-03/" + LOG, "of an earlier cluster")(hosts)
        hosts.interrupt(hosts.create, "ceph-03: podman pull")
        hosts.remove()
        self.assertEqual("of an earlier cluster", (hosts.folder / "ceph-03" / LOG).read_text())
        self.assertEqual([hosts.folder / "ceph-03/var/log/ceph"], list(hosts.folder.glob("*/var/log/*")))

        # Somebody deleted it on one member and opened it on the others. No manager works there since.
        hosts = self.standing()
        hosts.world.faults["manager-stands"] = True
        shutil.rmtree(hosts.folder / "ceph-01/var/log/ceph")
        for name in "ceph-02", "ceph-03":
            (hosts.folder / name / LOG).parent.chmod(0o755)
            (hosts.folder / name / LOG).chmod(0o644)
        hosts.remove()
        self.assertEqual(("absent", []), (hosts.read().name, list(hosts.folder.glob("*/var/log/*"))))

    def test_containers_of_others(self):
        # Proves: CEPH-28, CEPH-66, CEPH-192, SAFETY-2
        """They can have any UUID in their name or in a folder, and one can read the logs of our cluster."""
        hosts = self.standing()
        theirs = {"ceph-01": of_others("web", "/srv/" + OTHER), "ceph-02": of_others("runner_" + OTHER),
                  "ceph-03": of_others("logs", "/etc/logs", "/var/log/ceph/" + hosts.record["clusterID"])}

        def there():
            return {name: [one for one in host["containers"] if "image" in one]
                    for name, host in hosts.world.hosts.items()}
        with hosts.world as world:
            for name, one in theirs.items():
                world.hosts[name]["containers"].append(one)
        self.assertEqual(("present", ""), (hosts.read().name, hosts.read().reason))
        hosts.remove()
        self.assertEqual("absent", hosts.read().name)
        self.assertEqual({name: [one] for name, one in theirs.items()}, there())
        hosts.create()
        self.assertEqual({name: [one] for name, one in theirs.items()}, there())

    def test_a_new_build_before_a_restart(self):
        # Proves: CEPH-205
        """The running kernel still has what the first cluster needed, so cephadm writes no file for it."""
        hosts = self.standing(dict, stretch=True)
        # Two members have an ingress, all but the arbiter have OSDs.
        many, bind = "2097152", "1"
        wanted = [(many, bind), (many, None), (many, bind), (many, None), (None, None)]

        def after_restart():
            return [tuple(hosts.after_restart(name).values()) for name in sorted(hosts.world.hosts)]

        def files(pattern):
            return [str(path) for path in hosts.folder.glob("*/etc/sysctl.d/" + pattern)]
        self.assertEqual(wanted, after_restart())
        hosts.remove()
        self.assertEqual([], files("*"))
        hosts.create()
        self.assertEqual(([], 4, wanted), (files("90-ceph-*"), len(files("*")), after_restart()))

    def cleared(self, hosts, name=""):
        return sorted(line for line in hosts.effects() if "zap" in line and line.startswith(name))

    def test_a_disk_that_is_gone(self):
        # Proves: CEPH-195
        """One member has no disk any more. Another one has a new disk at this path, with files of somebody."""
        hosts = self.standing()
        pull(hosts, 2)
        with hosts.world as world:
            world.hosts["ceph-03"]["volumes"].clear()
        hosts.serial_number("ceph-03", "sdb", "NEW")
        (hosts.folder / "ceph-03/dev/sdb").write_bytes(FILES)
        self.assertEqual("partial", hosts.read().name)
        hosts.remove()
        lost = "The disk `DATA-%db` (0x50000000000%db00%d) of `%s` was not cleared: the member no longer has it."
        self.assertEqual([{"message": lost % (*[number] * 3, given.fqdn(number)), "code": "destroy.not-cleared"}
                          for number in (2, 3)], hosts.calls[-1].notes)
        self.assertEqual("absent", hosts.read().name)
        self.assertEqual(["ceph-01: zap nvme0n1", "ceph-01: zap sdb"], self.cleared(hosts))
        self.assertEqual(FILES, (hosts.folder / "ceph-03/dev/sdb").read_bytes())

    def test_without_an_fsid_it_changes_nothing(self):
        # Proves: CEPH-25
        hosts = self.standing()
        hosts.record = {}
        hosts.remove()
        self.assertEqual([], hosts.effects())


if __name__ == "__main__":
    unittest.main()
