"""The erase image boots on the installer runtime as Lorax ships it and raises the frozen boot network itself.

The network vectors hold the typed boot-network facts of the installer's own inputs (internal/managedos/physicalerase
TestEraseBootNetworkVectorsAreTheInstallersOwnFacts proves each one is), so the erase image is held to every
network the installer writes, a bond option with + or a comma-valued one included, and the Go predicate and this
renderer refuse the same facts."""

import base64
import inspect
import json
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils import physical_erase_boot as boot
from ansible_collections.bootwright.core.plugins.module_utils import physical_erase_runtime as runtime
from ansible_collections.bootwright.core.plugins.module_utils import physical_erase_worker as worker
from ansible_collections.bootwright.core.plugins.module_utils import physical_machine_identity

# Binaries the RHEL 9 installer runtime keeps: Lorax's runtime-cleanup.tmpl
# strips coreutils' base64 and shadow-utils' usermod, among others.
INSTALLER_RUNTIME = {
    "/usr/bin/python3", "/usr/bin/findmnt", "/usr/bin/systemctl", "/usr/sbin/dmsetup", "/usr/sbin/sshd",
    "/usr/sbin/chpasswd", "/usr/bin/anaconda", "/usr/sbin/anaconda",
}
PRE_COMMANDS = {"umask", "fail_closed()", "trap", "set", "test", "mkdir", "cat", "systemctl", "nmcli", "fail_closed", "/usr/bin/python3"}
NETWORKS = Path(__file__).parent / "goldens" / "physical_erase_boot_networks.json"
BOND_VLAN = {"address": "198.51.100.20", "prefix": 24, "gateway": "198.51.100.1", "interface": "bond0.120", "type": "vlan", "vlanBase": "bond0",
             "vlanID": 120, "bondPorts": ["enp1s0", "enp2s0"], "bondOptions": ["mode=active-backup", "miimon=100"]}


def pre_script(rendered):
    return rendered.split("%pre --erroronfail --interpreter=/bin/bash\n", 1)[1].split("\n%end\n", 1)[0]


def commands(script):
    """The first word of each %pre line outside a here-document."""
    words, closing = [], None
    for line in script.splitlines():
        if closing:
            closing = None if line == closing else closing
            continue
        words.append(line.split()[0])
        marker = re.search(r"<<'([A-Z_]+)'$", line)
        closing = marker.group(1) if marker else None
    return words


class InstallerRuntimeTests(unittest.TestCase):
    def test_the_pre_decodes_every_payload_file_without_a_command_from_path(self):
        rendered = boot.kickstart(BOND_VLAN, {"request": "frozen"}, "PRIVATE KEY", "ssh-ed25519 AAAA fleet")
        lines = pre_script(rendered).splitlines()
        start = next(index for index, line in enumerate(lines) if line.startswith(boot.DECODE))
        end = next(index for index, line in enumerate(lines) if line.startswith(boot.DECODE + " > " + boot.PROFILES + "/"))
        with tempfile.TemporaryDirectory() as ram:
            script = "\n".join(lines[start:end]).replace(boot.RAM + "/", ram + "/").replace("/usr/bin/python3", sys.executable)
            # pylint: disable-next=ansible-bad-function
            answer = subprocess.run(["/bin/bash", "-euo", "pipefail", "-c", script], env={"PATH": "/nonexistent"},
                                    capture_output=True, timeout=60, check=False)
            self.assertEqual(answer.returncode, 0, answer.stderr)
            shipped = {path.name: path.read_bytes() for path in Path(ram).iterdir()}
        self.assertEqual(shipped["runtime.py"], inspect.getsource(runtime).encode())
        self.assertEqual(shipped["physical_erase_worker.py"], inspect.getsource(worker).encode())
        self.assertEqual(shipped["request.json"], b'{"request": "frozen"}')
        self.assertEqual(shipped["host-key"], b"PRIVATE KEY")
        self.assertEqual(shipped["authorized_keys"], b"restrict ssh-ed25519 AAAA fleet\n")

    def test_the_pre_runs_only_shell_builtins_and_commands_the_installer_runtime_keeps(self):
        script = pre_script(boot.kickstart(BOND_VLAN, {}, "PRIVATE", "ssh-ed25519 AAAA fleet"))
        self.assertLessEqual(set(commands(script)), PRE_COMMANDS)
        self.assertNotIn("base64 ", script)

    def test_the_ram_payload_names_only_binaries_the_installer_runtime_keeps(self):
        for module in (runtime, worker, physical_machine_identity, bounded_process):
            named = set(re.findall(r'"(/usr/s?bin/[A-Za-z0-9._-]+)"', inspect.getsource(module)))
            with self.subTest(module=module.__name__):
                self.assertLessEqual(named, INSTALLER_RUNTIME)


class NetworkProfileTests(unittest.TestCase):
    def test_every_line_the_installer_writes_renders_its_profiles(self):
        vectors = json.loads(NETWORKS.read_text(encoding="utf-8"))["carried"]
        self.assertEqual({vector["name"] for vector in vectors},
                         {"ethernet", "bond-layer3+4", "bond-arp-targets", "vlan", "vlan-over-bond", "vlan-over-bond-plus-names", "vlan-long-name"})
        for vector in vectors:
            with self.subTest(name=vector["name"]):
                profiles, activation = boot.network_profiles(vector["fact"])
                self.assertEqual(profiles, vector["profiles"])
                self.assertEqual(activation, vector["activation"])

    def test_the_pre_raises_each_profile_before_any_erase_starts(self):
        vector = next(vector for vector in json.loads(NETWORKS.read_text(encoding="utf-8"))["carried"] if vector["name"] == "vlan-over-bond")
        script = pre_script(boot.kickstart(vector["fact"], {}, "PRIVATE", "ssh-ed25519 AAAA fleet"))
        lines = script.splitlines()
        written = {}
        for index, line in enumerate(lines):
            if line.startswith(boot.DECODE + " > " + boot.PROFILES + "/"):
                written[line.split(" > " + boot.PROFILES + "/", 1)[1].split(" ", 1)[0]] = base64.b64decode(lines[index + 1]).decode()
        self.assertEqual(written, vector["profiles"])
        raised = [lines.index("nmcli --wait 120 connection up id " + name) for name in vector["activation"]]
        self.assertEqual(raised, sorted(raised))
        self.assertLess(lines.index("nmcli connection reload"), raised[0])
        self.assertLess(raised[-1], lines.index("systemctl start --no-block bootwright-erase.service"))
        self.assertIn("set -euo pipefail", lines[:lines.index("nmcli connection reload")])

    def test_a_rebuild_renders_the_same_profiles(self):
        for vector in json.loads(NETWORKS.read_text(encoding="utf-8"))["carried"]:
            with self.subTest(name=vector["name"]):
                self.assertEqual(boot.network_profiles(vector["fact"]), boot.network_profiles(vector["fact"]))

    def test_a_fact_the_installer_never_writes_refuses_before_the_build(self):
        refused = json.loads(NETWORKS.read_text(encoding="utf-8"))["refused"]
        ethernet = {"address": "192.0.2.10", "prefix": 24, "interface": "eno1", "type": "ethernet"}
        malformed = [None, "network --bootproto=static", dict(ethernet, hostname="metal-01"), dict(ethernet, nameservers=["192.0.2.53"]),
                     {key: value for key, value in ethernet.items() if key != "type"}, dict(ethernet, prefix="24"), dict(ethernet, prefix=True),
                     dict(ethernet, bondPorts="eno2"), dict(ethernet, gateway=None)]
        for fact in [vector["fact"] for vector in refused] + malformed:
            with self.subTest(fact=fact), self.assertRaisesRegex(worker.Refusal, "^install-network$"):
                boot.network_profiles(fact)
            with self.subTest(fact=fact), self.assertRaisesRegex(worker.Refusal, "^install-network$"):
                boot.kickstart(fact, {}, "PRIVATE", "ssh-ed25519 AAAA fleet")

    def test_the_kickstart_network_line_is_the_installers_grammar_of_the_fact(self):
        rendered = boot.kickstart(BOND_VLAN, {}, "PRIVATE", "ssh-ed25519 AAAA fleet").splitlines()[0]
        self.assertEqual(rendered, "network --bootproto=static --device=bond0 --bondslaves=enp1s0,enp2s0 --bondopts=mode=active-backup,miimon=100 "
                                   "--vlanid=120 --interfacename=bond0.120 --ip=198.51.100.20 --netmask=255.255.255.0 --onboot=on --activate "
                                   "--gateway=198.51.100.1")
