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
            if "kind: Machine" not in descriptor.read_text(encoding="utf-8"):
                continue
            for path in descriptor.parent.glob("ansible/**/*"):
                if path.is_file():
                    with self.subTest(path=path.name):
                        self.assertIsNone(verbs.search(path.read_text(encoding="utf-8")), str(path))

    # Proves: OS-66, OS-S16
    def test_the_hostname_and_time_modules_name_no_registration_tool(self):
        for addon, module in (("rhel-hostname", "rhel_hostname"), ("rhel-time-sync", "rhel_time_sync"), ("rhel-ssh-sources", "rhel_ssh_sources")):
            text = (ADDONS / addon / "ansible/library" / (module + ".py")).read_text(encoding="utf-8")
            self.assertNotIn("subscription-manager", text)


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
