"""The program that runs in the installer, on a machine of files: `wipefs`, `mkswap` and `ssh-keygen` are the real ones.

Proves: RHEL-9, RHEL-56, RHEL-57, RHEL-62, RHEL-63, RHEL-64, RHEL-65, RHEL-66, RHEL-68, RHEL-70, RHEL-71
Proves: RHEL-72, RHEL-75, RHEL-76, RHEL-77, OS-10, OS-14, OS-30, OS-43, OS-74, OS-88, OS-90, OS-100, DISKS-1
Proves: DISKS-2, DISKS-3, DISKS-4, DISKS-5, DISKS-6, DISKS-7, DISKS-8, DISKS-9, DISKS-10, DISKS-12, DISKS-14
Proves: DISKS-15, DISKS-16, SAFETY-6, SAFETY-17, SAFETY-84, MACHINES-100
"""

import contextlib
import fnmatch
import functools
import io
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time
import types
import unittest
import unittest.mock
import urllib.parse

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import HERE, MACS, MIB, UUID, Machine, Server, key, made

ROOT = {"wwn": "0x5000000000000001", "serialNumber": "ROOT1", "sizeBytes": 64 * MIB, "onInstall": "overwrite"}
DATA = {"serialNumber": "DATA1", "sizeBytes": 32 * MIB, "onInstall": "requireBlank"}
OWNER = "0123456789abcdef/Machine/store-01"
PRIVATE = {"organization": "Example_Org", "activation-key": "key-9f3a", "recovery": "correct-horse-battery"}
TEMPLATE = pathlib.Path("/usr/share/lorax/templates.d/99-generic/runtime-cleanup.tmpl")


class Answers(dict):
    """The statuses of the artifact server. `when` holds what happens elsewhere right before the answer to a name: a list
    has something for each request of it."""

    def __init__(self, when):
        super().__init__()
        self.when = when

    def get(self, name, default=None):
        for act in self.when.get(name, [])[:1]:
            self.when[name].pop(0)
            if act:
                act()
        return super().get(name, default)


class Case(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        self.machine = Machine(self.folder / "machine")
        (self.folder / "served").mkdir()
        self.server = Server(self, self.folder / "served")
        for name, text in {**PRIVATE, "identity": (made() / "host").read_text()}.items():
            (self.folder / "served" / name).write_text(text)
        old = {name: os.environ.get(name) for name in ("PATH", "FAKE")}
        self.addCleanup(lambda: [os.environ.pop(name) if value is None else os.environ.__setitem__(name, value) for name, value in old.items()])
        os.environ.update(PATH=str(self.machine.folder / "bin") + ":" + old["PATH"], FAKE=str(self.machine.folder))
        authority = (made() / "tls.crt").read_text()
        self.data = {
            "fqdn": "store-01.example.com", "virtual": False, "uuid": UUID, "nics": [{"name": name, "macAddress": mac} for name, mac in MACS.items()],
            "network": {"address": "192.0.2.10", "prefix": 24, "gateway": "192.0.2.1", "dns": ["192.0.2.53"],
                        "ports": list(MACS),
                        "bond": {"name": "bond0", "options": {"mode": "active-backup", "miimon": 100}}, "vlan": {"name": "bond0.20", "id": 20}},
            "baseURL": self.server.url, "authority": authority, "files": ["activation-key", "identity", "organization", "recovery"],
            "hostKey": key("host"), "rootDisk": dict(ROOT), "dataDisks": [], "encryption": {"fips": True},
            "satellite": {"hostname": "localhost:%d" % self.server.http.server_port, "proxy": "", "authority": authority},
            "release": "9", "language": "en_US.UTF-8", "formats": "pt_BR.UTF-8", "owner": OWNER, "end": int(time.time()) + 7200}

    def start(self, part="pre", **changes):
        """Runs one part like the Kickstart does, and gives the exit code."""
        if part == "pre":  # a start of the machine: `/run` is empty
            shutil.rmtree(self.machine.folder / "run", ignore_errors=True)
        self.data.update(changes)
        self.module = self.machine.installer()
        self.machine.write("run/bootwright/data.json", json.dumps(self.data))
        self.said = io.StringIO()
        with contextlib.redirect_stderr(self.said):
            return self.module.main(part)

    def made(self, name):
        file = self.machine.folder / "run/bootwright" / name
        return file.read_text() if file.exists() else None

    def stops(self, code, *texts, **changes):
        """The installer refuses: no disk line, no write on any disk, no private file asked for, and it says why."""
        def written():
            return {file.name: (file.stat().st_mtime_ns, file.stat().st_blocks) for file in (self.machine.folder / "dev").iterdir()
                    if re.match("sd|nvme|vd", file.name)}
        before = written()
        self.assertEqual(1, self.start(**changes))
        self.assertTrue(self.machine.held.pop(), "the installer goes on")
        self.assertIsNone(self.made("disk.ks"), "the installer could have written")
        self.assertEqual(before, written(), "a disk was written")
        stage, members = self.server.reports()[-1]
        self.assertEqual(("stopped", code), (stage, members.get("code")), members)
        for text in texts:
            self.assertIn(text, members["message"])
        self.assertIn(members["message"], (self.machine.folder / "dev/console").read_text())
        return [found for name, found in self.server.reports() if name == "disk"]

    def mark(self, part, **mark):
        """An installed file system with an owner mark on a partition of a disk."""
        self.machine.write("mounts/%s/bootwright-owner.json" % part, json.dumps(mark))

    def asked(self, name):
        return ["/%s/%s" % (self.server.path, name) in self.server.requests].count(True)


class Good(Case):
    def test_order_and_result(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"], partitions=("sda1",))
        self.machine.sign("sda1")
        self.machine.disk("sdb", "DATA1", size=32 * MIB, links=("ata-DATA1",))
        self.machine.disk("sdc", "OTHER", size=32 * MIB, links=("ata-OTHER",))
        self.machine.sign("sdc")
        self.assertEqual(0, self.start(dataDisks=[DATA]), self.said.getvalue())
        order = [request.split("?")[0].split("/", 2)[2] for request in self.server.requests]
        self.assertEqual(["report/started", "report/proved", "recovery", "organization", "activation-key", "status", "activation-key"], order)
        self.assertEqual({"serialNumber": "ROOT1", "wwn": ROOT["wwn"], "sizeBytes": 64 * MIB}, dict(self.server.reports())["proved"])
        self.assertEqual("ignoredisk --only-use=disk/by-id/wwn-0x5000000000000001\n"
                         "clearpart --all --initlabel --drives=disk/by-id/wwn-0x5000000000000001\n", self.made("disk.ks"))
        self.assertEqual('autopart --type=lvm --nohome --encrypted --luks-version=luks2 --pbkdf=pbkdf2 --passphrase="correct-horse-battery"\n',
                         self.made("partitions.ks"))
        satellite = self.data["satellite"]["hostname"]
        self.assertEqual('rhsm --organization="Example_Org" --activation-key="key-9f3a" --server-hostname="not-satellite:%s" '
                         '--rhsm-baseurl="https://%s/pulp/content"\n' % (satellite, satellite), self.made("rhsm.ks"))
        self.assertEqual({"server.prefix": "/rhsm", "server.port": "443", "server.insecure": "0",
                          "rhsm.repo_ca_cert": "/etc/rhsm/ca/satellite-ca.pem"}, self.module.rhsm)
        self.assertEqual("9\n", (self.machine.folder / "etc/dnf/vars/releasever").read_text())
        for name in ("rhsm.ks", "partitions.ks", "disk.ks"):
            self.assertEqual(0o600, (self.machine.folder / "run/bootwright" / name).stat().st_mode & 0o777)
        self.assertEqual(["swap"], self.machine.signed("sdc"))

    def test_proxy(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        os.environ["https_proxy"] = "http://127.0.0.1:1"  # nobody declared it
        self.addCleanup(os.environ.pop, "https_proxy")
        self.assertEqual(0, self.start(), self.said.getvalue())
        self.stops("rhel.fetch", "Satellite", satellite={**self.data["satellite"], "proxy": "http://127.0.0.1:1"})
        self.assertIn(' --proxy="http://127.0.0.1:1"\n', self.made("rhsm.ks"))

    def test_network(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.start()
        folder = self.machine.folder / "run/profiles"
        texts = {file.name[len("install-"):-len(".nmconnection")]: file.read_text() for file in folder.iterdir()}
        self.assertEqual({"eno1", "eno2", "bond0", "bond0.20"}, set(texts))
        self.assertIn("mac-address=02:00:00:00:00:01", texts["eno1"])
        self.assertNotIn("interface-name", texts["eno1"])
        self.assertIn("[bond]\nmode=active-backup\nmiimon=100\n", texts["bond0"])
        self.assertIn("[ipv4]\nmethod=disabled", texts["bond0"])
        self.assertIn("address1=192.0.2.10/24,192.0.2.1\ndns=192.0.2.53;\n", texts["bond0.20"])
        self.assertIn("id=20\nparent=" + self.module.identifier("bond0"), texts["bond0.20"])
        self.assertIn("master=" + self.module.identifier("bond0"), texts["eno2"])
        ups = self.machine.calls("nmcli")
        self.assertIn("connection load", ups[0])
        self.assertEqual([self.module.identifier("bond0"), self.module.identifier("bond0.20")], [line.split()[-1] for line in ups[1:]])

    def test_later_parts(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.assertEqual(0, self.start())
        self.assertEqual(0, self.start("pre-install"))
        self.assertIsNone(self.made("rhsm.ks"))
        self.assertIsNone(self.made("partitions.ks"))
        self.assertEqual([{"bootwright-owner.json": json.dumps({"owner": OWNER}) + "\n"}], self.machine.settled)
        system, sda = self.machine.folder / "system", str(self.machine.folder / "dev/sda")
        self.machine.write("findmnt", "/dev/mapper/rhel-root")
        self.machine.write("lsblk", "/dev/mapper/rhel-root lvm xfs\n/dev/mapper/luks-1 crypt LVM2_member\n%s3 part crypto_LUKS\n%s disk " % (sda, sda))
        for name in ("root/anaconda-ks.cfg", "root/original-ks.cfg"):
            (system / name).write_text("secret")
        self.assertEqual(0, self.start("post"), self.said.getvalue())
        self.assertEqual(["started", "proved", "installing", "configuring", "finished"], [stage for stage, _ in self.server.reports()])
        self.assertEqual([], list((system / "root").iterdir()))
        self.assertEqual((made() / "host").read_text(), (system / "etc/ssh/ssh_host_ecdsa_key").read_text())
        self.assertEqual(0o600, (system / "etc/ssh/ssh_host_ecdsa_key").stat().st_mode & 0o777)
        shown = subprocess.run(["/usr/bin/ssh-keygen", "-y", "-f", str(system / "etc/ssh/ssh_host_ecdsa_key")], check=True, capture_output=True, text=True).stdout
        self.assertEqual(shown.split()[:2], (system / "etc/ssh/ssh_host_ecdsa_key.pub").read_text().split())
        self.assertEqual(0o644, (system / "etc/ssh/ssh_host_ecdsa_key.pub").stat().st_mode & 0o777)
        # It gives both files the label of the system, so it comes after them.
        self.assertEqual("restorecon -RF /etc/ssh ", self.machine.calls("ssh-keygen", "restorecon")[-1][:24])
        self.assertIn("PasswordAuthentication no\n", (system / "etc/ssh/sshd_config.d/00-lifecycle.conf").read_text())
        self.assertEqual("lifecycle ALL=(ALL) NOPASSWD: ALL\n", (system / "etc/sudoers.d/lifecycle").read_text())
        self.assertEqual(self.data["satellite"]["authority"], (system / "etc/rhsm/ca/satellite-ca.pem").read_text())
        self.assertIn("LANG=en_US.UTF-8\nLC_TIME=pt_BR.UTF-8\n", (system / "etc/locale.conf").read_text())
        clevis = self.machine.calls("clevis", "cryptsetup", "dracut")
        self.assertEqual(["clevis luks bind", "clevis luks list", "clevis luks pass", "cryptsetup open --test-passphrase", "dracut -f --regenerate-all"],
                         [" ".join(line.split()[:3]) for line in clevis])
        self.assertNotIn("correct-horse", "".join(self.machine.calls("clevis", "cryptsetup", "nmcli", "systemctl", "ssh-keygen")))
        # The same medium starts once more. It finds the system that it installed, also with `onInstall: overwrite`.
        self.assertEqual({"owner": OWNER, "installed": key("host")}, json.loads(self.machine.settled[-1]["bootwright-owner.json"]))
        self.machine.write("mounts/sda2/bootwright-owner.json", self.machine.settled[-1]["bootwright-owner.json"])
        self.machine.write("sys/class/block/sda/sda2/partition", "2")
        (self.machine.folder / "sys/class/block/sda/sda2/holders").mkdir()
        for declared in (ROOT, {**ROOT, "onInstall": "requireBlank"}, {"discover": {}, "onInstall": "requireBlank"}):
            self.server.requests.clear()
            self.stops("rhel.installer", "already installed", rootDisk=declared)
            self.assertNotIn("proved", dict(self.server.reports()))

    def test_boot_that_is_no_file_system(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.assertEqual(0, self.start())
        self.machine.write("proc/self/mountinfo", "22 1 0:21 / / rw - overlay overlay rw")
        self.assertEqual(1, self.start("pre-install"))
        self.assertIn("`/boot`", self.server.reports()[-1][1]["message"])
        self.assertEqual([], self.machine.settled)


class Refusals(Case):
    def test_another_machine(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("safety.identity", UUID, "4c4c4544-0000", uuid="4c4c4544-0000-3510-8054-b7c04f4d3332")
        self.assertEqual(0, sum(self.asked(name) for name in [*PRIVATE, "identity"]))
        self.assertEqual([], [stage for stage, _ in self.server.reports() if stage == "log"])

    def test_one_port_more(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.nic("eno3", "02:00:00:00:00:03")
        self.stops("safety.identity", "02:00:00:00:00:03")

    def test_one_port_less(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("safety.identity", nics=self.data["nics"] + [{"name": "eno3", "macAddress": "02:00:00:00:00:03"}])

    def test_ports_that_do_not_count(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.nic("usb0", "02:00:00:00:00:99", driver="cdc_ether")
        self.machine.nic("ib0", "80:00:02:08:fe:80:00:00:00:00:00:00:00:02:c9:03:00:00:00:01", driver="mlx5_core", kind=32)
        self.machine.nic("eno1v0", "02:00:00:00:00:98", driver="iavf", of="eno1")
        self.machine.write("sys/class/net/bond0/address", MACS["eno1"])
        self.machine.write("sys/class/net/eno2/address", MACS["eno1"])
        self.machine.write("sys/class/net/eno2/bonding_slave/perm_hwaddr", MACS["eno2"])
        self.assertEqual(0, self.start(), self.said.getvalue())

    def test_wrong_name(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("rhel.nic-name", "02:00:00:00:00:02 is `eno2` and not `ens5`",
                   nics=[self.data["nics"][0], {"name": "ens5", "macAddress": MACS["eno2"]}],
                   network={**self.data["network"], "ports": ["eno1", "ens5"]})

    def test_no_tpm(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.write("sys/class/tpm/tpm0/tpm_version_major", "1")
        self.stops("rhel.no-tpm")

    def test_named_root(self):
        cases = {
            "size": dict(size=65 * MIB), "serial": dict(serial="ROOT2"), "wwn": dict(wwn="0x5000000000000002"),
            "usb": dict(bus="pci0000:00/0000:00:14.0/usb2/2-1/host5"), "network": dict(bus="platform/host7/session3/target7:0:0")}
        for name, change in cases.items():
            with self.subTest(name):
                self.setUp()
                self.machine.disk("sda", **{"serial": "ROOT1", "wwn": ROOT["wwn"], **change})
                disks = self.stops("safety.identity")
                self.assertEqual("sda", disks[0]["name"])
        for name in ("removable", "ro"):
            with self.subTest(name):
                self.setUp()
                self.machine.disk("sda", "ROOT1", ROOT["wwn"])
                self.machine.write("sys/class/block/sda/" + name, "1")
                self.stops("safety.identity", "removable" if name == "removable" else "read-only")

    def test_nvme(self):
        for wwn in ("eui.0025385b01", "uuid.6f9619ff-8b86-4011-b42d-00c04fc964ff"):
            for of_linux in (wwn, ""):  # from the kernel, or only from the name of the link
                with self.subTest(wwn, of_linux=of_linux):
                    self.setUp()
                    self.machine.disk("nvme0n1", "ROOT1", of_linux, links=("nvme-" + wwn,))
                    self.assertEqual(0, self.start(rootDisk={**ROOT, "wwn": wwn}), self.said.getvalue())
                    self.assertEqual(wwn, dict(self.server.reports())["proved"]["wwn"])

    def test_two_disks_with_one_identity(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "ROOT1", ROOT["wwn"], links=("scsi-second",))
        disks = self.stops("safety.identity", "2 disks")
        self.assertEqual(["fits", "fits"], [disk["reason"] for disk in disks])

    def test_foreign_data_on_the_root_disk(self):
        for place in ("sda", "sda1"):
            with self.subTest(place):
                self.setUp()
                self.machine.disk("sda", "ROOT1", ROOT["wwn"], partitions=("sda1",))
                self.machine.sign(place)
                disks = self.stops("safety.disk-not-empty", "ROOT1", "swap", rootDisk={**ROOT, "onInstall": "requireBlank"})
                self.assertEqual("ROOT1", disks[0]["serialNumber"])

    def test_a_disk_in_use_or_unreadable(self):
        for name in ("holder", "mounted", "swap", "unreadable"):
            with self.subTest(name):
                self.setUp()
                self.machine.disk("sda", "ROOT1", ROOT["wwn"], partitions=("sda1",))
                if name == "holder":
                    (self.machine.folder / "sys/class/block/sda1/holders/dm-0").mkdir()
                elif name == "mounted":
                    self.machine.write("proc/self/mountinfo", "30 1 8:1 / /mnt rw - xfs /dev/sda1 rw")
                elif name == "swap":
                    self.machine.write("proc/swaps", "Filename\n/dev/sda1 partition 1 0 -2")
                else:
                    (self.machine.folder / "bin/wipefs").symlink_to(self.machine.folder / "tools")
                    self.machine.write("fail/wipefs", "")
                self.stops("safety.disk-not-empty", rootDisk={**ROOT, "onInstall": "requireBlank"})

    def test_data_disk_with_foreign_data(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "DATA1", size=32 * MIB)
        self.machine.disk("sdc", "DATA2", size=32 * MIB)
        self.machine.sign("sdb")
        self.machine.sign("sdc")
        # The second one may be cleared. Nothing happens to it, because the first one stops the install.
        self.stops("safety.disk-not-empty", "DATA1", dataDisks=[{**DATA, "serialNumber": "DATA2", "onInstall": "overwrite"}, DATA])
        self.assertEqual(["swap"], self.machine.signed("sdc"))

    def test_data_disk_that_is_not_there(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("safety.identity", "DATA1", dataDisks=[DATA])

    def test_root_disk_among_the_data_disks(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("safety.identity", dataDisks=[{"serialNumber": "ROOT1", "sizeBytes": 64 * MIB, "onInstall": "overwrite"}])

    def test_no_answer_to_proved(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.server.answers["report/proved"] = 404
        self.stops("rhel.fetch", "`proved`")
        self.assertEqual(0, self.asked("recovery"))

    def test_the_publication_is_gone(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.server.answers.update({"report/started": 404, "report/stopped": 404})
        self.assertEqual(1, self.start())
        self.assertIsNone(self.made("disk.ks"))
        self.assertIn("with 404", (self.machine.folder / "dev/console").read_text())

    def test_another_authority(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        other = tempfile.mkdtemp(dir=self.folder)
        os.system("openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj /CN=other -keyout %s/k -out %s/c 2>/dev/null" % (other, other))
        self.assertEqual(1, self.start(authority=pathlib.Path(other, "c").read_text()))
        self.assertEqual([], self.server.requests)
        self.assertIn("certificate", (self.machine.folder / "dev/console").read_text())

    def test_no_private_file(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.server.answers["activation-key"] = 404
        self.stops("rhel.fetch", "`activation-key`")

    def test_no_satellite(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "DATA1", size=32 * MIB)
        self.machine.sign("sdb")
        self.stops("rhel.fetch", "localhost:1", dataDisks=[{**DATA, "onInstall": "overwrite"}],
                   satellite={**self.data["satellite"], "hostname": "localhost:1"})

    def test_one_disk_named_twice(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "DATA1", "0x5000000000000009", size=32 * MIB)
        self.stops("safety.identity", "same disk", dataDisks=[DATA, {"wwn": "0x5000000000000009", "sizeBytes": 32 * MIB, "onInstall": "overwrite"}])

    def test_an_error_that_nobody_foresaw(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.stops("rhel.installer", "KeyError", release=None, language=None, dataDisks=[{"serialNumber": "ROOT1"}])


class Discover(Case):
    def setUp(self):
        super().setUp()
        self.data["rootDisk"] = {"discover": {"maxSizeBytes": 64 * MIB}, "onInstall": "requireBlank"}

    def disks(self):
        self.machine.disk("nvme0n1", "SMALL1", "eui.0025385b01", links=("nvme-eui.0025385b01", "nvme-EXAMPLE_SMALL1"))
        self.machine.disk("nvme1n1", "LARGE1", "eui.0025385b02", size=128 * MIB, links=("nvme-eui.0025385b02",))
        self.machine.disk("sda", "OLD1", size=32 * MIB)
        self.machine.sign("sda")

    def test_the_one_that_fits(self):
        self.disks()
        self.assertEqual(0, self.start(), self.said.getvalue())
        self.assertIn("--only-use=disk/by-id/nvme-eui.0025385b01\n", self.made("disk.ks"))
        self.assertEqual({"serialNumber": "SMALL1", "wwn": "eui.0025385b01", "sizeBytes": 64 * MIB}, dict(self.server.reports())["proved"])

    def test_two_fit(self):
        self.disks()
        self.machine.disk("sdb", "SMALL2", size=32 * MIB)
        self.machine.disk("sdc", "DATA1", size=32 * MIB)
        found = {disk["serialNumber"]: disk["reason"] for disk in self.stops("safety.identity", "2 fit", dataDisks=[DATA])}
        self.assertEqual({"SMALL1": "fits, but not alone", "SMALL2": "fits, but not alone", "LARGE1": "too large",
                          "OLD1": "holds the signature `swap` (sda)", "DATA1": "one of `dataDisks`"}, found)

    def test_no_bounds(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.assertEqual(0, self.start(rootDisk={"discover": {}, "onInstall": "requireBlank"}), self.said.getvalue())
        self.assertIn("wwn-0x5000000000000001\n", self.made("disk.ks"))

    def test_the_disk_of_an_earlier_try(self):
        self.disks()
        self.machine.disk("sdb", "SMALL2", size=32 * MIB, links=("ata-SMALL2",), partitions=("sdb1", "sdb2"))
        self.machine.sign("sdb")
        self.mark("sdb2", owner=OWNER)
        self.assertEqual(0, self.start(), self.said.getvalue())  # a blank one fits too
        self.assertEqual("SMALL2", dict(self.server.reports())["proved"]["serialNumber"])
        # A disk that does not fit stays as it is, also with the mark.
        self.server.requests.clear()
        self.assertEqual(0, self.start(rootDisk={"discover": {"minSizeBytes": 64 * MIB, "maxSizeBytes": 64 * MIB}}), self.said.getvalue())
        self.assertEqual("SMALL1", dict(self.server.reports())["proved"]["serialNumber"])
        self.machine.disk("sdd", "SMALL3", size=32 * MIB, partitions=("sdd1",))
        self.mark("sdd1", owner=OWNER)
        found = self.stops("safety.identity", "2 hold the mark", rootDisk={"discover": {"maxSizeBytes": 64 * MIB}})
        self.assertEqual({"SMALL1": "blank", "SMALL2": "fits, but not alone", "SMALL3": "fits, but not alone", "LARGE1": "too large",
                          "OLD1": "holds the signature `swap` (sda)"}, {disk["serialNumber"]: disk["reason"] for disk in found})

    def test_a_mark_of_others(self):
        self.machine.disk("sdb", "SMALL2", size=32 * MIB, partitions=("sdb1",))
        self.machine.sign("sdb1")
        self.mark("sdb1", owner="fedcba9876543210/Machine/store-01")
        self.stops("safety.identity", "and none does.")

    def test_what_is_no_disk(self):
        self.disks()
        for name in ("dm-0", "loop0", "sr0", "nvme0c0n1", "vda"):
            self.machine.disk(name, "X", links=("dm-name-" + name,))
        self.machine.disk("nvme2n1", "HIDDEN1", "eui.0025385b03")
        self.machine.write("sys/class/block/nvme2n1/hidden", "1")
        self.machine.disk("sdb", size=32 * MIB)  # no serial number and no WWN
        self.assertEqual(0, self.start(), self.said.getvalue())

    def test_a_virtual_machine(self):
        self.machine.disk("vda", size=64 * MIB, links=("virtio-disk0",))
        self.machine.disk("vdb", size=32 * MIB)
        virtual = dict(virtual=True, uuid="", encryption=None, rootDisk={"sizeBytes": 64 * MIB})
        self.assertEqual(0, self.start(**virtual), self.said.getvalue())
        self.assertIn("--only-use=disk/by-id/virtio-disk0\n", self.made("disk.ks"))
        self.assertEqual("autopart --type=lvm --nohome\n", self.made("partitions.ks"))
        self.machine.sign("vda")
        self.stops("safety.identity", "and none does.")


class Marks(Case):
    """Only the disk itself says that an earlier try wrote it (DISKS-14)."""

    def setUp(self):
        super().setUp()
        self.machine.disk("sda", "ROOT1", ROOT["wwn"], partitions=("sda1", "sda2"))
        self.data["rootDisk"] = {**ROOT, "onInstall": "requireBlank"}

    def test_ours(self):
        self.machine.sign("sda2")
        self.mark("sda2", owner=OWNER)
        self.assertEqual(0, self.start(), self.said.getvalue())
        looks = self.machine.calls("mount")
        self.assertTrue(looks and all(line.startswith("mount -o ro,norecovery ") for line in looks), looks)

    def test_not_ours(self):
        self.machine.sign("sda2")
        for owner in ("fedcba9876543210/Machine/store-01", "0123456789abcdef/Machine/store-02", None):
            with self.subTest(owner):
                self.mark("sda2", owner=owner)
                self.stops("safety.disk-not-empty")
        for text in ("{", "[]", "", json.dumps(OWNER)):
            with self.subTest(text):
                self.machine.write("mounts/sda2/bootwright-owner.json", text)
                self.stops("safety.disk-not-empty")

    def test_a_finished_system(self):
        """`create` took the owner out of the mark. The record is lost, so only the disk says what it holds (DISKS-16)."""
        from lib import installer, system
        self.machine.sign("sda2")
        self.mark("sda2", owner=OWNER, installed=key("host"))
        marks = [unittest.mock.patch.object(module, "MARK", str(self.machine.folder / path))
                 for module, path in ((installer, "mounts/sda2/bootwright-owner.json"), (system, "etc/owner.json"))]
        mark, owner, flushed = self.machine.folder / "mounts/sda2/bootwright-owner.json", self.machine.folder / "etc/owner.json", []
        fsync = unittest.mock.patch.object(system.os, "fsync", lambda _: flushed.append((json.loads(mark.read_text()), owner.exists())))
        with marks[0], marks[1], fsync:
            system.finish(OWNER, key("host"))
        self.assertEqual([({"installed": key("host")}, False)], flushed)
        self.assertEqual({"owner": OWNER}, json.loads(owner.read_text()))
        self.stops("rhel.installer", "already installed", rootDisk={**ROOT, "onInstall": "overwrite"})  # the same medium
        self.stops("safety.disk-not-empty", hostKey=key("other"), rootDisk={**ROOT, "onInstall": "requireBlank"})
        self.stops("safety.identity", "and none does.", rootDisk={"discover": {}, "onInstall": "requireBlank"})

    def test_a_try_that_wrote_nothing(self):
        """It ends after its report `proved`. Others use the disk before the next one."""
        satellite = self.data["satellite"]
        self.stops("rhel.fetch", satellite={**satellite, "hostname": "localhost:1"})
        self.assertIn("proved", dict(self.server.reports()))
        self.machine.sign("sda1")
        self.stops("safety.disk-not-empty", satellite=satellite)


class End(Case):
    """How long the medium is good (OS-100)."""

    def setUp(self):
        super().setUp()
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "DATA1", size=32 * MIB)
        self.machine.sign("sdb")
        self.data["dataDisks"] = [{**DATA, "onInstall": "overwrite"}]

    def test_the_server_says_the_time(self):
        self.server.date = "Fri, 01 Jan 2100 12:00:00 GMT"
        self.stops("os.medium-expired", "2100-01-01T12:00:00Z")
        # The clock of this machine is years after the end, and that of the server before it.
        self.server.date = "Thu, 01 Jan 2015 12:00:00 GMT"
        self.assertEqual(0, self.start(end=1420113660), self.said.getvalue())

    def test_no_time(self):
        for date in ("yesterday", "1420113660"):
            with self.subTest(date):
                self.server.date = date
                self.stops("rhel.fetch", "gives no date")

    def test_the_files_are_gone(self):
        """The command that waited for this install ended while it asked the Satellite."""
        self.server.answers = Answers({"activation-key": [None, lambda: self.server.answers.update({"activation-key": 404})]})
        self.stops("rhel.fetch", "404", "`activation-key`")
        self.assertEqual(2, sum(request.endswith("/activation-key") for request in self.server.requests))

    def test_a_virtual_machine_has_no_end(self):
        self.machine.disk("vda", size=128 * MIB, links=("virtio-disk0",))
        self.server.date = "Fri, 01 Jan 2100 12:00:00 GMT"
        self.assertEqual(0, self.start(end=None, virtual=True, uuid="", dataDisks=[], rootDisk={"sizeBytes": 128 * MIB}), self.said.getvalue())


class Small(Case):
    """The places to clear, small enough for disks that are files."""

    def start(self, part="pre", **changes):
        load = self.machine.installer

        def small():
            module = load()
            module.LABEL, module.GIB, module.COPIES = 2 * MIB, 8 * MIB, (1, 10)
            self.change(module)
            return module
        with unittest.mock.patch.object(self.machine, "installer", small):
            return super().start(part, **changes)

    def change(self, module):
        pass


class Names(Small):
    """A disk gets another name between the proof and the first write (DISKS-15)."""

    def setUp(self):
        super().setUp()
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        for name, serial in (("sdb", "DATA1"), ("sdc", "FOREIGN"), ("sdd", "DATA2")):
            self.machine.disk(name, serial, size=32 * MIB, links=("ata-" + serial,))
            with open(self.machine.folder / "dev" / name, "r+b") as stream:
                stream.write(serial.encode() * 1000)
        self.data["dataDisks"] = [{**DATA, "serialNumber": serial, "onInstall": "overwrite"} for serial in ("DATA2", "DATA1")]
        self.disks = {serial: self.machine.folder / "dev" / name for name, serial in (("sdb", "DATA1"), ("sdc", "FOREIGN"), ("sdd", "DATA2"))}

    def swap(self):
        """`sdb` and `sdc` leave the bus for a moment, and come back in the other order."""
        blocks, dev = self.machine.folder / "sys/class/block", self.machine.folder / "dev"
        for place in (blocks, dev):
            (place / "sdb").rename(place / "other")
            (place / "sdc").rename(place / "sdb")
            (place / "other").rename(place / "sdc")
        for link, name in (("ata-DATA1", "sdc"), ("ata-FOREIGN", "sdb")):
            (dev / "disk/by-id" / link).unlink()
            (dev / "disk/by-id" / link).symlink_to("../../" + name)
        self.disks.update(DATA1=dev / "sdc", FOREIGN=dev / "sdb")

    def nothing_written(self):
        self.assertIsNone(self.made("disk.ks"))
        for serial, path in self.disks.items():
            self.assertEqual(serial.encode() * 1000, path.read_bytes()[:len(serial) * 1000], serial)

    def test_before_the_disks_are_opened(self):
        for moment in ("report/proved", "activation-key"):
            with self.subTest(moment):
                self.setUp()
                self.server.answers = Answers({moment: [self.swap]})
                self.assertEqual(1, self.start())
                self.assertEqual("safety.identity", self.server.reports()[-1][1]["code"])
                self.nothing_written()

    def test_after_the_disks_are_opened(self):
        def change(module):
            real, first = module.name_behind, [1]

            def name_behind(stream):
                if first:
                    first.clear()
                    self.swap()
                return real(stream)
            module.name_behind = name_behind
        self.change = change
        self.assertEqual(1, self.start())
        self.assertEqual("safety.identity", self.server.reports()[-1][1]["code"])
        self.nothing_written()

    def test_another_size(self):
        """What Linux says about the name is still the old size. The open disk says the real one."""
        def change(module):
            module.describe = functools.lru_cache(maxsize=None)(module.describe)
        self.change = change
        self.server.answers = Answers({"activation-key": [lambda: os.truncate(self.disks["DATA1"], 16 * MIB)]})
        self.assertEqual(1, self.start())
        self.assertEqual("safety.identity", self.server.reports()[-1][1]["code"])
        self.nothing_written()

    def test_a_disk_that_went_away(self):
        gone = self.disks.pop("DATA1")
        self.server.answers = Answers({"activation-key": [gone.unlink]})
        self.assertEqual(1, self.start())
        self.assertEqual("stopped", self.server.reports()[-1][0])
        self.nothing_written()

    def test_open_until_the_last_write(self):
        seen = []

        def change(module):
            real = module.clear

            def clear(disk, stream):
                real(disk, stream)
                links = [os.path.realpath(os.path.join("/proc/self/fd", name)) for name in os.listdir("/proc/self/fd")]
                seen.append({name for name in ("sdb", "sdc", "sdd") if str(self.machine.folder / "dev" / name) in links})
            module.clear = clear
        self.change = change
        self.assertEqual(0, self.start(), self.said.getvalue())
        self.assertEqual([{"sdb", "sdd"}] * 2, seen)
        self.assertEqual({b"\0"}, {self.disks[serial].read_bytes()[:1] for serial in ("DATA1", "DATA2")})
        self.assertEqual(b"FOREIGN", self.disks["FOREIGN"].read_bytes()[:7])

    @unittest.skipUnless(list(pathlib.Path("/sys/class/block").glob("*")), "this machine has no block device")
    def test_the_name_that_linux_gives(self):
        from lib import installer
        names = [name for name in os.listdir("/sys/class/block") if os.path.exists("/dev/" + name)]
        for name in names[:20]:
            with unittest.mock.patch.object(installer.os, "fstat", lambda _, name=name: os.stat("/dev/" + name)):
                self.assertEqual(name, installer.name_behind(types.SimpleNamespace(fileno=lambda: 0)))


class Clear(Small):
    def setUp(self):
        super().setUp()
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.machine.disk("sdb", "DATA1", size=32 * MIB, partitions=("sdb1",))
        self.machine.sign("sdb")
        self.data["dataDisks"] = [{**DATA, "onInstall": "overwrite"}]
        (self.machine.folder / "sys/devices/holders").mkdir()

    def test_labels_and_their_copies(self):
        disk = self.machine.folder / "dev/sdb"
        with open(disk, "r+b") as stream:
            for place in (0, 5 * MIB, 8 * MIB, 31 * MIB):
                stream.seek(place)
                stream.write(b"bluestore block device")
        self.machine.sign("sdb")
        self.assertEqual(0, self.start(), self.said.getvalue())
        content = disk.read_bytes()
        self.assertEqual([5 * MIB], [found.start() for found in re.finditer(b"bluestore", content)])
        self.assertEqual([], self.machine.signed("sdb"))
        self.assertIsNotNone(self.made("disk.ks"))

    def test_old_volumes_go_first(self):
        holders = self.machine.folder / "sys/class/block/sdb/holders"
        (holders / "dm-3").mkdir()
        self.machine.write("sys/class/block/dm-3/dm/name", "old-osd")
        (self.machine.folder / "sys/class/block/dm-3/holders").mkdir()
        self.machine.write("dm/old-osd", "dm-3")
        self.machine.write("open/old-osd", "")
        self.assertEqual(1, self.start())
        self.assertEqual("safety.disk-not-empty", self.server.reports()[-1][1]["code"])
        self.assertIsNone(self.made("disk.ks"))
        self.assertEqual(["swap"], self.machine.signed("sdb"))
        (self.machine.folder / "open/old-osd").unlink()
        self.assertEqual(0, self.start(), self.said.getvalue())
        self.assertEqual([], self.machine.signed("sdb"))


class Failures(Case):
    """What `%onerror` and a failed `%post` say."""

    def proved(self):
        self.machine.disk("sda", "ROOT1", ROOT["wwn"])
        self.assertEqual(0, self.start(), self.said.getvalue())
        self.server.requests.clear()

    def test_package_that_is_missing(self):
        self.proved()
        self.machine.write("tmp/anaconda.log", "\n".join(["12:00:00,000 INF core: line %d %s" % (number, "é%" * 60) for number in range(300)] + [
            "12:00:01,000 DBG rhsm: activation key: something", "12:00:01,000 DBG x: Example_Org is there",
            "12:00:02,000 ERR payload: No match for argument: no-such-package"]))
        self.machine.write("tmp/packaging.log", "key-9f3a\ncorrect-horse-battery\nfine")
        self.assertEqual(1, self.start("on-error"))
        reports = self.server.reports()
        self.assertEqual("stopped", reports[-1][0])
        self.assertEqual("rhel.installer", reports[-1][1]["code"])
        self.assertIn("no-such-package", reports[-1][1]["message"])
        logs = [members for stage, members in reports if stage == "log"]
        self.assertTrue(1 < len(logs) <= 20)
        self.assertEqual({"anaconda.log", "packaging.log"}, {members["file"] for members in logs})
        self.assertIn("no-such-package", [members for members in logs if members["file"] == "anaconda.log"][-1]["text"])
        everything = json.dumps(reports)
        for value in PRIVATE.values():
            self.assertNotIn(value, everything)
        for request in self.server.requests:
            query = request.partition("?")[2]
            self.assertLessEqual(len(query), 6000)
            self.assertRegex(query, r"\A(%[0-9A-F]{2}|[A-Za-z0-9._~-])*\Z")

    # Proves: RHEL-68, OS-90, SECRETS-1
    def test_known_uuid(self):
        """The logs of a real installer. `anaconda.log` has only the end of the answer of the Satellite."""
        sentence = "The DMI UUID of this host (%s) matches other registered hosts: former.example.com"
        for answer, code in ((sentence % UUID, "rhel.already-registered"), ("O UUID DMI deste host (%s) já existe: former.example.com" % UUID, "rhel.already-registered"),
                             (sentence % UUID.replace("4c4c4544", "00000000"), "rhel.installer")):
            with self.subTest(answer):
                self.setUp()
                self.proved()
                self.machine.write("var/log/rhsm/rhsm.log", """\
2026-12-25 12:09:03,340 [DEBUG] rhsm-service:2313:MainThread @connection.py:1190 - Making request: POST /rhsm/consumers?owner=Example_Org&activation_keys=key-9f3a
2026-12-25 12:09:03,388 [DEBUG] rhsm-service:2313:MainThread @connection.py:1224 - Response: status=422, request="POST /rhsm/consumers?owner=Example_Org&activation_keys=key-9f3a"
2026-12-25 12:09:03,388 [ERROR] rhsm-service:2313:MainThread @util.py:72 - HTTP error (422 - Unprocessable Entity): Validation failed: %s
Traceback (most recent call last):
  File "/usr/lib64/python3.9/site-packages/rhsmlib/dbus/util.py", line 70, in dbus_handle_exceptions
    return func(*args, **kwargs)
rhsm.connection.RestlibException: HTTP error (422 - Unprocessable Entity): Validation failed: %s""" % (answer, answer))
                self.machine.write("tmp/anaconda.log", """\
12:09:04,150 CRT exception: Traceback (most recent call last):

  File "/usr/lib64/python3.9/site-packages/pyanaconda/ui/lib/subscription.py", line 297, in register_and_subscribe
    task_proxy.Finish()

pyanaconda.modules.common.errors.subscription.RegistrationError: former.example.com

12:09:05,455 INF core.util: Running kickstart %%onerror script(s)""")
                self.start("on-error")
                reports = self.server.reports()
                self.assertEqual(code, reports[-1][1]["code"])
                self.assertIn(UUID if code != "rhel.installer" else "RegistrationError: former.example.com", reports[-1][1]["message"])
                self.assertEqual({"anaconda.log"}, {members["file"] for stage, members in reports if stage == "log"})
                shown = json.dumps(reports) + self.said.getvalue() + (self.machine.folder / "dev/console").read_text()
                for text in (*PRIVATE.values(), "owner=", "activation_keys"):
                    self.assertNotIn(text, shown)

    # Proves: OS-90, RHEL-72
    def test_a_refused_registration(self):
        """The logs of a real installer with a wrong activation key. The sentence of the Satellite names the key."""
        refused = "refused the registration with HTTP %s."
        failure = "12:36:33,635 CRT exception: Traceback (most recent call last):\n\n  File \"x.py\", line 297, in register\n\n" \
                  "pyanaconda.modules.common.errors.subscription.RegistrationError: %s"
        for status, sentence, log, start in (
                ("404 - Not Found", "Couldn't find activation key 'key-9f3a'", failure, refused % 404 + " Check the organization and the activation key.\n(left out"),
                ("500 - Internal Server Error", "key-9f3a", failure, refused % 500 + "\nanaconda.log: "),
                ("404 - Not Found", "of another request", "12:36:33,635 ERR payload: No match for argument: chrony", "The installer stopped.\nanaconda.log: payload: No match")):
            with self.subTest(status + log):
                self.setUp()
                self.proved()
                self.machine.write("var/log/rhsm/rhsm.log", """\
2026-12-25 12:36:32,854 [DEBUG] rhsm-service:2302:MainThread @connection.py:1224 - Response: status=%s, request="POST /rhsm/consumers?owner=Example_Org&activation_keys=key-9f3a"
2026-12-25 12:36:32,855 [ERROR] rhsm-service:2302:MainThread @util.py:72 - HTTP error (%s): %s""" % (status[:3], status, sentence))
                self.machine.write("tmp/anaconda.log", log % sentence if "%s" in log else log)
                self.start("on-error")
                reports = self.server.reports()
                self.assertEqual("rhel.installer", reports[-1][1]["code"])
                said = reports[-1][1]["message"].replace("The Satellite `%s` " % self.data["satellite"]["hostname"], "")
                self.assertEqual(start, said[:len(start)])
                shown = json.dumps(reports) + self.said.getvalue() + (self.machine.folder / "dev/console").read_text()
                for text in (*PRIVATE.values(), "owner=", "activation_keys"):
                    self.assertNotIn(text, shown)

    # Proves: OS-90, RHEL-72
    def test_the_reason_of_the_installer(self):
        """The logs of a real installer whose package source could not be read."""
        self.proved()
        self.machine.write("tmp/anaconda.log", """12:00:00,000 ERR payload.manager: No base repo configured
12:00:01,000 ERR ui.tui.hubs.summary: CmdlineError: The following mandatory spokes are not completed:
Installation source
12:00:02,000 ERR ui.tui: 
======= Screen stack =======
12:00:03,000 CRT exception: Traceback (most recent call last):

  File "/usr/lib/python3.9/site-packages/simpleline/render/screen_scheduler.py", line 251, in _process_screen
    top_screen.ui_screen.get_input_with_error_check(top_screen.args)

pyanaconda.errors.CmdlineError: The following mandatory spokes are not completed:
Installation source
Software selection

12:00:04,000 INF core.util: Running kickstart %%onerror script(s)""")
        medium = """\
11:52:43,440 ERR packaging: Got HTTP 404 Error when downloading [.]treeinfo files
11:52:43,440 WRN packaging: Install tree metadata can't be loaded!
11:52:43,483 WRN dnf: Errors during downloading metadata for repository 'anaconda':
  - Curl error (37): Couldn't read a file:// file for file:///run/install/sources/mount-0000-cdrom/repodata/repomd.xml
11:52:43,484 ERR packaging: base repo (CDROM/file:///run/install/sources/mount-0000-cdrom) not valid -- removing it
11:52:43,484 ERR packaging: reason for repo removal: Failed to download metadata for repo 'anaconda': Cannot download repomd.xml: Cannot download repodata/repomd.xml: All mirrors were tried
"""
        self.machine.write("tmp/packaging.log", medium + """\
11:52:45,119 DBG dnf: error: Status code: 404 for https://satellite.example.com/pulp/content/Example_Org/a/repodata/repomd.xml (IP: 192.0.2.6)
11:52:45,126 WRN dnf: Errors during downloading metadata for repository 'rhel-9-for-x86_64-baseos-rpms':
  - Status code: 404 for https://satellite.example.com/pulp/content/Example_Org/a/repodata/repomd.xml (IP: 192.0.2.6)
11:52:45,134 INF packaging: _sync_metadata: addon repo error: Failed to download metadata for repo 'rhel-9-for-x86_64-baseos-rpms': Cannot download repomd.xml
11:52:45,134 INF packaging: Disabled 'rhel-9-for-x86_64-baseos-rpms'""")
        self.machine.write("tmp/storage.log", "INFO:blivet:failed to call /org/freedesktop/UDisks2/Manager: GDBus.Error:org.freedesktop.UDisks2.Error: none")
        self.start("on-error")
        self.assertEqual("""The installer stopped.
anaconda.log: pyanaconda.errors.CmdlineError: The following mandatory spokes are not completed:
Installation source
Software selection
packaging.log: dnf: Errors during downloading metadata for repository 'rhel-9-for-x86_64-baseos-rpms':
  - Status code: 404 for https://satellite.example.com/pulp/content/(secret)/a/repodata/repomd.xml (IP: 192.0.2.6)""", self.server.reports()[-1][1]["message"])
        self.assertIn("org.freedesktop.UDisks2", [members["text"] for stage, members in self.server.reports() if stage == "log"][-1])
        self.machine.write("tmp/anaconda.log", "12:00:00,000 INF core: fine")
        self.machine.write("tmp/packaging.log", medium)  # as after every good install
        (self.machine.folder / "run/bootwright/told").unlink()
        (self.machine.folder / "run/bootwright/stopped").unlink()
        self.start("on-error")
        self.assertEqual("The installer stopped, and its logs name no error.", self.server.reports()[-1][1]["message"])

    # Proves: OS-90, RHEL-72
    def test_a_line_that_is_too_long(self):
        """Wherever a secret stands in a long line, no part of it gets out, and the lines beside it do."""
        for length in (490, 590, 1985, 5990):
            with self.subTest(length):
                self.setUp()
                self.proved()
                line = "x" * length + "correct-horse-battery" + "y" * 3000
                self.machine.write("tmp/anaconda.log", "12:00:00,000 INF core: before\n12:00:01,000 INF core: %s\n12:00:02,000 ERR payload: %s\nafter" % (line, line))
                self.start("on-error")
                reports = self.server.reports()
                self.assertEqual("The installer stopped.\n(left out: this line can name a secret)\nafter", reports[-1][1]["message"])
                self.assertIn("before\n(left out", next(members["text"] for stage, members in reports if stage == "log"))
                for part in ("correct", "battery", "xxxx", "yyyy"):
                    self.assertNotIn(part, json.dumps(reports) + self.said.getvalue())

    # Proves: OS-90
    def test_a_program_that_repeats_its_input(self):
        module = self.machine.installer()
        for given, script, said in (("correct-horse-battery\n", "echo before >&2; sed 's/^/bad key: /' >&2; exit 3", "(left out: this line can name a secret)"),
                                    ("correct-horse-battery", "echo 'no TPM found' >&2; exit 3", "no TPM found"),
                                    (None, "echo 'no such device' >&2; exit 3", "no such device")):
            with self.subTest(said), self.assertRaises(module.Stop) as caught:
                module.run("sh", "-c", script, input=given)
            self.assertTrue(caught.exception.message.endswith(" ended with exit code 3: " + said), caught.exception.message)
            self.assertNotIn("correct", caught.exception.message)

    # Proves: OS-90, RHEL-70
    def test_a_report_that_is_too_long(self):
        module = self.machine.installer()
        members = {"code": "rhel.installer", "message": "x" * 5980 + "correct-horse-battery"}
        self.assertEqual({"code": "rhel.installer", "message": "(left out: too long for a report)"},
                         json.loads(urllib.parse.unquote(module.encode(members))))

    # Proves: OS-2, OS-74
    def test_a_stop_is_for_good(self):
        """No script returns after a stop. The reason comes again on the console, and to a server that did not take it."""
        self.machine.disk("sda", "ROOT2")
        self.server.answers["report/stopped"] = 503
        self.assertEqual(1, self.start())
        console, shown = self.machine.folder / "dev/console", []

        def sleep(seconds):
            self.assertEqual(self.module.HOLD, seconds)
            shown.append(console.read_text())
            console.write_text("I/O error, dev sr0")
            self.server.answers.clear()
            if len(shown) == 4:
                raise KeyboardInterrupt
        with unittest.mock.patch.object(self.module.time, "sleep", sleep), self.assertRaises(KeyboardInterrupt), \
                contextlib.redirect_stderr(io.StringIO()):
            self.module.really_hold(self.data, self.module.Stop("safety.identity", self.machine.held[0]))
        self.assertEqual(1, len(set(shown)))
        self.assertIn("safety.identity", shown[0])
        self.assertEqual(["stopped"] * 2, [stage for stage, _ in self.server.reports() if stage == "stopped"])

    def test_the_reason_is_said_once(self):
        self.machine.disk("sda", "ROOT2")
        self.stops("safety.identity")
        self.server.requests.clear()
        self.start("on-error")
        self.assertEqual([], self.server.requests)

    def test_a_reason_that_did_not_arrive(self):
        self.machine.disk("sda", "ROOT2")
        self.server.answers["report/stopped"] = 503
        self.start()
        self.server.answers.clear()
        self.server.requests.clear()
        self.start("on-error")
        self.assertEqual(["stopped"], [stage for stage, _ in self.server.reports()])
        self.assertEqual("safety.identity", self.server.reports()[0][1]["code"])

    def test_no_secret_before_the_proof(self):
        self.machine.write("tmp/anaconda.log", "12:00:02,000 ERR x: broken")
        self.start("on-error")
        self.assertEqual(["stopped"], [stage for stage, _ in self.server.reports()])
        self.assertEqual(1, len(self.server.requests))

    def test_post_that_fails(self):
        sda = str(self.machine.folder / "dev/sda")
        rows = "/dev/mapper/rhel-root lvm xfs\n%s3 part crypto_LUKS\n%s disk " % (sda, sda)
        for name in ("clevis", "cryptsetup", "dracut", "restorecon", "another disk", "not encrypted", "another key"):
            with self.subTest(name):
                self.setUp()
                self.proved()
                sda = str(self.machine.folder / "dev/sda")
                rows = "/dev/mapper/rhel-root lvm xfs\n%s3 part crypto_LUKS\n%s disk " % (sda, sda)
                self.machine.write("findmnt", "/dev/mapper/rhel-root")
                self.machine.write("lsblk", {"another disk": rows.replace("sda", "sdb"), "not encrypted": rows.replace("crypto_LUKS", "")}.get(name, rows))
                if name == "another key":
                    (self.folder / "served/identity").write_text((made() / "other").read_text())
                elif " " not in name:
                    self.machine.write("fail/" + name, "")
                self.assertEqual(1, self.start("post"))
                stages = [stage for stage, _ in self.server.reports()]
                self.assertEqual("stopped", stages[-1])
                self.assertNotIn("finished", stages)
                self.assertEqual(name != "restorecon", not (self.machine.folder / "system/etc/ssh/ssh_host_ecdsa_key.pub").exists())


class Text(unittest.TestCase):
    source = (HERE.parent / "lib/installer.py").read_text()

    def test_no_line_ends_the_script(self):
        self.assertEqual([], [line for line in self.source.splitlines() if line.startswith("%") or line == "END_OF_PROGRAM"])

    def test_only_the_standard_library(self):
        found = set(re.findall(r"^\s*(?:import|from) ([a-z_]+)", self.source, re.M)) - {"dasbus"}
        self.assertLessEqual(found, set(sys.stdlib_module_names) if hasattr(sys, "stdlib_module_names") else found)

    @unittest.skipUnless(TEMPLATE.exists(), "lorax is not installed, so nobody knows what the installer lacks")
    def test_programs_of_the_installer(self):
        used = {name for name, line in re.findall(r"\brun\(\"([a-z-]+)\"(.*)", self.source) if "inside=True" not in line}
        self.assertIn("wipefs", used)
        lines = TEMPLATE.read_text().replace("\\\n", " ").splitlines()
        removed = [line.split()[2:] for line in lines if line.startswith("removefrom")]
        kept = " ".join(word for words in removed if words[:1] == ["--allbut"] for word in words[1:])
        kept = {name for braces in re.findall(r"\{([^}]*)\}", kept) for name in braces.split(",")} | set(re.findall(r"[a-z]+(?=\s|$)", kept))
        gone = {word for words in removed if words[:1] != ["--allbut"] for word in words
                if not word.endswith("/*")}  # a whole package, such as `usbutils`
        for name in used:
            self.assertFalse([word for word in gone if fnmatch.fnmatch("/usr/bin/" + name, word)], name)
        # Of these packages the image keeps only what it lists.
        self.assertLessEqual(used & {"blockdev", "findmnt", "lsblk", "mount", "umount", "wipefs"}, kept)

    def test_the_registration_service(self):
        stored, asked = {}, []

        class Config:
            def SetAll(self, values, locale):
                stored.update(values)

            def Get(self, name, locale):
                return types.SimpleNamespace(unpack=lambda: stored[name])

        class Bus:
            def get_proxy(self, service, path, interface_name=None):
                asked.append((service, path, interface_name))
                return Config()
        fakes = {"dasbus": types.ModuleType("dasbus"), "dasbus.connection": types.ModuleType("dasbus.connection"),
                 "dasbus.typing": types.ModuleType("dasbus.typing")}
        fakes["dasbus.connection"].SystemMessageBus = Bus
        fakes["dasbus.typing"].Str, fakes["dasbus.typing"].get_variant = str, lambda kind, value: value
        with unittest.mock.patch.dict(sys.modules, fakes):
            from lib import installer
            installer.set_rhsm({"server.insecure": "0"})
        self.assertEqual({"server.insecure": "0"}, stored)
        self.assertEqual("com.redhat.RHSM1.Config", asked[0][2])


if __name__ == "__main__":
    unittest.main()
