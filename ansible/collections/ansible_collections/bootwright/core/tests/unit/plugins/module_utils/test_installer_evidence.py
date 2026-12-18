"""The installer evidence endpoint is read once per round, redacted, and changes nothing when it does not answer.

internal/anaconda/collection.go renders the %pre's endpoint and its report;
this reads that report over a fake ssh, as the await rounds do (OS-76), and
names a stopped installer's cause and its redacted lines (OS-77).
"""

from __future__ import annotations

import os

import pytest

from ansible_collections.bootwright.core.plugins.filter.installer_failure import LEAD, installer_failure
from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils import installer_evidence as evidence
from ansible_collections.bootwright.core.plugins.module_utils import ssh_key_policy

POLICY = {"configuration": "Ciphers aes256-gcm@openssh.com\n", "hostKeyAlgorithms": "ecdsa-sha2-nistp256,ssh-ed25519",
          "fleetKeyAlgorithms": "ecdsa-sha2-nistp256,ssh-ed25519"}
PUBLIC = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBExample="
ADDRESS = "192.0.2.10"
SOURCE = "192.0.2.5"
TOKEN = "0123456789abcdef" * 4
PASSPHRASE = "Synthetic-Passphrase-9"
REFUSAL = "Bootwright: refused the installation: the root disk serial SYN-001 is not among the whole disks"
TRACEBACK = [
    "anaconda 34.25.5.9-1.el9 exception report",
    "Traceback (most recent call last):",
    '  File "/usr/lib64/python3.9/site-packages/pyanaconda/core/threads.py", line 280, in run',
    "    threading.Thread.run(self)",
    "blivet.errors.StorageError: the disk sdz could not be partitioned",
]


def selected(machine):
    return POLICY


def work_area(tmp_path, monkeypatch):
    monkeypatch.setattr(evidence.records, "directory", lambda path, create, mode=0o700: path.mkdir(mode=mode, exist_ok=True))
    return str(tmp_path / "install")


def keygen(argv):
    path = argv[argv.index("-f") + 1]
    with open(path, "w", encoding="ascii") as key:
        key.write("SYNTHETIC PRIVATE KEY\n")
    with open(path + ".pub", "w", encoding="ascii") as key:
        key.write(PUBLIC + " \n")
    return b""


def prepared(tmp_path, monkeypatch):
    work = work_area(tmp_path, monkeypatch)
    os.mkdir(work)
    assert evidence.prepare(work, "metal-01", run=keygen, select=selected) == (PUBLIC, "")
    return work


def answered(stdout, code=0, stderr=b""):
    calls = []

    def run(argv, **keywords):
        calls.append((argv, keywords))
        return bounded_process.Result(code, stdout, stderr)

    return run, calls


def probed(work, run, source=SOURCE):
    """One probe with all of a 600-second wait left, which it reports back."""
    found = evidence.probe(work, ADDRESS, "metal-01", 600.0, source, run=run, select=selected, clock=lambda: 0.0)
    assert found.pop("remaining") == 600
    return found


def stopped(*sections):
    lines = [evidence.STOPPED]
    for header, body in sections:
        lines.append("=== " + header)
        lines.extend(body)
    return ("\n".join(lines) + "\n").encode()


# Proves: OS-75
def test_the_key_is_made_once_in_the_work_area_and_only_its_public_half_is_returned(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    directory = os.path.join(work, "collect")
    assert sorted(os.listdir(directory)) == ["client-key", "client-key.pub", "known_hosts"]
    assert all(os.stat(os.path.join(directory, name)).st_mode & 0o077 == 0 for name in os.listdir(directory))
    assert evidence.prepare(work, "metal-01", run=lambda argv: pytest.fail("made twice"), select=selected) == (PUBLIC, "")


# Proves: OS-75
def test_a_refused_key_type_or_an_unmade_key_starts_no_endpoint(tmp_path, monkeypatch):
    def refused(machine):
        raise ssh_key_policy.PolicyError("excluded")

    work = work_area(tmp_path, monkeypatch)
    os.mkdir(work)
    assert evidence.prepare(work, "metal-01", run=keygen, select=refused) == ("", "policy")
    assert not os.path.exists(os.path.join(work, "collect"))

    def failed(argv):
        raise evidence.Unavailable("no key")

    assert evidence.prepare(work, "metal-01", run=failed, select=selected) == ("", "custody")


# Proves: OS-76
def test_the_probe_reads_with_the_inventory_options_and_trusts_the_first_host_key_of_the_attempt(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    run, calls = answered((evidence.READY + "\n").encode())
    assert probed(work, run) == {"state": "running"}
    argv, keywords = calls[0]
    directory = os.path.join(work, "collect")
    assert argv[:5] == ["/usr/bin/ssh", "-o", "BindAddress=" + SOURCE, "-F", os.path.join(directory, "ssh_config")]
    options = [argv[index + 1] for index, word in enumerate(argv) if word == "-o"]
    assert "StrictHostKeyChecking=accept-new" in options and "StrictHostKeyChecking=yes" not in options
    for option in ("BatchMode=yes", "ConnectTimeout=10", "PasswordAuthentication=no", "GlobalKnownHostsFile=none",
                   "HostKeyAlgorithms=ecdsa-sha2-nistp256", "UserKnownHostsFile=" + os.path.join(directory, "known_hosts")):
        assert option in options
    assert argv[-4:] == ["-i", os.path.join(directory, "client-key"), "root@" + ADDRESS, "report"]
    assert keywords["timeout"] == evidence.TIMEOUT and keywords["environment"] == evidence.ENVIRONMENT
    with open(os.path.join(directory, "ssh_config"), encoding="ascii") as config:
        assert config.read() == POLICY["configuration"]


# Proves: OS-76
@pytest.mark.parametrize("failure, cause", [("timeout", "timeout"), ("command", "session"), ("output", "session")])
def test_an_endpoint_that_does_not_answer_changes_nothing(tmp_path, monkeypatch, failure, cause):
    work = prepared(tmp_path, monkeypatch)

    def run(argv, **keywords):
        raise bounded_process.Failure(failure)

    assert probed(work, run) == {"state": "unanswered", "cause": cause}


# Proves: OS-76
def test_a_refused_session_a_changed_host_key_and_a_foreign_answer_are_unanswered(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    run, unused = answered(b"", 255, b"ssh: connect to host 192.0.2.10 port 22: No route to host")
    assert probed(work, run) == {"state": "unanswered", "cause": "session"}
    run, unused = answered(b"", 255, b"@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@")
    assert probed(work, run) == {"state": "unanswered", "cause": "host-key"}
    run, unused = answered(b"Welcome to the shell\n")
    assert probed(work, run) == {"state": "unanswered", "cause": "answer"}
    assert probed(str(tmp_path / "absent"), run) == {
        "state": "unanswered", "cause": "unavailable"}


# Proves: OS-76, OS-77
def test_a_refusal_names_its_line_and_keeps_the_logs(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    run, unused = answered(stopped(("refusal", [REFUSAL]), ("log anaconda.log", ["10:00:01,000 INF anaconda: starting"]),
                                   ("log ks-script-a1b2c3.log", ["+ bootwright_refuse " + REFUSAL])))
    found = probed(work, run)
    assert found["state"] == "stopped" and found["kind"] == "refused" and found["cause"] == REFUSAL
    assert found["report"] == ["=== refusal", REFUSAL, "=== log anaconda.log", "10:00:01,000 INF anaconda: starting",
                               "=== log ks-script-a1b2c3.log", "+ bootwright_refuse " + REFUSAL]
    assert installer_failure(found) == LEAD + ": " + REFUSAL


# Proves: OS-76, OS-77
def test_a_traceback_names_its_exception_line(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    run, unused = answered(stopped(("traceback anaconda-tb-x1y2z3", TRACEBACK), ("log storage.log", ["DEBUG blivet: sdz"])))
    found = probed(work, run)
    assert found["kind"] == "traceback"
    assert found["cause"] == "Anaconda stopped with a traceback: blivet.errors.StorageError: the disk sdz could not be partitioned"
    assert found["report"][:2] == ["=== traceback anaconda-tb-x1y2z3", TRACEBACK[0]]
    unreadable = evidence.report("=== traceback anaconda-tb-x\n  File x\n")
    assert unreadable["cause"] == "Anaconda stopped with a traceback: the exception line was not read"


# Proves: OS-77
@pytest.mark.parametrize("line", [
    "luks passphrase " + PASSPHRASE,
    "rootpw --iscrypted " + PASSPHRASE,
    "rhc connect --activation-key " + PASSPHRASE + " --organization 1234567",
    "subscription-manager register --org=1234567 --activationkey=" + PASSPHRASE,
    "url fetched https://192.0.2.1/private/" + TOKEN + "/install.iso",
    "header: Authorization: Bearer token=" + PASSPHRASE,
    "key AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBExample9Secret",
])
def test_secret_shapes_are_redacted_from_every_line(line):
    redacted = evidence.redact(line)
    assert evidence.REDACTED in redacted
    for secret in (PASSPHRASE, TOKEN, "1234567", "BBBExample9Secret"):
        assert secret not in redacted
    found = evidence.report("=== refusal\n" + line + "\n=== log program.log\n" + line + "\n")
    assert all(PASSPHRASE not in text and TOKEN not in text for text in found["report"] + [found["cause"]])


def test_plain_log_lines_and_paths_are_kept():
    for line in ("10:00:01,000 INF storage: device sda (931.5 GiB) /dev/disk/by-id/wwn-0x5000c500a1b2c3d4",
                 "/usr/lib64/python3.9/site-packages/pyanaconda/modules/storage/partitioning/automatic/utils.py"):
        assert evidence.redact(line) == line
    assert evidence.redact("bad\x1b[31mcolour") == "bad?[31mcolour"


def test_an_oversized_answer_is_unanswered():
    assert evidence.read((evidence.STOPPED + "\n").encode() + b"x" * (evidence.MAX_REPORT + 1)) == {"state": "unanswered", "cause": "answer"}


def test_the_filter_names_only_a_stopped_installer():
    assert installer_failure({"state": "running", "cause": "x"}) == LEAD
    assert installer_failure({"state": "stopped", "cause": "a\nb " + TOKEN}) == LEAD + ": a b " + evidence.REDACTED
    with pytest.raises(Exception):
        installer_failure("stopped")


# Proves: OS-76
def test_no_probe_outlives_the_wait_deadline(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    run, calls = answered((evidence.READY + "\n").encode())
    now = [100.0]
    found = evidence.probe(work, ADDRESS, "metal-01", 112.5, SOURCE, run=run, select=selected, clock=lambda: now[0])
    assert found == {"state": "running", "remaining": 12} and calls[0][1]["timeout"] == 12.5
    now[0] = 112.0
    assert evidence.probe(work, ADDRESS, "metal-01", 112.5, SOURCE, run=run, select=selected, clock=lambda: now[0]) == {
        "state": "unanswered", "cause": "deadline", "remaining": 0}
    assert len(calls) == 1

    def slow(argv, **keywords):
        now[0] += keywords["timeout"]
        raise bounded_process.Failure("timeout")

    now[0] = 0.0
    assert evidence.probe(work, ADDRESS, "metal-01", 600.0, SOURCE, run=slow, select=selected, clock=lambda: now[0]) == {
        "state": "unanswered", "cause": "timeout", "remaining": 600 - evidence.TIMEOUT}


# Proves: OS-76
def test_the_wait_deadline_is_monotonic_and_needs_a_budget():
    assert evidence.start(3600, clock=lambda: 50.0) == {"deadline": 3650.0, "remaining": 3600}
    for seconds in (0, -1, True, "60"):
        with pytest.raises(ValueError):
            evidence.start(seconds)


# Proves: OS-75
@pytest.mark.parametrize("source", ["", "2001:db8::5", "artifacts.example.com", "192.0.2.05", "None"])
def test_without_the_one_admitted_source_nothing_is_sent(tmp_path, monkeypatch, source):
    work = prepared(tmp_path, monkeypatch)
    run, calls = answered((evidence.READY + "\n").encode())
    assert probed(work, run, source) == {"state": "unanswered", "cause": "unavailable"} and calls == []


# Proves: OS-77
def test_the_withdrawal_removes_the_collection_key_and_keeps_the_work_area(tmp_path, monkeypatch):
    work = prepared(tmp_path, monkeypatch)
    record = os.path.join(work, ".bootwright-installer-failed")
    with open(record, "w", encoding="ascii") as kept:
        kept.write("digest")
    assert evidence.withdraw(work) and not os.path.lexists(os.path.join(work, "collect"))
    assert os.listdir(work) == [".bootwright-installer-failed"]
    assert evidence.withdraw(work)
    os.symlink(str(tmp_path), os.path.join(work, "collect"))
    assert evidence.withdraw(work) and os.path.isdir(str(tmp_path)) and os.listdir(work) == [".bootwright-installer-failed"]


# Proves: OS-77
def test_a_long_line_is_redacted_before_it_is_cut():
    line = "x" * (evidence.MAX_LINE - 10) + " passphrase " + PASSPHRASE
    assert evidence.redact(line) == ("x" * (evidence.MAX_LINE - 10) + " passphrase " + evidence.REDACTED)[:evidence.MAX_LINE]
    blob = "A1b" * 40
    cut = "x" * (evidence.MAX_LINE - 20) + " " + blob
    assert "A1bA1b" not in evidence.redact(cut)


# Proves: OS-77
def test_base64url_runs_and_pem_blocks_are_redacted():
    jwt = "eyJhbGciOiJSUzI1NiJ9_eyJzdWIiOiJzeW50aGV0aWMifQ-Synthetic9Signature_Value"
    assert jwt not in evidence.redact("header " + jwt) and evidence.REDACTED in evidence.redact("header " + jwt)
    pem = ["-----BEGIN OPENSSH PRIVATE KEY-----", "b3BlbnNzaC1rZXktdjEAAAAA", "short", "-----END OPENSSH PRIVATE KEY-----", "after"]
    found = evidence.report("=== log program.log\n" + "\n".join(pem) + "\n")
    assert found["report"] == ["=== log program.log"] + [evidence.REDACTED] * 4 + ["after"]
