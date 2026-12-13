"""The installed manager needs only declarative files and OpenSSH."""

import base64
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_tunnel as tunnel, ceph_tunnel_custody


class NativeTransport(unittest.TestCase):
    def setUp(self):
        self.request = {
            "version": "ceph-core-v1", "owner": "test", "clusterSSHTransport": "verifiedTunnel",
            "fsid": "11111111-1111-4111-8111-111111111111", "clusterSSHUser": "cephadm",
            "hosts": [{"name": "east", "address": "192.0.2.2", "port": 22},
                      {"name": "west", "address": "2001:db8::1", "port": 2222}],
        }

    def test_manager_has_no_bootwright_program(self):
        key = "ssh-ed25519 " + base64.b64encode(b"\x00\x00\x00\x0bssh-ed25519" + b"\x00\x00\x00\x20" + b"a" * 32).decode()
        known = f"192.0.2.2 {key}\n[2001:db8::1]:2222 {key}\n"
        files = tunnel.bundle(self.request, b"fixture", known.encode(), public=key)
        self.assertEqual(set(files), {"identity", "known_hosts", "native_config", "outer_config", "manifest.json"})
        self.assertEqual(set(files), ceph_tunnel_custody.SLOTS["transport-original"])
        config = files["native_config"].decode()
        commands = [shlex.split(line)[1:] for line in config.splitlines() if line.startswith("  ProxyCommand ")]
        self.assertEqual(len(commands), 3)
        for argv, host in zip(commands, self.request["hosts"]):
            self.assertEqual(argv[0], "/usr/bin/ssh")
            self.assertEqual(argv[-8:], ["-l", "cephadm", "-p", str(host["port"]), "-W", "127.0.0.1:22", "--", host["address"]])
        self.assertEqual(commands[-1], ["/usr/bin/false"])
        self.assertIn(b"StrictHostKeyChecking yes", files["outer_config"])
        self.assertIn(b"UserKnownHostsFile " + tunnel.CONTAINER_ROOT.encode() + b"/known_hosts", files["outer_config"])

    @unittest.skipUnless(shutil.which("ssh"), "OpenSSH client required")
    def test_openssh_resolves_routes_without_a_connection(self):
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "config"
            config.write_bytes(tunnel.native_configuration(self.request))
            for address in ("192.0.2.2", "2001:db8::1", "192.0.2.99"):
                options = subprocess.check_output(["ssh", "-G", "-F", str(config), address],
                                                  stderr=subprocess.DEVNULL, text=True)
                command, = [line for line in options.splitlines() if line.startswith("proxycommand ")]
                if address == "192.0.2.99":
                    self.assertEqual(command, "proxycommand /usr/bin/false")
                else:
                    self.assertTrue(command.startswith("proxycommand /usr/bin/ssh "))
                    self.assertTrue(command.endswith("-- " + address))

    def test_refuse_command_interpolation(self):
        for user in ("cephadm -o", "%h", "user\nHost *", "$(id)"):
            with self.assertRaises(tunnel.TunnelRefusal):
                tunnel.native_configuration(dict(self.request, clusterSSHUser=user))


if __name__ == "__main__":
    unittest.main()
