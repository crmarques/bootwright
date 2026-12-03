"""The managed-service inspection compares the content a container started from with the files its task names.

The comparison itself is tested over infra_service.observe in
tests/unit/plugins/module_utils/test_infra_service.py. These cases run the
module as a task would, so a role's runs_from reaches that comparison and a
configuration published since the start is not read as the one the service
runs.
"""

from __future__ import annotations

import hashlib
import json
import os
import pathlib
import socket

import pytest
from ansible.module_utils.basic import AnsibleModule
from ansible.module_utils.testing import patch_module_args

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_sockets, infra_service, unit_content
from ansible_collections.bootwright.core.plugins.modules import infra_service_inspect as inspect

UNIT = "bootwright-lab-proxy-egress"
IMAGE = "registry.example/service@sha256:" + "0" * 64

# systemctl show --value prints the value alone (systemctl(1), --value), and
# podman inspect executes its --format template over the container's inspect
# data, whose Config.Labels is a map of strings (InspectContainerConfig in
# libpod/define/container_inspect.go, https://github.com/containers/podman), so
# the index template prints the label's value. STARTED is a start podman 5.8.4
# printed as .State.StartedAt.UnixNano, as
# tests/unit/test_substrate_libvirt_replay.py records.
LABEL_FORMAT = '{{index .Config.Labels "run-content-sha256"}}'
STARTED = 1790779100675992231
HOUR = 3600 * 10**9
STARTED_FROM = {}


def host(_module, argv, check_rc=False, environ_update=None, handle_exceptions=True):
    """systemctl and podman on a host running the service's container."""
    assert check_rc is False and environ_update == infra_service.ENVIRONMENT
    if argv[:2] == [infra_service.SYSTEMCTL, "show"]:
        return 0, "active\n", ""
    if argv[:3] == [infra_service.PODMAN, "container", "exists"]:
        return 0, "", ""
    if argv[:2] == [infra_service.PODMAN, "inspect"] and argv[-1] == UNIT:
        template = argv[argv.index("--format") + 1]
        if template == "{{.ImageName}}":
            return 0, IMAGE + "\n", ""
        if template == LABEL_FORMAT:
            return 0, STARTED_FROM.get("label", "") + "\n", ""
    raise AssertionError("unexpected command %r" % (argv,))


@pytest.fixture(name="service")
def service_files(tmp_path, monkeypatch):
    """A unit definition written an hour before the start and a configuration file."""
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(tmp_path) + "/")
    bounded_host(monkeypatch, host)
    unit = tmp_path / (UNIT + ".container")
    unit.write_text("published\n")
    os.utime(unit, ns=(STARTED - HOUR, STARTED - HOUR))
    root = tmp_path / "content"
    (root / "config").mkdir(parents=True)
    configuration = root / "config" / "squid.conf"
    configuration.write_text("published\n")
    return {"unit": UNIT, "contentRoot": str(root)}, configuration


# An apply stopped between publishing the configuration and restarting leaves
# the daemon on the file it read at its start, so the container started from
# other content than the file the role names. File times later than the start,
# as a host clock stepped back leaves them, decide nothing.
@pytest.mark.parametrize("published, started_after", [
    ("published again\n", False),
    ("published\n", True),
], ids=["published since the start", "unchanged since the start"])
def test_the_module_compares_the_start_with_the_files_its_task_names(service, capsys, published, started_after):
    request, configuration = service
    unit = pathlib.Path(infra_service.UNIT_DIRECTORY) / (UNIT + ".container")
    STARTED_FROM["label"] = unit_content.content_digest(
        unit.read_text(), {str(configuration): hashlib.sha256(configuration.read_bytes()).hexdigest()})
    configuration.write_text(published)
    os.utime(configuration, ns=(STARTED + HOUR, STARTED + HOUR))
    result = run({"request": request, "runs_from": [str(configuration)]}, capsys)
    assert result["changed"] is False
    assert result["observation"] == {
        "unit": "active", "container": IMAGE, "containerPresent": True, "contentRoot": True,
        "startedAfterFiles": started_after,
    }


def bounded_host(monkeypatch, host):
    """Answer the module's bounded runs from a run_command-shaped fake host; Ansible's own run_command must not run."""
    def run(argv, data=b"", timeout=60, limit=bounded_process.MAX_OUTPUT, *, environment, **options):
        assert timeout == infra_service.COMMAND_SECONDS and limit == bounded_process.MAX_OUTPUT and data == b"" and options == {}
        code, out, err = host(None, argv, check_rc=False, environ_update=environment)
        return bounded_process.Result(code, out.encode(), err.encode())

    monkeypatch.setattr(bounded_process, "run", run)
    monkeypatch.setattr(AnsibleModule, "run_command", lambda *args, **kwargs: pytest.fail("the module used run_command"))


def run(arguments, capsys):
    """One module run in process, as a task would make it, and what it returned."""
    capsys.readouterr()
    with patch_module_args(arguments), pytest.raises(SystemExit):
        inspect.main()
    return json.loads(capsys.readouterr().out)


def state_host(unit, present):
    """systemctl and podman on a host whose unit is in `unit` and whose container is or is not present."""
    def run_command(_module, argv, check_rc=False, environ_update=None, handle_exceptions=True):
        assert check_rc is False and environ_update == infra_service.ENVIRONMENT
        if argv[:2] == [infra_service.SYSTEMCTL, "show"]:
            return 0, (unit or "inactive") + "\n", ""
        if argv[:3] == [infra_service.PODMAN, "container", "exists"]:
            return (0 if present else 1), "", ""
        if argv[:2] == [infra_service.PODMAN, "inspect"]:
            return (0, IMAGE + "\n", "") if present else (125, "", "no such container")
        raise AssertionError("unexpected command %r" % (argv,))
    return run_command


@pytest.fixture(name="listener")
def planted_listener(monkeypatch):
    """A real TCP listener this process holds, read from its own socket tables in place of PID 1's."""
    own = host_sockets.table_lines
    monkeypatch.setattr(host_sockets, "table_lines", lambda path: own(path.replace("/proc/1/", "/proc/self/")))
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    sock.bind(("127.0.0.1", 0))
    sock.listen(1)
    yield sock.getsockname()[1]
    sock.close()


# A unit that is active, or a container that exists, may hold the socket
# itself, so only a service with neither reads what listens there as foreign.
@pytest.mark.parametrize("unit, present, foreign", [
    ("active", True, False), ("failed", True, False), ("", False, True), ("failed", False, True),
], ids=["active", "container present", "undefined", "failed"])
def test_the_module_reports_a_listener_the_service_does_not_own(service, listener, monkeypatch, capsys, unit, present, foreign):
    request, _configuration = service
    request = dict(request, kind="Proxy", bindAddress="127.0.0.1", port=listener)
    bounded_host(monkeypatch, state_host(unit, present))
    result = run({"request": request, "foreign": True}, capsys)
    assert result["foreign"] == ([{"transport": "tcp", "address": "127.0.0.1", "port": listener}] if foreign else [])
    assert "foreign" not in run({"request": request}, capsys)


@pytest.mark.parametrize("failure,reason", [(socket.timeout(), "readiness-timeout"), (ConnectionRefusedError(), "listener-failed")])
def test_readiness_classifies_timeout_and_refusal(monkeypatch, capsys, failure, reason):
    monkeypatch.setattr(inspect, "observe", lambda *_: {"unit": "active"})
    monkeypatch.setattr(inspect, "probe_targets", lambda _: ["192.0.2.1"])

    def fail(*_arguments):
        raise failure
    monkeypatch.setattr(inspect, "answer_for", fail)
    result = run({"request": {"port": 53}, "readiness": True, "attempts": 1}, capsys)
    assert result["failures"] == [{"port": 53, "reason": reason}]
    assert not result["answers"]


def test_definite_readiness_failure_precedes_an_unanswered_address(monkeypatch, capsys):
    monkeypatch.setattr(inspect, "observe", lambda *_: {"unit": "active"})
    monkeypatch.setattr(inspect, "probe_targets", lambda _: ["192.0.2.1", "192.0.2.2"])

    def fail(_request, address, _credential):
        if address.endswith("1"):
            raise socket.timeout()
        raise ConnectionRefusedError()
    monkeypatch.setattr(inspect, "answer_for", fail)
    result = run({"request": {"port": 53}, "readiness": True, "attempts": 1}, capsys)
    assert [failure["reason"] for failure in result["failures"]] == ["listener-failed", "readiness-timeout"]


# The registry's credential reaches the module as one opaque token, so the
# masking Ansible applies to a hidden argument cannot alter the evidence: a
# username such as "registry" would otherwise mask the image the evidence names.
def test_a_registry_credential_never_masks_its_evidence(monkeypatch, capsys):
    image = "docker.io/library/registry@sha256:" + "a" * 64
    monkeypatch.setattr(inspect, "observe", lambda *_: {"unit": "active", "container": image})
    monkeypatch.setattr(inspect, "probe_targets", lambda _: ["192.0.2.5"])
    tokens = []

    def answer(_request, _address, token):
        tokens.append(token)
        return "HTTP/1.1 200 OK", "b" * 64
    monkeypatch.setattr(inspect, "answer_for", answer)
    token = "cmVnaXN0cnk6c2VjcmV0"
    result = run({"request": {"port": 5000, "kind": "Registry"}, "readiness": True, "attempts": 1, "authorization": token, "fingerprint": "b" * 64}, capsys)
    assert tokens == [(token, "b" * 64)] and token not in json.dumps(result)
    assert result["observation"]["container"] == image
    assert result["answers"] == [{"address": "192.0.2.5", "answer": "HTTP/1.1 200 OK", "fingerprint": "b" * 64, "port": 5000}]


def test_a_definite_refusal_is_not_retried(monkeypatch, capsys):
    monkeypatch.setattr(inspect, "observe", lambda *_: {"unit": "active"})
    monkeypatch.setattr(inspect, "probe_targets", lambda _: ["192.0.2.5"])
    calls = []

    def refuse(*_arguments):
        calls.append(1)
        raise infra_service.Refused("status 401")
    monkeypatch.setattr(inspect, "answer_for", refuse)
    monkeypatch.setattr(inspect, "RETRY_DELAY", 0)
    result = run({"request": {"port": 5000}, "readiness": True, "attempts": 5}, capsys)
    assert calls == [1] and result["failures"] == [{"port": 5000, "reason": "listener-failed"}]


def test_a_host_command_past_its_bound_fails_the_observation(service, monkeypatch, capsys):
    request, _configuration = service

    def outran(*args, **kwargs):
        raise bounded_process.Failure("timeout")
    monkeypatch.setattr(bounded_process, "run", outran)
    result = run({"request": request}, capsys)
    assert result["failed"] is True and result["msg"] == "the managed service could not be observed: TimeoutError"


# The inspection judges whether the running registry accepts the credential it
# was handed, so the role reads one boolean rather than re-deriving it.
@pytest.mark.parametrize("unit, answers, accepted", [
    ("active", ["HTTP/1.1 200 OK", "HTTP/1.1 200 OK"], True),
    ("active", ["HTTP/1.1 200 OK", "certificate-mismatch"], False),
    ("active", [None], False),
    ("inactive", ["HTTP/1.1 200 OK"], False),
])
def test_the_inspection_reports_whether_the_registry_accepts_the_credential(monkeypatch, capsys, unit, answers, accepted):
    monkeypatch.setattr(inspect, "observe", lambda *_: {"unit": unit})
    addresses = ["192.0.2.%d" % index for index in range(1, len(answers) + 1)]
    monkeypatch.setattr(inspect, "probe_targets", lambda _: addresses)

    def answer(_request, address, _credential):
        given = answers[addresses.index(address)]
        if given is None:
            raise ConnectionRefusedError()
        return given, "b" * 64
    monkeypatch.setattr(inspect, "answer_for", answer)
    result = run({"request": {"port": 5000, "kind": "Registry"}, "readiness": True, "attempts": 1, "authorization": "dG9rZW4="}, capsys)
    assert result["accepted"] is accepted
    assert "accepted" not in run({"request": {"port": 5000, "kind": "Registry"}}, capsys)
