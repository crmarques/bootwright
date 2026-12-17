"""The installed manager needs only declarative files and OpenSSH."""

import base64
import json
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile
import sys
import types
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_evidence, ceph_host_image_probe, ceph_host_runtime, ceph_native
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_bootstrap as bootstrap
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


def public(key_type):
    name = key_type.encode()
    return key_type + " " + base64.b64encode(len(name).to_bytes(4, "big") + name + b"\x00\x00\x00\x20" + b"a" * 32).decode()


# The client back-end crypto-policies writes under FIPS: no HostKeyAlgorithms, its signature set as PubkeyAcceptedAlgorithms.
FIPS_POLICY = """Ciphers aes256-gcm@openssh.com,aes256-ctr,aes128-gcm@openssh.com,aes128-ctr
MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-512-etm@openssh.com,hmac-sha2-256,hmac-sha2-512
GSSAPIKexAlgorithms gss-nistp256-sha256-,gss-group14-sha256-,gss-group16-sha512-
KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group14-sha256,diffie-hellman-group16-sha512
PubkeyAcceptedAlgorithms ecdsa-sha2-nistp256,ecdsa-sha2-nistp256-cert-v01@openssh.com,ecdsa-sha2-nistp384,rsa-sha2-256,rsa-sha2-512
CASignatureAlgorithms ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,rsa-sha2-256,rsa-sha2-512
RequiredRSASize 2048
"""
SIGNATURES = "ecdsa-sha2-nistp256,ecdsa-sha2-nistp256-cert-v01@openssh.com,ecdsa-sha2-nistp384,rsa-sha2-256,rsa-sha2-512"


def fips_request():
    return {
        "version": "ceph-core-v1", "owner": "test", "clusterSSHTransport": "verifiedTunnel",
        "fsid": "11111111-1111-4111-8111-111111111111", "clusterSSHUser": "cephadm",
        "hosts": [{"name": "east", "address": "192.0.2.2", "port": 22}, {"name": "west", "address": "192.0.2.3", "port": 22}],
        "security": {"fips": True},
    }


def known_hosts(west="ecdsa-sha2-nistp256"):
    return ("192.0.2.2 " + public("ecdsa-sha2-nistp256") + "\n192.0.2.3 " + public(west) + "\n").encode()


# What an image's AsyncSSH could implement: every FIPS name, Curve25519 and ChaCha20, but no ML-KEM or sntrup761 hybrid.
SUPPORTED = {
    "Ciphers": ["chacha20-poly1305@openssh.com", "aes256-gcm@openssh.com", "aes128-gcm@openssh.com", "aes256-ctr", "aes192-ctr", "aes128-ctr"],
    "MACs": ["umac-64-etm@openssh.com", "hmac-sha2-256-etm@openssh.com", "hmac-sha2-512-etm@openssh.com", "hmac-sha2-256", "hmac-sha2-512",
             "hmac-sha1"],
    "KexAlgorithms": ["curve25519-sha256", "ecdh-sha2-nistp256", "ecdh-sha2-nistp384", "ecdh-sha2-nistp521", "diffie-hellman-group14-sha256",
                      "diffie-hellman-group16-sha512"],
    "HostKeyAlgorithms": ["ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "rsa-sha2-256", "rsa-sha2-512",
                          "ecdsa-sha2-nistp256-cert-v01@openssh.com"],
}


class FIPSNarrowing(unittest.TestCase):
    """cephadm's own sessions and the OpenSSH hop under them carry the manager's crypto policy, as the image implements it."""

    def setUp(self):
        self.request = fips_request()

    def known(self, west="ecdsa-sha2-nistp256"):
        return known_hosts(west)

    def fips_bundle(self, key="ecdsa-sha2-nistp256", known=None, policy=FIPS_POLICY, fips=True, supported=None):
        return tunnel.bundle(self.request, b"fixture", known or self.known(), policy, public=public(key), fips=fips,
                             supported=supported or SUPPORTED)

    def test_native_configuration_carries_the_policy(self):
        # Proves: CEPH-91
        files = self.fips_bundle()
        config = files["native_config"].decode()
        lines = [line.strip() for line in config.splitlines()]
        self.assertIn("Ciphers aes256-gcm@openssh.com,aes256-ctr,aes128-gcm@openssh.com,aes128-ctr", lines)
        self.assertIn("MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-512-etm@openssh.com,hmac-sha2-256,hmac-sha2-512", lines)
        self.assertIn("KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group14-sha256,"
                      "diffie-hellman-group16-sha512", lines)
        self.assertIn("HostKeyAlgorithms " + SIGNATURES, lines)
        self.assertNotIn("25519", config)
        self.assertNotIn("chacha20", config)
        self.assertNotIn("RequiredRSASize", config)
        self.assertLess(lines.index("HostKeyAlgorithms " + SIGNATURES), lines.index("ProxyCommand /usr/bin/false"))
        self.assertEqual(json.loads(files["manifest.json"])["nativeDropped"], {})

    def test_unimplemented_names_are_left_out_and_recorded(self):
        # Proves: CEPH-91
        policy = FIPS_POLICY.replace("KexAlgorithms ", "KexAlgorithms mlkem768nistp256-sha256,").replace(
            "MACs ", "MACs hmac-sha2-256-etm@example.com,")
        files = self.fips_bundle(policy=policy)
        lines = [line.strip() for line in files["native_config"].decode().splitlines()]
        self.assertIn("KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group14-sha256,"
                      "diffie-hellman-group16-sha512", lines)
        self.assertNotIn("mlkem", files["native_config"].decode())
        self.assertEqual(json.loads(files["manifest.json"])["nativeDropped"],
                         {"MACs": ["hmac-sha2-256-etm@example.com"], "KexAlgorithms": ["mlkem768nistp256-sha256"]})
        default = ("Ciphers aes256-gcm@openssh.com,chacha20-poly1305@openssh.com\nMACs hmac-sha2-256-etm@openssh.com\n"
                   "KexAlgorithms mlkem768x25519-sha256,sntrup761x25519-sha512@openssh.com,curve25519-sha256,ecdh-sha2-nistp256\n"
                   "PubkeyAcceptedAlgorithms ssh-ed25519,ecdsa-sha2-nistp256,webauthn-sk-ecdsa-sha2-nistp256@openssh.com\n")
        directives, dropped = tunnel.native_directives(default, SUPPORTED)
        self.assertEqual(dict(directives)["KexAlgorithms"], "curve25519-sha256,ecdh-sha2-nistp256")
        self.assertEqual(dropped, {"KexAlgorithms": ["mlkem768x25519-sha256", "sntrup761x25519-sha512@openssh.com"],
                                   "HostKeyAlgorithms": ["webauthn-sk-ecdsa-sha2-nistp256@openssh.com"]})
        self.assertEqual(ceph_host_runtime.dropped_algorithms({"policy": default, "sshAlgorithms": SUPPORTED}), dropped)
        self.assertTrue(ceph_evidence.ssh_dropped(dropped))

    def test_an_empty_intersection_refuses(self):
        # Proves: CEPH-91
        kex = next(line for line in FIPS_POLICY.splitlines() if line.startswith("KexAlgorithms "))
        with self.assertRaises(tunnel.TunnelRefusal) as refused:
            self.fips_bundle(policy=FIPS_POLICY.replace(kex, "KexAlgorithms mlkem768nistp256-sha256"))
        self.assertEqual(str(refused.exception), "fips-policy")
        with self.assertRaises(tunnel.AlgorithmRefusal) as refused:
            tunnel.native_directives("KexAlgorithms mlkem768x25519-sha256,sntrup761x25519-sha512@openssh.com\n", SUPPORTED)
        self.assertEqual((str(refused.exception), refused.exception.directive), ("tunnel-algorithms-excluded", "KexAlgorithms"))

    def test_an_unreported_list_is_never_narrowed_blind(self):
        # Proves: CEPH-91
        unknown = dict(SUPPORTED, KexAlgorithms=None)
        directives, dropped = tunnel.native_directives(FIPS_POLICY, unknown)
        self.assertNotIn("KexAlgorithms", dict(directives))
        self.assertEqual(dropped, {})
        with self.assertRaises(tunnel.TunnelRefusal) as refused:
            self.fips_bundle(supported=unknown)
        self.assertEqual(str(refused.exception), "fips-policy")
        self.assertNotIn(b"Ciphers", tunnel.bundle(self.request, b"fixture", self.known(), FIPS_POLICY, public=public("ssh-rsa"))["native_config"])

    def test_policy_free_configuration_is_unchanged(self):
        # Proves: CEPH-91
        config = tunnel.native_configuration(self.request).decode()
        for name in tunnel.NATIVE_DIRECTIVES:
            self.assertNotIn(name, config)
        explicit = tunnel.native_directives("HostKeyAlgorithms ecdsa-sha2-nistp256\n" + FIPS_POLICY, SUPPORTED)[0]
        self.assertEqual(dict(explicit)["HostKeyAlgorithms"], "ecdsa-sha2-nistp256")

    def test_manifest_reproduces_the_native_configuration(self):
        # Proves: CEPH-91
        files = self.fips_bundle()
        manifest = tunnel.validate_manifest(json.loads(files["manifest.json"]))
        self.assertEqual(tunnel.native_configuration(tunnel.manifest_request(manifest), manifest["nativePolicy"]), files["native_config"])
        self.assertNotEqual(tunnel.native_configuration(tunnel.manifest_request(manifest)), files["native_config"])
        forged = dict(manifest, nativePolicy=[["Ciphers", "chacha20-poly1305@openssh.com"]])
        with self.assertRaises(tunnel.TunnelRefusal):
            tunnel.validate_manifest(forged)

    @unittest.skipUnless(shutil.which("ssh"), "OpenSSH client required")
    def test_openssh_reads_the_narrowed_lists(self):
        # Proves: CEPH-91
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "config"
            config.write_bytes(self.fips_bundle()["native_config"])
            options = subprocess.check_output(["ssh", "-G", "-F", str(config), "192.0.2.2"], stderr=subprocess.DEVNULL, text=True)
            values = dict(line.split(" ", 1) for line in options.splitlines() if " " in line)
            self.assertEqual(values["ciphers"], "aes256-gcm@openssh.com,aes256-ctr,aes128-gcm@openssh.com,aes128-ctr")
            self.assertEqual(values["hostkeyalgorithms"], SIGNATURES)

    def test_outer_hop_narrows_by_the_signature_list(self):
        # Proves: CEPH-91
        outer = self.fips_bundle()["outer_config"].decode()
        self.assertIn("Host 192.0.2.2\n  HostKeyAlgorithms ecdsa-sha2-nistp256\n", outer)
        rsa = self.fips_bundle(known=self.known(west="ssh-rsa"))["outer_config"].decode()
        self.assertIn("Host 192.0.2.3\n  HostKeyAlgorithms rsa-sha2-512,rsa-sha2-256\n", rsa)
        with self.assertRaises(tunnel.HostKeyRefusal) as refused:
            self.fips_bundle(known=self.known(west="ssh-ed25519"))
        self.assertEqual((str(refused.exception), refused.exception.host, refused.exception.key_type),
                         ("tunnel-host-key-excluded", "west", "ssh-ed25519"))

    def test_fips_refuses_a_policy_that_leaves_a_default(self):
        # Proves: CEPH-91
        for policy in ("", FIPS_POLICY.replace("Ciphers", "#Ciphers"), FIPS_POLICY.replace("Ciphers ", "Ciphers +"),
                       FIPS_POLICY.replace("PubkeyAcceptedAlgorithms", "CASignatureAlgorithms")):
            with self.assertRaises(tunnel.TunnelRefusal) as refused:
                self.fips_bundle(policy=policy)
            self.assertEqual(str(refused.exception), "fips-policy")
        self.assertIn(b"Ciphers +aes", self.fips_bundle(policy=FIPS_POLICY.replace("Ciphers ", "Ciphers +"), fips=False)["native_config"])

    def test_cluster_key_must_be_admitted(self):
        # Proves: CEPH-92
        for key, policy, fips in (("ssh-ed25519", FIPS_POLICY, True), ("ssh-ed25519", FIPS_POLICY, False),
                                  ("ssh-ed25519", FIPS_POLICY.replace("PubkeyAcceptedAlgorithms ", "PubkeyAcceptedAlgorithms ssh-ed25519,"), True),
                                  ("ecdsa-sha2-nistp521", FIPS_POLICY, True)):
            with self.assertRaises(tunnel.IdentityRefusal) as refused:
                self.fips_bundle(key=key, policy=policy, fips=fips)
            self.assertEqual((str(refused.exception), refused.exception.key_type), ("tunnel-identity-excluded", key))
        self.assertIn("identity", self.fips_bundle(key="ssh-rsa"))
        self.assertIn("identity", tunnel.bundle(self.request, b"fixture", self.known(), "", public=public("ssh-ed25519")))


def fake_asyncssh(honoured, getters=("encryption", "mac", "kex", "public_key", "certificate")):
    """A stand-in AsyncSSH: its parser applies the directives it honours, and it exports the algorithm getters it is given."""
    class Options:
        def __init__(self, config, **unused):
            values = dict(line.strip().split(" ", 1) for line in Path(config[0]).read_text().splitlines() if line.startswith("  "))
            self.proxy_command = values["ProxyCommand"].split()
            self.encryption_algs, self.mac_algs, self.kex_algs = (
                [value.encode() for value in values[name].split(",")] if name in honoured else [b"default"]
                for name in ("Ciphers", "MACs", "KexAlgorithms"))
    lists = {"encryption": [b"aes256-ctr", b"aes128-gcm@openssh.com"], "mac": [b"hmac-sha2-256"], "kex": [b"ecdh-sha2-nistp256"],
             "public_key": [b"ecdsa-sha2-nistp256", b"rsa-sha2-256"], "certificate": [b"ecdsa-sha2-nistp256-cert-v01@openssh.com"]}
    module = types.SimpleNamespace(SSHClientConnectionOptions=Options)
    for name in getters:
        setattr(module, "get_" + name + "_algs", lambda name=name: list(lists[name]))
    return module


class ImageParser(unittest.TestCase):
    def test_parser_must_apply_algorithm_lists(self):
        # Proves: CEPH-91
        ceph_host_image_probe.prove_parser(fake_asyncssh({"Ciphers", "MACs", "KexAlgorithms"}))
        for honoured in ({"MACs", "KexAlgorithms"}, {"Ciphers", "KexAlgorithms"}, {"Ciphers", "MACs"}):
            with self.assertRaises(ValueError):
                ceph_host_image_probe.prove_parser(fake_asyncssh(honoured))

    def test_probe_reports_what_the_image_implements(self):
        # Proves: CEPH-91
        reported = ceph_host_image_probe.supported_algorithms(fake_asyncssh(set()))
        self.assertEqual(reported, {"Ciphers": ["aes256-ctr", "aes128-gcm@openssh.com"], "MACs": ["hmac-sha2-256"],
                                    "KexAlgorithms": ["ecdh-sha2-nistp256"],
                                    "HostKeyAlgorithms": ["ecdsa-sha2-nistp256", "rsa-sha2-256", "ecdsa-sha2-nistp256-cert-v01@openssh.com"]})
        self.assertEqual(tunnel.supported_algorithms(reported), reported)
        partial = ceph_host_image_probe.supported_algorithms(fake_asyncssh(set(), getters=("encryption", "mac", "public_key")))
        self.assertEqual((partial["KexAlgorithms"], partial["HostKeyAlgorithms"]), (None, ["ecdsa-sha2-nistp256", "rsa-sha2-256"]))
        nested = types.SimpleNamespace(kex=types.SimpleNamespace(get_kex_algs=lambda: [b"ecdh-sha2-nistp384"]))
        self.assertEqual(ceph_host_image_probe.algorithm_names(nested, ("kex", "get_kex_algs")), ["ecdh-sha2-nistp384"])
        self.assertIsNone(ceph_host_image_probe.algorithm_names(types.SimpleNamespace(), ("kex", "get_kex_algs")))


class Recorded:
    def __init__(self, values):
        self.values = values

    def read(self, key):
        return self.values.get(key)


class BootstrapReadBack(unittest.TestCase):
    """The stored cephadm configuration is proved against the narrowing the published bundle recorded."""

    def files(self, policy=FIPS_POLICY):
        return tunnel.bundle(fips_request(), b"fixture", known_hosts(), policy, public=public("ecdsa-sha2-nistp256"),
                             fips=True, supported=SUPPORTED)

    def worker(self, stored):
        record = {"custodyID": "fixture", "manifest": json.loads(self.files()["manifest.json"])}
        markers = Recorded({ceph_native.journal_key("transport", "ready"): record})
        texts = {("cephadm", "get-ssh-config"): stored, ("cephadm", "get-user"): b"cephadm\n"}
        return types.SimpleNamespace(request=fips_request(), markers=markers, ceph_text=lambda *args: texts[args],
                                     native_coordinate=lambda: "native", manager_policy=lambda: FIPS_POLICY, manager_algorithms=lambda: SUPPORTED)

    def test_read_back_needs_the_policy_directives(self):
        # Proves: CEPH-91
        wanted = self.files()["native_config"]
        bootstrap.Bootstrap(self.worker(wanted + b"\n")).verify_tunnel_configuration()
        with self.assertRaises(ceph_native.Refusal) as refused:
            bootstrap.Bootstrap(self.worker(tunnel.native_configuration(fips_request()))).verify_tunnel_configuration()
        self.assertEqual(str(refused.exception), "native-tunnel-unproved")

    def test_refusals_are_named_native_failures(self):
        # Proves: CEPH-91, CEPH-92
        subject = bootstrap.Bootstrap(self.worker(b""))

        def identity():
            raise tunnel.IdentityRefusal("ssh-ed25519")

        def policy():
            raise tunnel.TunnelRefusal("fips-policy")

        def algorithms():
            raise tunnel.AlgorithmRefusal("KexAlgorithms")

        for render, reason in ((identity, "tunnel-identity-excluded"), (policy, "fips-policy"), (algorithms, "tunnel-algorithms-excluded")):
            with self.assertRaises(ceph_native.NativeFailure) as refused:
                subject._tunnel_host_keys(render)  # pylint: disable=protected-access
            self.assertEqual(str(refused.exception), reason)
        with self.assertRaises(tunnel.TunnelRefusal):
            subject._tunnel_host_keys(lambda: tunnel.require(False))  # pylint: disable=protected-access


if __name__ == "__main__":
    unittest.main()


