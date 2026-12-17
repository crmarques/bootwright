"""Narrow a Ceph cluster's dashboard and monitoring listeners against a fake firewall-cmd, never a real firewall."""

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import firewalld_owned as owned  # noqa: E402
from test_service_firewall import Firewalld  # noqa: E402

MARK = "bootwright-ceph-listeners owner-1 1b6e8f3c-0000-8000-8000-000000000001"
NAME = "bwceph-0123456789ab-in"
LISTENER = {"name": NAME, "ports": ["8443/tcp", "9283/tcp"], "sources": ["192.0.2.10/32", "192.0.2.11/32", "2001:db8::10/128"]}


class Narrowing(Firewalld):
    """Firewalld with owned IP sets and rich rules in the permanent and runtime configuration."""

    def __init__(self, running=True):
        super().__init__(running=running)
        self.ipsets = {}
        self.rules = {name: set() for name in self.zones}
        self.runtime_ipsets = {}
        self.runtime_rules = {name: set() for name in self.zones}

    def __call__(self, argv, check_rc=False, environ_update=None, handle_exceptions=True):
        command, arguments = argv[0], argv[1:]
        offline = command == owned.OFFLINE_CMD
        if self.running and offline or not self.running and command == owned.FIREWALL_CMD and arguments != ["--state"]:
            return super().__call__(argv, check_rc, environ_update, handle_exceptions)
        persistent = offline or "--permanent" in arguments
        options = dict(argument.partition("=")[::2] for argument in arguments if argument != "--permanent")
        ipsets = self.ipsets if persistent else self.runtime_ipsets
        rules = self.rules if persistent else self.runtime_rules
        if "--reload" in options:
            self.runtime_ipsets = {name: {"description": value["description"], "entries": set(value["entries"])} for name, value in self.ipsets.items()}
            self.runtime_rules = {name: set(items) for name, items in self.rules.items()}
        if "--new-ipset" in options:
            self.effects.append(("new-ipset", options["--new-ipset"], options["--option"]))
            ipsets[options["--new-ipset"]] = {"description": "", "entries": set(), "family": options["--option"]}
            return 0, "success", ""
        if "--delete-ipset" in options:
            name = options["--delete-ipset"]
            self.effects.append(("delete-ipset", name))
            if any(name in text for items in rules.values() for text in items):
                return 12, "", "ipset in use"
            del ipsets[name]
            return 0, "success", ""
        if "--ipset" in options:
            name = options["--ipset"]
            if name not in ipsets:
                return owned.INVALID_IPSET, "", ""
            entry = ipsets[name]
            if "--get-description" in options:
                return 0, entry["description"] + "\n", ""
            if "--get-entries" in options:
                return 0, "\n".join(sorted(entry["entries"])), ""
            self.effects.append(("ipset", name) + tuple(arguments[-1:]))
            if "--set-description" in options:
                entry["description"] = options["--set-description"]
            elif "--add-entry" in options:
                entry["entries"].add(options["--add-entry"])
            elif "--remove-entry" in options:
                entry["entries"].discard(options["--remove-entry"])
            return 0, "success", ""
        if "--zone" in options and any(key.endswith("-rich-rule") for key in options):
            zone = rules[options["--zone"]]
            if "--query-rich-rule" in options:
                return (0, "yes", "") if options["--query-rich-rule"] in zone else (1, "no", "")
            self.effects.append(("rule", persistent, options["--zone"]))
            if "--add-rich-rule" in options:
                zone.add(options["--add-rich-rule"])
            else:
                zone.discard(options["--remove-rich-rule"])
            return 0, "success", ""
        return super().__call__(argv, check_rc, environ_update, handle_exceptions)


class ListenerNarrowing(unittest.TestCase):
    # Proves: CEPH-101, CEPH-S30
    def test_narrows_every_zone_and_reads_back(self):
        fake = Narrowing()
        self.assertTrue(owned.narrow(fake, LISTENER, MARK))
        self.assertEqual(fake.services[NAME], {"description": MARK, "ports": {"8443/tcp", "9283/tcp"}})
        self.assertEqual(fake.ipsets[NAME + "-4"]["entries"], {"192.0.2.10/32", "192.0.2.11/32"})
        self.assertEqual(fake.ipsets[NAME + "-6"]["entries"], {"2001:db8::10/128"})
        self.assertEqual(fake.ipsets[NAME + "-6"]["family"], "family=inet6")
        expected = {owned.rule(NAME, "4"), owned.rule(NAME, "6")}
        for zone in fake.zones:
            self.assertEqual(fake.rules[zone], expected)
            self.assertEqual(fake.runtime_rules[zone], expected)
        self.assertEqual(owned.rule(NAME, "4"), 'rule family="ipv4" source NOT ipset="%s-4" service name="%s" reject' % (NAME, NAME))
        # Nothing is accepted: no zone names the service, and SSH stays as the installer wrote it.
        self.assertFalse(any(NAME in items for items in fake.zones.values()))
        self.assertEqual(fake.zones["public"], {"ssh"})
        self.assertTrue(owned.narrowed(fake, LISTENER, MARK))
        fake.effects.clear()
        self.assertFalse(owned.narrow(fake, LISTENER, MARK))
        self.assertEqual(fake.effects, [])

    # Proves: CEPH-101, CEPH-103
    def test_a_removed_rule_or_moved_source_is_drift_that_narrow_repairs(self):
        fake = Narrowing()
        owned.narrow(fake, LISTENER, MARK)
        fake.runtime_rules["internal"].clear()
        self.assertFalse(owned.narrowed(fake, LISTENER, MARK))
        self.assertTrue(owned.narrow(fake, LISTENER, MARK))
        moved = dict(LISTENER, sources=["192.0.2.10/32", "198.51.100.0/24"])
        self.assertFalse(owned.narrowed(fake, moved, MARK))
        self.assertTrue(owned.narrow(fake, moved, MARK))
        self.assertEqual(fake.runtime_ipsets[NAME + "-4"]["entries"], {"192.0.2.10/32", "198.51.100.0/24"})
        # A family without sources keeps an empty set, so every source of that family is rejected.
        self.assertEqual(fake.runtime_ipsets[NAME + "-6"]["entries"], set())
        self.assertTrue(owned.narrowed(fake, moved, MARK))

    # Proves: CEPH-102
    def test_inactive_firewall_refuses_and_stays_stopped(self):
        fake = Narrowing(running=False)
        with self.assertRaises(owned.Inactive):
            owned.narrow(fake, LISTENER, MARK)
        self.assertFalse(fake.running)
        self.assertEqual(fake.effects, [])
        self.assertFalse(owned.narrowed(fake, LISTENER, MARK))

        def missing(argv, **_options):
            raise FileNotFoundError(argv[0])
        with self.assertRaises(owned.Inactive):
            owned.narrow(missing, LISTENER, MARK)
        self.assertFalse(owned.widen(missing, NAME, MARK))

    # Proves: CEPH-102
    def test_foreign_objects_are_never_changed(self):
        for kind in ("service", "ipset"):
            fake = Narrowing()
            if kind == "service":
                fake.services[NAME] = {"description": "someone else", "ports": {"8443/tcp"}}
            else:
                fake.ipsets[NAME + "-4"] = {"description": "someone else", "entries": set(), "family": "family=inet"}
            with self.assertRaises(owned.Foreign):
                owned.narrow(fake, LISTENER, MARK)
            with self.assertRaises(owned.Foreign):
                owned.widen(fake, NAME, MARK)
            self.assertFalse(any(change[0] in ("ipset", "rule", "delete-ipset", "delete") for change in fake.effects))

    # Proves: CEPH-103
    def test_widen_takes_back_every_rule_then_deletes(self):
        fake = Narrowing()
        owned.narrow(fake, LISTENER, MARK)
        self.assertTrue(owned.widen(fake, NAME, MARK))
        self.assertNotIn(NAME, fake.services)
        self.assertNotIn(NAME + "-4", fake.ipsets)
        self.assertFalse(any(items for items in fake.rules.values()))
        self.assertFalse(any(items for items in fake.runtime_rules.values()))
        self.assertEqual(fake.zones["public"], {"ssh"})
        self.assertFalse(owned.present(fake, NAME, MARK))
        self.assertFalse(owned.widen(fake, NAME, MARK))

    # Proves: CEPH-103
    def test_widen_while_stopped_uses_the_offline_tool(self):
        fake = Narrowing()
        owned.narrow(fake, LISTENER, MARK)
        fake.running = False
        self.assertTrue(owned.widen(fake, NAME, MARK))
        self.assertFalse(fake.running)
        self.assertNotIn(NAME, fake.services)
        self.assertFalse(any(items for items in fake.rules.values()))

    def test_refuses_a_malformed_narrowing(self):
        for bad in (dict(LISTENER, name="Bad_Name"), dict(LISTENER, ports=[]), dict(LISTENER, ports=["9283/tcp", "8443/tcp"]),
                    dict(LISTENER, sources=["0.0.0.0/0"]), dict(LISTENER, sources=["192.0.2.10/24"]), dict(LISTENER, sources=[]),
                    dict(LISTENER, extra=1)):
            with self.assertRaises(ValueError):
                owned.narrowing(bad)


def host_runtime(fake):
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime
    runtime = object.__new__(ceph_host_runtime.HostRuntime)
    runtime.request = {"owner": "owner-1", "fsid": "1b6e8f3c-0000-8000-8000-000000000001"}
    runtime.firewall = fake
    return runtime


OTHER = "bwceph-0123456789ab-gw"


class HostListenerPhases(unittest.TestCase):
    # Proves: CEPH-101, CEPH-103
    def test_narrow_widens_what_the_host_no_longer_narrows(self):
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime
        fake = Narrowing()
        runtime = host_runtime(fake)
        mark = ceph_host_runtime.listener_mark(runtime.request)
        owned.narrow(fake, dict(LISTENER, name=OTHER), mark)
        listeners = {"narrow": [LISTENER], "widen": [OTHER]}
        self.assertEqual(runtime.listener_observe(listeners), {"narrowed": False})
        self.assertEqual(runtime.listener_narrow(listeners), {"changed": True})
        self.assertNotIn(OTHER, fake.services)
        self.assertEqual(runtime.listener_observe(listeners), {"narrowed": True})
        self.assertEqual(runtime.listener_narrow(listeners), {"changed": False})
        self.assertEqual(runtime.listener_widen({"narrow": [], "widen": [NAME, OTHER]}), {"changed": True, "removed": True})
        self.assertFalse(any(items for items in fake.rules.values()))

    # Proves: CEPH-102
    def test_an_unenforceable_host_refuses_by_name(self):
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native
        listeners = {"narrow": [LISTENER], "widen": []}
        stopped = host_runtime(Narrowing(running=False))
        with self.assertRaisesRegex(ceph_native.Refusal, "listener-firewall"):
            stopped.listener_narrow(listeners)
        foreign = Narrowing()
        foreign.services[NAME] = {"description": "someone else", "ports": {"8443/tcp"}}
        with self.assertRaisesRegex(ceph_native.Refusal, "listener-firewall"):
            host_runtime(foreign).listener_narrow(listeners)
        self.assertEqual(foreign.services[NAME]["description"], "someone else")

    def test_the_frozen_narrowing_is_closed(self):
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime, ceph_native
        for bad in ({"narrow": [LISTENER]}, {"narrow": [LISTENER], "widen": [NAME]}, {"narrow": [], "widen": []},
                    {"narrow": [LISTENER], "widen": [OTHER, "bwceph-0123456789ab-xx"]}, {"narrow": [dict(LISTENER, ports=[])], "widen": []}):
            with self.assertRaises(ceph_native.Refusal):
                ceph_host_runtime.listener_request(bad)
        self.assertIn("listener_observe", ceph_native.HOST_READ_ONLY_PHASES)
        self.assertTrue(ceph_host_runtime.LISTENER_PHASES <= ceph_native.HOST_PHASES <= ceph_host_runtime.PHASES | ceph_native.HOST_PHASES)


class Transport:
    def __init__(self, narrowed):
        self.calls, self.narrowed = [], narrowed

    def call(self, host, phase, listeners=None, **_options):
        self.calls.append(phase)
        if phase == "listener_narrow":
            self.narrowed = True
            return {"changed": True}
        if phase == "listener_observe":
            return {"narrowed": self.narrowed}
        if phase == "listener_widen":
            return {"changed": True, "removed": True}
        if phase == "host_observe":
            return {"observed": True}
        raise AssertionError(phase)


class HostListenerOperations(unittest.TestCase):
    def setUp(self):
        from unittest import mock
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_core, ceph_evidence, ceph_host_runtime, ceph_native
        self.core = ceph_core
        self.request = {"cluster": {"hosts": [{"name": "ceph-01"}], "owner": "owner-1", "fsid": "f"}, "host": "ceph-01", "imagesSeconds": 60,
                        "pulls": [], "version": "ceph-host-v1", "listeners": {"narrow": [LISTENER], "widen": [OTHER]}}
        for target, value in ((ceph_core, "host_request"), (ceph_host_runtime, "observes_fips"), (ceph_native, "supported_transport"),
                              (ceph_evidence, "host_evidence"), (ceph_core, "released")):
            replacement = {"host_request": lambda request, removal=False: request, "observes_fips": lambda cluster, host: False,
                           "supported_transport": lambda cluster: True, "host_evidence": lambda value, digest, request=None: value,
                           "released": lambda request, digest: {"removed": True}}[value]
            patcher = mock.patch.object(target, value, replacement)
            patcher.start()
            self.addCleanup(patcher.stop)

    # Proves: CEPH-103
    def test_observe_reads_the_narrowing_without_changing_it(self):
        transport = Transport(False)
        result = self.core.execute_host(self.request, "observe", "d" * 64, transport)
        self.assertEqual(transport.calls, ["host_observe", "listener_observe"])
        self.assertIs(result["evidence"]["listeners"], False)
        bare = dict(self.request)
        del bare["listeners"]
        transport = Transport(False)
        result = self.core.execute_host(bare, "observe", "d" * 64, transport)
        self.assertEqual(transport.calls, ["host_observe"])
        self.assertNotIn("listeners", result["evidence"])

    # Proves: CEPH-101, CEPH-103
    def test_narrow_updates_only_the_listeners_then_proves_them(self):
        transport = Transport(False)
        result = self.core.execute_host(self.request, "narrow", "d" * 64, transport)
        self.assertEqual(transport.calls, ["listener_narrow", "host_observe", "listener_observe"])
        self.assertTrue(result["changed"])
        self.assertIs(result["evidence"]["listeners"], True)
        self.assertEqual(self.core.host_step(self.request, "listeners", "d" * 64, Transport(True))["changed"], True)
        bare = dict(self.request)
        del bare["listeners"]
        self.assertEqual(self.core.host_step(bare, "listeners", "d" * 64, Transport(True))["changed"], False)
        with self.assertRaises(Exception):
            self.core.execute_host(bare, "narrow", "d" * 64, Transport(True))

    # Proves: CEPH-103
    def test_widen_takes_the_narrowing_back_and_reports_the_removal(self):
        transport = Transport(True)
        result = self.core.execute_host(self.request, "widen", "d" * 64, transport)
        self.assertEqual(transport.calls, ["listener_widen"])
        self.assertTrue(result["changed"])
        self.assertTrue(result["evidence"]["removed"])


if __name__ == "__main__":
    unittest.main()
