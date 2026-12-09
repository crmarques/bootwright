"""Exercise the provided hostname worker against a fake hostnamectl and kernel nodename."""

import json
import os
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils import managedos_provided_hostname as worker

DIGEST = "2" * 64
NAME = "witness.example.test"
OPERATION = "op-" + "0" * 32
DESTROY = "op-" + "f" * 32
BLOCK = "os-hostname-witness"
STAMP = {"context": "lab", "ownership": "ctx-" + "1" * 32, "operation": OPERATION}


class Host:
    """A host whose hostnamectl answers the static name and set-hostname changes both names."""

    def __init__(self, monkeypatch, nodename="other", static="other", write=0, sticky=False):
        self.nodename, self.static, self.write, self.sticky, self.calls = nodename, static, write, sticky, []
        monkeypatch.setattr(worker.os, "uname", lambda: SimpleNamespace(nodename=self.nodename))
        monkeypatch.setattr(worker.os, "geteuid", lambda: 0)
        monkeypatch.setattr(worker.bounded_process, "run", self.run)
        self.record = None

    def run(self, argv, **keywords):
        assert argv[0] == "/usr/bin/hostnamectl" and keywords["timeout"] > 0 and keywords["environment"]["LC_ALL"] == "C"
        self.calls.append(argv[1:])
        if argv[1:] == ["--static"]:
            return bounded_process.Result(0, self.static.encode() + b"\n", b"")
        if self.write == 0 and not self.sticky:
            self.nodename = self.static = argv[2]
        return bounded_process.Result(self.write, b"", b"")


@pytest.fixture(autouse=True)
def ledger(tmp_path, monkeypatch):
    user = os.getuid()
    monkeypatch.setattr(worker.host_lock, "owned_private", lambda info, kind: kind(info.st_mode) and info.st_uid == user and not info.st_mode & 0o077)
    (tmp_path / "locks").mkdir(mode=0o700)
    return tmp_path


def execute(operation, digest, hostname, tmp_path=None, destroy="", rollback=False, stamp=None):
    root = tmp_path if tmp_path is not None else execute.root
    return worker.execute(operation, digest, hostname, dict(stamp or STAMP), BLOCK, rollback, destroy, str(root / "provided"), str(root / "locks"), os.getuid())


@pytest.fixture(autouse=True)
def rooted(ledger):
    execute.root = ledger


def stored(root):
    return json.loads((root / "provided" / ("%s-%s.json" % (OPERATION, BLOCK))).read_bytes())


def test_apply_writes_a_different_hostname_and_proves_both_names(monkeypatch):
    host = Host(monkeypatch)
    assert execute("apply", DIGEST, NAME) == {"changed": True, "state": "complete", "hostname": NAME, "recorded": True}
    assert ["set-hostname", NAME] in host.calls


def test_apply_leaves_a_matching_host_untouched(monkeypatch):
    host = Host(monkeypatch, NAME, NAME)
    assert execute("apply", DIGEST, NAME) == {"changed": False, "state": "complete", "hostname": NAME, "recorded": False}
    assert host.calls == [["--static"]]


@pytest.mark.parametrize("nodename,static", [(NAME, "other"), ("other", NAME)])
def test_apply_repairs_one_name_that_differs(monkeypatch, nodename, static):
    Host(monkeypatch, nodename, static)
    assert execute("apply", DIGEST, NAME)["changed"] is True


def test_observe_never_writes(monkeypatch):
    host = Host(monkeypatch)
    assert execute("observe", DIGEST, NAME) == {"changed": False, "state": "absent", "hostname": NAME, "recorded": False}
    assert host.calls == [["--static"]]
    Host(monkeypatch, NAME, NAME)
    assert execute("observe", DIGEST, NAME)["state"] == "complete"


def test_a_failed_hostnamectl_refuses_the_write(monkeypatch):
    Host(monkeypatch, write=1)
    with pytest.raises(worker.Refused) as error:
        execute("apply", DIGEST, NAME)
    assert error.value.reason == "hostname-write"


def test_a_name_something_else_keeps_rewriting_is_unproved(monkeypatch):
    Host(monkeypatch, sticky=True)
    with pytest.raises(worker.Refused) as error:
        execute("apply", DIGEST, NAME)
    assert error.value.reason == "hostname-unproved"


def test_an_unreadable_static_hostname_is_unproved(monkeypatch):
    Host(monkeypatch)
    monkeypatch.setattr(worker.bounded_process, "run", lambda *arguments, **keywords: bounded_process.Result(1, b"", b""))
    with pytest.raises(worker.Refused) as error:
        execute("observe", DIGEST, NAME)
    assert error.value.reason == "hostname-unproved"

    def stalled(*arguments, **keywords):
        raise bounded_process.Failure("timeout")

    monkeypatch.setattr(worker.bounded_process, "run", stalled)
    with pytest.raises(worker.Refused):
        execute("observe", DIGEST, NAME)


@pytest.mark.parametrize("operation,digest,hostname", [
    ("remove", DIGEST, NAME), ("apply", "short", NAME), ("apply", DIGEST, ""), ("apply", DIGEST, "-bad.example"),
    ("apply", DIGEST, "bad..example"), ("apply", DIGEST, "bad name"), ("apply", DIGEST, "a" * 64 + ".test"),
    ("apply", DIGEST, ".".join(["abc"] * 80)),
])
def test_a_request_outside_the_closed_grammar_runs_nothing(monkeypatch, operation, digest, hostname):
    host = Host(monkeypatch)
    with pytest.raises(worker.Refused):
        execute(operation, digest, hostname)
    assert host.calls == []


def test_the_worker_requires_root(monkeypatch):
    host = Host(monkeypatch)
    monkeypatch.setattr(os, "geteuid", lambda: 1000)
    with pytest.raises(worker.Refused):
        execute("apply", DIGEST, NAME)
    assert host.calls == []


def test_the_names_found_are_recorded_before_set_hostname_and_settled_after_the_proof(monkeypatch, ledger):
    host = Host(monkeypatch, "localhost", "old.example.test")
    original = host.run

    def run(argv, **keywords):
        if argv[1:2] == ["set-hostname"]:
            record = stored(ledger)
            assert record["state"] == "pending"
            assert {item["key"]: item["prior"] for item in record["settings"]} == {"kernel-hostname": "localhost", "static-hostname": "old.example.test"}
        return original(argv, **keywords)

    monkeypatch.setattr(worker.bounded_process, "run", run)
    assert execute("apply", DIGEST, NAME)["changed"] is True
    record = stored(ledger)
    assert record["state"] == "applied" and {item["key"]: item["current"] for item in record["settings"]} == {"kernel-hostname": NAME, "static-hostname": NAME}


def test_a_crash_after_the_record_and_before_hostnamectl_resumes_the_found_names(monkeypatch, ledger):
    host = Host(monkeypatch, "localhost", "localhost")
    original = host.run

    def crash(argv, **keywords):
        if argv[1:2] == ["set-hostname"]:
            raise KeyboardInterrupt("killed")
        return original(argv, **keywords)

    monkeypatch.setattr(worker.bounded_process, "run", crash)
    with pytest.raises(KeyboardInterrupt):
        execute("apply", DIGEST, NAME)
    assert stored(ledger)["state"] == "pending"
    monkeypatch.setattr(worker.bounded_process, "run", original)
    assert execute("apply", DIGEST, NAME)["changed"] is True
    record = stored(ledger)
    assert record["state"] == "applied" and {item["key"]: item["prior"] for item in record["settings"]}["static-hostname"] == "localhost"


def test_a_release_keeps_the_new_name_and_reports_the_prior_one(monkeypatch, ledger):
    host = Host(monkeypatch, "localhost", "localhost")
    execute("apply", DIGEST, NAME)
    calls = len(host.calls)
    assert execute("inspect", DIGEST, NAME)["state"] == "held"
    released = execute("release", DIGEST, NAME, destroy=DESTROY)
    assert released["state"] == "released" and host.calls[calls:] == [] and (host.nodename, host.static) == (NAME, NAME)
    assert {item["key"]: item["prior"] for item in released["settings"]} == {"kernel-hostname": "localhost", "static-hostname": "localhost"}
    assert execute("inspect", DIGEST, NAME)["state"] == "released"


def test_another_applys_unreleased_record_refuses_as_foreign(monkeypatch, ledger):
    Host(monkeypatch, "localhost", "localhost")
    execute("apply", DIGEST, NAME)
    other = dict(STAMP, operation="op-" + "2" * 32)
    with pytest.raises(worker.Refused) as error:
        execute("apply", DIGEST, NAME, stamp=other)
    assert error.value.reason == "hostname-record-foreign"
    assert execute("apply", DIGEST, NAME, stamp=other, rollback=True)["state"] == "complete"


def test_a_found_name_too_long_to_record_as_is_keeps_its_escaped_bounded_text(monkeypatch, ledger):
    Host(monkeypatch, "localhost", "s" * 300)
    execute("apply", DIGEST, NAME)
    prior = {item["key"]: item["prior"] for item in stored(ledger)["settings"]}["static-hostname"]
    assert prior is not None and prior.startswith("s" * 200) and prior.endswith("...") and len(prior) <= 256
