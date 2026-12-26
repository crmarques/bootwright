"""A person who follows the runbook gets the same medium as `media`, and the same system as `create`.

Proves: RHEL-82, RUNBOOK-7, RUNBOOK-12, RUNBOOK-13, RUNBOOK-14, RUNBOOK-37, RUNBOOK-38, RUNBOOK-40, RUNBOOK-43
"""

import copy
import hashlib
import json
import os
import pathlib
import re
import shutil
import stat
import subprocess
import sys
import time
import unittest
import urllib.parse
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from running import ROOT, Case as System
from support import MACS, MIB, SECRETS, UUID, call_for, key, machine, made, objects

from MachineOS import main
from bootwright import ssh, testing
from lib import installer, kickstart, system
from lib.declared import machine_os, ssh_sources, time_servers

PATH = "0123456789abcdef"
# What the tests replace on the host of the person. `HERE` is their folder.
PROGRAMS = {
    "ssh": "",  # that of `running`
    "unshare": '#!/bin/bash\nexec /usr/bin/unshare --map-root-user "$@"\n',
    "mkksiso": """#!/bin/bash
echo "$*" >> HERE/medium
[ ! -e HERE/broken ] || { echo 'No space left on device' >&2; exit 1; }
cp "$2" HERE/ks.cfg
[ -d "$TMPDIR" ] && [ ! -e "${@: -1}" ] && cat "$2" > "${@: -1}"
"""}
# What `running` does not have, on the machine. `sudo` drops the variables of the connection, and stays as a process.
MACHINE = {
    "sudo": r"""
while [ "$1" != -- ]; do shift; done; shift
env -u SSH_CONNECTION "$@"
""",
    "systemd-run": r"""
unit=
while [ "$1" != -- ] && [ "$1" != systemctl ]; do case $1 in --unit) unit=$2; shift ;; esac; shift; done
[ "$1" != -- ] || shift
[ -n "$unit" ] || exec "$@"
[ ! -e "$FAKE/units/$unit" ] || { echo "Unit $unit was already loaded" >&2; exit 1; }
echo "in $unit: $*" >> "$FAKE/calls"
cat /proc/sys/kernel/random/uuid > "$FAKE/invocation"
if "$@" > "$FAKE/journal" 2>&1; then echo running > "$FAKE/units/$unit"; else echo failed > "$FAKE/units/$unit"; fi
""",
    "systemctl": r"""
for name; do :; done
state=inactive file=disabled
unit=$FAKE/units/$name
! grep -qx "${name%.service}" "$FAKE/active" || state=active
! grep -qx "$name" "$FAKE/enabled" || file=enabled
case "$1 $2" in
"show --property=SubState") cat "$unit" 2>/dev/null || echo dead
    ! grep -q running "$unit" 2>/dev/null || echo exited > "$unit" ;;
"show --property=InvocationID") cat "$FAKE/invocation" ;;
"show --property=UnitFileState") echo $file ;;
"show --property=ActiveState") echo $state ;;
"show --property=UnitFileState,ActiveState") printf 'ActiveState=%s\nUnitFileState=%s\n' $state $file ;;
enable*) echo "systemctl $*" >> "$FAKE/calls"; shift; for one; do grep -qx "$one" "$FAKE/enabled" || echo "$one" >> "$FAKE/enabled"; done ;;
disable*) echo "systemctl $*" >> "$FAKE/calls"; sed -i "/^$2\$/d" "$FAKE/enabled" ;;
stop*) grep -q exited "$unit" && rm "$unit" ;;
reset-failed*) grep -q failed "$unit" && rm "$unit" ;;
reboot*) echo systemctl reboot >> "$FAKE/calls"; cp /proc/sys/kernel/random/uuid "$FAKE/boot-id"; printf '1\n2\n' > "$FAKE/down" ;;
esac
""",
    "journalctl": r"""
! grep -qx "${4#_SYSTEMD_INVOCATION_ID=}" "$FAKE/invocation" || cat "$FAKE/journal"
""",
    "rpm": r"""
code=0
for one; do case $one in
--*) ;;
*) if grep -qxF "$one" "$FAKE/packages"; then echo "$one-1-1.x86_64"; else echo "no package provides $one"; code=1; fi ;;
esac; done
exit $code
""",
    "timedatectl": r"""
readlink /etc/localtime | sed 's#.*/zoneinfo/##'
"""}


def entry(stage, path=PATH, **members):
    """A line of the access log, as SERVICES-81 says."""
    query = urllib.parse.quote(json.dumps(members, ensure_ascii=False), safe="") if members else ""
    return json.dumps({"time": time.strftime("%Y-%m-%dT%H:%M:%S+00:00", time.gmtime()), "client": "192.0.2.10", "method": "GET",
                       "path": "/%s/%s" % (path, stage), "query": query, "range": "", "status": "204", "bytes": "0"})


PROVED = entry("report/proved", **ROOT)
LOG = [entry("install.iso"), "no JSON", "5", entry("report/stopped", code="rhel.installer", message="an earlier start"),
       entry("report/started"), entry("report/stopped", path="another", code="x.y", message="of another machine"), PROVED,
       entry("report/installing"), entry("report/finished")]


class Case(System):
    def setUp(self):
        super().setUp()
        self.host = self.folder.parent / "person"
        self.host.mkdir()
        for name, text in {**PROGRAMS, "ssh": (self.folder / "ssh").read_text()}.items():
            self.program(self.host / name, text.replace("HERE", str(self.host)))
        for name, text in MACHINE.items():
            (self.folder / "rhel" / name).unlink(missing_ok=True)
            self.program(self.folder / "rhel" / name, "#!/bin/sh\n" + text.replace("$FAKE", str(self.folder)))
        self.machine.write("sys/class/net/bonding_masters", "bond0")  # a file between the folders of the ports
        self.machine.write("packages", "\n".join(kickstart.packages(machine_os(self.call), time_servers(self.call, machine_os(self.call)))))
        for name, target in (("stdin", "/proc/self/fd/0"), ("fd", "/proc/self/fd")):
            (self.folder / "dev" / name).symlink_to(target)
        self.image = self.host / "boot image.iso"
        self.image.write_bytes(b"the image of the vendor")
        self.log_file = self.host / "access.log"
        self.log_file.write_text("\n".join(LOG) + "\n")

    def program(self, path, text):
        path.write_text(text)
        path.chmod(0o755)

    def input(self, spec=None, **changes):
        found = objects(image={"file": str(self.image), "sha256": hashlib.sha256(self.image.read_bytes()).hexdigest()}, **changes)
        secrets = copy.deepcopy(SECRETS)
        secrets["satellite-ca"]["ca.crt"] = (made() / "tls.crt").read_text()
        secrets["login"]["ssh-publickey"] = key("other") + ' "somebody"@example.com\n'
        return {"object": {"kind": "Machine", "metadata": {"name": "store-01"}, "spec": spec or machine(),
                           "facts": {"name": "store-01", "fqdn": "store-01.example.com", "address": "192.0.2.10"}},
                "objects": found, "secrets": secrets}

    def book(self, about=None, operations=("media", "wait", "create", "read"), spec=None, limit=2):
        """With `create` alone, the variables of the pages before it have their values already."""
        about = about or self.input(spec)
        macs = [nic["macAddress"] for nic in about["objects"]["BareMetalHost/host-01"]["spec"]["nics"]]
        book = testing.Runbook(programs=self.host, visible=("onInstall", "extension", "type"), machines={
            "store-01": "lifecycle@192.0.2.10 22 LOGIN_SSH_PRIVATEKEY STORE_01_HOST_KEY", "controller": "local"})
        record = {"nativeID": UUID.upper(), "macAddresses": [mac.lower() for mac in macs]}
        if "media" not in operations:
            book.values.update(STORE_01_HOST_KEY=key("host"), STORE_01_ROOT_DISK=json.dumps(ROOT))
            record.update(hostKey="${STORE_01_HOST_KEY}", rootDisk="${STORE_01_ROOT_DISK}")
        inputs = {
            "media": {**record, "folder": "${WORK}/media/store-01", "baseURL": "https://192.0.2.9:8443/" + PATH,
                      "trustBundle": (made() / "tls.crt").read_text()},
            "wait": {"path": PATH, "accessLog": str(self.log_file)}, "create": {}, "read": {}}
        for operation in operations:
            given = {**inputs[operation], **({"hostKey": record["hostKey"]} if operation in ("create", "read") else {})}
            answer = book.ask(main.runbook, operation, "Machine/store-01", record=record, inputs=given, **about)
            record.update((name, value) for name, value in answer.get("outputs", {}).items() if name != "media")
        # What does not succeed at once here never does.
        book.blocks = [(title, re.sub(r"\bretry \d+", "retry %d" % limit, run), *more) for title, run, *more in book.blocks]
        return book

    def follow(self, book, **how):
        failed = book.follow(**how)
        for _, text in book.printed:
            for secret in ("Example_Org", "key-9f3a", "correct-horse-battery", "PRIVATE KEY"):
                self.assertNotIn(secret, text)
        return failed

    def stops(self, title, *texts, book=None, blocks=None):
        """The first block that fails is the one with this title. Only the blocks before it changed something."""
        book = book or self.book(operations=("create",))
        book.blocks = [one for one in book.blocks if one[0] == title or not blocks]
        failed = self.follow(book)
        self.assertEqual(title, failed[0][0] if failed else None, failed)
        for text in texts:
            self.assertIn(text, failed[0][1])
        return failed

    def order(self):
        """What changed the machine, each command once."""
        lines = [line.replace("--no-block ", "") for line in self.said("nmstatectl", "subscription-manager", "firewall-cmd", "dnf", "systemctl")]
        return list(dict.fromkeys(" ".join(line.split()[:3]) for line in lines if not re.search(
            "systemctl (stop|reset|is-)|--(list|add|remove)|identity|dnf --cacheonly", line)))

    def state(self):
        folder = self.folder
        return [set((folder / "rules.active").read_text().splitlines()), set((folder / "enabled").read_text().split()),
                set((folder / "repositories").read_text().split()),
                json.loads((folder / "running").read_text()), json.loads((folder / "etc/bootwright/owner.json").read_text()), self.order()]


class Follow(Case):
    def test_a_person_gets_the_same_system(self):
        """Each block is pasted twice, and each time into a new shell."""
        size = (self.folder / "boot/bootwright-owner.json").stat().st_size
        rules = ('rule priority="-200" family="ipv4" source address="203.0.113.9" service name="ssh" accept\n'
                 'rule service name="http" accept')
        self.machine.write("rules", rules)
        self.machine.write("enabled", "sshd\nkdump")
        self.assertEqual([], self.follow(self.book(), times=2, shells=True))
        self.assertEqual("present", main.read(self.made_call("read")).name)
        found, mark = self.state(), self.folder / "boot/bootwright-owner.json"
        self.assertEqual(size, mark.stat().st_size)
        self.assertRegex(json.loads(mark.read_text())["installed"], r"\Aecdsa-sha2-nistp256 \S+\Z")
        self.assertEqual([], list((self.folder / "units").iterdir()))
        System.setUp(self)
        self.machine.write("rules", rules)
        self.machine.write("enabled", "sshd\nkdump")
        main.create(self.made_call("create"))
        self.assertEqual(self.state(), found)
        self.assertEqual(5, len(found[0]))
        self.assertEqual({"sshd", "podman.socket"}, found[1])

    def test_another_machine(self):
        for name, value, text in (("sys/class/dmi/id/product_uuid", "another", "Another machine answers"),
                                  ("sys/class/net/eno1/bonding_slave/perm_hwaddr", "02:00:00:00:00:77", "other network ports"),
                                  ("etc/bootwright/owner.json", '{"owner": "fedcba9876543210/Machine/store-01"}', "belongs to somebody else"),
                                  ("etc/os-release", "VERSION_ID=9.9", "installed another release")):
            with self.subTest(name):
                self.setUp()
                self.machine.write(name, value)
                self.stops("Prove the machine", "STOP. ", text, blocks=1)
        self.assertEqual([], self.said("nmstatectl", "firewall-cmd", "dnf"))
        self.machine.write("etc/bootwright/owner.json", '{"owner": "fedcba9876543210/Machine/store-01"}')
        self.stops("Check the system", "belongs to somebody else", book=self.book(operations=("read",)))

    def test_an_update_that_fails(self):
        (self.folder / "fail").mkdir(exist_ok=True)
        (self.folder / "fail/dnf").touch()
        book = self.book(operations=("create", "read"))
        self.stops("Update the packages", "dnf: made to fail", book=book, blocks=1)
        self.assertEqual("partial", main.read(self.made_call("read")).name)
        (self.folder / "fail/dnf").unlink()
        self.assertEqual([], self.follow(book))

    def test_a_network_that_does_not_work(self):
        """Nobody commits it, so the machine goes back by itself."""
        text = (self.folder / "rhel.sh").read_text()
        (self.folder / "rhel.sh").write_text(text.replace("printf '1\\n2\\n3\\n' >", "seq 999 >"))
        self.stops("Set up the network", "This did not succeed in 2 seconds: no connection to store-01", blocks=1)
        self.assertEqual([], [line for line in self.said("nmstatectl") if line.startswith("nmstatectl commit")])
        # The person looks at it, and pastes the block again.
        (self.folder / "rhel.sh").write_text(text)
        for name in ("down", "pending"):
            (self.folder / name).unlink()
        self.machine.write("units/bootwright-network.service", "exited")
        book = self.book(operations=("create",))
        book.blocks = [one for one in book.blocks if one[0] == "Set up the network"]
        self.assertEqual([], self.follow(book))
        self.assertEqual("nmstatectl commit /org/freedesktop/NetworkManager/Checkpoint/7", self.said("nmstatectl")[-1])

    def test_a_system_that_is_not_as_declared(self):
        title, sources = "Check the system and mark it as complete", ssh_sources(self.call)
        running, programs = ((self.folder / name).read_text() for name in ("running", "rhel.sh"))
        programs = programs.replace(str(self.folder), "$FAKE")
        for name, value, text in (("selinux", "Permissive", "SELinux is Permissive"), ("name", "localhost", "the host name is localhost"),
                                  ("below", "sdb", "but from /dev/sdb"), ("packages", "podman", "no package provides"), ("active", "", "the firewall is"),
                                  ("enabled", "sshd", "is not enabled"), ("etc/locale.conf", "LANG=C.UTF-8", "a setting is not"),
                                  ("etc/chrony.conf", "server 192.0.2.99", "time servers"), ("repositories", "", "the repository"),
                                  ("running", running.replace("9000", "1500"), "the network lacks: eno1 has the mtu 9000"),
                                  ("rhel.sh", programs.replace("Container Management", "Other"), "are missing: Container Management"),
                                  ("rhel.sh", programs.replace("1: tpm2", "1: tang"), "the TPM does not open"),
                                  ("rhel.sh", programs.replace("org ID: Example_Org", "org ID: Other"), "in another organization")):
            with self.subTest(text):
                self.setUp()
                self.machine.write("rules.active", "\n".join([*system.accepting(sources), system.REJECT]))
                self.machine.write(name, value.replace("$FAKE", str(self.folder)))
                self.stops(title, text, book=self.book(operations=("create",), limit=0), blocks=1)
                self.assertIsNone(self.mark())


class Medium(Case):
    maxDiff = None

    def test_the_same_medium(self):
        about = self.input()
        nics = about["objects"]["BareMetalHost/host-01"]["spec"]["nics"]
        nics[0]["macAddress"], nics[1]["macAddress"] = "02:00:00:00:AB:CD", "02:00:00:00:00:ef"
        self.assertEqual([], self.follow(self.book(about, ("media",)), times=2))
        found = (self.host / "ks.cfg").read_text()
        folder = self.host / "folder"
        folder.mkdir()
        call = call_for("media", objects=about["objects"], secrets=about["secrets"], tools={
            "ssh-keygen": shutil.which("ssh-keygen"), "ssh": "/usr/bin/ssh", **{name: str(self.host / name) for name in ("mkksiso", "unshare")}}, inputs={
                "folder": str(folder), "baseURL": "https://192.0.2.9:8443/" + PATH, "nativeID": UUID.upper(),
                "trustBundle": (made() / "tls.crt").read_text(), "macAddresses": [nic["macAddress"] for nic in nics]})
        with mock.patch.object(ssh, "SSH", "/usr/bin/ssh"):
            main.media(call)
        (real, wanted), (by_hand, got) = self.parts((self.host / "ks.cfg").read_text()), self.parts(found)
        self.assertLess(abs(wanted.pop("end") - got.pop("end")), 60)
        self.assertNotEqual(wanted.pop("hostKey"), got.pop("hostKey"))
        # The shell drops the last line break of a value.
        wanted["satellite"]["authority"] = wanted["satellite"]["authority"].rstrip("\n")
        self.assertEqual(wanted, got)
        self.assertEqual(real, by_hand)
        lines = (self.host / "medium").read_text().replace(str(self.image), "IMAGE").splitlines()
        self.assertEqual(3, len(lines))
        self.assertEqual(1, len({re.sub(r"/\S+/", "", line) for line in lines}), lines)

    def test_a_medium_that_cannot_be_built(self):
        (self.host / "broken").touch()
        book = self.book(operations=("media",))
        book.blocks.append(("Look", 'ls "${WORK}/media/store-01"', {}, ["WORK"], []))
        self.stops("Build the medium", "No space left on device", book=book)
        self.assertEqual(["activation-key", "identity", "organization", "recovery", "ok"], book.printed[-1][1].split())
        book.blocks.pop()
        (self.host / "broken").unlink()
        self.image.write_bytes(b"another image")
        self.stops("Build the medium", "STOP. This is not the declared image", book=book)

    def test_a_secret_that_the_medium_cannot_carry(self):
        about = self.input()
        for name, text in (("recovery", "short"), ("activation", 'key"9'), ("organization", "Example Org"), ("activation", "key\nkey")):
            with self.subTest(text):
                changed = {**about, "secrets": {**about["secrets"], name: {"token": text + "\n"}}}
                failed = self.stops("Make the keys and the private files", "256 printable ASCII characters", book=self.book(changed, ("media",)))
                self.assertNotIn(text, failed[0][1])

    def test_the_reports_of_the_installer(self):
        end = LOG.index(PROVED)
        for lines, title, texts in (
                (LOG[:end], "Wait until the installer proved the machine", ["the installer has not proved the machine"]),
                (LOG[:-1], "Wait for the end of the install", ["the installer still works"]),
                ([], "Wait until the installer proved the machine", ["the installer has not proved the machine"]),
                (LOG[:end] + [entry("report/log", file="anaconda.log", text='a "line"\nüber 100 %\\n'),
                              entry("report/stopped", code="safety.identity", message="This machine is `another`.")],
                 "Wait until the installer proved the machine", [
                     "STOP. The installer stopped. safety.identity: This machine is `another`.\nIts logs are in /",
                     "/installer-of-store-01.log.\nCorrect the cause, turn the machine off, and begin this page again.\n"]),
                (LOG[:end] + [entry("report/disk", name="sda", serialNumber="S1"),
                              entry("report/stopped", code="safety.disk", message="No disk fits.")],
                 "Wait until the installer proved the machine", [
                     'STOP. The installer stopped. safety.disk: No disk fits.\n{"name":"sda","serialNumber":"S1"}\nCorrect the cause'])):
            with self.subTest(lines=len(lines)):
                self.log_file.write_text("\n".join(lines) + "\n")
                failed = self.stops(title, *texts, book=self.book(operations=("media", "wait"), limit=0), blocks=1)
                self.assertNotIn("another machine", failed[0][1])
                self.assertNotIn("an earlier start", failed[0][1])
                self.assertLessEqual(failed[0][1].count("STOP"), 1)

    def parts(self, text):
        begin, data, end = re.split(r"<<'END_OF_DATA'\n|\nEND_OF_DATA\n", text)
        # The order of the units in one line has no meaning.
        begin = re.sub('--enabled="(.*?)"', lambda found: "--enabled=" + ",".join(sorted(found[1].split(","))), begin)
        return [begin, end], json.loads(data)


class Pages(Case):
    """What the pages look like. Nobody follows them here."""

    def other(self):
        """The same input with other values."""
        nics = [{"name": name, "macAddress": "02:00:00:00:01:%02X" % number} for number, name in enumerate(MACS)]
        about = self.input(machine(hostRef="host-01", rootDisk={
            "wwn": "eui.0000000000000009", "serialNumber": "OTHER9", "sizeBytes": 99 * MIB, "onInstall": "overwrite"}))
        about["spec"] = about["object"]["spec"]
        about["object"]["facts"] = {"name": "store-01", "fqdn": "other.example.org", "address": "192.0.2.99"}
        about["spec"]["network"]["addresses"][0]["address"] = "192.0.2.99"
        del about["spec"]
        of = {name: one["spec"] for name, one in about["objects"].items()}
        of["BareMetalHost/host-01"]["nics"] = nics
        of["DNSServer/dns"]["address"], of["NTPServer/time"]["address"] = "192.0.2.54", "192.0.2.124"
        of["MachineNetworkConfig/bonded"]["nmstate"]["interfaces"][0]["mtu"] = 1500
        of["Network/machines"]["ipv4"] = {"cidr": "192.0.2.0/25", "gateway": "192.0.2.126"}
        of["Machine/ops"]["network"]["addresses"][0]["address"] = "198.51.100.77"
        about["objects"]["MachineOS/rhel-9"]["spec"].update({
            "version": "9.6", "localization": {"language": "de_DE.UTF-8", "formats": "fr_FR.UTF-8", "keyboard": "de", "timezone": "Europe/Berlin"},
            "packages": {"install": ["git", "@Development Tools"]}, "services": {"enabled": ["cockpit.socket"], "disabled": ["cups"]},
            "image": {"file": "/srv/another.iso", "sha256": "0" * 64}})
        spec = about["objects"]["MachineOS/rhel-9"]["spec"]
        spec["security"]["ssh"]["allowedCIDRs"], spec["config"]["subscription"]["repositories"] = ["2001:db8::/32"], ["other-9"]
        spec["config"]["subscription"]["satellite"]["hostname"] = "other.example.net"
        return about

    def small(self):
        """A virtual machine with only what the input must have."""
        about = self.input(machine(providerRef="virtual", profileRef="small", nics=[{"name": name} for name in MACS]))
        for name in ("ntp", "localization", "packages", "services", "security"):
            del about["objects"]["MachineOS/rhel-9"]["spec"][name]
        del about["objects"]["MachineOS/rhel-9"]["spec"]["config"]["subscription"]["repositories"]
        return about

    def test_other_values(self):
        one, two = self.book(), self.book(self.other())
        self.assertEqual(one.blocks, two.blocks)
        self.assertNotEqual(one.values, two.values)
        for name, value in {**one.values, **two.values}.items():
            self.assertTrue(value != "", name)

    def test_a_small_input(self):
        text = "\n".join(run for _, run, *_ in self.book(self.small()).blocks)
        for word in ("product_uuid", "firewall", "chrony", "clevis", "fips=1", "crypto-policies", "repos ", "date +%s"):
            self.assertNotIn(word, text)
        book = self.book(self.small())
        files = {name: text for _, _, files, *_ in book.blocks for name, text in files.items()}
        self.assertIn('"end": null', files["data.json"])
        self.assertIn('"sizeBytes": ${STORE_01_ROOT_BYTES}', files["data.json"])
        self.assertEqual(str(1 << 30), book.values["STORE_01_ROOT_BYTES"])

    def test_what_is_lost(self):
        found, runbook = {}, main.runbook
        for state in ("overwrite", "requireBlank"):
            spec = machine()
            spec["hardware"]["rootDisk"]["onInstall"] = state
            with mock.patch.object(main, "runbook", side_effect=lambda call: found.setdefault(state, runbook(call))) as one:
                self.book(self.input(spec), ("media",))
            one.assert_called_once()
            found[state] = [one.get("loses", "") for one in found[state]["instructions"]]
        self.assertIn("loses all data", found["overwrite"][1])
        self.assertEqual(["", ""], found["requireBlank"])

    def test_the_program_is_that_of_the_installer(self):
        begin = next(files["begin.cfg"] for title, _, files, *_ in self.book().blocks if title == "Build the medium")
        self.assertIn(pathlib.Path(installer.__file__).read_text().rstrip("\n"), begin)
        self.assertEqual(re.findall(r'"mac-address"|USB_LINK = .*', kickstart.program()), re.findall(r'"mac-address"|USB_LINK = .*', begin))

    @unittest.skipUnless(shutil.which("shellcheck"), "`shellcheck` is not installed")
    def test_the_commands(self):
        for about in (self.input(), self.small()):
            for title, run, files, *_ in self.book(about).blocks:
                for text in ["{\n%s\n}" % run, *(text for name, text in files.items() if name.endswith(".sh"))]:
                    done = subprocess.run(["shellcheck", "--shell", "bash", "--exclude", "SC2043,SC2066,SC2034,SC2153,SC2154", "-"], input=text, capture_output=True, text=True)
                    self.assertEqual("", done.stdout, title)
                    self.assertLess(max(map(len, text.replace(str(self.host), "").splitlines())), 111, title)


if __name__ == "__main__":
    unittest.main()
