"""The checks of the input, and the medium: built with the real `mkksiso` from a tiny image, read with pykickstart.

Proves: RHEL-1, RHEL-4, RHEL-7, RHEL-29, RHEL-54, RHEL-59, RHEL-60, RHEL-61, RHEL-69, OS-2, OS-12, OS-26
Proves: OS-40, OS-42, OS-59, OS-72, OS-93, NETWORKS-16, NETWORKS-20, NETWORKS-24, NETWORKS-26, NETWORKS-41
Proves: CALLS-26, SECRETS-2, OS-100, DISKS-14, RHEL-83
"""

import copy
import hashlib
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
import warnings

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import MACS, UUID, call_for, key, machine, made, objects, quiet

from MachineOS import main
from bootwright import network
from bootwright.call import Failure
from lib import installer, kickstart, nmstate

try:
    from pykickstart.constants import KS_SCRIPT_ONERROR, KS_SCRIPT_POST, KS_SCRIPT_PRE, KS_SCRIPT_PREINSTALL
    from pykickstart.parser import KickstartParser
    from pykickstart.version import makeVersion
except ImportError:
    KickstartParser = None
VOLUME = "RHEL-9-8-0-BaseOS-x86_64"
CONFIGURATION = "linux /vmlinuz inst.stage2=hd:LABEL=%s rd.live.check quiet\n" % VOLUME


def image(folder):
    """A tiny image with the parts of the boot image that `mkksiso` looks at, except the EFI ones, which need root."""
    source = folder / "source"
    for name, text in ((".discinfo", "1700000000.0\n9.8\n%s\n" % os.uname().machine), ("isolinux/isolinux.cfg", "append " + CONFIGURATION),
                       ("boot/grub2/grub.cfg", CONFIGURATION)):
        (source / name).parent.mkdir(parents=True, exist_ok=True)
        (source / name).write_text(text)
    subprocess.run(["xorriso", "-as", "mkisofs", "-quiet", "-V", VOLUME, "-R", "-J", "-o", str(folder / "boot.iso"), str(source)],
                   check=True, capture_output=True)


class Case(unittest.TestCase):
    def setUp(self):
        self.log = quiet(self)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        (self.folder / "medium").mkdir()

    def program(self, name, text):
        path = self.folder / name
        path.write_text("#!/bin/sh\n" + text)
        path.chmod(0o755)
        return str(path)

    def media_call(self, spec=None, changes=None, **fields):
        if not (self.folder / "boot.iso").exists():
            (self.folder / "boot.iso").write_bytes(b"no real image")
        file = self.folder / "boot.iso"
        found = objects(image={"file": str(file), "sha256": hashlib.sha256(file.read_bytes()).hexdigest()}, **(changes or {}))
        inputs = {"folder": str(self.folder / "medium"), "baseURL": "https://192.0.2.9:8443/0123456789abcdef", "nativeID": UUID.upper(),
                  "trustBundle": (made() / "tls.crt").read_text(), "macAddresses": sorted(MACS.values()), **fields.pop("inputs", {})}
        # Without root, the namespace needs an own user. The rest is the real program.
        unshare = shutil.which("unshare") if os.geteuid() == 0 else self.program("unshare", 'exec /usr/bin/unshare --map-root-user "$@"\n')
        tools = {"mkksiso": shutil.which("mkksiso") or "/nonexistent", "ssh-keygen": shutil.which("ssh-keygen"), "unshare": unshare}
        return call_for("media", spec, objects=found, inputs=inputs, tools=fields.pop("tools", tools), **fields)

    def refuses(self, code, *texts, call=None):
        with self.assertRaises(Failure) as raised:
            main.media(call or self.media_call())
        self.assertEqual(code, raised.exception.code)
        for text in texts:
            self.assertIn(text, raised.exception.message)
        self.assertEqual([], os.listdir(self.folder / "medium"))


@unittest.skipUnless(shutil.which("mkksiso") and shutil.which("xorriso"), "`mkksiso` and `xorriso` are not installed")
class RealMedium(Case):
    def test_medium(self):
        image(self.folder)
        call = self.media_call()
        found = main.media(call)
        files = ["activation-key", "identity", "organization", "recovery"]
        self.assertEqual([{"machine": "store-01", "file": "install.iso", "files": files}], found["media"])
        self.assertEqual(sorted(files + ["install.iso"]), sorted(os.listdir(self.folder / "medium")))
        medium = self.folder / "medium/install.iso"

        def extract(name):
            target = self.folder / "extracted"
            subprocess.run(["xorriso", "-osirrox", "on", "-indev", str(medium), "-extract", name, str(target)], check=True, capture_output=True)
            text = target.read_text()
            target.unlink()
            return text
        for name in ("/boot/grub2/grub.cfg", "/isolinux/isolinux.cfg"):
            words = extract(name).split()
            self.assertIn("fips=1", words)
            self.assertIn("inst.nosave=all", words)
            self.assertNotIn("rd.live.check", words)
            self.assertIn("inst.ks=hd:LABEL=%s:/ks.cfg" % VOLUME, words)
        self.assertEqual("/usr/bin/python3 -I -B /run/bootwright/installer.py pre", extract("/ks.cfg").split("%pre --erroronfail")[1].split("\n%end")[0].splitlines()[-1])

        # The private half belongs to the public one, and no secret is in the medium or in a command.
        private = (self.folder / "medium/identity").read_text()
        shown = subprocess.run(["ssh-keygen", "-y", "-f", str(self.folder / "medium/identity")], check=True, capture_output=True, text=True)
        self.assertEqual(found["hostKey"], shown.stdout.strip())
        self.assertRegex(found["hostKey"], r"\Aecdsa-sha2-nistp256 \S+\Z")
        content, log = medium.read_bytes(), self.log.getvalue()
        for secret in ("Example_Org", "key-9f3a", "correct-horse-battery", private.splitlines()[2]):
            self.assertNotIn(secret.encode(), content)
            self.assertNotIn(secret, log)
        for name in files:
            self.assertEqual(0o600, (self.folder / "medium" / name).stat().st_mode & 0o777)

    def test_a_new_key_for_each_try(self):
        image(self.folder)
        first = main.media(self.media_call())["hostKey"]
        shutil.rmtree(self.folder / "medium")
        (self.folder / "medium").mkdir()
        self.assertNotEqual(first, main.media(self.media_call(changes={"security": {}}))["hostKey"])
        content = (self.folder / "medium/install.iso").read_bytes()
        self.assertIn(b"inst.nosave=all", content)
        self.assertNotIn(b"fips=1", content)


class Refusals(Case):
    def test_a_virtual_machine_without_addresses(self):
        guest = machine(providerRef="virtual", profileRef="small", nics=[{"name": "eno1"}, {"name": "eno2"}])
        self.refuses("safety.identity", "0 MAC addresses for the 2 NICs", call=self.media_call(guest, inputs={"macAddresses": []}))

    def test_another_image(self):
        call = self.media_call()
        (self.folder / "boot.iso").write_bytes(b"changed")
        self.refuses("os.image", hashlib.sha256(b"changed").hexdigest(), call=call)
        (self.folder / "boot.iso").unlink()
        self.refuses("os.image", "No such file", call=call)

    def test_no_space(self):
        call = self.media_call()
        usage, shutil.disk_usage = shutil.disk_usage, lambda _: shutil._ntuple_diskusage(100, 90, 3 * len(b"no real image") - 1)
        self.addCleanup(setattr, shutil, "disk_usage", usage)
        self.refuses("rhel.no-space", call=call)

    def test_builder_fails(self):
        call = self.media_call()
        call.tools["mkksiso"] = self.program("mkksiso", 'touch "$TMPDIR/left"; echo "no boot configuration" >&2; exit 1\n')
        self.refuses("rhel.medium", "no boot configuration", call=call)

    def test_values_that_break_a_line(self):
        for name, value in (("organization", "two words"), ("activation", 'a"b'), ("recovery", "short"), ("activation", "a#b"), ("organization", "\n")):
            call = self.media_call()
            path = call.secrets[name]["token"]
            pathlib.Path(path).write_text(value)
            self.refuses("input.invalid", "`%s`" % name, call=call)

    def test_keys(self):
        call = self.media_call()
        pathlib.Path(call.secrets["login"]["ssh-publickey"]).write_text(key("old"))
        self.refuses("os.key-type", "`ssh-ed25519`", call=call)  # FIPS
        policy, main.ssh.POLICY = main.ssh.POLICY, str(self.folder / "policy")
        self.addCleanup(setattr, main.ssh, "POLICY", policy)
        (self.folder / "policy").write_text("PubkeyAcceptedAlgorithms rsa-sha2-512\n")
        self.refuses("os.key-type", "`ecdsa-sha2-nistp256`")
        (self.folder / "policy").write_text("HostKeyAlgorithms rsa-sha2-512\n")
        self.refuses("os.key-type", "a host key")

    def test_a_login_key_that_is_none(self):
        for text in ("", "nothing", 'ecdsa-sha2-nistp256 AAAA"', "%end AAAA"):
            call = self.media_call()
            pathlib.Path(call.secrets["login"]["ssh-publickey"]).write_text(text)
            self.refuses("input.invalid", "`login`", call=call)

    def test_machine_that_nobody_could_prove(self):
        self.refuses("safety.identity", call=self.media_call(inputs={"nativeID": "not reported"}))
        virtual = machine(providerRef="virtual", profileRef="small", nics=[{"name": "eno1"}, {"name": "eno2"}])
        self.refuses("safety.identity", call=self.media_call(virtual, inputs={"macAddresses": ["02:00:00:00:00:01"]}))


class Answers(Case):
    """The Kickstart and the data of the scripts, without a medium."""

    def text(self, spec=None, changes=None, **fields):
        call = self.media_call(spec, changes, **fields)
        system = main.machine_os(call)
        self.data = kickstart.installer_data(call, system, key("host"), ["identity"])
        servers = main.time_servers(call, system)
        return kickstart.kickstart(system, self.data, key("other"), servers, pathlib.Path(installer.__file__).read_text())

    def line(self, text, start):
        return [line for line in text.splitlines() if line.startswith(start)]

    def test_lines(self):
        text = self.text()
        self.assertEqual(["network --bootproto=static --device=bond0 --bondslaves=eno1,eno2 "
                          '--bondopts="mode=active-backup,miimon=100,all_slaves_active=1" --vlanid=20 --interfacename=bond0.20 --ip=192.0.2.10 '
                          "--netmask=255.255.255.0 --gateway=192.0.2.1 --nameserver=192.0.2.53 --hostname=store-01.example.com --onboot=on --activate"],
                         self.line(text, "network"))
        for line in ("cmdline", "poweroff", "rootpw --lock", "user --name=lifecycle --groups=wheel --lock", 'sshkey --username=lifecycle "%s"' % key("other"),
                     "selinux --enforcing", "firewall --enabled --service=ssh", 'timesource --ntp-server="192.0.2.123"', 'timezone "Etc/UTC" --utc',
                     'services --enabled="chronyd,firewalld,podman.socket,sshd" --disabled="kdump"', "%packages --excludedocs --exclude-weakdeps",
                     "@^minimal-environment", "@Container Management", "clevis-dracut", "glibc-langpack-pt", "glibc-langpack-en", "nmstate", "podman"):
            self.assertIn(line, text.splitlines())
        self.assertNotIn("clearpart", text.split("%packages")[0])
        self.assertNotIn("comment", text.split("%packages")[0])
        self.assertEqual("0123456789abcdef/Machine/store-01", self.data["owner"])
        self.assertAlmostEqual(time.time() + 7200, self.data["end"], delta=60)
        order = [text.index(part) for part in ("%include /run/bootwright/rhsm.ks", "%include /run/bootwright/disk.ks", "%include /run/bootwright/partitions.ks")]
        self.assertEqual(sorted(order), order)

    def test_crash_dumps(self):
        """An add-on of the installer turns `kdump` on after the command `services`, unless it gets this option."""
        for units, option in (({"disabled": ["kdump"]}, "--disable"), ({"disabled": ["cups", "kdump.service"]}, "--disable"),
                              ({"disabled": ["cups"]}, "--enable"), ({"enabled": ["kdump"]}, "--enable"), ({}, "--enable")):
            with self.subTest(units):
                self.assertIn("%%end\n\n%%addon com_redhat_kdump %s\n%%end\n" % option, self.text(changes={"services": units}))

    def test_the_gateway_is_that_of_ipv4(self):
        call = self.media_call()
        routes = call.objects["MachineNetworkConfig/bonded"]["spec"]["nmstate"]["routes"]["config"]
        routes.insert(0, {"destination": "::/0", "next-hop-interface": "bond0.20", "next-hop-address": "2001:db8::1"})
        self.assertEqual("192.0.2.1", nmstate.for_installer(call, "store-01")["gateway"])
        routes.pop()
        self.assertIsNone(nmstate.for_installer(call, "store-01")["gateway"])

    def test_no_localization(self):
        call = self.media_call()
        call.objects["MachineOS/rhel-9"]["spec"].pop("localization")
        system = main.machine_os(call)
        data = kickstart.installer_data(call, system, key("host"), ["identity"])
        self.assertEqual(("en_US.UTF-8", "en_US.UTF-8"), (data["language"], data["formats"]))
        text = kickstart.kickstart(system, data, key("other"), [], "")
        for line in ('lang "en_US.UTF-8"', 'keyboard --vckeymap="us"', 'timezone "UTC" --utc', "glibc-langpack-en"):
            self.assertIn(line, text.splitlines())

    def test_a_plain_machine(self):
        spec = machine(providerRef="virtual", profileRef="small", nics=[{"name": "eth0"}])
        spec["network"] = {"addresses": [{"name": "main", "address": "192.0.2.10", "interface": "eth0"}]}
        plain = {"security": {}, "ntp": [], "packages": {}, "services": {}, "localization": {"language": "C.UTF-8", "keyboard": "us", "timezone": "UTC"}}
        text = self.text(spec, plain, inputs={"macAddresses": ["02:00:00:00:00:0A"], "nativeID": "a-name-of-the-provider"})
        self.assertEqual(["network --bootproto=static --device=eth0 --ip=192.0.2.10 --netmask=255.255.255.0 --hostname=store-01.example.com "
                          "--onboot=on --activate"], self.line(text, "network"))
        self.assertEqual([], self.line(text, "firewall") + self.line(text, "timesource") + self.line(text, "clevis"))
        self.assertEqual((True, "", {"sizeBytes": 1 << 30}, None), tuple(self.data[name] for name in ("virtual", "uuid", "rootDisk", "encryption")))
        self.assertEqual([{"name": "eth0", "macAddress": "02:00:00:00:00:0a"}], self.data["nics"])
        self.assertIsNone(self.data["end"])

    @unittest.skipUnless(KickstartParser, "pykickstart is not installed")
    def test_syntax(self):
        plain = {"security": {}, "ntp": [], "packages": {}, "services": {}}
        for release in ("RHEL9", "RHEL10"):
            for changes in ({}, plain):
                text = self.text(changes=changes)
                handler = makeVersion(release)
                with warnings.catch_warnings():
                    warnings.simplefilter("error")
                    KickstartParser(handler, missingIncludeIsFatal=False).readKickstartFromString(text)
                self.assertEqual([KS_SCRIPT_PRE, KS_SCRIPT_PREINSTALL, KS_SCRIPT_POST, KS_SCRIPT_ONERROR], [script.type for script in handler.scripts])
                self.assertTrue(all(script.errorOnFail for script in handler.scripts[:3]))
                self.assertFalse(handler.scripts[2].inChroot)

    def test_the_scripts_are_whole(self):
        """The shell of `%pre` writes the program and its data byte for byte."""
        text = self.text()
        script = text.split("%pre --erroronfail\n")[1].split("\n%end")[0].splitlines()
        self.assertTrue(script.pop().startswith("/usr/bin/python3"))
        target = self.folder / "run"
        subprocess.run(["bash", "-c", "\n".join(script).replace("/run/bootwright", str(target))], check=True)
        self.assertEqual(self.data, json.loads((target / "data.json").read_text()))
        self.assertEqual(pathlib.Path(installer.__file__).read_text().replace("/run/bootwright", str(target)), (target / "installer.py").read_text())
        self.assertEqual(0o700, target.stat().st_mode & 0o777)
        self.assertEqual([], [line for line in script if line.startswith("%")])

    def test_document(self):
        call = self.media_call()
        state = nmstate.bind(network.document(call, "store-01"), main.nics(call))
        by_name = {one["name"]: one for one in state["interfaces"]}
        self.assertEqual(("mac-address", "02:00:00:00:00:01"), (by_name["eno1"]["identifier"], by_name["eno1"]["mac-address"]))
        self.assertNotIn("identifier", by_name["bond0"])
        self.assertEqual("stays", by_name["bond0.20"]["unknown-key"])
        self.assertEqual({"dhcp": False, "enabled": True, "address": [{"ip": "192.0.2.10", "prefix-length": 24}]}, by_name["bond0.20"]["ipv4"])
        self.assertEqual(["192.0.2.53"], state["dns-resolver"]["config"]["server"])
        self.assertNotIn("dns-resolver", call.objects["MachineNetworkConfig/bonded"]["spec"]["nmstate"])


class Validate(Case):
    def findings(self, spec=None, more=None, **changes):
        found = objects(**changes)
        for name, value in (more or {}).items():
            found[name] = {"spec": value}
        call = call_for("validate", spec, objects=found, secrets={})
        main.validate(call)
        return {(one["object"], one["path"]) for one in call.findings}

    def test_good(self):
        self.assertEqual(set(), self.findings())

    def test_the_object_itself(self):
        """The core asks for the `MachineOS` too, which has no machine."""
        for version, expected in (("9.8", set()), ("9", {"spec.version"})):
            found = objects(version=version, packages={"install": ["podman"]})
            found["MachineOS/rhel-9"]["spec"].pop("localization")
            call = call_for("validate", objects=found, secrets={})
            call.object = {"kind": "MachineOS", "metadata": {"name": "rhel-9"}, **found.pop("MachineOS/rhel-9")}
            main.validate(call)
            self.assertEqual(expected, {one["path"] for one in call.findings})

    def test_addresses_of_nmstate(self):
        def config(server="192.0.2.53", gateway="192.0.2.1", vlan=20):
            found = copy.deepcopy(objects()["MachineNetworkConfig/bonded"]["spec"])
            found.pop("dns")
            found["nmstate"]["dns-resolver"] = {"config": {"server": [server]}}
            found["nmstate"]["routes"]["config"][0]["next-hop-address"] = gateway
            found["nmstate"]["interfaces"][3]["vlan"]["id"] = vlan
            return {"MachineNetworkConfig/bonded": found}
        self.assertEqual(set(), self.findings(more=config()))
        self.assertEqual(set(), self.findings(more=config("2001:db8::53", vlan="20")))
        call = call_for("validate", objects={**objects(), "MachineNetworkConfig/bonded": {"spec": config(vlan="20")["MachineNetworkConfig/bonded"]}})
        self.assertEqual({"name": "bond0.20", "id": 20}, nmstate.for_installer(call, "store-01")["vlan"])
        for wrong in ({"server": "192.0.2.53\nclearpart --all --drives=sdb\n#"}, {"server": "192.0.2.53 --nodefroute"},
                      {"server": "dns.example.com"}, {"gateway": "192.0.2.1 --nodefroute"}, {"vlan": "20 --x"}):
            with self.subTest(wrong):
                self.assertEqual({("Machine/store-01", "spec.network.configRef")}, self.findings(more=config(**wrong)))

    def test_the_operating_system(self):
        usual = objects()["MachineOS/rhel-9"]["spec"]
        place = usual["localization"]
        for path, changes in {
                "spec.version": {"version": "9"},
                "spec.artifactServer": {"artifactServer": {"serverRef": "files", "endpointRef": "other"}},
                "spec.localization.keyboard": {"localization": {**place, "keyboard": 'us" --x'}},
                "spec.localization.timezone": {"localization": {**place, "timezone": "UTC\nreboot"}},
                "spec.packages.install[1]": {"packages": {"install": ["podman", "%end"]}},
                "spec.services.enabled[0]": {"services": {"enabled": ["a#b"]}}}.items():
            with self.subTest(path):
                self.assertEqual({("MachineOS/rhel-9", path)}, self.findings(**changes))
        for name in (" %end", " -openssh-server", "\u00a0%end", "-podman"):
            with self.subTest(name):
                self.assertEqual({("MachineOS/rhel-9", "spec.packages.install[0]")}, self.findings(packages={"install": [name]}))
        for unit in ("sshd", "firewalld.service", "chronyd"):
            self.assertEqual({("MachineOS/rhel-9", "spec.services.disabled")}, self.findings(services={"disabled": [unit]}))
        self.assertEqual(set(), self.findings(services={"disabled": ["chronyd"]}, ntp=[]))

    def test_login_key(self):
        made_later = {"Secret/login": {"type": "sshKeyPair", "generate": {}}}
        self.assertEqual({("Machine/store-01", "spec.os.install.keyPairRef")}, self.findings(more=made_later))
        self.assertEqual(set(), self.findings(more=made_later, security={}))

    def test_proxy(self):
        def way(proxy, direct=()):
            return dict(more={"EgressProfile/out": {"proxyRef": "way", "noProxy": list(direct)}, "Proxy/way": proxy}, egressProfileRef="out")
        good, bad = {"httpsProxy": "http://proxy.example.com:3128"}, ("MachineOS/rhel-9", "spec.egressProfileRef")
        self.assertEqual(set(), self.findings(**way(good)))
        self.assertEqual({bad}, self.findings(**way({"httpsProxy": 'http://proxy.example.com"--x:3128'})))
        for change in ({"httpsProxy": "https://proxy.example.com"}, {"credentialsRef": "login"}, {"trustBundleRef": "ca"}):
            self.assertEqual({bad}, self.findings(**way({**good, **change})))
            for direct in ("satellite.example.com", ".example.com"):
                self.assertEqual(set(), self.findings(**way({**good, **change}, [direct])))
            self.assertEqual({bad}, self.findings(**way({**good, **change}, ["other.example.com", "example.com"])))

    def test_network_that_the_installer_cannot_use(self):
        usual = objects()["MachineNetworkConfig/bonded"]["spec"]
        for change in ({"type": "vlan", "vlan": {"base-iface": "bond0", "id": 20, "protocol": "802.1ad"}}, {"type": "linux-bridge"},
                       {"type": "bond", "link-aggregation": {"mode": "802.3ad", "port": ["eno1", "ens9"]}},
                       {"type": "bond", "link-aggregation": {"mode": "802.3ad"}}):
            config = copy.deepcopy(usual)
            config["nmstate"]["interfaces"][3] = {"name": "bond0.20", "state": "up", **change}
            self.assertEqual({("Machine/store-01", "spec.network.configRef")}, self.findings(more={"MachineNetworkConfig/bonded": config}))

    def test_sources(self):
        security, bad = objects()["MachineOS/rhel-9"]["spec"]["security"], {("MachineOS/rhel-9", "spec.security.ssh")}
        # A Machine that gives no address must not end as no limit at all.
        nameless = {"Machine/ops": {"network": {"contacts": [{"name": "fqdn", "address": "ops.example.com"}]}}}
        for ssh, more in (({"allowedCIDRs": ["nobody"]}, {}), ({"allowedCIDRs": ["192.0.2.1/24"]}, {}), ({"allowedMachineRefs": ["ops"]}, nameless)):
            self.assertEqual(bad, self.findings(more=more, security={**security, "ssh": ssh}))
        for ssh, found in (({"allowedMachineRefs": ["ops"]}, ["198.51.100.7"]), ({"allowedCIDRs": ["2001:db8::/64"]}, ["2001:db8::/64"]),
                           ({"allowedCIDRs": [], "allowedMachineRefs": []}, [])):
            self.assertEqual(found, main.ssh_sources(call_for("create", objects=objects(security={**security, "ssh": ssh}))))


if __name__ == "__main__":
    unittest.main()
