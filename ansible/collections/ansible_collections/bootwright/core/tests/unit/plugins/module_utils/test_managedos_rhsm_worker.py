"""The guest RHSM worker registers once, owns only what it registered and never reflects service text.

The D-Bus surface the fake models is subscription-manager's
src/rhsmlib/dbus/objects/register.py (RegisterServer.Start/Stop and the
private Register.RegisterWithActivationKeys returning the consumer as JSON) and
src/rhsmlib/dbus/util.py, which carries every service exception as a D-Bus
error whose message is JSON {"exception", "severity", "message"}. The collision
text is Katello's app/services/katello/registration_manager.rb.
"""

from __future__ import annotations

import ast
import builtins
import io
import json
import os
import pathlib
import re
import stat
import sys
import types

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_rhsm_worker as worker

DIGEST = "0123456789abcdef" * 4
OTHER = "fedcba9876543210" * 4
U1 = "11111111-2222-4333-8444-555555555555"
U2 = "22222222-3333-4444-8555-666666666666"
UNEW = "33333333-4444-4555-8666-777777777777"
ORG = "org-sentinel-7f3a"
KEY = "key-sentinel-91c2"
SM = worker.SUBSCRIPTION_MANAGER


class DBusException(Exception):
    def __init__(self, message="", name="org.freedesktop.DBus.Python.Exception"):
        super().__init__(message)
        self.message = message
        self.name = name

    def get_dbus_name(self):
        return self.name

    def get_dbus_message(self):
        return self.message


class Array(list):
    def __init__(self, values, signature):
        super().__init__(values)
        self.signature = signature


class Dictionary(dict):
    def __init__(self, values, signature):
        super().__init__(values)
        self.signature = signature


class FakeBus:
    """A recording python3-dbus module; register writes the consumer certificate as the service would."""

    def __init__(self, cert, consumer=UNEW, error=None, observe=None):
        self.calls = []
        self.cert = cert
        self.consumer = consumer
        self.error = error
        self.observe = observe
        self.exceptions = types.SimpleNamespace(DBusException=DBusException)
        self.connection = types.SimpleNamespace(Connection=self.private)
        self.Array = Array
        self.Dictionary = Dictionary

    def SystemBus(self):
        self.calls.append(("SystemBus",))
        return self

    def private(self, address):
        self.calls.append(("Connection", address))
        return types.SimpleNamespace(get_object=self.get_object, close=lambda: self.calls.append(("close",)))

    def get_object(self, name, path, introspect=True):
        self.calls.append(("get_object", name, path, introspect))
        return path

    def Interface(self, path, interface):
        if path == worker.REGISTER_SERVER_PATH:
            assert interface == worker.REGISTER_SERVER_INTERFACE
            return types.SimpleNamespace(Start=self.start, Stop=self.stop)
        assert (path, interface) == (worker.REGISTER_PATH, worker.REGISTER_INTERFACE)
        return types.SimpleNamespace(RegisterWithActivationKeys=self.register)

    def start(self, locale, timeout):
        self.calls.append(("Start", locale, timeout))
        return "unix:abstract=/tmp/dbus-private"

    def stop(self, locale, timeout):
        self.calls.append(("Stop", locale, timeout))
        return True

    def register(self, organization, keys, options, connection, locale, timeout):
        self.calls.append(("Register", organization, list(keys), keys.signature, dict(options), options.signature,
                           dict(connection), connection.signature, locale, timeout))
        if self.observe is not None:
            self.observe()
        if self.error is not None:
            raise self.error
        with open(self.cert, "w", encoding="ascii") as handle:
            handle.write(self.consumer)
        return json.dumps({"uuid": self.consumer, "name": "guest", "owner": {"key": "redacted"}})

    def registrations(self):
        return [call for call in self.calls if call[0] == "Register"]


class Runner:
    def __init__(self, code=0, effect=None):
        self.calls = []
        self.code = code
        self.effect = effect

    def __call__(self, argv, timeout):
        self.calls.append((list(argv), timeout))
        if self.effect is not None:
            self.effect(argv)
        return self.code


def fake_identity(path):
    with open(path, encoding="ascii") as handle:
        text = handle.read().strip()
    return text if worker.UUID.fullmatch(text) else None


LISTED = (b"+-------------------------------------------+\n          Available Releases\n"
          b"+-------------------------------------------+\n9.6\n9.8\n10.0\n")


class Capture:
    """A recording `subscription-manager release --list`; answer is (code, output) or None for a timeout."""

    def __init__(self, answer=(0, LISTED)):
        self.calls = []
        self.answer = answer

    def __call__(self, argv, timeout):
        self.calls.append((list(argv), timeout))
        return self.answer


class Setup:
    def __init__(self, tmp_path, consumer=UNEW, error=None, code=0, effect=None, observe=None, capture=None):
        tmp_path.mkdir(parents=True, exist_ok=True)
        self.cert = str(tmp_path / "cert.pem")
        self.directory = str(tmp_path / "etc")
        self.record = os.path.join(self.directory, "registration.json")
        self.bus = FakeBus(self.cert, consumer=consumer, error=error, observe=observe)
        self.run = Runner(code, effect)
        self.capture = capture or Capture()
        self.ca_directory = str(tmp_path / "rhsm-ca")
        os.makedirs(self.ca_directory, exist_ok=True)
        self.ca = os.path.join(self.ca_directory, "bootwright-satellite.pem")
        self.guest = worker.Guest(cert=self.cert, record=self.record, directory=self.directory, owner=os.getuid(),
                                  run=self.run, bus=lambda: self.bus, identity=fake_identity, capture=self.capture,
                                  ca=self.ca, ca_directory=self.ca_directory, group=os.getgid())

    def with_cert(self, consumer):
        with open(self.cert, "w", encoding="ascii") as handle:
            handle.write(consumer)

    def with_record(self, consumer, request=DIGEST, raw=None):
        os.makedirs(self.directory, 0o700, exist_ok=True)
        data = raw if raw is not None else json.dumps({"consumer": consumer, "request": request}).encode()
        with open(self.record, "wb") as handle:
            handle.write(data)
        os.chmod(self.record, 0o600)

    def record_bytes(self):
        try:
            with open(self.record, "rb") as handle:
                return handle.read()
        except FileNotFoundError:
            return None

    def call(self, operation, **values):
        payload = {"operation": operation, "request": DIGEST}
        if operation == "register":
            payload.update({"organization": ORG, "activationKey": KEY, "enable": [], "disable": [], "release": "", "satellite": None})
        payload.update(values)
        output = io.StringIO()
        assert worker.main(stdin=io.BytesIO(json.dumps(payload).encode()), stdout=output, guest=self.guest) == 0
        text = output.getvalue()
        assert text.endswith("\n") and text.count("\n") == 1
        return json.loads(text), text


def canonical(consumer, request=DIGEST):
    return json.dumps({"consumer": consumer, "request": request}, sort_keys=True, separators=(",", ":")).encode()


def registering(request=DIGEST):
    return json.dumps({"consumer": "", "registering": True, "request": request}, sort_keys=True, separators=(",", ":")).encode()


def test_registers_once_and_records_the_consumer(tmp_path):
    seen = []
    setup = Setup(tmp_path, observe=lambda: seen.append(setup.record_bytes()))
    answer = setup.call("register")[0]
    assert answer == {"ok": True, "result": {"changed": True, "consumer": UNEW, "owned": True, "release": "",
                                             "repositories": {"disable": [], "enable": []}, "state": "registered"}}
    assert seen == [registering()]
    assert setup.bus.registrations() == [("Register", ORG, [KEY], "s", {}, "sv", {}, "sv", "", worker.REGISTER_CEILING)]
    starts = [call for call in setup.bus.calls if call[0] in ("Start", "Stop")]
    assert starts == [("Start", "", worker.REGISTER_CEILING), ("Stop", "", worker.REGISTER_CEILING)]
    assert ("get_object", None, worker.REGISTER_PATH, False) in setup.bus.calls
    assert setup.record_bytes() == canonical(UNEW)
    assert os.stat(setup.record).st_mode & 0o777 == 0o600
    assert os.stat(setup.directory).st_mode & 0o777 == 0o700
    assert not os.path.exists(os.path.join(setup.directory, ".registration.json.tmp"))
    assert setup.run.calls == []


@pytest.mark.parametrize("record", ["none", "other-consumer", "other-request", "unreadable"])
def test_retains_a_foreign_registration(tmp_path, record):
    setup = Setup(tmp_path)
    setup.with_cert(U2)
    if record == "other-consumer":
        setup.with_record(U1)
    elif record == "other-request":
        setup.with_record("", request=OTHER)
    elif record == "unreadable":
        setup.with_record("", raw=b"{not json")
    before = setup.record_bytes()
    answer = setup.call("register", enable=["rhel-9-for-x86_64-baseos-rpms"])[0]
    assert answer == {"ok": False, "reason": "registration-foreign"}
    assert setup.bus.calls == [] and setup.run.calls == []
    assert setup.record_bytes() == before
    answer = setup.call("unregister")[0]
    assert answer["result"]["state"] == "retained" and answer["result"]["changed"] is False
    assert answer["result"]["consumer"] == "" and answer["result"]["owned"] is False
    assert setup.run.calls == [] and setup.record_bytes() == before
    answer = setup.call("inspect")[0]
    assert answer["result"]["state"] == "foreign" and answer["result"]["consumer"] == ""


def test_a_record_another_account_could_write_is_not_proof(tmp_path):
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record(U1)
    os.chmod(setup.record, 0o644)
    answer = setup.call("register")[0]
    assert answer == {"ok": False, "reason": "registration-foreign"}
    os.chmod(setup.record, 0o600)
    os.symlink(setup.record, setup.record + ".link")
    setup.guest.record = setup.record + ".link"
    answer = setup.call("inspect")[0]
    assert answer["result"]["state"] == "foreign"


def test_replays_an_owned_registration_unchanged(tmp_path):
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record(U1)
    before = setup.record_bytes()
    answer = setup.call("register", enable=["rhel-9-for-x86_64-baseos-rpms"])[0]
    assert answer == {"ok": True, "result": {"changed": False, "consumer": U1, "owned": True, "release": "",
                                             "repositories": {"disable": [], "enable": ["rhel-9-for-x86_64-baseos-rpms"]},
                                             "state": "unchanged"}}
    assert setup.bus.calls == []
    assert setup.run.calls == [([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)]
    assert setup.record_bytes() == before


def test_registers_again_when_its_record_survives_without_identity(tmp_path):
    setup = Setup(tmp_path / "a")
    setup.with_record(U1)
    answer = setup.call("register")[0]
    assert answer["ok"] is True and answer["result"]["state"] == "registered"
    assert len(setup.bus.registrations()) == 1 and setup.record_bytes() == canonical(UNEW)

    setup = Setup(tmp_path / "b")
    setup.with_record(U1, request=OTHER)
    answer = setup.call("register")[0]
    assert answer == {"ok": False, "reason": "registration-foreign"} and setup.bus.calls == []

    setup = Setup(tmp_path / "c")
    setup.with_cert(U1)
    setup.with_record("")
    answer = setup.call("register")[0]
    assert answer["ok"] is True and answer["result"]["state"] == "adopted"
    assert answer["result"]["changed"] is True and answer["result"]["consumer"] == U1
    assert setup.bus.calls == [] and setup.record_bytes() == canonical(U1)


def test_a_certificate_after_its_own_unanswered_register_call_is_never_adopted(tmp_path):
    """The record the worker writes before its own call proves no consumer: one that appears after the call
    failed, whoever made it, is refused and left registered, and destroy never unregisters it."""
    setup = Setup(tmp_path, error=DBusException("no reply", name="org.freedesktop.DBus.Error.NoReply"))
    assert setup.call("register")[0]["ok"] is False
    setup.with_cert(U2)
    setup.bus.error = None
    before, registrations = setup.record_bytes(), len(setup.bus.registrations())
    answer = setup.call("register")[0]
    assert answer == {"ok": False, "reason": "registration-foreign"}
    assert len(setup.bus.registrations()) == registrations and setup.record_bytes() == before
    answer = setup.call("unregister")[0]
    assert answer["ok"] is True and answer["result"]["state"] == "retained" and answer["result"]["consumer"] == ""
    assert setup.run.calls == [] and setup.guest.certificate() == (True, U2)
    for raw in ({"consumer": U2, "registering": True, "request": DIGEST}, {"consumer": "", "registering": False, "request": DIGEST}):
        setup.with_record("", raw=json.dumps(raw).encode())
        assert setup.guest.read_record() is worker.UNREADABLE and setup.guest.state(DIGEST)[0] == "foreign"


def test_a_reply_that_disagrees_with_the_certificate_stays_pending(tmp_path):
    setup = Setup(tmp_path)
    setup.bus.register = lambda *arguments, **options: json.dumps({"uuid": U2})
    answer = setup.call("register")[0]
    assert answer == {"ok": False, "reason": "transport"}
    assert setup.record_bytes() == registering()


def test_unregisters_only_its_own_consumer_and_proves_absence(tmp_path):
    setup = Setup(tmp_path / "owned", effect=lambda argv: os.unlink(setup.cert))
    setup.with_cert(U1)
    setup.with_record(U1)
    answer = setup.call("unregister")[0]
    assert answer == {"ok": True, "result": {"changed": True, "consumer": U1, "owned": False, "release": "",
                                             "repositories": {"disable": [], "enable": []}, "state": "unregistered"}}
    assert setup.run.calls == [([SM, "unregister"], worker.UNREGISTER_CEILING)]
    assert setup.record_bytes() is None

    stays = Setup(tmp_path / "stays")
    stays.with_cert(U1)
    stays.with_record(U1)
    kept = stays.record_bytes()
    answer = stays.call("unregister")[0]
    assert answer == {"ok": False, "reason": "registration-unavailable", "cause": "unregister"}
    assert stays.run.calls == [([SM, "unregister"], worker.UNREGISTER_CEILING)] and stays.record_bytes() == kept

    failed = Setup(tmp_path / "failed", code=1)
    failed.with_cert(U1)
    failed.with_record("")
    answer = failed.call("unregister")[0]
    assert answer == {"ok": False, "reason": "registration-unavailable", "cause": "unregister"}
    assert failed.record_bytes() is not None

    none = Setup(tmp_path / "none")
    answer = none.call("unregister")[0]
    assert answer["result"]["state"] == "absent" and answer["result"]["changed"] is False and none.run.calls == []

    leftover = Setup(tmp_path / "leftover")
    leftover.with_record(U1)
    answer = leftover.call("unregister")[0]
    assert answer["result"]["state"] == "absent" and answer["result"]["changed"] is True
    assert leftover.run.calls == [] and leftover.record_bytes() is None

    other = Setup(tmp_path / "other")
    other.with_record(U1, request=OTHER)
    answer = other.call("unregister")[0]
    assert answer["result"]["state"] == "absent" and answer["result"]["changed"] is False
    assert other.record_bytes() is not None

    for each in (setup, stays, failed, none, leftover, other):
        for argv in (call[0] for call in each.run.calls):
            assert "clean" not in argv and "--force" not in argv


COLLISION = json.dumps({"exception": "RestlibException", "severity": "error",
                        "message": "The DMI UUID of this host (AAAAAAAA-0000-4000-8000-000000000001) "
                                   "matches other registered hosts: host-a.example.test"})


@pytest.mark.parametrize("error,expected", [
    (DBusException(COLLISION), {"ok": False, "reason": "registration-identity-collision"}),
    (DBusException(json.dumps({"exception": "UnauthorizedException", "severity": "error", "message": "Invalid credentials"})),
     {"ok": False, "reason": "registration-refused"}),
    (DBusException(json.dumps({"exception": "ConnectionException", "severity": "error", "message": "unreachable"})),
     {"ok": False, "reason": "registration-unavailable", "cause": "service"}),
    (DBusException("", name="org.freedesktop.DBus.Error.NoReply"),
     {"ok": False, "reason": "registration-unavailable", "cause": "timeout"}),
    (DBusException("", name="org.freedesktop.DBus.Error.ServiceUnknown"),
     {"ok": False, "reason": "registration-unavailable", "cause": "tooling"}),
    (DBusException("This system is already registered."), {"ok": False, "reason": "registration-foreign"}),
], ids=["collision", "unauthorized", "connection", "noreply", "service-unknown", "already-registered"])
def test_classifies_a_dmi_uuid_collision_without_reflecting_server_text(tmp_path, error, expected):
    setup = Setup(tmp_path, error=error)
    answer, text = setup.call("register")
    assert answer == expected
    for leaked in ("AAAAAAAA", "host-a.example.test", "DMI", "Invalid credentials", "unreachable", "already"):
        assert leaked not in text
    assert ("Stop", "", worker.REGISTER_CEILING) in setup.bus.calls
    assert setup.record_bytes() == registering()


def test_repository_changes_disable_before_enable_and_purge_on_star(tmp_path):
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record(U1)
    enable = ["rhel-9-for-x86_64-baseos-rpms", "rhel-9-for-x86_64-appstream-rpms"]
    answer = setup.call("register", enable=enable, disable=["*"])[0]
    assert answer["ok"] is True and answer["result"]["repositories"] == {"disable": ["*"], "enable": enable}
    assert setup.run.calls == [([SM, "repos", "--disable=*", "--enable=rhel-9-for-x86_64-baseos-rpms",
                                 "--enable=rhel-9-for-x86_64-appstream-rpms"], worker.REPOSITORIES_CEILING)]

    empty = Setup(tmp_path / "empty")
    empty.with_cert(U1)
    empty.with_record(U1)
    assert empty.call("register")[0]["ok"] is True and empty.run.calls == []

    failing = Setup(tmp_path / "failing", code=1)
    failing.with_cert(U1)
    failing.with_record(U1)
    assert failing.call("register", enable=enable)[0] == {"ok": False, "reason": "registration-repositories"}

    for enable_list, disable_list in ((["*"], []), (["a"], ["a"]), (["a b"], []), (["a,b"], []), (["%x"], []),
                                      (["a", "a"], []), ([], ["x/y"]), (["é"], []), (["x" * 256], [])):
        refused = Setup(tmp_path / "refused")
        refused.with_cert(U1)
        refused.with_record(U1)
        assert refused.call("register", enable=enable_list, disable=disable_list)[0] == {"ok": False, "reason": "registration-input"}
        assert refused.run.calls == [] and refused.bus.calls == []


def owned_setup(path, **options):
    setup = Setup(path, **options)
    setup.with_cert(U1)
    setup.with_record(U1)
    return setup


def test_a_release_is_proved_offered_and_set_before_the_repositories_on_every_run(tmp_path):
    enable = ["rhel-9-for-x86_64-baseos-rpms"]
    setup = owned_setup(tmp_path)
    for attempt in range(2):
        assert setup.call("register", enable=enable, release="9.8")[0]["ok"] is True, attempt
    assert setup.capture.calls == [([SM, "release", "--list"], worker.RELEASE_CEILING)] * 2
    assert setup.run.calls == [([SM, "release", "--set=9.8"], worker.RELEASE_CEILING),
                               ([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)] * 2
    assert worker.REGISTER_CEILING + worker.REPOSITORIES_CEILING + 2 * worker.RELEASE_CEILING <= 750 - 30
    assert worker.REGISTER_CEILING + worker.REPOSITORIES_CEILING + 2 * worker.RELEASE_CEILING + worker.CONFIG_CEILING <= 810 - 30

    fresh = Setup(tmp_path / "fresh")
    assert fresh.call("register", release="10.0")[0]["result"]["state"] == "registered"
    assert fresh.run.calls == [([SM, "release", "--set=10.0"], worker.RELEASE_CEILING)]

    none = owned_setup(tmp_path / "none")
    assert none.call("register", enable=enable)[0]["ok"] is True
    assert none.capture.calls == [] and none.run.calls == [([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"],
                                                            worker.REPOSITORIES_CEILING)]


@pytest.mark.parametrize("capture, code, expected", [
    (Capture((0, b"9.6\n9.7\n")), 0, {"ok": False, "reason": "update-release-unavailable"}),
    (Capture((0, b"Available Releases 9.8\n")), 0, {"ok": False, "reason": "update-release-unavailable"}),
    (Capture((0, b"9.8\n" * (worker.MAX_RELEASES // 4 + 1))), 0, {"ok": False, "reason": "update-release-unavailable"}),
    (Capture((1, b"9.8\n")), 0, {"ok": False, "reason": "registration-unavailable", "cause": "service"}),
    (Capture(None), 0, {"ok": False, "reason": "registration-unavailable", "cause": "timeout"}),
    (Capture(), 1, {"ok": False, "reason": "registration-unavailable", "cause": "service"}),
], ids=["not-offered", "not-a-line", "unbounded", "list-failed", "list-timeout", "set-failed"])
def test_a_release_the_service_does_not_offer_or_set_refuses_before_the_repositories(tmp_path, capture, code, expected):
    setup = owned_setup(tmp_path, capture=capture, code=code)
    answer, text = setup.call("register", enable=["rhel-9-for-x86_64-baseos-rpms"], release="9.8")
    assert answer == expected and "Available" not in text
    assert not any(call[0][1] == "repos" for call in setup.run.calls)


PEM = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUQ0FTRUxMSVRF\nU0FURUxMSVRF\n-----END CERTIFICATE-----\n"
SATELLITE = {"hostname": "satellite.example.test", "contentBaseURL": "https://capsule.example.test/pulp/content", "caBundle": PEM}
CONFIG = [SM, "config", "--server.hostname=satellite.example.test", "--server.port=443", "--server.prefix=/rhsm",
          "--server.insecure=0", "--rhsm.baseurl=https://capsule.example.test/pulp/content"]


def config_call(setup):
    return (CONFIG + ["--rhsm.repo_ca_cert=" + setup.ca], worker.CONFIG_CEILING)


def test_a_satellite_gets_its_ca_and_configuration_before_the_registration(tmp_path):
    seen = []
    setup = Setup(tmp_path, observe=lambda: seen.append((os.path.exists(setup.ca), list(setup.run.calls))))
    answer = setup.call("register", satellite=SATELLITE, enable=["rhel-9-for-x86_64-baseos-rpms"])[0]
    assert answer["ok"] is True and answer["result"]["state"] == "registered" and answer["result"]["release"] == ""
    assert seen == [(True, [config_call(setup)])]
    assert setup.run.calls == [config_call(setup), ([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)]
    status = os.lstat(setup.ca)
    assert status.st_mode & 0o777 == 0o644 and (status.st_uid, status.st_gid) == (os.getuid(), os.getgid())
    with open(setup.ca, "rb") as handle:
        assert handle.read() == PEM.encode()
    assert os.listdir(setup.ca_directory) == ["bootwright-satellite.pem"]
    assert setup.bus.registrations() == [("Register", ORG, [KEY], "s", {}, "sv", {}, "sv", "", worker.REGISTER_CEILING)]
    for argv in (call[0] for call in setup.run.calls):
        assert "--insecure" not in argv and "--server.insecure=1" not in argv and not any("katello" in item for item in argv)


@pytest.mark.parametrize("state", ["owned", "pending"])
def test_an_owned_or_adopted_satellite_registration_is_configured_on_every_run(tmp_path, state):
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record(U1 if state == "owned" else "")
    first = setup.call("register", satellite=SATELLITE)[0]
    assert first["result"]["state"] == ("unchanged" if state == "owned" else "adopted") and first["result"]["changed"] is True
    second = setup.call("register", satellite=SATELLITE)[0]
    assert second["result"]["state"] == "unchanged" and second["result"]["changed"] is False
    assert setup.run.calls == [config_call(setup)] * 2 and setup.bus.calls == []


def test_a_foreign_registration_is_not_reconfigured_for_a_satellite(tmp_path):
    setup = Setup(tmp_path)
    setup.with_cert(U2)
    assert setup.call("register", satellite=SATELLITE)[0] == {"ok": False, "reason": "registration-foreign"}
    assert setup.run.calls == [] and not os.path.exists(setup.ca)


@pytest.mark.parametrize("planted, found", [("symlink", "link"), ("directory", "not-regular"), ("fifo", "not-regular")])
def test_a_ca_path_that_is_not_a_regular_file_refuses_trust_path_and_is_left(tmp_path, planted, found):
    setup = Setup(tmp_path)
    target = str(tmp_path / "elsewhere.pem")
    with open(target, "w", encoding="ascii") as handle:
        handle.write("kept")
    if planted == "symlink":
        os.symlink(target, setup.ca)
    elif planted == "directory":
        os.mkdir(setup.ca)
    else:
        os.mkfifo(setup.ca)
    answer = setup.call("register", satellite=SATELLITE)[0]
    assert answer == {"ok": False, "reason": "registration-trust-path", "cause": "file:" + found}
    assert setup.run.calls == [] and setup.bus.calls == []
    with open(target, encoding="ascii") as handle:
        assert handle.read() == "kept"
    assert os.path.lexists(setup.ca) and not os.path.lexists(os.path.join(setup.ca_directory, ".bootwright-satellite.pem.tmp"))


def test_a_ca_file_of_another_mode_or_content_is_replaced(tmp_path):
    setup = owned_setup(tmp_path)
    with open(setup.ca, "w", encoding="ascii") as handle:
        handle.write(PEM)
    os.chmod(setup.ca, 0o666)
    assert setup.call("register", satellite=SATELLITE)[0]["result"]["changed"] is True
    assert os.lstat(setup.ca).st_mode & 0o777 == 0o644
    other = dict(SATELLITE, caBundle=PEM + PEM)
    assert setup.call("register", satellite=other)[0]["result"]["changed"] is True
    with open(setup.ca, "rb") as handle:
        assert handle.read() == (PEM + PEM).encode()


@pytest.mark.parametrize("code, expected", [
    (None, {"ok": False, "reason": "registration-unavailable", "cause": "timeout"}),
    (1, {"ok": False, "reason": "registration-unavailable", "cause": "tooling"}),
])
def test_a_configuration_that_fails_refuses_before_the_registration(tmp_path, code, expected):
    setup = Setup(tmp_path, code=code)
    assert setup.call("register", satellite=SATELLITE)[0] == expected
    assert setup.bus.calls == [] and setup.run.calls == [config_call(setup)]


TRUST_FAILURE = json.dumps({"exception": "SSLCertVerificationError", "severity": "error",
                            "message": "[SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: self-signed certificate in chain"})
TRUST_TEXT = json.dumps({"exception": "ConnectionException", "severity": "error",
                         "message": "Unable to verify server's identity: [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed"})


@pytest.mark.parametrize("message", [TRUST_FAILURE, TRUST_TEXT], ids=["exception", "text"])
def test_a_certificate_the_bundle_does_not_verify_refuses_registration_trust(tmp_path, message):
    setup = Setup(tmp_path, error=DBusException(message))
    answer, text = setup.call("register", satellite=SATELLITE)
    assert answer == {"ok": False, "reason": "registration-trust"}
    assert "self-signed" not in text and "SSL" not in text
    hosted = Setup(tmp_path / "hosted", error=DBusException(message))
    assert hosted.call("register")[0]["reason"] != "registration-trust"


@pytest.mark.parametrize("satellite", [
    dict(SATELLITE, hostname="https://satellite.example.test"), dict(SATELLITE, hostname="sat ellite"), dict(SATELLITE, hostname=""),
    dict(SATELLITE, contentBaseURL="http://capsule.example.test/pulp/content"),
    dict(SATELLITE, contentBaseURL="https://capsule.example.test/pulp/content?x=1"),
    dict(SATELLITE, contentBaseURL="https://capsule.example.test/pulp/content#x"),
    dict(SATELLITE, contentBaseURL="https://user@capsule.example.test/pulp/content"),
    dict(SATELLITE, caBundle=""), dict(SATELLITE, caBundle="not a certificate"),
    dict(SATELLITE, caBundle=PEM + "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"),
    dict(SATELLITE, caBundle=PEM + "trailing"), dict(SATELLITE, caBundle=PEM * 33),
    dict(SATELLITE, caBundle=PEM.replace("MIIB", "MI\u00e9B")), dict(SATELLITE, caBundle=None),
    {"hostname": "satellite.example.test", "contentBaseURL": "https://capsule.example.test/pulp/content"},
    dict(SATELLITE, extra=1), "satellite.example.test", {},
])
def test_a_satellite_outside_the_grammar_is_refused_before_any_call(tmp_path, satellite):
    setup = Setup(tmp_path)
    assert setup.call("register", satellite=satellite)[0] == {"ok": False, "reason": "registration-input"}
    assert setup.run.calls == [] and setup.bus.calls == [] and not os.path.lexists(setup.ca)


def test_a_bundle_at_its_bounds_is_accepted():
    many = PEM * worker.MAX_CERTIFICATES
    assert worker.ca_bundle(many) == many.encode()
    assert worker.ca_bundle("\n " + PEM + "\r\n") == ("\n " + PEM + "\r\n").encode()
    with pytest.raises(worker.Refused):
        worker.ca_bundle(PEM + " " * worker.MAX_BUNDLE)


@pytest.mark.parametrize("satellite, listed, argv, pinned", [
    (None, LISTED, [SM, "release", "--set=9.8"], "set"),
    (SATELLITE, LISTED, [SM, "release", "--set=9.8"], "set"),
    (SATELLITE, b"9.6\n9.7\n", [SM, "release", "--unset"], "unset"),
    (SATELLITE, b"", [SM, "release", "--unset"], "unset"),
], ids=["hosted-offered", "satellite-offered", "satellite-not-offered", "satellite-none-offered"])
def test_the_release_pin_follows_the_registration(tmp_path, satellite, listed, argv, pinned):
    setup = owned_setup(tmp_path, capture=Capture((0, listed)))
    values = {"enable": ["rhel-9-for-x86_64-baseos-rpms"], "release": "9.8"}
    if satellite is not None:
        values["satellite"] = satellite
    answer = setup.call("register", **values)[0]
    assert answer["ok"] is True and answer["result"]["release"] == pinned
    calls = [call for call in setup.run.calls if call[0][1] != "config"]
    assert calls == [(argv, worker.RELEASE_CEILING), ([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)]


@pytest.mark.parametrize("satellite", [None, SATELLITE], ids=["hosted", "satellite"])
@pytest.mark.parametrize("capture", [Capture(), Capture((0, b"")), Capture((1, b"")), Capture(None)],
                         ids=["offered", "none-offered", "failing", "timing-out"])
def test_a_major_only_release_unsets_the_release_without_listing_any(tmp_path, satellite, capture):
    setup = owned_setup(tmp_path, capture=capture)
    values = {"enable": ["rhel-9-for-x86_64-baseos-rpms"], "release": "9"}
    if satellite is not None:
        values["satellite"] = satellite
    answer = setup.call("register", **values)[0]
    assert answer["ok"] is True and answer["result"]["release"] == "unset"
    assert capture.calls == []
    calls = [call for call in setup.run.calls if call[0][1] != "config"]
    assert calls == [([SM, "release", "--unset"], worker.RELEASE_CEILING),
                     ([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)]


@pytest.mark.parametrize("code, expected", [
    (None, {"ok": False, "reason": "registration-unavailable", "cause": "timeout"}),
    (1, {"ok": False, "reason": "registration-unavailable", "cause": "service"}),
])
def test_a_major_only_release_that_cannot_be_unset_refuses_registration_unavailable(tmp_path, code, expected):
    setup = owned_setup(tmp_path)
    setup.guest.run = lambda argv, timeout: code if argv[1] == "release" else 0
    assert setup.call("register", release="9")[0] == expected
    assert setup.capture.calls == []


def test_the_hosted_service_still_refuses_a_release_it_does_not_offer(tmp_path):
    setup = owned_setup(tmp_path, capture=Capture((0, b"9.6\n9.7\n")))
    assert setup.call("register", release="9.8")[0] == {"ok": False, "reason": "update-release-unavailable"}
    assert setup.run.calls == []


def test_inspect_and_unregister_read_no_satellite(tmp_path):
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record(U1)
    assert setup.call("inspect", satellite=SATELLITE)[0] == {"ok": False, "reason": "registration-input"}
    assert setup.call("inspect")[0]["result"]["release"] == ""
    assert setup.run.calls == [] and not os.path.lexists(setup.ca)


@pytest.mark.parametrize("release", ["09", "9.", ".8", "9.08", "9.8.1", "9.8 ", "--set=9.8", 9.8, None])
def test_a_release_outside_the_grammar_is_refused_before_any_call(tmp_path, release):
    setup = owned_setup(tmp_path)
    assert setup.call("register", release=release)[0] == {"ok": False, "reason": "registration-input"}
    assert setup.capture.calls == [] and setup.run.calls == [] and setup.bus.calls == []


def test_worker_answers_transport_for_any_unexpected_failure(tmp_path):
    setup = Setup(tmp_path, error=RuntimeError("boom " + KEY))
    answer, text = setup.call("register")
    assert answer == {"ok": False, "reason": "transport"} and KEY not in text and "boom" not in text

    for data in (b"{not json", b"[]", json.dumps({"operation": "inspect"}).encode(),
                 json.dumps({"operation": "inspect", "request": "ABC"}).encode(),
                 json.dumps({"operation": "inspect", "request": DIGEST, "extra": 1}).encode(),
                 json.dumps({"operation": "register", "request": DIGEST, "organization": "a b", "activationKey": KEY,
                             "enable": [], "disable": [], "release": "", "satellite": None}).encode(),
                 b" " * (worker.MAX_INPUT + 1)):
        output = io.StringIO()
        assert worker.main(stdin=io.BytesIO(data), stdout=output, guest=setup.guest) == 0
        assert output.getvalue() == '{"ok":false,"reason":"registration-input"}\n'

    def explode():
        raise KeyboardInterrupt

    setup.guest.certificate = explode
    output = io.StringIO()
    assert worker.main(stdin=io.BytesIO(json.dumps({"operation": "inspect", "request": DIGEST}).encode()),
                       stdout=output, guest=setup.guest) == 0
    assert output.getvalue() == '{"ok":false,"reason":"transport"}\n'


def test_worker_source_loads_with_the_standard_library_only(monkeypatch):
    path = worker.__file__
    with open(path, encoding="utf-8") as handle:
        source = handle.read()
    real_import = builtins.__import__

    def blocked(name, *arguments, **options):
        if name.split(".")[0] in ("dbus", "rhsm", "ansible", "ansible_collections"):
            raise ImportError(name)
        return real_import(name, *arguments, **options)

    monkeypatch.setattr(builtins, "__import__", blocked)
    for name in ("dbus", "rhsm"):
        monkeypatch.setitem(sys.modules, name, None)
    namespace = {"__name__": "fixed_rhsm_worker"}
    exec(compile(source, "<fixed-rhsm-worker>", "exec"), namespace)  # pylint: disable=exec-used
    assert callable(namespace["main"])
    with pytest.raises(namespace["Refused"]) as refused:
        namespace["load_dbus"]()
    assert (refused.value.reason, refused.value.cause) == ("registration-unavailable", "tooling")
    monkeypatch.setattr(builtins, "__import__", real_import)

    tree = ast.parse(source)
    allowed = {"__future__", "json", "os", "re", "stat", "subprocess", "sys"}
    for node in tree.body:
        if isinstance(node, ast.Import):
            assert {alias.name.split(".")[0] for alias in node.names} <= allowed
        elif isinstance(node, ast.ImportFrom):
            assert node.module in allowed
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and isinstance(node.value, str):
            assert not re.search(r"-v[0-9]+\b", node.value), node.value


def test_the_worker_accepts_every_bundle_and_content_root_go_admits(tmp_path):
    spaced = PEM.replace("MIIBszCCAVmgAwIBAgIUQ0FTRUxMSVRF\n", "MIIBszCCAVmgAwIBAgIUQ0FTRUxMSVRF  \t\n")
    framed = "\v\f\n" + PEM.replace("-----END CERTIFICATE-----\n", "-----END CERTIFICATE----- \t\r\n") + "\f\v"
    for bundle in (spaced, framed, PEM + "\n\n" + PEM):
        assert worker.ca_bundle(bundle) == bundle.encode()
    for root in ("https://capsule.example.test/pulp/a@b\\c", "https://capsule.example.test/" + "a" * 2000):
        satellite = worker.satellite_of(dict(SATELLITE, contentBaseURL=root))
        assert satellite["contentBaseURL"] == root
    with pytest.raises(worker.Refused):
        worker.satellite_of(dict(SATELLITE, contentBaseURL="https://capsule.example.test/" + "a" * 2048))
    setup = Setup(tmp_path)
    assert setup.call("register", satellite=dict(SATELLITE, caBundle=spaced))[0]["ok"] is True
    with open(setup.ca, "rb") as handle:
        assert handle.read() == spaced.encode()


@pytest.mark.parametrize("parent, found", [
    ("symlink", "link"), ("group-writable", "mode:775"), ("world-writable", "mode:757"), ("low-mode", "mode:022"), ("missing", "missing"),
    ("file", "not-directory"), ("foreign-owner", "owner:%d" % os.getuid()),
])
def test_a_ca_directory_that_is_not_root_s_own_refuses_trust_path_and_writes_nothing(tmp_path, monkeypatch, parent, found):
    setup = Setup(tmp_path)
    real = str(tmp_path / "real-ca")
    os.mkdir(real)
    os.rmdir(setup.ca_directory)
    if parent == "symlink":
        os.symlink(real, setup.ca_directory)
    elif parent in ("group-writable", "world-writable"):
        os.mkdir(setup.ca_directory)
        os.chmod(setup.ca_directory, 0o775 if parent == "group-writable" else 0o757)
    elif parent == "low-mode":
        os.mkdir(setup.ca_directory, 0o755)
        real_fstat = os.fstat

        def low(descriptor):
            status = real_fstat(descriptor)
            if not stat.S_ISDIR(status.st_mode):
                return status
            return os.stat_result((stat.S_IFDIR | 0o022,) + tuple(status)[1:])

        monkeypatch.setattr(worker.os, "fstat", low)
    elif parent == "file":
        with open(setup.ca_directory, "w", encoding="ascii"):
            pass
    elif parent == "foreign-owner":
        os.mkdir(setup.ca_directory, 0o755)
        setup.guest.owner = os.getuid() + 1
    answer = setup.call("register", satellite=SATELLITE)[0]
    assert answer == {"ok": False, "reason": "registration-trust-path", "cause": "directory:" + found}
    assert worker.TRUST_PATH.fullmatch(answer["cause"])
    assert os.listdir(real) == [] and setup.run.calls == [] and setup.bus.calls == []


@pytest.mark.parametrize("cause", ["directory:/etc", "file:owner:", "file:mode:8", "other:link", "file:link ", "directory:mode:77777"])
def test_a_trust_path_cause_outside_the_grammar_is_not_answered(cause):
    assert not worker.valid_cause("registration-trust-path", cause)
    assert worker.valid_cause("registration-trust-path", "file:mode:644") and worker.caused("registration-trust-path")


def test_a_failed_ca_write_refuses_tooling_and_leaves_no_stage(tmp_path):
    setup = Setup(tmp_path)
    os.mkdir(os.path.join(setup.ca_directory, ".bootwright-satellite.pem.tmp"))
    answer = setup.call("register", satellite=SATELLITE)[0]
    assert answer == {"ok": False, "reason": "registration-unavailable", "cause": "tooling"}
    assert setup.run.calls == [] and not os.path.lexists(setup.ca)

    failing = Setup(tmp_path / "failing")

    def broken(*arguments, **options):
        raise OSError("disk full")

    failing.guest.publish_ca = lambda parent, bundle: broken()
    assert failing.call("register", satellite=SATELLITE)[0] == {"ok": False, "reason": "registration-unavailable", "cause": "tooling"}


def test_a_failed_stage_write_removes_its_stage(tmp_path, monkeypatch):
    setup = Setup(tmp_path)
    real_fsync = os.fsync

    def failing_fsync(descriptor):
        if stat.S_ISREG(os.fstat(descriptor).st_mode):
            raise OSError("io error")
        return real_fsync(descriptor)

    monkeypatch.setattr(worker.os, "fsync", failing_fsync)
    answer = setup.call("register", satellite=SATELLITE)[0]
    assert answer == {"ok": False, "reason": "registration-unavailable", "cause": "tooling"}
    assert os.listdir(setup.ca_directory) == []


@pytest.mark.parametrize("answer", [(1, b""), (1, b"9.8\n")], ids=["failed-empty", "failed-listing"])
def test_a_release_list_that_fails_on_a_satellite_unsets_the_release(tmp_path, answer):
    setup = owned_setup(tmp_path, capture=Capture(answer))
    result = setup.call("register", satellite=SATELLITE, release="9.8")[0]
    assert result["ok"] is True and result["result"]["release"] == "unset"
    assert [call[0] for call in setup.run.calls if call[0][1] == "release"] == [[SM, "release", "--unset"]]
    failing = owned_setup(tmp_path / "unreachable", capture=Capture(answer))
    failing.guest.run = lambda argv, timeout: 1 if argv[1] == "release" else 0
    assert failing.call("register", satellite=SATELLITE, release="9.8")[0] == {
        "ok": False, "reason": "registration-unavailable", "cause": "service"}
    hosted = owned_setup(tmp_path / "hosted", capture=Capture(answer))
    assert hosted.call("register", release="9.8")[0] == {"ok": False, "reason": "registration-unavailable", "cause": "service"}


@pytest.mark.parametrize("view", ["rhel9", "composite_rhel9_ceph", "a" * 255])
def test_explicit_content_view_reaches_the_private_bus_and_replays_once(tmp_path, view):
    identity = ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\nenvironment name: Production/" + view + "\n").encode()
    setup = Setup(tmp_path, capture=Capture((0, identity)))
    selection = dict(SATELLITE, contentView=view, lifecycleEnvironment="Production")
    assert setup.call("register", satellite=selection)[0]["result"]["state"] == "registered"
    registration = setup.bus.registrations()[0]
    assert registration[4] == {"environment_names": "Production/" + view}
    assert registration[6] == {}  # Connection options carry no credentials or overrides.
    assert setup.call("register", satellite=selection)[0]["result"]["state"] == "unchanged"
    assert len(setup.bus.registrations()) == 1


@pytest.mark.parametrize("selection", [
    {"contentView": "rhel9"}, {"lifecycleEnvironment": "Production"},
    *[{"contentView": bad, "lifecycleEnvironment": "Production"} for bad in ("", None, 1, "a/b", "a,b", "a b", "é", "a" * 256)],
    {"contentView": "rhel9", "lifecycleEnvironment": "a/b"},
])
def test_invalid_content_selection_refuses_before_guest_reads_or_effects(tmp_path, selection):
    setup = Setup(tmp_path)
    assert setup.call("register", satellite=dict(SATELLITE, **selection))[0] == {"ok": False, "reason": "registration-input"}
    assert setup.bus.calls == setup.run.calls == []
    assert setup.record_bytes() is None


def test_unsupported_content_selection_is_a_sanitized_registration_refusal(tmp_path):
    error = DBusException(json.dumps({"exception": "ValidationError", "message": "Unknown arguments: environment_names " + KEY}))
    setup = Setup(tmp_path, error=error)
    answer, text = setup.call("register", satellite=dict(SATELLITE, contentView="rhel9", lifecycleEnvironment="Production"))
    assert answer == {"ok": False, "reason": "registration-refused"}
    assert KEY not in text
    assert setup.run.calls == [config_call(setup)]


class SelectionCapture(Capture):
    """Native identity and release-list replies for selection-before-effects checks."""

    def __call__(self, argv, timeout):
        answer = super().__call__(argv, timeout)
        return answer if argv[-1] == "identity" else (0, LISTED)


@pytest.mark.parametrize("state", ["new", "pending", "owned"])
@pytest.mark.parametrize("identity, reason", [
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\nenvironment name: Production/rhel9\n").encode()), ""),
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\nenvironment names: Production/rhel9\n").encode()), ""),
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\nenvironment name: Production/other\n").encode()), "registration-refused"),
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\n"
          "environment names: Production/rhel9,Production/extra\n").encode()), "registration-refused"),
    ((0, ("system identity: " + U2 + "\nname: guest\norg name: org\norg ID: org\nenvironment name: Production/rhel9\n").encode()), "registration-refused"),
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: org\norg ID: org\n"
          "environment name: Production/rhel9\nenvironment name: Production/rhel9\n").encode()), "registration-refused"),
    ((0, b"environment name: Production/rhel9\n"), "registration-refused"),
    ((0, ("system identity: " + UNEW + "\nname: guest\norg name: remote\nenvironment name: Production/rhel9\norg ID: org\n").encode()), "registration-refused"),
    ((0, b""), "registration-refused"), ((0, b"environment name: None\n"), "registration-refused"),
    ((1, b"native failure with secret " + KEY.encode()), "registration-unavailable"),
    (None, "registration-unavailable"), ((0, b"x" * 65537), "registration-unavailable"),
])
def test_live_selection_is_proved_before_adoption_repositories_or_release(tmp_path, state, identity, reason):
    setup = Setup(tmp_path, capture=SelectionCapture(identity))
    if state != "new":
        setup.with_cert(UNEW)
        setup.with_record("" if state == "pending" else UNEW)
    before = setup.record_bytes()
    answer, text = setup.call("register", satellite=dict(SATELLITE, contentView="rhel9", lifecycleEnvironment="Production"),
                              enable=["rhel-9-for-x86_64-baseos-rpms"], release="9.8")
    assert setup.capture.calls[0] == ([SM, "identity"], worker.SELECTION_CEILING)
    if reason:
        assert answer["ok"] is False and answer["reason"] == reason
        assert setup.run.calls == [config_call(setup)]
        assert setup.record_bytes() == (canonical(UNEW) if state == "new" else before)
    else:
        assert answer["ok"] is True
        assert setup.run.calls == [config_call(setup), ([SM, "release", "--set=9.8"], worker.RELEASE_CEILING),
                                   ([SM, "repos", "--enable=rhel-9-for-x86_64-baseos-rpms"], worker.REPOSITORIES_CEILING)]
        assert setup.record_bytes() == (before if state == "owned" else canonical(UNEW))
    assert KEY not in text and "Production/" not in text


def test_the_record_a_subscription_source_installer_leaves_is_adopted_and_registers_nothing(tmp_path):
    """The Kickstart Go froze writes the record this worker reads as pending, so the installer's consumer is adopted."""
    goldens = pathlib.Path(__file__).resolve().parents[2] / "goldens" / "managedos_request_goldens.json"
    kickstart = json.loads(goldens.read_text(encoding="utf-8"))["requests"]["request-lab-rhel-subscription-source"]["kickstart"].splitlines()
    written = [re.fullmatch(r"printf '(.+)\\n' '(@@BOOTWRIGHT_REQUEST_DIGEST@@)' > (\S+)", line) for line in kickstart]
    written = [match for match in written if match is not None]
    assert len(written) == 1 and written[0].group(3) == worker.RECORD
    assert kickstart[kickstart.index(written[0].group(0)) + 1] == "chmod 0600 " + worker.RECORD
    assert kickstart[kickstart.index(written[0].group(0)) - 1] == "test -s " + worker.CONSUMER_CERT
    setup = Setup(tmp_path)
    setup.with_cert(U1)
    setup.with_record("", raw=(written[0].group(1).replace("%s", DIGEST) + "\n").encode("ascii"))
    assert setup.guest.state(DIGEST)[0] == "pending"
    answer = setup.call("register", satellite=SATELLITE)[0]
    assert answer["ok"] is True and answer["result"]["state"] == "adopted" and answer["result"]["owned"] is True
    assert answer["result"]["consumer"] == U1 and setup.bus.registrations() == []
    assert setup.record_bytes() == canonical(U1)
    assert Setup(tmp_path / "other").guest.state(OTHER)[0] == "absent"
    stranger = Setup(tmp_path / "stranger")
    stranger.with_cert(U2)
    stranger.with_record("", raw=(written[0].group(1).replace("%s", OTHER) + "\n").encode("ascii"))
    assert stranger.guest.state(DIGEST)[0] == "foreign"
