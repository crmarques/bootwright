"""The day-2 host add-ons for a Machine: rhel-time-sync, rhel-hostname and rhel-ssh-sources.

Each module runs here against a fake host that answers the vendor commands from a small state; nothing
touches a real host, a network or a service.
"""

import ipaddress
import runpy
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ADDONS = ROOT / "addons"


def load(addon, module):
    return runpy.run_path(str(ADDONS / addon / "ansible/library" / (module + ".py")))


class FakeTimeHost:
    """chrony.conf, chronyd and the clock of one host."""

    def __init__(self, code, conf, enabled=True, active=True, syncs=True, conflict=None, package=True):
        self.code = code
        self.conf = conf
        self.units = {"chronyd": [enabled, active]}
        self.syncs = syncs
        self.conflict = conflict
        self.package_present = package
        self.calls = []
        self.now = 0

    def read(self):
        return self.conf

    def write(self, data):
        self.conf = data
        self.calls.append("write")

    def unit(self, verb, name):
        if name == "chronyd.service" or name == "chronyd":
            state = self.units["chronyd"]
            return {"is-enabled": "enabled" if state[0] else "disabled", "is-active": "active" if state[1] else "inactive"}[verb]
        if name == self.conflict:
            return "enabled" if verb == "is-enabled" else "active"
        return "disabled" if verb == "is-enabled" else "inactive"

    def conflicts(self):
        self.code["Host"].conflicts(self)

    def package(self):
        if not self.package_present:
            raise self.code["Refusal"]("missing", "package")

    def chronyd(self):
        return tuple(self.units["chronyd"])

    def succeed(self, argv):
        verb, name = argv[1], argv[2]
        self.calls.append(verb)
        state = self.units[name]
        if verb == "enable":
            state[0] = True
        elif verb == "disable":
            state[0] = False
        elif verb == "restart":
            state[1] = True
        elif verb == "stop":
            state[1] = False

    def synchronized(self):
        return self.syncs and self.units["chronyd"][1] and b"server 192.0.2.53 iburst" in self.conf

    def await_sync(self):
        return self.synchronized()


class TimeSync(unittest.TestCase):
    def setUp(self):
        self.code = load("rhel-time-sync", "rhel_time_sync")
        self.servers = ["192.0.2.53", "ntp.example.com"]
        self.original = b"# conf\npool 2.rhel.pool.ntp.org iburst\ndriftfile /var/lib/chrony/drift\nrtcsync\n"

    def host(self, **kwargs):
        return FakeTimeHost(self.code, kwargs.pop("conf", self.original), **kwargs)

    # Proves: OS-63
    def test_rewritten_replaces_sources_and_keeps_other_lines(self):
        rewritten = self.code["rewritten"]
        data = b"# a\nserver old1 iburst\nPOOL old2\ndriftfile /d\npeer old3\n"
        self.assertEqual(rewritten(data, ["192.0.2.53", "b.example.com"]),
                         b"# a\nserver 192.0.2.53 iburst\nserver b.example.com iburst\ndriftfile /d\n")
        self.assertEqual(rewritten(b"rtcsync", ["192.0.2.53"]), b"server 192.0.2.53 iburst\nrtcsync")
        self.assertEqual(rewritten(b"rtcsync\n", ["192.0.2.53"]), b"server 192.0.2.53 iburst\nrtcsync\n")
        once = rewritten(self.original, self.servers)
        self.assertEqual(rewritten(once, self.servers), once)

    # Proves: OS-63
    def test_valid_servers(self):
        valid = self.code["valid_servers"]
        self.assertTrue(valid(["192.0.2.53", "2001:db8::1", "ntp.example.com"]))
        for bad in ([], "a", ["a", "a"], ["a b"], ["a\nserver b"], ["-a"], [1], ["x"] * 17, ["a;b"]):
            with self.subTest(bad=bad):
                self.assertFalse(valid(bad))

    # Proves: OS-63, OS-S13
    def test_apply_sets_servers_and_proves_the_clock(self):
        host = self.host(enabled=False, active=False)
        self.assertEqual(self.code["observe"](host, ["192.0.2.53"]), "absent")
        self.assertTrue(self.code["apply"](host, ["192.0.2.53"]))
        self.assertIn(b"server 192.0.2.53 iburst\n", host.conf)
        self.assertNotIn(b"pool", host.conf)
        self.assertIn(b"rtcsync", host.conf)
        self.assertEqual(self.code["observe"](host, ["192.0.2.53"]), "present")
        host.calls.clear()
        self.assertFalse(self.code["apply"](host, ["192.0.2.53"]))
        self.assertEqual(host.calls, [])

    # Proves: OS-63, OS-S13
    def test_unsynchronized_clock_restores_the_previous_state(self):
        host = self.host(enabled=False, active=False, syncs=False)
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["apply"](host, ["192.0.2.53"])
        self.assertEqual(caught.exception.check, "unproved")
        self.assertEqual(host.conf, self.original)
        self.assertEqual(host.units["chronyd"], [False, False])

    # Proves: OS-63
    def test_observe_is_partial_when_the_file_matches_but_the_clock_does_not(self):
        host = self.host(conf=self.code["rewritten"](self.original, ["192.0.2.53"]), syncs=False)
        self.assertEqual(self.code["observe"](host, ["192.0.2.53"]), "partial")
        host.syncs = True
        self.assertEqual(self.code["observe"](host, ["192.0.2.53"]), "present")

    # Proves: OS-63
    def test_refuses_another_time_service_and_a_missing_package(self):
        for conflict in ("systemd-timesyncd.service", "ntpd.service", "ntpsec.service", "openntpd.service", "timemaster.service"):
            host = self.host(conflict=conflict)
            with self.subTest(conflict=conflict), self.assertRaises(self.code["Refusal"]) as caught:
                self.code["apply"](host, ["192.0.2.53"])
            self.assertEqual(caught.exception.check, "service-conflict")
            self.assertEqual(host.conf, self.original)
        host = self.host(package=False)
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["apply"](host, ["192.0.2.53"])
        self.assertEqual(caught.exception.check, "package")
        self.assertEqual(host.conf, self.original)


class FakeHostname:
    def __init__(self, code, node, static):
        self.code = code
        self.state = [node, static]
        self.accept = True

    def names(self):
        return tuple(self.state)

    def run(self, argv):
        if argv[1] == "set-hostname" and self.accept:
            self.state = [argv[2], argv[2]]
            return 0, ""
        return 1, ""


class Hostname(unittest.TestCase):
    def setUp(self):
        self.code = load("rhel-hostname", "rhel_hostname")

    # Proves: OS-64, OS-S15
    def test_valid_hostname(self):
        valid = self.code["valid_hostname"]
        for good in ("arbiter", "arbiter.example.com", "a1-b2.example.com", "a" * 63 + ".example.com"):
            with self.subTest(good=good):
                self.assertTrue(valid(good))
        for bad in ("", "-a", "a-", "a..b", "a b", "a\n", "A.example.com", "a_b", "a" * 64, ".".join(["a" * 50] * 6), 5, None):
            with self.subTest(bad=bad):
                self.assertFalse(valid(bad))

    # Proves: OS-64, OS-S15
    def test_apply_sets_both_names_and_replays_as_a_noop(self):
        host = FakeHostname(self.code, "localhost", "")
        self.assertEqual(self.code["observe"](host, "arbiter.example.com"), "absent")
        self.assertTrue(self.code["apply"](host, "arbiter.example.com"))
        self.assertEqual(self.code["observe"](host, "arbiter.example.com"), "present")
        self.assertFalse(self.code["apply"](host, "arbiter.example.com"))

    # Proves: OS-64, OS-S15
    def test_a_refused_or_unproved_name_fails_the_step(self):
        host = FakeHostname(self.code, "old", "old")
        host.accept = False
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["apply"](host, "new.example.com")
        self.assertEqual(caught.exception.check, "write")
        host.accept = True
        host.names = lambda: ("new.example.com", "stale.example.com")
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["apply"](host, "new.example.com")
        self.assertEqual(caught.exception.check, "unproved")


class FakeFirewall:
    """firewalld with one zone, its permanent and runtime rich rules, and the route of the session."""

    def __init__(self, code, running=True, rules=()):
        self.code = code
        self.running = running
        self.permanent = list(rules)
        self.runtime = list(rules)
        self.log = []

    def run(self, argv):
        tool, args = argv[0], argv[1:]
        if tool.endswith("/ip"):
            return 0, '[{"dst":"203.0.113.10","dev":"eth0"}]'
        if args == ["--state"]:
            return (0, "running") if self.running else (252, "not running")
        if args == ["--get-zone-of-interface=eth0"]:
            return 0, "public"
        return 1, ""

    def firewall(self, *args):
        permanent = args[0] == "--permanent"
        rest = args[1:] if permanent else args
        rules = self.permanent if permanent else self.runtime
        self.log.append(rest[1])
        assert rest[0] == "--zone=public"
        if rest[1] == "--list-rich-rules":
            return "\n".join(rules)
        name, _, line = rest[1].partition("=")
        if name == "add-rich-rule":
            rules.append(line)
        elif name == "remove-rich-rule":
            rules.remove(line)
        return ""


def fake(code, **kwargs):
    host = FakeFirewall(code, **kwargs)
    real = code["Host"]()
    host.require_running = lambda: real.__class__.require_running(host)
    host.zone = lambda address: real.__class__.zone(host, address)
    host.listing = lambda zone, permanent: real.__class__.listing(host, zone, permanent)
    host.change = lambda zone, permanent, verb, line: real.__class__.change(host, zone, permanent, verb, line)
    return host


class SSHSources(unittest.TestCase):
    def setUp(self):
        self.code = load("rhel-ssh-sources", "rhel_ssh_sources")
        self.session = ipaddress.ip_address("203.0.113.10")
        self.sources = self.code["networks"](["198.51.100.0/24", "2001:db8::/32"])

    # Proves: OS-65
    def test_sources_are_addresses_or_cidrs_without_host_bits(self):
        networks = self.code["networks"]
        self.assertEqual([str(n) for n in networks(["192.0.2.5", "192.0.2.0/24"])], ["192.0.2.5/32", "192.0.2.0/24"])
        for bad in ([], "x", ["host.example.com"], ["192.0.2.5/24"], ["192.0.2.0/24 "], ["any"], [5], ["192.0.2.0/24\n"], ["0.0.0.0/33"],
                    ["192.0.2.%d" % n for n in range(65)]):
            with self.subTest(bad=bad):
                self.assertIsNone(networks(bad))

    # Proves: OS-65
    def test_session_address(self):
        session = self.code["session_address"]
        self.assertEqual(str(session("203.0.113.10 51234 192.0.2.7 22")), "203.0.113.10")
        self.assertEqual(str(session("::ffff:203.0.113.10 5 ::ffff:192.0.2.7 22")), "203.0.113.10")
        self.assertEqual(str(session("2001:db8::10 5 2001:db8::7 22")), "2001:db8::10")
        for bad in ("", "203.0.113.10", "x 1 2 3", None):
            with self.subTest(bad=bad), self.assertRaises(self.code["Refusal"]):
                session(bad)

    # Proves: OS-65
    def test_desired_rules_keep_the_session_and_end_with_the_reject(self):
        wanted = self.code["desired"](self.sources, self.session)
        self.assertEqual(wanted[-1], 'rule priority="-100" service name="ssh" reject')
        self.assertEqual(wanted[:-1], [
            'rule priority="-200" family="ipv4" source address="198.51.100.0/24" service name="ssh" accept',
            'rule priority="-200" family="ipv4" source address="203.0.113.10/32" service name="ssh" accept',
            'rule priority="-200" family="ipv6" source address="2001:db8::/32" service name="ssh" accept',
        ])
        again = self.code["desired"](self.sources + [ipaddress.ip_network("203.0.113.10/32")], self.session)
        self.assertEqual(again, wanted)

    # Proves: OS-65, OS-S14
    def test_apply_adds_accepts_before_the_reject_and_replays_as_a_noop(self):
        host = fake(self.code)
        self.assertEqual(self.code["observe"](host, self.sources, self.session), "absent")
        self.assertTrue(self.code["apply"](host, self.sources, self.session))
        for rules in (host.permanent, host.runtime):
            self.assertEqual(rules, self.code["desired"](self.sources, self.session))
        self.assertEqual(self.code["observe"](host, self.sources, self.session), "present")
        host.log.clear()
        self.assertFalse(self.code["apply"](host, self.sources, self.session))
        self.assertNotIn("add-rich-rule", " ".join(host.log))

    # Proves: OS-65, OS-S14
    def test_apply_removes_only_stale_rules_of_its_own_shape(self):
        foreign = 'rule family="ipv4" source address="192.0.2.99" service name="http" accept'
        stale = 'rule priority="-200" family="ipv4" source address="192.0.2.0/24" service name="ssh" accept'
        host = fake(self.code, rules=[foreign, stale])
        self.assertEqual(self.code["observe"](host, self.sources, self.session), "partial")
        self.assertTrue(self.code["apply"](host, self.sources, self.session))
        for rules in (host.permanent, host.runtime):
            self.assertIn(foreign, rules)
            self.assertNotIn(stale, rules)
            self.assertEqual([r for r in rules if r != foreign], self.code["desired"](self.sources, self.session))

    # Proves: OS-65, OS-S14
    def test_inactive_firewalld_is_refused_without_a_change(self):
        host = fake(self.code, running=False)
        for operation in (self.code["apply"], self.code["observe"]):
            with self.subTest(operation=operation), self.assertRaises(self.code["Refusal"]) as caught:
                operation(host, self.sources, self.session)
            self.assertEqual(caught.exception.check, "firewalld-inactive")
        self.assertEqual((host.permanent, host.runtime), ([], []))

    # Proves: OS-65
    def test_plan_names_missing_and_stale_rules(self):
        wanted = self.code["desired"](self.sources, self.session)
        add, remove = self.code["plan"](wanted[:1] + ["other"], wanted)
        self.assertEqual(add, wanted[1:])
        self.assertEqual(remove, [])


class NoRegistration(unittest.TestCase):
    # Proves: OS-66, OS-S16
    def test_no_shipped_machine_add_on_registers_or_unregisters_a_host(self):
        import re

        verbs = re.compile(r"""["']--?(?:register|unregister|clean)["']|\b(?:subscription-manager|rhsm)\W+(?:register|unregister|clean)\b""")
        for descriptor in ADDONS.glob("*/addon.yaml"):
            # rhel-update moves a registration only under OS-67, tested in SatelliteReregistration.
            if "kind: Machine" not in descriptor.read_text(encoding="utf-8") or descriptor.parent.name == "rhel-update":
                continue
            for path in descriptor.parent.glob("ansible/**/*"):
                if path.is_file():
                    with self.subTest(path=path.name):
                        self.assertIsNone(verbs.search(path.read_text(encoding="utf-8")), str(path))

    # Proves: OS-31, OS-67
    def test_the_update_module_never_cleans_forces_or_registers_through_the_cli(self):
        import re

        text = (ADDONS / "rhel-update/ansible/library/rhel_update.py").read_text(encoding="utf-8")
        self.assertIsNone(re.search(r"""rhsm\(\s*["'](?:clean|register)["']|["'](?:clean|--force|--insecure|--activationkey|--org)\b""", text))
        self.assertEqual(text.count('rhsm("unregister")'), 1)

    # Proves: OS-66, OS-S16
    def test_the_hostname_and_time_modules_name_no_registration_tool(self):
        for addon, module in (("rhel-hostname", "rhel_hostname"), ("rhel-time-sync", "rhel_time_sync"), ("rhel-ssh-sources", "rhel_ssh_sources")):
            text = (ADDONS / addon / "ansible/library" / (module + ".py")).read_text(encoding="utf-8")
            self.assertNotIn("subscription-manager", text)


CONSUMER_A = "11111111-1111-4111-8111-111111111111"
CONSUMER_B = "22222222-2222-4222-8222-222222222222"
ORGANIZATION = "org-fixture-value"
KEY = "activation-key-fixture-value"
BUNDLE = "-----BEGIN CERTIFICATE-----\nZmFrZQ==\n-----END CERTIFICATE-----\n"


class FakeRegisteredHost:
    """A real rhsm.conf file, the consumer certificate and the RHSM CLI and D-Bus API of one host."""

    def __init__(self, conf, server="sat-a.example.com", present=True, insecure="0"):
        self.conf = conf
        self.write("server", hostname=server, port="443", prefix="/subscription", insecure=insecure,
                   proxy_hostname="", proxy_port="", no_proxy="")
        self.present = present
        self.consumer = CONSUMER_A if present else None
        self.argv = []
        self.inputs = []
        self.registrations = []
        self.trusted = []
        self.prechecked = []
        self.interrupt = None
        self.dbus_error = None
        self.precheck_error = None
        self.unregister_code = 0
        self.refresh_code = 0

    def write(self, section, **settings):
        import configparser

        config = configparser.ConfigParser(interpolation=None)
        config.read(self.conf)
        if not config.has_section(section):
            config.add_section(section)
        for name, value in settings.items():
            config.set(section, name, value)
        with open(self.conf, "w", encoding="utf-8") as stream:
            config.write(stream)

    def setting(self, section, name):
        import configparser

        config = configparser.ConfigParser(interpolation=None)
        config.read(self.conf)
        return config.get(section, name)

    def precheck(self, url, bundle):
        self.argv.append(["precheck", url.hostname, str(url.port or 443)])
        self.prechecked.append(bundle)
        if self.precheck_error is not None:
            raise self.precheck_error

    def run(self, argv, **options):
        from types import SimpleNamespace

        self.argv.append(list(argv))
        self.inputs.append(repr(options.get("input")))
        verb = argv[1]
        if verb == "unregister":
            if self.unregister_code == 0:
                self.present, self.consumer = False, None
            return SimpleNamespace(returncode=self.unregister_code, stdout="", stderr="")
        if verb == "config":
            for item in argv[2:]:
                name, value = item[2:].split("=", 1)
                section, key = name.split(".", 1)
                self.write(section, **{key: value})
            return SimpleNamespace(returncode=0, stdout="", stderr="")
        if verb == "refresh":
            return SimpleNamespace(returncode=self.refresh_code, stdout="", stderr="")
        if verb == "identity" and self.present:
            return SimpleNamespace(returncode=0, stdout="system identity: " + self.consumer + "\nname: arbiter\norg ID: org\n"
                                   "environment name: lab/view\n", stderr="")
        return SimpleNamespace(returncode=1, stdout="", stderr="")

    def dbus(self):
        import json
        import types

        host = self
        dbus = types.ModuleType("dbus")
        dbus.exceptions = types.ModuleType("dbus.exceptions")
        dbus.connection = types.ModuleType("dbus.connection")

        class DBusException(Exception):
            def __init__(self, name, message):
                super().__init__(message)
                self.name, self.message = name, message

            def get_dbus_name(self):
                return self.name

            def get_dbus_message(self):
                return self.message

        class Remote:
            def get_object(self, *args, **options):
                return self

            def Start(self, locale, timeout):
                return "unix:abstract=fixture"

            def Stop(self, locale, timeout):
                return None

            def close(self):
                return None

            def RegisterWithActivationKeys(self, organization, keys, options, connection, locale, timeout):
                host.registrations.append((organization, list(keys), dict(options), dict(connection)))
                if host.interrupt == "register":
                    host.interrupt = None
                    raise InterruptedError
                if host.dbus_error is not None:
                    raise DBusException(*host.dbus_error)
                host.present, host.consumer = True, CONSUMER_B
                return json.dumps({"uuid": CONSUMER_B})

        dbus.exceptions.DBusException = DBusException
        dbus.SystemBus = Remote
        dbus.connection.Connection = lambda address: Remote()
        dbus.Interface = lambda remote, interface: remote
        dbus.Array = lambda values, signature: list(values)
        dbus.Dictionary = lambda values, signature: dict(values)
        return {"dbus": dbus, "dbus.exceptions": dbus.exceptions, "dbus.connection": dbus.connection}


# Like the RHEL 9 tool: without a terminal it refuses the login and exits 0;
# at a terminal it asks with input() and getpass, which reads /dev/tty.
FAKE_SUBSCRIPTION_MANAGER = r'''
import getpass
import json
import os
import sys

with open(CONFIG, encoding="utf-8") as stream:
    config = json.load(stream)
with open(RECORD, "a", encoding="utf-8") as stream:
    stream.write(json.dumps({"argv": sys.argv, "environ": dict(os.environ), "tty": os.isatty(0)}) + "\n")


def fail(text):
    print(config.get("out", ""))
    print(text, file=sys.stderr)
    sys.exit(config.get("code", 70))


if config.get("early"):
    fail(config["early"])
if not os.isatty(0):
    print("Error: --username is a required parameter in non-interactive mode.", file=sys.stderr)
    print("This operation requires user credentials")
    sys.exit(0)
os.close(os.open("/dev/tty", os.O_RDWR))
print("This operation requires user credentials", flush=True)
if config.get("stall"):
    input("Continue? [y/N] ")
username = input("Username: ")
password = getpass.getpass("Password: ")
if [username, password] != config["login"]:
    fail("Invalid Credentials")
if config.get("again"):
    getpass.getpass("Password: ")
if config.get("late") is not None:
    fail(config["late"])
print(config.get("answer", "Name: lab/view"))
'''


class FakeSubscriptionManager:
    """An executable subscription-manager that accepts a login only at its terminal prompts."""

    LOGIN = {"username": "operator-x7", "password": "synthetic-pass-9q"}

    def __init__(self, directory, **behaviour):
        import json
        import sys

        self.directory = Path(directory)
        self.config = self.directory / "config.json"
        self.record = self.directory / "record.jsonl"
        self.path = self.directory / "subscription-manager"
        self.config.write_text(json.dumps(dict(behaviour, login=[self.LOGIN["username"], self.LOGIN["password"]])))
        self.path.write_text("#!" + sys.executable + " -I\nCONFIG = " + repr(str(self.config)) + "\nRECORD = "
                             + repr(str(self.record)) + "\n" + FAKE_SUBSCRIPTION_MANAGER)
        self.path.chmod(0o700)

    def calls(self):
        import json

        if not self.record.exists():
            return []
        return [json.loads(line) for line in self.record.read_text().splitlines()]


class SatelliteLogin(unittest.TestCase):
    """SECRETS-73, PACKAGES-19, OS-61: the login reaches subscription-manager at its prompts, and a refusal is named by its cause."""

    def setUp(self):
        import tempfile

        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        # run_path returns a copy: the functions read their own globals.
        self.code = load("rhel-update", "rhel_update")["rhsm"].__globals__

    def fake(self, **behaviour):
        fake = FakeSubscriptionManager(self.directory.name, **behaviour)
        self.code["SUBSCRIPTION_MANAGER"] = str(fake.path)
        return fake

    def assertHidden(self, fake, *texts):
        import json

        login = FakeSubscriptionManager.LOGIN
        for text in (json.dumps(fake.calls()), *texts):
            self.assertNotIn(login["username"], text)
            self.assertNotIn(login["password"], text)

    def run_rhsm(self, stderr, args=("environments", "--list"), login=True, stdout=""):
        from types import SimpleNamespace
        from unittest.mock import patch

        if login:
            fake = self.fake(late=stderr, out=stdout)
            with self.assertRaises(self.code["Refusal"]) as caught:
                self.code["rhsm"](*args, login=dict(FakeSubscriptionManager.LOGIN))
            self.assertHidden(fake, str(caught.exception))
            return caught.exception.check
        result = SimpleNamespace(returncode=1, stdout=stdout, stderr=stderr)
        with patch("subprocess.run", return_value=result), self.assertRaises(self.code["Refusal"]) as caught:
            self.code["rhsm"](*args)
        return caught.exception.check

    # Proves: OS-61, OS-S20, SECRETS-3
    def test_the_fake_refuses_a_login_on_a_pipe_like_the_real_tool(self):
        import subprocess

        fake = self.fake()
        piped = subprocess.run([str(fake.path), "environments", "--list"], input="operator-x7\nsynthetic-pass-9q\n",
                               capture_output=True, text=True, start_new_session=True, timeout=60, check=False)
        self.assertEqual(piped.returncode, 0)
        self.assertIn("required parameter in non-interactive mode", piped.stderr)
        self.assertNotIn("Name:", piped.stdout)

    # Proves: OS-61, OS-S20, SECRETS-3
    def test_the_login_is_typed_at_the_terminal_prompts(self):
        for args in (("environments", "--list"), ("environments", "--set", "lab/view")):
            fake = self.fake(answer="Name: lab/view\nName: next/new")
            output = self.code["rhsm"](*args, login=dict(FakeSubscriptionManager.LOGIN))
            self.assertEqual(output, "Name: lab/view\nName: next/new", args)
            call = fake.calls()[-1]
            self.assertTrue(call["tty"])
            self.assertEqual(call["argv"][1:], list(args))
            self.assertHidden(fake, output)
        self.assertEqual(self.code["environments"]("--list", login=dict(FakeSubscriptionManager.LOGIN)),
                         ["lab/view", "next/new"])

    # Proves: OS-61, PACKAGES-19
    def test_without_a_login_the_credential_request_asks_for_one_whatever_the_exit_code(self):
        fake = self.fake()
        for option in ("--list", "--set"):
            with self.assertRaises(self.code["Refusal"]) as caught:
                self.code["rhsm"]("environments", option, *(("lab/view",) if option == "--set" else ()))
            self.assertEqual(caught.exception.check, "authorization", option)
        self.assertFalse(fake.calls()[-1]["tty"])
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["rhsm"]("release", "--list")
        self.assertEqual(caught.exception.check, "release-query")

    # Proves: OS-61, OS-S20, PACKAGES-19
    def test_a_prompt_that_never_comes_or_comes_again_ends_the_command(self):
        import time

        self.code["RHSM_TIMEOUT"] = 3
        for behaviour, check in (({"stall": True}, "login"), ({"again": True}, "login-prompt")):
            fake = self.fake(**behaviour)
            started = time.monotonic()
            with self.assertRaises(self.code["Refusal"]) as caught:
                self.code["rhsm"]("environments", "--list", login=dict(FakeSubscriptionManager.LOGIN))
            self.assertEqual(caught.exception.check, check, behaviour)
            self.assertTrue(fake.calls()[-1]["tty"])
            self.assertLess(time.monotonic() - started, 30)
            self.assertHidden(fake, str(caught.exception))

    # Proves: OS-61, OS-S19, PACKAGES-19
    def test_a_server_failure_before_the_prompts_is_not_a_bad_login(self):
        for text, check in (("Unable to reach the server at sat-a.example.com:443/rhsm", "server-unreachable"),
                            ("Unable to verify server's identity: certificate verify failed", "server-trust"),
                            ("Proxy error: unable to connect to proxy.example.com:3128", "server-proxy")):
            self.fake(early=text)
            with self.assertRaises(self.code["Refusal"]) as caught:
                self.code["rhsm"]("environments", "--list", login=dict(FakeSubscriptionManager.LOGIN))
            self.assertEqual(caught.exception.check, check, text)

    def test_refused_login(self):
        fake = self.fake()
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["rhsm"]("environments", "--list", login={"username": "operator-x7", "password": "wrong-pass-3"})
        self.assertEqual(caught.exception.check, "login-refused")
        self.assertHidden(fake, str(caught.exception))
        self.assertEqual(self.run_rhsm("Invalid Credentials"), "login-refused")
        self.assertEqual(self.run_rhsm("HTTP error (401 - Unauthorized)"), "login-refused")

    # Proves: OS-61, OS-S19, PACKAGES-19
    def test_a_connection_failure_is_not_a_bad_login(self):
        for output in ("Connection error: Connection refused (error code 111)", "Unable to reach the server",
                       "Network error, unable to connect to server.", "Request timed out",
                       "Name or service not known", "No route to host"):
            self.assertEqual(self.run_rhsm(output), "server-unreachable", output)
        self.assertEqual(self.run_rhsm("", stdout="Connection refused (error code 111)"), "server-unreachable")
        self.assertEqual(self.run_rhsm("Connection refused (error code 111)", login=False), "server-unreachable")

    # Proves: OS-61, PACKAGES-19
    def test_every_command_classifies_a_server_failure(self):
        for args in (("repos", "--list-enabled"), ("identity",), ("refresh",), ("release", "--list"),
                     ("environments", "--list-enabled")):
            self.assertEqual(self.run_rhsm("Connection error: Connection refused (error code 111)", args, login=False),
                             "server-unreachable", args)
            self.assertEqual(self.run_rhsm("SSLError: certificate verify failed", args, login=False), "server-trust", args)
            self.assertEqual(self.run_rhsm("Proxy error: 407", args, login=False), "server-proxy", args)

    # Proves: OS-61, OS-S19, PACKAGES-19
    def test_trust_proxy_and_permission_failures(self):
        self.assertEqual(self.run_rhsm("[SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed"), "server-trust")
        self.assertEqual(self.run_rhsm("self-signed certificate in certificate chain"), "server-trust")
        self.assertEqual(self.run_rhsm("Proxy error: Tunnel connection failed"), "server-proxy")
        self.assertEqual(self.run_rhsm("HTTP error (407 - Proxy Authentication Required)"), "server-proxy")
        self.assertEqual(self.run_rhsm("HTTP error (403 - Forbidden)"), "login-permission")
        # The RHEL 9 answer to a correct login without permission to change the host's view.
        self.assertEqual(self.run_rhsm("Access denied (HTTP error code 403: Forbidden)",
                                       ("environments", "--set", "lab/view")), "login-permission")
        self.assertEqual(self.run_rhsm("User operator is not authorized to view environments"), "login-permission")
        self.assertEqual(self.run_rhsm("Insufficient permissions"), "login-permission")

    # Proves: OS-61, PACKAGES-19
    def test_permission_and_credential_text_without_a_login_keeps_the_command_check(self):
        self.assertEqual(self.run_rhsm("HTTP error (403 - Forbidden)", ("release", "--list"), login=False), "release-query")
        self.assertEqual(self.run_rhsm("Invalid Credentials", ("release", "--list"), login=False), "release-query")

    def test_an_unclassified_failure_keeps_the_login_check(self):
        self.assertEqual(self.run_rhsm("Something else went wrong"), "login")


class SatelliteReregistration(unittest.TestCase):
    """OS-67: a binding that names reregisterFrom moves the registration to the declared Satellite."""

    def setUp(self):
        import tempfile
        from urllib.parse import urlsplit

        self.code = load("rhel-update", "rhel_update")
        self.globals = self.code["reregister"].__globals__
        self.url = urlsplit("https://sat-b.example.com/pulp/content")
        self.request = {"release": "9.8", "allowEarlierMinor": True, "contentBaseURL": self.url.geturl(),
                        "contentView": "view", "reregisterFrom": "SAT-A.example.com"}
        self.secrets = {"organization": ORGANIZATION + "\n", "activationKey": KEY, "trust": BUNDLE}
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name) / "receipt.registration.json"
        self.conf = str(Path(self.directory.name) / "rhsm.conf")

    def host(self, **state):
        from unittest.mock import patch

        host = FakeRegisteredHost(self.conf, **state)
        for patcher in (patch.dict(self.globals, RHSM_CONF=self.conf, consumer_present=lambda: host.present,
                                   publish_trust=host.trusted.append, precheck=host.precheck),
                        patch("subprocess.run", side_effect=host.run),
                        patch.dict("sys.modules", host.dbus()),
                        patch("pathlib.Path.glob", return_value=iter(()))):
            patcher.start()
            self.addCleanup(patcher.stop)
        return host

    def reregister(self, operation, registration=None, bound=True, request=None, url=None):
        return self.code["reregister"](operation, request or self.request, url or self.url, self.path, registration, bound)

    def refused(self, check, operation="apply", **options):
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.reregister(operation, **options)
        self.assertEqual(caught.exception.check, check)
        return str(caught.exception)

    def verbs(self, host):
        return [argv[0] if argv[0] == "precheck" else argv[1] for argv in host.argv]

    # Proves: OS-67, OS-S18
    def test_moves_the_registration_with_the_secrets_off_argv(self):
        host = self.host()
        self.assertEqual(self.reregister("probe"), "absent")
        self.assertEqual(self.reregister("observe"), "absent")
        self.assertEqual(host.argv, [])
        self.assertEqual(self.reregister("apply", self.secrets), "moved")
        # The read-only check comes first and the content refresh last.
        self.assertEqual(self.verbs(host), ["precheck", "unregister", "config", "identity", "refresh"])
        self.assertEqual((host.argv[0], host.prechecked), (["precheck", "sat-b.example.com", "443"], [BUNDLE.encode()]))
        self.assertEqual(host.argv[2][2:], ["--server.hostname=sat-b.example.com", "--server.port=443", "--server.prefix=/rhsm",
                                            "--server.insecure=0", "--rhsm.baseurl=https://sat-b.example.com/pulp/content",
                                            "--rhsm.repo_ca_cert=/etc/rhsm/ca/bootwright-satellite.pem"])
        self.assertEqual(host.registrations, [(ORGANIZATION, [KEY], {},
                                               {"host": "sat-b.example.com", "port": "443", "handler": "/rhsm"})])
        self.assertEqual(host.trusted, [BUNDLE.encode()])
        for secret in (ORGANIZATION, KEY):
            self.assertNotIn(secret, repr(host.argv) + repr(host.inputs) + self.path.read_text())
        self.assertEqual(json_of(self.path), {"from": "sat-a.example.com", "to": ["sat-b.example.com", 443],
                                              "state": "registered", "consumer": CONSUMER_B})
        self.assertEqual(self.globals["server"](), ("sat-b.example.com", 443, False))
        self.assertEqual((host.setting("server", "prefix"), host.setting("rhsm", "repo_ca_cert")),
                         ("/rhsm", "/etc/rhsm/ca/bootwright-satellite.pem"))
        # Proves: OS-67
        # A host already on the declared server is left registered, with no secret needed.
        host.argv.clear()
        for operation in ("probe", "observe", "apply", "verify"):
            self.assertIsNone(self.reregister(operation))
        self.assertEqual((host.argv, len(host.registrations)), ([], 1))

    # Proves: OS-67, OS-61
    def test_without_the_opt_in_the_registration_is_kept_and_repo_host_refuses(self):
        from types import SimpleNamespace

        host = self.host()
        request = dict(self.request)
        del request["reregisterFrom"]
        for operation in ("probe", "observe", "apply"):
            self.assertIsNone(self.reregister(operation, self.secrets, request=request))
        self.assertEqual((host.argv, host.registrations), ([], []))
        repo = SimpleNamespace(id="rhel-9-for-x86_64-baseos-rpms", repofile="/etc/yum.repos.d/redhat.repo",
                               sslverify=True, gpgcheck=True, metalink=None, mirrorlist=None,
                               sslclientcert="cert", sslclientkey="key",
                               baseurl=["https://sat-a.example.com/pulp/content/org/env/view/content/dist/9.8"])
        with self.assertRaises(self.code["Refusal"]) as caught:
            self.code["source"](repo, self.url.geturl(), "view")
        self.assertEqual(caught.exception.check.split(" ")[0], "repo-host")

    # Proves: OS-67
    def test_a_failed_precheck_changes_nothing(self):
        host = self.host()
        host.precheck_error = self.code["Refusal"]("unreachable", "registration-precheck")
        self.refused("registration-precheck", registration=self.secrets)
        self.assertEqual((self.verbs(host), host.present, host.registrations, host.trusted), (["precheck"], True, [], []))
        self.assertFalse(self.path.exists())

    # Proves: OS-67
    def test_register_failures_are_bounded_and_name_the_unregistered_state(self):
        secret_text = KEY + " The DMI UUID of this host (x) matches other registered hosts: sat-a.example.com"
        for error, check in ((("com.redhat.RHSM1.Error", secret_text), "registration-collision"),
                             (("com.redhat.RHSM1.Error", '{"exception": "SSLCertVerificationError", "message": "' + KEY + '"}'),
                              "registration-trust"),
                             (("org.freedesktop.DBus.Error.NoReply", KEY), "registration-unavailable"),
                             (("com.redhat.RHSM1.Error", "Invalid activation key " + KEY), "registration-refused")):
            with self.subTest(check=check):
                self.path.unlink(missing_ok=True)
                host = self.host()
                host.dbus_error = error
                message = self.refused(check, registration=self.secrets)
                self.assertIn("unregistered from reregisterFrom", message)
                self.assertNotIn(KEY, message)
                self.assertNotIn("sat-a", message)
                self.assertFalse(host.present)
                self.assertEqual(self.reregister("observe"), "partial")
                if check == "registration-trust":
                    # RHSM trusts every CA file there, the earlier server's included.
                    self.assertIn("CA files in /etc/rhsm/ca", message)

    # Proves: OS-67
    def test_an_interrupted_move_resumes_from_the_receipt(self):
        host = self.host()
        host.interrupt = "register"
        with self.assertRaises(InterruptedError):
            self.reregister("apply", self.secrets)
        self.assertEqual((host.present, json_of(self.path)["state"]), (False, "register"))
        self.assertEqual(self.reregister("observe"), "partial")
        self.assertEqual(self.reregister("probe"), "partial")
        self.assertEqual(self.reregister("apply", self.secrets), "moved")
        self.assertEqual(self.verbs(host).count("unregister"), 1)
        self.assertEqual((len(host.registrations), self.verbs(host).count("precheck")), (2, 2))
        # A lost reply after the consumer certificate was written settles
        # without a second registration, after refreshing the content.
        self.path.write_text('{"from": "sat-a.example.com", "to": ["sat-b.example.com", 443], "state": "register"}')
        host.argv.clear()
        self.assertIsNone(self.reregister("apply"))
        self.assertEqual((json_of(self.path)["state"], len(host.registrations), self.verbs(host)), ("registered", 2, ["refresh"]))

    # Proves: OS-67
    def test_an_interrupted_move_follows_a_changed_destination(self):
        from urllib.parse import urlsplit

        host = self.host()
        host.interrupt = "register"
        with self.assertRaises(InterruptedError):
            self.reregister("apply", self.secrets)
        url = urlsplit("https://sat-d.example.com:8443/pulp/content")
        request = dict(self.request, contentBaseURL=url.geturl())
        self.assertEqual(self.reregister("observe", request=request, url=url), "partial")
        self.assertEqual(self.reregister("apply", self.secrets, request=request, url=url), "moved")
        self.assertEqual(host.registrations[-1][3], {"host": "sat-d.example.com", "port": "8443", "handler": "/rhsm"})
        self.assertEqual((json_of(self.path)["to"], self.verbs(host).count("unregister")), (["sat-d.example.com", 8443], 1))

    # Proves: OS-67
    def test_a_host_that_left_the_declared_server_after_a_move(self):
        host = self.host()
        self.assertEqual(self.reregister("apply", self.secrets), "moved")
        # Back on reregisterFrom: a new move, which the plan asks for again.
        host.write("server", hostname="sat-a.example.com")
        host.consumer = CONSUMER_A
        self.assertEqual(self.reregister("observe"), "absent")
        self.assertEqual(self.reregister("apply", self.secrets), "moved")
        self.assertEqual(self.verbs(host).count("unregister"), 2)
        host.present = False
        self.refused("registration-left", operation="observe")
        host.present = True
        host.write("server", hostname="sat-c.example.com")
        self.refused("registration-left", operation="observe")

    # Proves: OS-67, OS-66, OS-S16
    def test_refusals_before_any_change(self):
        host = self.host(server="sat-c.example.com")
        self.refused("registration-server", operation="observe")
        host = self.host(server="sat-a.example.com", insecure="1")
        self.refused("registration-server", operation="observe")
        host = self.host(server="sat-a.example.com", present=False)
        self.assertEqual(self.reregister("observe"), "absent")
        for server in ("sat-b.example.com", "sat-c.example.com"):
            host = self.host(server=server, present=False)
            self.refused("registration", operation="observe")
        host = self.host()
        self.refused("registration-input", operation="observe", bound=False)
        self.refused("registration-input", registration=None)
        self.refused("registration-input", registration=dict(self.secrets, activationKey="two words"))
        self.refused("registration-input", registration=dict(self.secrets, trust="not a certificate"))
        self.refused("registration-input", request=dict(self.request, reregisterFrom="sat-b.example.com"))
        self.refused("registration-input", request=dict(self.request, reregisterFrom="https://sat-a.example.com"))
        self.refused("registration", operation="verify")
        self.assertEqual((host.argv, host.registrations, host.trusted), ([], [], []))
        self.assertFalse(self.path.exists())
        for text in ("{", "[]", '{"state": 3}', '{"state": "bogus"}'):
            with self.subTest(receipt=text):
                self.path.write_text(text)
                self.refused("receipt", operation="observe")

    # Proves: OS-67
    def test_a_failed_unregister_keeps_the_earlier_registration_until_cleaned(self):
        host = self.host()
        host.unregister_code = 1
        message = self.refused("unregister", registration=self.secrets)
        self.assertIn("subscription-manager clean", message)
        self.assertEqual((host.present, host.setting("server", "hostname"), host.registrations, host.trusted),
                         (True, "sat-a.example.com", [], []))
        self.assertEqual(self.verbs(host), ["precheck", "unregister"])
        # The operator cleans the host as root; rhsm.conf still names reregisterFrom.
        host.present = False
        self.assertEqual(self.reregister("observe"), "partial")
        self.assertEqual(self.reregister("apply", self.secrets), "moved")
        self.assertEqual(self.verbs(host).count("unregister"), 1)

    # Proves: OS-67
    def test_a_failed_refresh_resumes_without_registering_again(self):
        host = self.host()
        host.refresh_code = 1
        self.refused("registration-refresh", registration=self.secrets)
        self.assertEqual((host.present, json_of(self.path)["state"]), (True, "register"))
        host.refresh_code = 0
        self.assertIsNone(self.reregister("apply"))
        self.assertEqual((json_of(self.path)["state"], len(host.registrations)), ("registered", 1))

    # Proves: OS-67, OS-31
    def test_the_rhsm_configuration_is_read_from_the_file(self):
        from unittest.mock import patch

        server = self.code["server"]
        with patch.dict(server.__globals__, RHSM_CONF=self.conf):
            self.assertEqual(server(), ("", 443, False))
            host = FakeRegisteredHost(self.conf, server="SAT-A.Example.COM", insecure="1")
            self.assertEqual(server(), ("sat-a.example.com", 443, True))
            host.write("server", port="8443", insecure="0")
            self.assertEqual(server(), ("sat-a.example.com", 8443, False))
            host.write("server", port="not-a-port")
            with self.assertRaises(self.code["Refusal"]) as caught:
                server()
            self.assertEqual(caught.exception.check, "server")
            Path(self.conf).write_text("[server\nhostname")
            with self.assertRaises(self.code["Refusal"]) as caught:
                server()
            self.assertEqual(caught.exception.check, "server")

    # Proves: OS-67
    def test_the_precheck_verifies_the_declared_server_with_the_bound_bundle_alone(self):
        import base64
        from types import SimpleNamespace
        from unittest.mock import patch

        precheck = self.code["precheck"]
        calls = []

        class Connection:
            status, body, failure = 200, b'{"result": true}', None

            def __init__(self, host, port, context=None, timeout=None):
                calls.append(("connect", host, port, context))

            def set_tunnel(self, host, port, headers=None):
                calls.append(("tunnel", host, port, headers))

            def request(self, method, path, headers=None):
                calls.append(("request", method, path))
                if Connection.failure is not None:
                    raise Connection.failure

            def getresponse(self):
                return SimpleNamespace(status=Connection.status, read=lambda limit: Connection.body)

            def close(self):
                calls.append(("close",))

        context = object()
        host = FakeRegisteredHost(self.conf)
        with patch.dict(precheck.__globals__, RHSM_CONF=self.conf), patch("http.client.HTTPSConnection", Connection):
            with self.assertRaises(self.code["Refusal"]) as caught:
                precheck(self.url, BUNDLE.encode())
            self.assertEqual((caught.exception.check, calls), ("registration-precheck", []))
            with patch("ssl.create_default_context", return_value=context) as trust:
                precheck(self.url, BUNDLE.encode())
                trust.assert_called_once_with(cadata=BUNDLE)
                self.assertEqual(calls, [("connect", "sat-b.example.com", 443, context),
                                         ("request", "GET", "/rhsm/status"), ("close",)])
                calls.clear()
                host.write("server", proxy_hostname="proxy.example.com", proxy_user="proxy-user", proxy_password="proxy-pass")
                precheck(self.url, BUNDLE.encode())
                token = "Basic " + base64.b64encode(b"proxy-user:proxy-pass").decode()
                self.assertEqual(calls[:2], [("connect", "proxy.example.com", 3128, context),
                                             ("tunnel", "sat-b.example.com", 443, {"Proxy-Authorization": token})])
                calls.clear()
                host.write("server", no_proxy="localhost, .example.com")
                precheck(self.url, BUNDLE.encode())
                self.assertEqual(calls[0], ("connect", "sat-b.example.com", 443, context))
                host.write("server", no_proxy="", proxy_scheme="https")
                for setting, status, body, failure in ((True, 200, b"{}", None), (False, 503, b"{}", None),
                                                       (False, 200, b"<html>", None), (False, 200, b"{}", OSError("reset"))):
                    with self.subTest(status=status, body=body, failure=failure, proxy=setting):
                        if not setting:
                            host.write("server", proxy_hostname="")
                        Connection.status, Connection.body, Connection.failure = status, body, failure
                        with self.assertRaises(self.code["Refusal"]) as caught:
                            precheck(self.url, BUNDLE.encode())
                        self.assertEqual(caught.exception.check, "registration-precheck")
                        self.assertIn("Nothing changed", str(caught.exception))

    # Proves: OS-67, OS-29
    def test_the_ca_bundle_is_a_root_only_file_that_replaces_a_link(self):
        import os

        directory = Path(self.directory.name) / "ca"
        directory.mkdir(mode=0o755)
        target = Path(self.directory.name) / "elsewhere"
        target.write_text("kept")
        (directory / "bootwright-satellite.pem").symlink_to(target)
        from unittest.mock import patch

        with patch.dict(self.globals, CA_DIRECTORY=str(directory), ROOT=os.getuid()):
            self.code["publish_trust"](BUNDLE.encode())
            written = directory / "bootwright-satellite.pem"
            self.assertFalse(written.is_symlink())
            self.assertEqual((written.read_text(), oct(written.stat().st_mode & 0o777), target.read_text()), (BUNDLE, "0o644", "kept"))
            directory.chmod(0o775)
            with self.assertRaises(self.code["Refusal"]) as caught:
                self.code["publish_trust"](BUNDLE.encode())
            self.assertEqual(caught.exception.check, "registration-trust-path")

    # Proves: OS-67, PACKAGES-19
    def test_update_probes_and_observes_a_pending_move(self):
        from unittest.mock import patch

        self.host()
        update = self.code["update"]
        with patch.dict(self.globals, installed=lambda: "9.8"):
            path = Path(self.directory.name) / "receipt.json"
            probe = update("probe", self.request, path, "a" * 36, bound=True)
            self.assertEqual(probe, {"changed": False, "needs_login": False, "needs_registration": True})
            self.assertEqual(update("observe", self.request, path, "a" * 36, bound=True), {"observation": "absent", "changed": False})


def json_of(path):
    import json

    return json.loads(path.read_text())


class UpdateLock(unittest.TestCase):
    """SAFETY-39: the rhel-update observer answers only while it holds the host's update lock."""

    def setUp(self):
        import tempfile

        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.lock = str(Path(directory.name) / "bootwright-rhel-update.lock")

    def holder(self):
        import subprocess
        import sys

        child = subprocess.Popen([sys.executable, "-I", "-c", "import fcntl, sys\nlock = open(sys.argv[1], 'a')\n"
                                  "fcntl.flock(lock, fcntl.LOCK_EX)\nprint('held', flush=True)\nsys.stdin.read()\n", self.lock],
                                 stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.addCleanup(child.wait)
        self.addCleanup(child.stdout.close)
        self.addCleanup(child.stdin.close)
        self.assertEqual(child.stdout.readline().strip(), "held")

    def run_module(self, operation):
        import sys
        import types
        from unittest.mock import patch

        code = load("rhel-update", "rhel_update")
        answers, updates = [], []

        class Exit(Exception):
            pass

        class Module:
            def __init__(self, argument_spec):
                del argument_spec
                self.params = {"operation": operation, "run": "a" * 64, "request": {}, "login": None,
                               "registration": None, "bound": False}

            def exit_json(self, **result):
                answers.append(result)
                raise Exit()

            def fail_json(self, **result):
                answers.append(dict(result, failed=True))
                raise Exit()

        def update(*arguments):
            updates.append(arguments[0])
            return {"observation": "absent", "changed": False}

        basic = types.ModuleType("ansible.module_utils.basic")
        basic.AnsibleModule = Module
        modules = {"ansible": types.ModuleType("ansible"), "ansible.module_utils": types.ModuleType("ansible.module_utils"),
                   "ansible.module_utils.basic": basic}
        with patch.dict(code["main"].__globals__, update=update, LOCK=self.lock), patch.dict(sys.modules, modules):
            with self.assertRaises(Exit):
                code["main"]()
        return answers[0], updates

    # Proves: OS-68, OS-S21, SAFETY-39
    def test_an_earlier_module_holding_the_lock_keeps_the_step_unknown(self):
        self.assertEqual(self.run_module("observe"), ({"observation": "absent", "changed": False}, ["observe"]))
        self.holder()
        answer, updates = self.run_module("observe")
        self.assertEqual((answer, updates), ({"observation": "unknown:running", "changed": False}, []))
        answer, updates = self.run_module("apply")
        self.assertEqual((answer.get("failed"), updates), (True, []))
        self.assertIn("still runs", answer["msg"])

    # Proves: OS-68, SAFETY-39
    def test_a_subscription_manager_that_outlives_the_module_keeps_the_lock(self):
        import fcntl
        import os
        import signal
        import subprocess
        import sys
        import time

        directory = Path(self.lock).parent
        started = directory / "tool.pid"
        tool = directory / "subscription-manager"
        tool.write_text("#!" + sys.executable + " -I\nimport os, time\nopen(" + repr(str(started)) + ", 'w').write(str(os.getpid()))\n"
                        "time.sleep(60)\n", encoding="utf-8")
        tool.chmod(0o700)
        script = ("import runpy, sys\ncode = runpy.run_path(sys.argv[1])\ncode['rhsm'].__globals__['SUBSCRIPTION_MANAGER'] = sys.argv[3]\n"
                  "with code['exclusive'](sys.argv[2]):\n    code['rhsm']('identity')\n")
        module = subprocess.Popen([sys.executable, "-I", "-c", script, str(ADDONS / "rhel-update/ansible/library/rhel_update.py"), self.lock, str(tool)])
        self.addCleanup(module.wait)
        deadline = time.monotonic() + 30
        while not started.exists() or not started.read_text(encoding="utf-8"):
            self.assertTrue(time.monotonic() < deadline and module.poll() is None, "the subscription-manager child never started")
            time.sleep(0.05)
        child = int(started.read_text(encoding="utf-8"))
        self.addCleanup(lambda: os.kill(child, signal.SIGKILL) if os.path.exists("/proc/%d" % child) else None)
        module.kill()
        module.wait()
        with open(self.lock, "a", encoding="utf-8") as probe:
            with self.assertRaises(BlockingIOError):
                fcntl.flock(probe, fcntl.LOCK_EX | fcntl.LOCK_NB)
        answer, updates = self.run_module("observe")
        self.assertEqual((answer, updates), ({"observation": "unknown:running", "changed": False}, []))


class Playbooks(unittest.TestCase):
    # Proves: OS-63, OS-64, OS-65
    def test_each_add_on_targets_a_machine_with_an_apply_and_a_read_only_observer(self):
        import yaml

        for name, capability in (("rhel-time-sync", "timeSync"), ("rhel-hostname", "hostName"), ("rhel-ssh-sources", "sshSources")):
            with self.subTest(name=name):
                spec = yaml.safe_load((ADDONS / name / "addon.yaml").read_text(encoding="utf-8"))["spec"]
                self.assertEqual(spec["target"], {"kind": "Machine"})
                self.assertEqual(spec["delivers"], [{"capability": capability}])
                (step,) = spec["flow"]
                action = step["ansible"]
                self.assertEqual(action["retry"], "safe")
                self.assertEqual(action["hosts"], [{"group": "machine", "target": True}])
                observer = (ADDONS / name / "ansible" / action["observe"].removeprefix("ansible/")).read_text(encoding="utf-8")
                self.assertIn("operation: observe", observer)
                self.assertNotIn("operation: apply", observer)
                self.assertTrue((ADDONS / name / "README.md").is_file())


if __name__ == "__main__":
    unittest.main()
