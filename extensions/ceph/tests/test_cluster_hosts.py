"""Members that cannot join, disks that are not the declared ones, and what another cluster has on a host."""

import json
import os
import pathlib
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, write  # noqa: E402
from cluster_input import FILES, FIRST, MOUNTED, OTHER, SECOND, THIRD  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from StorageCluster import main  # noqa: E402
from lib import member  # noqa: E402

NVME = given.link(given.disk(1, "c"))


def fault(name, value=True):
    return lambda hosts: hosts.world.faults.update({name: value})


def partition(host, name, content=bytes(1 << 20)):
    """The kernel puts the folder of a partition, such as `sdb1`, into that of its disk."""
    def change(hosts):
        kernel, disk = hosts.folder / host / "sys", name[:3]
        folder, numbers = kernel / "class/block" / disk / name, kernel / "dev/block"
        number = "240:%d" % len(list(numbers.iterdir()))
        (folder / "holders").mkdir(parents=True)
        (folder / "partition").write_text("1\n")
        (folder / "dev").write_text(number + "\n")
        (kernel / "class/block" / name).symlink_to("%s/%s" % (disk, name))
        (numbers / number).symlink_to("../../class/block/" + name)
        (hosts.folder / host / "dev" / name).write_bytes(content)
    return change


def filled(host, disk="sdb", **volume):
    """The disk holds a volume of LVM."""
    def change(hosts):
        with hosts.world as world:
            from cluster_fake import volume as make
            make(world, host, disk, "group-1", "0000", {})
            world.hosts[host]["volumes"][-1]["tags"].update(volume)
    return change


class Refused(Case):
    def refused(self, code, changes, reasons, objects=None):
        """`create` ends with this code after these changes of the hosts, and names each reason."""
        hosts = self.hosts(objects)
        for change in changes:
            change(hosts)
        with self.assertRaises(Failure) as raised:
            hosts.create()
        said = raised.exception.message + "\n" + raised.exception.detail
        missing = [reason for reason in reasons if reason not in said]
        self.assertEqual((code, []), (raised.exception.code, missing), said)
        return hosts

    def check(self, *arguments):
        """The same, and nothing changed. Not even an FSID was saved."""
        hosts = self.refused(*arguments)
        self.assertEqual(([], {}), (hosts.effects(), hosts.record))

    def test_the_check_names_every_failure(self):
        # Proves: CEPH-28
        def bad(hosts):
            with hosts.world as world:
                world.faults["no-time@ceph-02"] = True
                world.hosts["ceph-02"]["ports"].append(9283)
                world.hosts["ceph-03"]["packages"]["ceph-osd"] = "18.2.4-1.el9"

        def renamed(hosts):
            subprocess.run(["nsenter", "--target", (hosts.folder / "ceph-03/pid").read_text(), "--user", "--uts",
                            "--preserve-credentials", "hostname", "old"], check=True)
        names = write("ceph-01/etc/hosts", "192.0.2.11 %s\n192.0.2.99 %s\n" % (FIRST, SECOND))
        self.check("ceph.host", [bad, names, renamed, write("ceph-03/fips", "0\n")], [
            "`%s`: It resolves `%s` to 192.0.2.99 and not to 192.0.2.12." % (FIRST, SECOND),
            "`%s`: It resolves `%s` to nothing and not to 192.0.2.13." % (FIRST, THIRD),
            "`%s`: Its clock is not synchronized: see `timedatectl`." % SECOND,
            "`%s`: Another program listens on the port 9283." % SECOND,
            "`%s`: Its host name is `old` and not `%s`." % (THIRD, THIRD), "`%s`: FIPS mode is off." % THIRD,
            "`%s`: Its package `ceph-osd` has a Ceph daemon of its own." % THIRD],
            given.with_fips(given.small(given.platform())))

    def test_what_belongs_to_others(self):
        # Proves: CEPH-28, SAFETY-83
        def unit(hosts):
            with hosts.world as world:
                world.hosts["ceph-02"]["units"]["ceph-%s@mon.x.service" % OTHER] = "inactive"
        mark = json.dumps({"owner": "feedfeedfeedfeed/StorageCluster/ceph"})
        files = {"/etc/ceph/ceph.conf": "[global]\n", "/etc/ceph/ceph.client.other.keyring": "",
                 "/etc/ceph/podman-auth.json": "{}", "/etc/bootwright/storage-cluster.json": mark}
        folder = "/var/lib/ceph/" + OTHER
        found = [(SECOND, "ceph-%s@mon.x.service" % OTHER), (THIRD, folder), *[(FIRST, one) for one in files]]
        # Its code wins over the one of a member that is only not ready, and no reason gets lost.
        self.check(
            "safety.foreign", [unit, fault("no-time@ceph-01"), write("ceph-03%s/config" % folder, ""),
                               *[write("ceph-01" + one, files[one]) for one in files]],
            ["`%s`: Its clock is not synchronized" % FIRST]
            + ["`%s`: It has `%s` of another cluster." % one for one in found])

    def test_a_monitor_on_an_open_disk(self):
        # Proves: CEPH-210
        """Others installed `ceph-05`. Its system lies on a volume, and this on a partition or on LUKS."""
        def notes(*uuids, change=lambda objects: None):
            objects = given.give_away(given.small(given.platform(True)), "ceph-05")
            change(objects)
            hosts = self.hosts(objects)
            number = os.stat(hosts.folder / "ceph-05/var/lib").st_dev
            device = hosts.folder / "ceph-05/sys/dev/block" / ("%d:%d" % (os.major(number), os.minor(number)))
            for at, uuid in enumerate(("LVM-root", *uuids)):
                folder = device / "slaves" / ("dm-%d" % at) if at else device
                (folder / "dm").mkdir(parents=True)
                (folder / "dm/uuid").write_text(uuid + "\n")
            main.check(hosts.call("create", {}), OTHER)
            return hosts.calls[-1].notes

        def plain(objects):
            for one in objects["StorageCluster/ceph"]["spec"]["config"]["services"]:
                one.get("spec", {}).pop("encrypted", None)
        for uuids in (), ("part-1",), ("CRYPT-LUKS2-1", "part-1"):
            [note] = notes(*uuids)
            self.assertEqual("ceph.monitor-not-encrypted", note["code"])
            self.assertIn("`ceph-05` shows no encryption (LUKS) under `/var/lib/ceph`", note["message"])
        self.assertEqual([], notes("CRYPT-LUKS2-1", "CRYPT-LUKS2-2"))
        self.assertEqual([], notes(change=plain))

    def test_another_context_is_faster(self):
        # Proves: SAFETY-1, CEPH-192, CEPH-197
        """Both find the host free. The other one writes its mark after our check."""
        hosts, file = self.hosts(), "ceph-02/etc/bootwright/storage-cluster.json"
        mark = json.dumps({"owner": "feedfeedfeedfeed/StorageCluster/ceph", "user": "ceph-admin"})

        def before(step):
            if step.startswith("Prepares"):
                write(file, mark)(hosts)
        message = self.fails("safety.foreign", hosts.create, before)
        self.assertEqual("`%s`: `feedfeedfeedfeed/StorageCluster/ceph` took this host after the check." % SECOND,
                         message)
        # The others have our key and our `sudo` right. The removal takes both back, and passes by this one.
        self.assertEqual("partial", hosts.read().name)
        before = len(hosts.world.calls)
        hosts.remove()
        started = {line[0] for line in hosts.world.calls[before:] if line[1] == "systemd-run"}
        self.assertEqual({"ceph-01", "ceph-03"}, started)
        self.assertEqual([{"code": "safety.foreign", "message": "`%s` has `/etc/bootwright/storage-cluster.json` of "
                           "others and nothing of the cluster `%s`. It stays as it is." % (
                               SECOND, hosts.record["clusterID"])}], hosts.calls[-1].notes)
        self.assertEqual("absent", hosts.read().name)
        done = hosts.effects()
        self.assertIn("It has `/etc/bootwright/storage-cluster.json` of another cluster",
                      self.fails("safety.foreign", hosts.create))
        there = [line for line in done if line.startswith("ceph-02")]
        self.assertEqual((mark, [], done), ((hosts.folder / file).read_text(), there, hosts.effects()))
        self.assertEqual([], [str(path) for path in hosts.folder.glob("*/etc/sudoers.d/*")])
        self.assertEqual({""}, {path.read_text() for path in hosts.folder.glob("*/home/*/.ssh/authorized_keys")})

    def test_a_key_that_fips_does_not_allow(self):
        # Proves: CEPH-7
        """`validate` does not see the type of a key that comes from outside."""
        hosts = self.hosts(given.with_fips(given.small(given.platform())))
        hosts.secrets["login"] = {"ssh-privatekey": given.text("old"), "ssh-publickey": given.text("old.pub")}
        self.assertIn("does not allow the `ed25519` key `login`", self.fails("ceph.invalid", hosts.create))
        self.assertEqual(([], {}), (hosts.effects(), hosts.record))

    def test_an_image_that_needs_md5(self):
        # Proves: CEPH-208
        """FIPS mode forbids MD5. So the manager would fail with the first certificate that it looks at."""
        def only(name, **options):
            """With FIPS, and this service with these options, beside those that a cluster must have."""
            objects = given.with_fips(given.platform())
            config = objects["StorageCluster/ceph"]["spec"]["config"]
            service = next(one for one in config["services"] if given.name(one) == name)
            service["spec"] = {**service.get("spec", {}), **options}
            config["services"] = [one for one in config["services"] if one["service_type"] in ("mon", "mgr", "osd")]
            config["services"].append(service)
            return objects

        def check(case):
            objects, needs, refused, asked = case
            hosts = self.hosts(objects)
            hosts.world.faults["needs-md5"] = needs
            call, found = hosts.call("create", {}), None
            call.vendor = main.COMMUNITY
            try:
                main.prepare(call)
            except Failure as failure:
                found = failure.code, "TLS (ValueError: [digital envelope routines] unsupported)." in failure.message
            return (("ceph.invalid", True) if refused else None, asked), (
                found, any("python3" in line for line in hosts.said("podman")))
        self.together(check, [
            (only("mgmt-gateway"), True, True, True), (only("ingress.rgw.s3"), True, True, True),
            (only("mgmt-gateway"), False, False, True), (only("mgmt-gateway"), "nowhere", False, True),
            (only("ingress.rgw.s3", ssl=False), True, False, False), (only("mds.files"), True, False, False),
            (given.small(given.platform()), True, False, False)])

    def test_a_password_that_the_dashboard_refuses(self):
        # Proves: CEPH-166
        """`validate` does not see it either."""
        hosts = self.hosts()
        hosts.secrets["admin"] = {"username": "admin", "password": "1234567"}
        self.assertIn("The password in the Secret `admin` has fewer than 8", self.fails("ceph.invalid", hosts.create))
        self.assertEqual(([], {}), (hosts.effects(), hosts.record))

    def test_a_disk_that_is_not_the_declared_one(self):
        # Proves: CEPH-28, CEPH-37, SAFETY-6
        links = "/dev/disk/by-id/wwn-0x5000000000"

        def leads_to_a_partition(hosts):
            partition("ceph-03", "sdb1")(hosts)
            (hosts.folder / ("ceph-03" + links + "03b003")).unlink()
            (hosts.folder / ("ceph-03" + links + "03b003")).symlink_to("../../sdb1")
        self.check("safety.identity", [
            write("ceph-01/sys/class/block/sdb/size", "8388607\n"), leads_to_a_partition,
            lambda hosts: (hosts.folder / ("ceph-01" + NVME)).unlink(),
            lambda hosts: hosts.serial_number("ceph-02", "sdb", "OTHER"),
            write("ceph-02/sys/class/net/eno2/address", "02:00:00:00:07:07\n")], [
            "`%s`: It is not what its Machine declares: `%s01b001` has 4294966784 bytes and not 4294967296; "
            "`%s` does not open: No such file or directory." % (FIRST, links, NVME),
            "`%s`: It is not what its Machine declares: it has the MAC addresses 02:00:00:00:02:01, "
            "02:00:00:00:07:07 and not 02:00:00:00:02:01, 02:00:00:00:02:02; "
            "`%s02b002` has the serial number `OTHER` and not `DATA-2b`." % (SECOND, links),
            "`%s`: It is not what its Machine declares: `%s03b003` leads to `sdb1`, and this is no whole disk." % (
                THIRD, links)])

    def test_a_disk_that_is_not_blank(self):
        # Proves: CEPH-28, CEPH-39, DISKS-5
        def used(hosts):
            filled("ceph-01", "nvme0n1")(hosts)
            (hosts.folder / "ceph-01/dev/nvme0n1").write_bytes(b"\0" * (8 << 20))

        def unreadable(hosts):
            (hosts.folder / "ceph-03/bin/wipefs").unlink()
            write("ceph-03/bin/wipefs", "#!/bin/sh\nexit 1\n")(hosts)
            (hosts.folder / "ceph-03/bin/wipefs").chmod(0o755)
        disk = "`/dev/disk/by-id/wwn-0x5000000000%s` "
        self.check("safety.disk-not-empty", [
            partition("ceph-01", "sdb1", FILES), used, filled("ceph-02"), unreadable], [
            "`%s`: It has disks that are not blank: " % FIRST + disk % "01b001" + "holds the signature `ext2`; "
            + "`%s` is used by `dm-1`." % NVME,
            "`%s`: It has disks that are not blank: " % SECOND + disk % "02b002"
            + "holds the signature `LVM2_member`.",
            "`%s`: It has disks that are not blank: " % THIRD + disk % "03b003" + "cannot be read."])
        # Nothing is on this one, but the system uses it.
        numbers = "ceph-02/sys/dev/block/" + MOUNTED.strip()
        self.check("safety.disk-not-empty", [
            write("ceph-02/sys/class/block/sdb/dev", MOUNTED),
            lambda hosts: (hosts.folder / numbers).symlink_to("../../class/block/sdb")], [
            "`%s`: It has disks that are not blank: " % SECOND + disk % "02b002" + "is mounted or swap (`sdb`)."])

    def overwritten(self, number):
        """The input with `onInstall: overwrite` for each data disk of a member."""
        objects = given.small(given.platform())
        for disk in objects["Machine/ceph-%02d" % number]["spec"]["hardware"]["dataDisks"]:
            disk["onInstall"] = "overwrite"
        return objects

    def test_a_disk_that_may_be_cleared(self):
        # Proves: CEPH-39, CEPH-178, CEPH-188
        """The same member has a kernel that starts a container only with the cgroup manager `cgroupfs`."""
        hosts = self.hosts(self.overwritten(2))
        filled("ceph-02", cluster_fsid=OTHER)(hosts)
        fault("needs-cgroupfs@ceph-02")(hosts)
        hosts.create()
        self.assertEqual("present", hosts.read().name)
        done = hosts.effects()
        self.assertLess(done.index("keep disks"), done.index("ceph-02: zap sdb"))
        self.assertLess(done.index("ceph-02: zap sdb"), done.index("ceph-01: orch apply osd.data-1"))
        files = [hosts.folder / name / "etc/containers/containers.conf.d/90-ceph-cluster.conf" for name in (
            "ceph-01", "ceph-02", "ceph-03")]
        self.assertEqual([False, True, False], ["cgroupfs" in file.read_text() for file in files])

        def encrypted(hosts):
            """LVM shows only the device over the encryption of the disk `sda`."""
            (hosts.folder / "ceph-01/dev/dm-7").write_bytes(bytes(1 << 20))
            (hosts.folder / "ceph-01/sys/class/block/dm-7/slaves/sda").mkdir(parents=True)
            filled("ceph-01", "dm-7")(hosts)

        def check(case):
            reason, changes = case
            hosts = self.hosts(self.overwritten(1))
            for change in changes:
                change(hosts)
            message = self.fails("safety.disk-not-empty", hosts.create)
            cleared = [line for line in hosts.effects() if "zap" in line]
            return (reason, []), (reason if reason in message else message, cleared)
        shares = "1b001` shares a volume group with `sda`"
        cases = [("1b001` is mounted or swap (`dm-1`)", [
                     filled("ceph-01"), write("ceph-01/sys/class/block/dm-1/dev", MOUNTED)]),
                 # An old system had one volume group over partitions of two disks.
                 (shares, [change for name in ("sdb1", "sda3") for change in (
                     partition("ceph-01", name), filled("ceph-01", name))]),
                 (shares, [filled("ceph-01"), encrypted])]
        self.together(check, cases)

    def test_a_disk_that_changes_its_name(self):
        # Proves: DISKS-15, SAFETY-6
        """The disk of the system and the one to clear change their names whenever no program holds them open."""
        hosts = self.hosts(self.overwritten(2))
        filled("ceph-02")(hosts)
        hosts.disk("ceph-02", "ROOT-ceph-02").write_bytes(FILES)
        fault("disks-swap@ceph-02", ["sda", "sdb"])(hosts)
        hosts.create()
        self.assertEqual("present", hosts.read().name)
        hosts.remove()
        self.assertEqual("absent", hosts.read().name)
        self.assertGreater(hosts.world.state["swaps"], 20)
        self.assertEqual(FILES, hosts.disk("ceph-02", "ROOT-ceph-02").read_bytes())
        self.assertEqual(b"", hosts.disk("ceph-02", "DATA-2b").read_bytes().strip(b"\0"))

    def test_an_interruption_leaves_a_file_as_it_was(self):
        # Proves: CEPH-179
        """The account can exist already, with the keys of others."""
        with tempfile.TemporaryDirectory() as folder, mock.patch("os.replace", side_effect=InterruptedError):
            file = pathlib.Path(folder, "authorized_keys")
            file.write_text("the key of others")
            self.assertRaises(InterruptedError, member.write, str(file), "all keys")
            self.assertEqual("the key of others", file.read_text())

    def test_the_log_folder_leads_nowhere_else(self):
        # Proves: CEPH-207
        """A test has only one account, so the call for the owner must do."""
        with tempfile.TemporaryDirectory() as folder, mock.patch.object(member.os, "fchown") as owner:
            logs, other = pathlib.Path(folder, "ceph"), pathlib.Path(folder, "of-others")
            log = logs / "cephadm.log"
            other.mkdir(0o755)
            (other / "file").touch(0o644)
            with mock.patch.multiple(member, LOGS=str(logs), LOG=str(log)):
                member.close_logs()
                self.assertEqual([(0, 0)] * 2, [one.args[1:] for one in owner.call_args_list])
                log.unlink()
                log.symlink_to(other / "file")
                self.assertIn("`%s` is a link" % log, self.fails("ceph.host", member.close_logs))
                log.unlink()
                # A pipe without a reader is refused at once, and one with a reader too.
                os.mkfifo(log)
                late = threading.Timer(10, os.open, (log, os.O_RDONLY | os.O_NONBLOCK))
                late.start()
                self.assertIn("does not open", self.fails("ceph.host", member.close_logs))
                self.assertTrue(late.is_alive())
                late.cancel()
                reader = os.open(log, os.O_RDONLY | os.O_NONBLOCK)
                self.assertIn("does not open", self.fails("ceph.host", member.close_logs))
                os.close(reader)
                log.unlink()
                logs.rmdir()
                logs.symlink_to(other)
                self.assertIn("`%s` is a link" % logs, self.fails("ceph.host", member.close_logs))
            self.assertEqual([0o755, 0o644], [path.stat().st_mode & 0o777 for path in (other, other / "file")])

    def test_the_way_to_packages_and_images(self):
        # Proves: CEPH-29, CEPH-42, NETWORKS-42, TRUST-58
        """The vendor is behind a proxy that opens TLS. An own source of packages is reached directly."""
        own = {"url": "https://mirror.internal.example.com/ceph", "keyURL": "https://mirror.internal.example.com/key",
               "trustBundleRef": "authority"}

        def files(source):
            objects = given.small(given.platform())
            objects["Proxy/way"]["spec"]["trustBundleRef"] = "opener"
            objects["StorageCluster/ceph"]["spec"]["config"].update(source)
            authorities = {"authority": {"ca.crt": "AUTHORITY"}, "opener": {"ca.crt": "OPENER"}}
            etc = self.refused("ceph.host", [lambda hosts: hosts.secrets.update(authorities), fault(
                "no-login@ceph-03")], [], objects).folder / "ceph-02/etc"
            trust = (etc / "yum.repos.d/ceph-cluster.pem").read_text()
            # podman and every other program in Go trusts all files of this folder.
            self.assertFalse((etc / "pki/tls/certs").exists())
            registry = (etc / "containers/certs.d/registry.example.com:5000/ceph-cluster.crt").read_text()
            lines = (etc / "yum.repos.d/ceph-cluster.repo").read_text().splitlines()
            return lines[2:4] + lines[-2:-1], trust, registry
        vendor, place = files({}), "https://download.ceph.com/"
        lines = ["baseurl=%srpm-20.2.1/el9/noarch" % place, "gpgkey=%skeys/release.asc" % place,
                 "proxy=http://proxy.example.com:3128"]
        self.assertEqual((lines, given.text("ca.crt") + "OPENER\n", "AUTHORITY\nOPENER\n"), vendor)
        lines = ["baseurl=" + own["url"], "gpgkey=" + own["keyURL"], "proxy="]
        self.assertEqual((lines, "AUTHORITY\n", "AUTHORITY\nOPENER\n"), files({"packageRepository": own}))

    def test_a_member_that_cannot_be_prepared(self):
        # Proves: CEPH-29, CEPH-41, CEPH-168, CEPH-178, CEPH-179
        def newer(hosts):
            with hosts.world as world:
                world.hosts["ceph-02"]["packages"]["cephadm"] = "20.3.0-0.el9"

        def login(hosts):
            with hosts.world as world:
                world.state["login"][1] = "another"

        def image(hosts):
            with hosts.world as world:
                world.state["registry"].popitem()
        first = [
            ("ceph.host", [fault("no-package@ceph-01"), newer, fault("no-container@ceph-03")], [
                "`%s`: `dnf` ended with exit code 1: Error: Unable to find a match: cephadm-20.2.1-0.el9" % FIRST,
                "`%s`: `dnf` would lower the version of a package." % SECOND,
                "`%s`: No container of the Ceph image runs: Error: OCI runtime error" % THIRD]),
            ("ceph.host", [fault("dnf-skips@ceph-02"), newer], [
                "`%s`: The package `cephadm` is 20.3.0-0.el9 and not 20.2.1-0.el9." % SECOND]),
            ("ceph.host", [fault("firewall-forgets@ceph-03")], [
                "`%s`: firewalld does not have the rule `rule port port=\"29443\"" % THIRD]),
            ("ceph.registry", [login], ["`%s`: " % FIRST, "invalid username/password"]),
            ("ceph.registry", [image], ["`%s`: " % FIRST, "nginx:v1: reading manifest: manifest unknown"]),
            ("ceph.registry", [fault("other-content@ceph-03", "f" * 64)], [
                "`%s` got another content of `registry.example.com:5000/mirror/ceph/ceph:v20.2.1` than" % THIRD]),
            ("ceph.host", [fault("no-login@ceph-03")], [
                "`%s` cannot log in as `ceph-admin`: `%s`: " % (FIRST, THIRD), "Permission denied (publickey)."]),
            # `sshd` offers no key that nobody can read, whatever other pairs are there.
            ("ceph.host", [write("ceph-02/etc/ssh/ssh_host_ecdsa_key", "damaged")], [
                "`%s` cannot log in as `ceph-admin`: `%s`: Host key verification failed." % (FIRST, SECOND)])]
        self.together(lambda one: (True, bool(self.refused(*one).record["clusterID"])), first)


if __name__ == "__main__":
    unittest.main()
