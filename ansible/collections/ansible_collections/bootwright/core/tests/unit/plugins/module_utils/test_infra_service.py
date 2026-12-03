"""The probe packets are built and read here, so they are tested without sockets.

The observation is read over the answers systemctl and podman give, faked below,
and over real files whose content and modification times the tests set.
"""

from __future__ import annotations

import hashlib
import os
import socket
import struct

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import infra_service, unit_content
from ansible_collections.bootwright.core.plugins.module_utils.infra_service import (
    PODMAN,
    SYSTEMCTL,
    dns_addresses,
    dns_answers,
    dns_expected,
    dns_query,
    observe,
    probe_dns,
    probe_targets,
)

UNIT = "bootwright-lab-proxy-egress"
IMAGE = "registry.example/service@sha256:" + "0" * 64

# podman inspect executes its --format template over the container's inspect
# data, whose ImageName is a string and whose Config.Labels is a map of strings
# (InspectContainerData and InspectContainerConfig in
# libpod/define/container_inspect.go, https://github.com/containers/podman), so
# {{index .Config.Labels "run-content-sha256"}} prints the label's value, and
# nothing for a container without it. podman exits 125 when the error is
# podman's own, such as no container of that name
# (docs/source/markdown/podman.1.md, "Exit Codes"). systemctl show --value
# prints the value alone (systemctl(1), --value), which systemd 258 printed as
# "active" and a newline for a running unit on the host these tests were written
# on.
LABEL_FORMAT = '{{index .Config.Labels "run-content-sha256"}}'
STARTED = 1790779100675992231
MINUTE, HOUR = 60 * 10**9, 3600 * 10**9


class Host:
    """systemctl and podman on a host running the service's container, started with the content `label` names."""

    def __init__(self, start=(0, "", "")):
        self.start = start

    def __call__(self, argv, check_rc=False, environ_update=None, handle_exceptions=True):
        assert check_rc is False and environ_update == infra_service.ENVIRONMENT
        assert handle_exceptions is (argv[0] != PODMAN)
        if argv[:2] == [SYSTEMCTL, "show"]:
            return 0, "active\n", ""
        if argv[:3] == [PODMAN, "container", "exists"]:
            return 0, "", ""
        if argv[:2] == [PODMAN, "inspect"] and argv[-1] == UNIT:
            template = argv[argv.index("--format") + 1]
            if template == "{{.ImageName}}":
                return 0, IMAGE + "\n", ""
            if template == LABEL_FORMAT:
                return self.start
        raise AssertionError("unexpected command %r" % (argv,))


def started_from(files, *names):
    """A host whose container started from the named files as they are now: the unit and those besides it."""
    others = {str(files[name]): hashlib.sha256(files[name].read_bytes()).hexdigest() for name in names}
    return Host((0, unit_content.content_digest(files["unit"].read_text(), others) + "\n", ""))


@pytest.fixture(name="service")
def service_files(tmp_path, monkeypatch):
    """The service's unit definition and configuration, each written an hour before the start."""
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(tmp_path) + "/")
    root = tmp_path / "content"
    (root / "config").mkdir(parents=True)
    files = {"unit": tmp_path / (UNIT + ".container"), "configuration": root / "config" / "squid.conf"}
    files["unit"].write_text("[Container]\nContainerName=%s\nLabel=run-content-sha256=\n" % UNIT)
    files["configuration"].write_text("published\n")
    for path in files.values():
        os.utime(path, ns=(STARTED - HOUR, STARTED - HOUR))
    return {"unit": UNIT, "contentRoot": str(root)}, files


def written(path, when):
    os.utime(path, ns=(when, when))


def test_a_container_started_from_its_files_runs_them(service):
    request, files = service
    host = started_from(files, "configuration")
    assert observe(host, request, [str(files["configuration"])]) == {
        "unit": "active", "container": IMAGE, "containerPresent": True, "contentRoot": True, "startedAfterFiles": True,
    }


# A host clock stepped back after a publication leaves every file time later
# than any start; the content the container started from still decides.
def test_a_start_earlier_than_its_files_with_their_content_runs_them(service):
    request, files = service
    host = started_from(files, "configuration")
    for path in files.values():
        written(path, STARTED + HOUR)
    assert observe(host, request, [str(files["configuration"])])["startedAfterFiles"] is True


# An apply stopped between publishing a file and restarting leaves the daemon on
# the file it read at its start, so the container started from other content.
@pytest.mark.parametrize("published", ["configuration", "unit"])
def test_a_container_started_from_other_content_runs_an_earlier_one(service, published):
    request, files = service
    host = started_from(files, "configuration")
    files[published].write_text(files[published].read_text() + "# published again\n")
    written(files[published], STARTED - MINUTE)
    observation = observe(host, request, [str(files["configuration"])])
    assert observation["startedAfterFiles"] is False
    assert (observation["unit"], observation["container"], observation["contentRoot"]) == ("active", IMAGE, True)


def test_the_label_line_is_not_content_the_label_names(service):
    request, files = service
    host = started_from(files, "configuration")
    files["unit"].write_text(files["unit"].read_text().replace("run-content-sha256=", "run-content-sha256=" + "a" * 64))
    assert observe(host, request, [str(files["configuration"])])["startedAfterFiles"] is True


def test_the_unit_definition_is_compared_when_no_other_file_is_named(service):
    request, files = service
    host = started_from(files)
    assert observe(host, request)["startedAfterFiles"] is True
    files["unit"].write_text(files["unit"].read_text() + "Network=host\n")
    assert observe(host, request)["startedAfterFiles"] is False


@pytest.mark.parametrize("start", [
    (125, "", ""),
    (0, "", ""),
    (0, "<no value>\n", ""),
], ids=["a podman error", "no label", "podman's missing value"])
def test_a_label_that_cannot_be_read_proves_nothing(service, start):
    request, files = service
    assert observe(Host(start), request, [str(files["configuration"])])["startedAfterFiles"] is False


@pytest.mark.parametrize("fault", ["missing", "link", "oversized"])
def test_a_file_that_cannot_be_read_proves_nothing(service, fault, monkeypatch):
    request, files = service
    host = started_from(files, "configuration")
    if fault == "oversized":
        monkeypatch.setattr(infra_service, "MAX_RUN_FILE", 256)
        files["configuration"].write_bytes(b"x" * 257)
        host = started_from(files, "configuration")
        read = []
        original = infra_service.read_regular
        monkeypatch.setattr(infra_service, "read_regular", lambda path: read.append(path) or original(path))
        assert observe(host, request, [str(files["configuration"])])["startedAfterFiles"] is False
        assert str(files["configuration"]) in read
        return
    target = files["configuration"].with_name("elsewhere.conf")
    files["configuration"].rename(target)
    if fault == "link":
        files["configuration"].symlink_to(target)
    assert observe(host, request, [str(files["configuration"])])["startedAfterFiles"] is False


@pytest.mark.parametrize("host", [Host(), Host((125, "", ""))], ids=["running", "a podman error"])
def test_a_relative_file_is_refused(service, host):
    request, _files = service
    with pytest.raises(ValueError):
        observe(host, request, ["config/squid.conf"])


def test_dns_query_asks_one_a_record_for_the_exact_name():
    payload = dns_query("controller.lab.example.test")
    identifier, flags, questions, answers = struct.unpack(">HHHH", payload[:8])
    assert (identifier, flags, questions, answers) == (0x4257, 0x0100, 1, 0)
    assert payload.endswith(struct.pack(">HH", 1, 1))
    assert b"\x0acontroller" in payload


def test_dns_answers_counts_only_a_matching_reply():
    payload = dns_query("controller.lab.example.test")
    reply = payload[:6] + struct.pack(">H", 2) + payload[8:]
    assert dns_answers(payload, reply) == 2
    with pytest.raises(ValueError):
        dns_answers(payload, b"\x00\x00" + reply[2:])
    with pytest.raises(ValueError):
        dns_answers(payload, b"short")


def test_probe_targets_follow_the_bind_address_then_the_endpoints():
    exact = {"bindAddress": "192.0.2.1", "endpoints": [{"address": "192.0.2.9"}]}
    assert probe_targets(exact) == ["192.0.2.1"]
    wildcard = {
        "bindAddress": "0.0.0.0",
        "endpoints": [{"address": "192.0.2.9"}, {"address": "192.0.2.1"}, {"address": "192.0.2.9"}],
    }
    assert probe_targets(wildcard) == ["192.0.2.1", "192.0.2.9"]
    assert probe_targets({"bindAddress": "::", "endpoints": []}) == []


def reply(payload, record_type, addresses):
    """A reply to payload carrying the addresses, the way a resolver compresses the answer name."""
    family = socket.AF_INET6 if record_type == 28 else socket.AF_INET
    body = b"".join(
        b"\xc0\x0c" + struct.pack(">HHIH", record_type, 1, 0, 16 if record_type == 28 else 4) + socket.inet_pton(family, value)
        for value in addresses)
    return payload[:2] + struct.pack(">HHHHH", 0x8180, 1, len(addresses), 0, 0) + payload[12:] + body


def test_dns_addresses_reads_every_address_of_the_asked_type():
    payload = dns_query("ceph-01.lab.example.test")
    assert dns_addresses(payload, reply(payload, 1, ["198.51.100.11", "203.0.113.11"]), 1) == [
        "198.51.100.11", "203.0.113.11"]
    payload = dns_query("dual-01.lab.example.test", 28)
    assert dns_addresses(payload, reply(payload, 28, ["2001:0db8::12"]), 28) == ["2001:db8::12"]
    assert dns_addresses(payload, reply(payload, 1, ["192.0.2.12"]), 28) == []
    with pytest.raises(ValueError):
        dns_addresses(payload, reply(payload, 28, ["2001:db8::12"])[:-4], 28)


def test_dns_expected_merges_a_name_across_records_by_address_family():
    records = [
        {"addresses": ["203.0.113.11", "198.51.100.11", "2001:DB8::11"], "name": "ceph-01.lab.example.test"},
        {"addresses": ["192.0.2.50"], "name": "ceph-01.lab.example.test", "subtree": True},
    ]
    assert dns_expected(records) == {
        ("ceph-01.lab.example.test", 1): {"198.51.100.11", "203.0.113.11", "192.0.2.50"},
        ("ceph-01.lab.example.test", 28): {"2001:db8::11"},
    }


class Stream:
    def __init__(self, payload):
        self.payload = payload

    def __enter__(self):
        return self

    def __exit__(self, *_):
        return False

    def settimeout(self, seconds):
        pass

    def sendall(self, data):
        self.sent = data

    def recv(self, count):
        if count == 2:
            return struct.pack(">H", len(self.payload))
        result, self.payload = self.payload[:count], self.payload[count:]
        return result


def resolver(monkeypatch, served, tcp_served=None):
    """A resolver answering the addresses served for each (name, type), over both transports."""
    def exchange(_address, _port, payload):
        name = ".".join(part.decode() for part in dns_labels(payload))
        kind = struct.unpack(">H", payload[-4:-2])[0]
        return reply(payload, kind, served.get((name, kind), []))

    class ResolverStream(Stream):
        def sendall(self, data):
            payload = data[2:]
            name = ".".join(part.decode() for part in dns_labels(payload))
            kind = struct.unpack(">H", payload[-4:-2])[0]
            answer = reply(payload, kind, (served if tcp_served is None else tcp_served).get((name, kind), []))
            self.payload = struct.pack(">H", len(answer)) + answer

        def recv(self, count):
            result, self.payload = self.payload[:min(count, 1)], self.payload[min(count, 1):]
            return result

    def connect(_endpoint, timeout):
        assert timeout == infra_service.PROBE_TIMEOUT
        return ResolverStream(b"")

    monkeypatch.setattr(infra_service, "dns_exchange", exchange)
    monkeypatch.setattr(infra_service.socket, "create_connection", connect)


def dns_labels(payload):
    offset, labels = 12, []
    while payload[offset]:
        labels.append(payload[offset + 1:offset + 1 + payload[offset]])
        offset += 1 + payload[offset]
    return labels


RECORDS = [
    {"addresses": ["198.51.100.11", "203.0.113.11"], "name": "ceph-01.lab.example.test"},
    {"addresses": ["192.0.2.12", "2001:db8::12"], "name": "dual-01.lab.example.test"},
]


def test_a_resolver_answering_every_declared_address_is_proved(monkeypatch):
    resolver(monkeypatch, {
        ("ceph-01.lab.example.test", 1): ["198.51.100.11", "203.0.113.11"],
        ("dual-01.lab.example.test", 1): ["192.0.2.12"],
        ("dual-01.lab.example.test", 28): ["2001:db8::12"],
    })
    assert probe_dns("192.0.2.1", 53, RECORDS) == "answers=4"


def test_a_resolver_answering_only_one_of_two_addresses_is_not_proved(monkeypatch):
    resolver(monkeypatch, {
        ("ceph-01.lab.example.test", 1): ["203.0.113.11"],
        ("dual-01.lab.example.test", 1): ["192.0.2.12"],
        ("dual-01.lab.example.test", 28): ["2001:db8::12"],
    })
    with pytest.raises(ValueError, match="unanswered ceph-01.lab.example.test 198.51.100.11"):
        probe_dns("192.0.2.1", 53, RECORDS)


def test_dns_tcp_proves_ipv6_only_first_record_and_each_address(monkeypatch):
    records = [{"name": "a.example.test", "addresses": ["2001:db8::1"]}]
    served = dns_expected(records)
    resolver(monkeypatch, served)
    assert probe_dns("::1", 53, records) == "answers=1"


def test_dns_tcp_missing_declared_address_refuses(monkeypatch):
    resolver(monkeypatch, dns_expected(RECORDS), {})
    with pytest.raises(ValueError, match="unanswered"):
        probe_dns("192.0.2.1", 53, RECORDS)


def test_dns_tcp_slow_fragments_share_one_deadline(monkeypatch):
    clock = iter([0, 2, 4, 6])
    monkeypatch.setattr(infra_service.time, "monotonic", lambda: next(clock))
    stream = Stream(b"x" * 100)
    stream.recv = lambda count: b"x"
    with pytest.raises(infra_service.socket.timeout, match="deadline"):
        infra_service.dns_stream_read(stream, 100, 5)


def without_podman(argv, check_rc=False, environ_update=None, handle_exceptions=True):
    """A host with systemctl and no /usr/bin/podman, which the pinned ansible-core reports as FileNotFoundError."""
    if argv[0] == PODMAN:
        assert handle_exceptions is False
        raise FileNotFoundError(2, "No such file or directory", PODMAN)
    return 0, "inactive\n", ""


def test_a_host_without_podman_holds_no_container_and_observes_cleanly(service):
    request, _files = service
    assert infra_service.container_image(without_podman, UNIT) == ""
    assert infra_service.container_present(without_podman, UNIT) is False
    assert infra_service.container_content(without_podman, UNIT) is None
    observation = observe(without_podman, request)
    assert (observation["container"], observation["containerPresent"], observation["startedAfterFiles"]) == ("", False, False)


def test_a_podman_that_fails_to_start_is_not_read_as_no_container():
    def denied(argv, check_rc=False, environ_update=None, handle_exceptions=True):
        raise PermissionError(13, "Permission denied", PODMAN)

    with pytest.raises(PermissionError):
        infra_service.container_present(denied, UNIT)


class Secured:
    """A TLS stream that presents a certificate and answers one response, recording what was sent."""

    def __init__(self, response, certificate=b"certificate-der"):
        self.response, self.certificate, self.sent = response, certificate, b""

    def __enter__(self):
        return self

    def __exit__(self, *_exception):
        return False

    def getpeercert(self, binary_form=False):
        assert binary_form is True
        return self.certificate

    def sendall(self, data):
        self.sent += data

    def recv(self, size):
        part, self.response = self.response[:size], self.response[size:]
        return part


class Raw:
    def __enter__(self):
        return self

    def __exit__(self, *_exception):
        return False

    def settimeout(self, _timeout):
        pass


def registry(monkeypatch, secured):
    """Connect the registry probe to one scripted TLS stream, unverified as the probe asks."""
    contexts = []

    class Context:
        def __init__(self, protocol):
            contexts.append(self)

        def wrap_socket(self, raw):
            assert isinstance(raw, Raw) and self.verify_mode == infra_service.ssl.CERT_NONE and self.check_hostname is False
            return secured
    monkeypatch.setattr(infra_service.socket, "create_connection", lambda address, timeout: Raw())
    monkeypatch.setattr(infra_service.ssl, "SSLContext", Context)
    return contexts


API = b"Docker-Distribution-Api-Version: registry/2.0\r\n"
BOUND = infra_service.hashlib.sha256(b"certificate-der").hexdigest()


def test_a_registry_answering_its_api_to_the_credential_names_its_certificate(monkeypatch):
    secured = Secured(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n" + API + b"\r\n{}")
    registry(monkeypatch, secured)
    status, fingerprint = infra_service.probe_registry("2001:db8::5", 5000, "bWlycm9yOnNlY3JldA==", BOUND)
    assert status == "HTTP/1.1 200 OK"
    assert fingerprint == infra_service.hashlib.sha256(b"certificate-der").hexdigest()
    assert secured.sent.startswith(b"GET /v2/ HTTP/1.1\r\nHost: [2001:db8::5]:5000\r\n")
    assert b"Authorization: Basic bWlycm9yOnNlY3JldA==\r\n" in secured.sent


@pytest.mark.parametrize("response, credential", [
    (b"HTTP/1.1 401 Unauthorized\r\n" + API + b"\r\n", "bWlycm9yOnNlY3JldA=="),
    (b"HTTP/1.1 200 OK\r\n\r\n", "bWlycm9yOnNlY3JldA=="),
    (b"SSH-2.0-OpenSSH\r\n\r\n", "bWlycm9yOnNlY3JldA=="),
    (b"HTTP/1.1 200 OK\r\n" + API, "bWlycm9yOnNlY3JldA=="),
    (b"HTTP/1.1 200 OK\r\n" + b"X: " + b"y" * 9000 + b"\r\n\r\n", "bWlycm9yOnNlY3JldA=="),
    (b"HTTP/1.1 200 OK\r\n" + API + b"\r\n", ""),
], ids=["refused credential", "not a distribution API", "not HTTP", "truncated", "unbounded headers", "no credential"])
def test_a_registry_that_does_not_serve_its_api_to_the_credential_is_unproved(monkeypatch, response, credential):
    registry(monkeypatch, Secured(response))
    with pytest.raises(ValueError):
        infra_service.probe_registry("192.0.2.5", 5000, credential, BOUND)


def test_a_registry_presenting_no_certificate_is_unproved(monkeypatch):
    registry(monkeypatch, Secured(b"HTTP/1.1 200 OK\r\n" + API + b"\r\n", certificate=b""))
    with pytest.raises(ValueError):
        infra_service.probe_registry("192.0.2.5", 5000, "bWlycm9yOnNlY3JldA==", BOUND)


# The credential goes only to the listener presenting the bound certificate:
# another one answers certificate-mismatch with what it presented and is sent
# nothing, and a probe that holds no bound certificate sends nothing either.
def test_a_listener_presenting_another_certificate_receives_no_credential(monkeypatch):
    impostor = Secured(b"HTTP/1.1 200 OK\r\n" + API + b"\r\n", certificate=b"another-der")
    registry(monkeypatch, impostor)
    answer, presented = infra_service.probe_registry("192.0.2.5", 5000, "bWlycm9yOnNlY3JldA==", BOUND)
    assert answer == "certificate-mismatch" and presented == infra_service.hashlib.sha256(b"another-der").hexdigest()
    assert impostor.sent == b""
    unbound = Secured(b"HTTP/1.1 200 OK\r\n" + API + b"\r\n")
    registry(monkeypatch, unbound)
    with pytest.raises(infra_service.Refused):
        infra_service.probe_registry("192.0.2.5", 5000, "bWlycm9yOnNlY3JldA==", "")
    assert unbound.sent == b""


def test_a_refused_credential_is_definite_and_never_retried(monkeypatch):
    registry(monkeypatch, Secured(b"HTTP/1.1 401 Unauthorized\r\n" + API + b"\r\n"))
    with pytest.raises(infra_service.Refused):
        infra_service.probe_registry("192.0.2.5", 5000, "bWlycm9yOnNlY3JldA==", BOUND)


class Silent(Host):
    """The running host, except that one read fails with a code its command never answers with."""

    def __init__(self, fault):
        super().__init__()
        self.fault, self.fired = fault, False

    def __call__(self, argv, check_rc=False, environ_update=None, handle_exceptions=True):
        if argv[:len(self.fault[0])] == self.fault[0]:
            self.fired = True
            return self.fault[1]
        return super().__call__(argv, check_rc, environ_update, handle_exceptions)


# systemctl exits non-zero only when systemd did not answer (systemctl(1), "Exit
# status"), and a unit it never heard of is shown `inactive` with exit 0; podman
# container exists answers 0 or 1 and exits 125 on its own errors
# (podman-container-exists(1)).
@pytest.mark.parametrize("fault", [
    ([SYSTEMCTL, "show"], (1, "", "")),
    ([SYSTEMCTL, "show"], (0, "", "")),
    ([PODMAN, "container", "exists"], (125, "", "")),
    ([PODMAN, "inspect", "--type", "container", "--format", "{{.ImageName}}"], (125, "", "")),
], ids=["a failed systemctl show", "an empty systemctl show", "a failed container listing", "a failed image read"])
def test_each_unanswered_read_is_never_an_observation(service, fault):
    request, files = service
    host = Silent(fault)
    with pytest.raises(infra_service.Unanswered):
        observe(host, request, [str(files["configuration"])])
    assert host.fired


def test_a_container_podman_says_is_gone_is_absent_without_an_image_read(service):
    request, _files = service

    def gone(argv, check_rc=False, environ_update=None, handle_exceptions=True):
        if argv[:3] == [PODMAN, "container", "exists"]:
            return 1, "", ""
        if argv[:2] == [SYSTEMCTL, "show"]:
            return 0, "inactive\n", ""
        if argv[:2] == [PODMAN, "inspect"] and LABEL_FORMAT in argv:
            return 125, "", ""
        raise AssertionError("unexpected command %r" % (argv,))

    request = dict(request, unit=UNIT + "-gone")
    observation = observe(gone, request)
    assert (observation["unit"], observation["container"], observation["containerPresent"]) == ("", "", False)
