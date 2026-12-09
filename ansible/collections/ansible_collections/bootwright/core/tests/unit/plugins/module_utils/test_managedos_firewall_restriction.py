"""A listener source restriction is one marked firewalld policy and two marked ipsets that the shared worker owns byte for byte.

The worker runs against a fake firewalld and temporary policy, ipset and service directories, so nothing here reaches a host."""

from __future__ import annotations

import io
import json
import os
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker

MARK = "bootwright-host-firewall context=lab block=os-firewall-ceph-01 apply=op-0123"
NAME = "bw-0123456789ab"


def policy(name=NAME, mark=MARK, ports=(8443,)):
    rules = "".join('  <rule family="ipv%s">\n    <source ipset="%s-%s" invert="True"/>\n    <port port="%d" protocol="tcp"/>\n    <drop/>\n  </rule>\n'
                    % (family, name, family, port, ) for port in ports for family in "46")
    return ('<?xml version="1.0" encoding="utf-8"?>\n<policy priority="-100" target="CONTINUE">\n  <short>%s</short>\n'
            '  <description>%s</description>\n  <ingress-zone name="ANY"/>\n  <egress-zone name="HOST"/>\n%s</policy>\n' % (name, mark, rules))


def ipset(name, family, entries, mark=MARK):
    rows = "".join("  <entry>%s</entry>\n" % entry for entry in entries)
    return ('<?xml version="1.0" encoding="utf-8"?>\n<ipset type="hash:net">\n  <short>%s-%s</short>\n  <description>%s</description>\n'
            '  <option name="family" value="%s"/>\n%s</ipset>\n' % (name, family, mark, "inet" if family == "4" else "inet6", rows))


def restriction(name=NAME, ports=(8443,), mark=MARK):
    return {"name": name, "policy": policy(name, mark, ports), "ipv4": ipset(name, "4", ["192.0.2.0/24"], mark),
            "ipv6": ipset(name, "6", [], mark)}


class FakeFirewalld:
    """A recording firewalld whose permanent and runtime policies and ipsets only a reload refreshes from the files on disk."""

    def __init__(self, root):
        self.root = root
        self.policies, self.ipsets, self.services = root / "policies", root / "ipsets", root / "services"
        for directory in (self.policies, self.ipsets, self.services):
            directory.mkdir()
        self.runtime = {}
        self.permanent = {}
        self.supports = True
        self.ssh = (22,)
        self.calls = []
        self.load = self.disk

    def disk(self):
        loaded = {}
        for directory in (self.policies, self.ipsets):
            for path in directory.glob("*.xml"):
                loaded[path.stem] = path.read_text()
        return loaded

    def script(self, argv):
        mark, checks = argv[4], argv[7:]
        lines = []
        for check in checks:
            name, proof = check.split(":")
            members = (name, name + "-4", name + "-6")
            held = [table[member] for member in members for table in (self.runtime, self.permanent) if member in table]
            if not held:
                lines.append(name + " absent")
            elif any("<description>" + mark + "</description>" not in definition for definition in held):
                lines.append(name + " foreign")
            elif len(held) == 6 and all(self.runtime[m] == self.permanent[m] and
                                          (proof == "owner" or self.permanent[m] == self.disk()[m]) for m in members):
                lines.append(name + " loaded")
            else:
                lines.append(name + " owned")
        return 0, ("\n".join(lines) + "\n").encode()

    def __call__(self, argv):
        self.calls.append(list(argv))
        if argv[0] == worker.SSHD:
            return 0, b"".join(b"port %d\n" % port for port in self.ssh)
        if argv[0] == worker.PYTHON:
            assert "registries_equal" not in argv[3]
            return self.script(argv)
        assert argv[0] == worker.FIREWALL_CMD, argv
        arguments = argv[1:]
        if arguments == ["--state"]:
            return 0, b"running\n"
        if arguments == ["--get-policies"]:
            return (0, b"allow-host-ipv6\n") if self.supports else (2, b"")
        if arguments in (["--permanent", "--get-policies"], ["--permanent", "--get-ipsets"]):
            kind = "-" if "ipsets" in arguments[1] else ""
            return 0, " ".join(sorted(name for name in self.permanent if ("-" in name[3:]) == bool(kind))).encode() + b"\n"
        if arguments == ["--permanent", "--get-services"]:
            return 0, b"ssh\n"
        if arguments == ["--reload"]:
            self.permanent = self.load()
            self.runtime = dict(self.permanent)
            return 0, b""
        raise AssertionError(argv)

    def reloads(self):
        return sum(call[1:] == ["--reload"] for call in self.calls)

    def touched_ssh(self):
        return any(call[0] in (worker.NFT, worker.SYSTEMCTL, worker.SYSTEMD_RUN) for call in self.calls)


@pytest.fixture
def host(tmp_path):
    return FakeFirewalld(tmp_path)


def guest(host):
    return worker.Guest(run=host, directory=str(host.services), owner=os.getuid(), policies=str(host.policies), ipsets=str(host.ipsets))


def ask(host, operation, restrictions, services=()):
    stdout = io.StringIO()
    request = {"operation": operation, "mark": MARK, "services": list(services), "restrictions": restrictions}
    assert worker.main(stdin=io.BytesIO(json.dumps(request).encode()), stdout=stdout, guest=guest(host)) == 0
    return json.loads(stdout.getvalue())


def files(host):
    return sorted(path.name for directory in (host.policies, host.ipsets) for path in directory.iterdir())


def test_an_apply_writes_the_marked_policy_and_both_ipsets_reloads_and_reads_them_back_ready(host):
    wanted = restriction()
    reply = ask(host, "apply", [wanted])
    assert reply == {"ok": True, "result": {"changed": True, "services": [], "restrictions": [{"name": NAME, "state": "ready"}]}}
    assert (host.policies / (NAME + ".xml")).read_text() == wanted["policy"]
    assert (host.ipsets / (NAME + "-4.xml")).read_text() == wanted["ipv4"]
    assert (host.ipsets / (NAME + "-6.xml")).read_text() == wanted["ipv6"]
    assert all("<description>%s</description>" % MARK in (directory / name).read_text()
               for directory, name in ((host.policies, NAME + ".xml"), (host.ipsets, NAME + "-4.xml"), (host.ipsets, NAME + "-6.xml")))
    assert host.reloads() == 1
    host.calls.clear()
    assert ask(host, "apply", [wanted]) == {"ok": True, "result": {"changed": False, "services": [], "restrictions": [{"name": NAME, "state": "ready"}]}}
    assert host.reloads() == 0
    assert not host.touched_ssh()


@pytest.mark.parametrize("member", ["policies/" + NAME + ".xml", "ipsets/" + NAME + "-4.xml", "ipsets/" + NAME + "-6.xml"])
def test_a_foreign_policy_or_ipset_refuses_before_any_write(host, member):
    path = host.root / member
    path.write_text(path.name.startswith(NAME + "-") and ipset(NAME, "4", [], mark="someone-else") or policy(mark="someone-else"))
    other = restriction("bw-ba9876543210")
    for operation in ("apply", "remove"):
        assert ask(host, operation, [other, restriction()]) == {"ok": False, "reason": "host-firewall-foreign", "detail": NAME}
    assert files(host) == [path.name]
    assert host.reloads() == 0


def test_a_name_firewalld_already_knows_from_elsewhere_is_foreign(host):
    host.permanent[NAME] = "shipped"
    assert ask(host, "apply", [restriction()]) == {"ok": False, "reason": "host-firewall-foreign", "detail": NAME}
    assert files(host) == []


@pytest.mark.parametrize("registry", ["runtime", "permanent"])
@pytest.mark.parametrize("member", [NAME, NAME + "-6"])
def test_a_foreign_native_object_is_never_taken_over_even_with_our_disk_files(host, registry, member):
    wanted = restriction()
    assert ask(host, "apply", [wanted])["ok"]
    getattr(host, registry)[member] = policy(mark="someone-else")
    before = files(host)
    host.calls.clear()
    assert ask(host, "inspect", [wanted])["result"]["restrictions"] == [{"name": NAME, "state": "foreign"}]
    for operation in ("apply", "remove"):
        assert ask(host, operation, [wanted]) == {"ok": False, "reason": "host-firewall-foreign", "detail": NAME}
    assert files(host) == before
    assert host.reloads() == 0


def test_unowned_runtime_only_object_without_files_is_kept_on_removal(host):
    host.runtime[NAME] = policy(mark="someone-else")
    assert ask(host, "remove", [restriction()]) == {"ok": False, "reason": "host-firewall-foreign", "detail": NAME}
    assert NAME in host.runtime
    assert host.reloads() == 0


def test_a_restriction_of_a_port_sshd_listens_on_refuses_before_any_write(host):
    host.ssh = (2222,)
    reply = ask(host, "apply", [restriction(ports=(2222, 8443))])
    assert reply == {"ok": False, "reason": "host-firewall-failed", "cause": "ssh-port"}
    assert files(host) == [] and host.reloads() == 0


def test_a_daemon_without_policies_refuses(host):
    host.supports = False
    assert ask(host, "apply", [restriction()]) == {"ok": False, "reason": "host-firewall-failed", "cause": "policies"}
    assert files(host) == []


def test_removal_deletes_only_owned_files_and_reloads(host):
    ask(host, "apply", [restriction()])
    unrelated = host.policies / "bw-ffffffffffff.xml"
    unrelated.write_text(policy("bw-ffffffffffff", mark="someone-else"))
    host.calls.clear()
    reply = ask(host, "remove", [restriction()])
    assert reply == {"ok": True, "result": {"changed": True, "services": [], "restrictions": [{"name": NAME, "state": "absent"}]}}
    assert files(host) == [unrelated.name] and host.reloads() == 1
    host.calls.clear()
    assert ask(host, "remove", [restriction()])["result"]["changed"] is False and host.reloads() == 0
    assert not host.touched_ssh()


def test_a_removal_that_ended_before_its_reload_reloads_on_retry(host):
    ask(host, "apply", [restriction()])
    for path in list(host.policies.iterdir()) + list(host.ipsets.iterdir()):
        path.unlink()
    assert ask(host, "inspect", [restriction()])["result"]["restrictions"] == [{"name": NAME, "state": "drifted"}]
    host.calls.clear()
    assert ask(host, "remove", [restriction()])["result"] == {"changed": True, "services": [], "restrictions": [{"name": NAME, "state": "absent"}]}
    assert host.reloads() == 1


def test_a_read_back_mismatch_is_never_ready(host):
    wanted = restriction()
    ask(host, "apply", [wanted])
    host.runtime[NAME + "-4"] = ipset(NAME, "4", ["198.51.100.0/24"])
    assert ask(host, "inspect", [wanted])["result"]["restrictions"] == [{"name": NAME, "state": "pending"}]
    original = host.load
    host.load = lambda: dict(original(), **{NAME + "-6": ipset(NAME, "6", ["2001:db8::5/128"])})
    assert ask(host, "apply", [wanted]) == {"ok": False, "reason": "host-firewall-failed", "cause": "restriction"}


def test_inspect_reports_each_state_and_writes_nothing(host):
    wanted = restriction()
    assert ask(host, "inspect", [wanted])["result"]["restrictions"] == [{"name": NAME, "state": "absent"}]
    (host.policies / (NAME + ".xml")).write_text(wanted["policy"])
    (host.ipsets / (NAME + "-4.xml")).write_text(wanted["ipv4"])
    (host.ipsets / (NAME + "-6.xml")).write_text(wanted["ipv6"])
    assert ask(host, "inspect", [wanted])["result"]["restrictions"] == [{"name": NAME, "state": "pending"}]
    host.calls.clear()
    (host.ipsets / (NAME + "-4.xml")).write_text(ipset(NAME, "4", ["198.51.100.0/24"]))
    assert ask(host, "inspect", [wanted]) == {"ok": True, "result": {"changed": False, "services": [], "restrictions": [{"name": NAME, "state": "drifted"}]}}
    assert host.reloads() == 0
    assert (host.ipsets / (NAME + "-4.xml")).read_text() == ipset(NAME, "4", ["198.51.100.0/24"])


def test_a_request_without_restrictions_never_reads_policies(host):
    stdout = io.StringIO()
    request = {"operation": "inspect", "mark": MARK, "services": []}
    assert worker.main(stdin=io.BytesIO(json.dumps(request).encode()), stdout=stdout, guest=guest(host)) == 0
    assert json.loads(stdout.getvalue()) == {"ok": True, "result": {"changed": False, "services": []}}
    assert not any(call[0] == worker.PYTHON for call in host.calls)


@pytest.mark.parametrize("change", [
    lambda r: r.update(name="bw-XYZ"),
    lambda r: r.update(name="bootwright-lab-x"),
    lambda r: r.update(policy=r["policy"].replace(MARK, "unmarked")),
    lambda r: r.update(ipv6="not xml"),
    lambda r: r.pop("ipv4"),
    lambda r: r.update(extra="x"),
])
def test_a_malformed_restriction_is_a_transport_refusal(host, change):
    wanted = restriction()
    change(wanted)
    assert ask(host, "apply", [wanted]) == {"ok": False, "reason": "transport"}
    assert files(host) == []


def test_restriction_evidence_is_a_closed_list_in_request_order():
    assert worker.valid_restriction_evidence([{"name": NAME, "state": "ready"}], [NAME])
    assert not worker.valid_restriction_evidence([{"name": NAME, "state": "loaded"}], [NAME])
    assert not worker.valid_restriction_evidence([{"name": NAME, "state": "ready"}], ["bw-ba9876543210"])
    assert not worker.valid_restriction_evidence([{"name": NAME, "state": "ready", "digest": ""}], [NAME])


def test_owned_policies_and_ipsets_leave_the_foreign_drift_comparison():
    output = (b"allow-host-ipv6 (active)\n  priority: -15000\n  target: CONTINUE\n\n" + NAME.encode() + b" (active)\n"
              b"  priority: -100\n  rich rules:\n\trule drop\n")
    drifted = output.replace(b"rule drop", b"rule accept")
    owned = {NAME, NAME + "-4", NAME + "-6"}
    assert worker.zone_snapshot(worker.without_sections(output, owned), set()) == worker.zone_snapshot(worker.without_sections(drifted, owned), set())
    assert worker.zone_snapshot(output, set()) != worker.zone_snapshot(drifted, set())
    namespace = {}
    exec(worker.REGISTRY_COMPARISON, namespace)  # pylint: disable=exec-used
    config = SimpleNamespace(getIPSetNames=lambda: [], getIPSetByName=lambda _name: None)
    client = SimpleNamespace(config=lambda: config, getIPSets=lambda: [NAME], getIPSetSettings=lambda _name: None)
    for runtime, setting, permanent, by_name in (
        ("listServices", "getServiceSettings", "getServiceNames", "getServiceByName"),
        ("listIcmpTypes", "getIcmpTypeSettings", "getIcmpTypeNames", "getIcmpTypeByName"),
        ("getHelpers", "getHelperSettings", "getHelperNames", "getHelperByName"),
    ):
        setattr(client, runtime, lambda: [])
        setattr(client, setting, lambda _name: None)
        setattr(config, permanent, lambda: [])
        setattr(config, by_name, lambda _name: None)
    same = namespace["registries_equal"]
    assert same(client, set(), {NAME})
    assert not same(client, {NAME}, set())


@pytest.mark.parametrize("port, harmless", [(8443, True), (22, False)])
def test_a_restriction_policy_blocks_no_firewalld_start_unless_it_drops_an_ssh_port(port, harmless):
    from ansible_collections.bootwright.core.plugins.modules import managedos_host_firewall as direct
    info = (NAME + "\n  priority: -100\n  target: CONTINUE\n  ingress-zones: ANY\n  egress-zones: HOST\n  services: \n  ports: \n"
            "  protocols: \n  masquerade: no\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n"
            '\trule family="ipv4" source NOT ipset="%s-4" port port="%d" protocol="tcp" drop\n' % (NAME, port))
    offline = type("Offline", (), {"run": staticmethod(lambda argv: (0, info.encode()))})()
    assert direct.harmless_offline_policy(offline, NAME, (22,)) is harmless


def test_the_published_evidence_proves_a_restriction_only_when_ready_or_absent_on_removal():
    from ansible_collections.bootwright.core.plugins.action import managedos_firewall_protocol as protocol
    digest = "0123456789abcdef" * 4
    for state, removed, proved in (("ready", False, True), ("pending", False, False), ("absent", True, True), ("drifted", True, False)):
        evidence, _unreached = protocol.completion({"services": [], "digest": digest, "removed": removed, "restrictions": [{"name": NAME, "state": state}]})
        assert evidence["restrictions"] == [{"name": NAME, "state": state}] and evidence["postcondition"] is proved
    with pytest.raises(ValueError):
        protocol.completion({"services": [], "digest": digest, "restrictions": [{"name": NAME, "state": "loaded"}]})
    assert "restrictions" not in protocol.completion({"services": [], "digest": digest})[0]


def test_the_installed_module_accepts_restriction_states_only_for_the_restrictions_it_sent():
    from ansible_collections.bootwright.core.plugins.modules import managedos_firewall as module
    result = {"changed": False, "services": [], "restrictions": [{"name": NAME, "state": "ready"}]}
    assert module.valid_result("apply", [], result, [NAME])
    assert not module.valid_result("apply", [], result)
    assert not module.valid_result("apply", [], {"changed": False, "services": []}, [NAME])
    assert not module.valid_result("apply", [], result, ["bw-ba9876543210"])
