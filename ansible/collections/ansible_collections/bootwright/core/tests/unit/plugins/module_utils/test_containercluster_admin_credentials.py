"""The console update pins the original account and never creates a replacement."""

from __future__ import annotations

import base64
import copy
import json

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import containercluster_admin_credentials as credentials


@pytest.fixture
def account(monkeypatch):
    current = {"kind": "Secret", "metadata": {"name": "kubeadmin", "namespace": "kube-system", "uid": "original", "resourceVersion": "1",
                                              "creationTimestamp": "2026-01-01T00:05:00Z"},
               "data": {"kubeadmin": base64.b64encode(b"$2b$10$" + b"a" * 53).decode()}}
    namespace = {"metadata": {"uid": "system", "creationTimestamp": "2026-01-01T00:00:00Z"}}
    calls = []
    faults = {"reads": [], "patches": [], "cost": 0}
    naps = []
    now = [1000.0]
    limits = []
    monkeypatch.setattr(credentials, "clock", lambda: now[0])

    def sleep(seconds):
        naps.append(seconds)
        now[0] += seconds

    monkeypatch.setattr(credentials.time, "sleep", sleep)

    def run(client, kubeconfig, argv, deadline, body=None):
        assert client == "/pinned/oc" and kubeconfig == "/private/kubeconfig" and deadline > 0
        calls.append((argv, body))
        allowed = min(30, deadline - credentials.time.time())
        limits.append(now[0] + allowed)
        now[0] += min(faults["cost"], max(0, allowed))
        if argv[:2] == ["get", "secret"]:
            if faults["reads"]:
                return faults["reads"].pop(0)
            return 0, json.dumps(current), ""
        if argv[:2] == ["get", "namespace"]:
            return 0, json.dumps(namespace), ""
        assert argv == ["patch", "secret", "kubeadmin", "--namespace", "kube-system", "--type", "json", "--patch-file", "/dev/stdin"]
        patch = json.loads(body)
        if faults["patches"]:
            lost = faults["patches"].pop(0)
            if lost["applied"]:
                current["data"]["kubeadmin"] = patch[-1]["value"]
                current["metadata"]["resourceVersion"] = "2"
            return 1, "", lost["error"]
        assert patch[:3] == [{"op": "test", "path": "/metadata/uid", "value": current["metadata"]["uid"]},
                             {"op": "test", "path": "/metadata/resourceVersion", "value": current["metadata"]["resourceVersion"]},
                             {"op": "test", "path": "/data/kubeadmin", "value": current["data"]["kubeadmin"]}]
        current["data"]["kubeadmin"] = patch[-1]["value"]
        current["metadata"]["resourceVersion"] = "2"
        return 0, "", ""

    monkeypatch.setattr(credentials.native, "run", run)
    credentials.faults, credentials.naps, credentials.limits, credentials.started = faults, naps, limits, now[0]
    return current, namespace, calls


def candidate():
    return {"password": "synthetic-password-never-in-argv", "hash": "$2b$10$" + "b" * 53}


def test_existing_account_update_is_pinned_and_repeatable(account):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.update("/pinned/oc", "/private/kubeconfig", update)
    credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert len([argv for argv, body in calls if argv[0] == "patch"]) == 1
    assert base64.b64decode(current["data"]["kubeadmin"]).decode() == update["hash"]
    assert all(update["password"] not in " ".join(argv) for argv, body in calls)


@pytest.mark.parametrize("change", ["uid", "version", "hash", "namespace", "deleted", "late"])
def test_changed_or_disabled_account_refuses_without_mutation(account, change):
    current, namespace, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    if change == "uid":
        current["metadata"]["uid"] = "replacement"
    elif change == "version":
        current["metadata"]["resourceVersion"] = "later"
    elif change == "hash":
        current["data"]["kubeadmin"] = base64.b64encode(b"$2b$10$" + b"c" * 53).decode()
    elif change == "namespace":
        namespace["metadata"]["uid"] = "other"
    elif change == "deleted":
        current["metadata"]["deletionTimestamp"] = "2026-01-01T01:00:00Z"
    else:
        current["metadata"]["creationTimestamp"] = "2026-01-02T00:00:00Z"
    before = copy.deepcopy(current)
    with pytest.raises(ValueError):
        credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert current == before and not any(argv[0] == "patch" for argv, body in calls)


UNAVAILABLE = (1, "", "Unable to connect to the server: net/http: TLS handshake timeout")


def test_a_read_the_api_refused_is_read_again(account):
    credentials.faults["reads"] += [UNAVAILABLE, (1, "", "error: the server is currently unable to handle the request"), (0, "", "")]
    guard = credentials.read("/pinned/oc", "/private/kubeconfig")
    assert guard["uid"] == "original" and credentials.naps == [10, 10, 10]


def test_a_read_that_is_never_answered_stops_after_six_attempts(account):
    credentials.faults["reads"] += [UNAVAILABLE] * 6
    with pytest.raises(ValueError, match="original account unavailable"):
        credentials.read("/pinned/oc", "/private/kubeconfig")
    assert credentials.naps == [10] * 5


@pytest.mark.parametrize("error", ["Error from server (Forbidden): secrets \"kubeadmin\" is forbidden",
                                   "Unable to connect to the server: x509: certificate signed by unknown authority",
                                   "error: You must be logged in to the server (Unauthorized)",
                                   "Error from server (NotFound): secrets \"kubeadmin\" not found"])
def test_a_refusal_of_this_builds_access_is_never_read_again(account, error):
    credentials.faults["reads"] += [(1, "", error)]
    with pytest.raises(ValueError, match="original account unavailable"):
        credentials.read("/pinned/oc", "/private/kubeconfig")
    assert credentials.naps == []


def test_a_patch_whose_reply_was_lost_is_proved_by_the_read_back(account):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.faults["patches"].append({"applied": True, "error": "Unable to connect to the server: EOF"})
    credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert base64.b64decode(current["data"]["kubeadmin"]).decode() == update["hash"]
    assert len([argv for argv, body in calls if argv[0] == "patch"]) == 1


def test_a_patch_the_api_refused_before_writing_is_pinned_again_and_applied(account):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.faults["patches"].append({"applied": False, "error": "Error from server (ServiceUnavailable): etcdserver: leader changed"})
    credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert base64.b64decode(current["data"]["kubeadmin"]).decode() == update["hash"]
    assert len([argv for argv, body in calls if argv[0] == "patch"]) == 2 and credentials.naps == [10]


@pytest.mark.parametrize("error, patches", [
    ("Error from server (ServiceUnavailable): etcdserver: leader changed", 3),
    ("Error from server (Forbidden): denied", 1)])
def test_a_patch_that_never_lands_is_unproved_and_a_refusal_of_access_is_not_repeated(account, error, patches):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.faults["patches"] += [{"applied": False, "error": error}] * 3
    with pytest.raises(ValueError, match="bootstrap account update unproved"):
        credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert len([argv for argv, body in calls if argv[0] == "patch"]) == patches
    assert base64.b64decode(current["data"]["kubeadmin"]) != update["hash"].encode()


def test_a_read_the_api_never_answers_ends_inside_the_run_deadline(account):
    credentials.faults["cost"] = 30
    credentials.faults["reads"] += [UNAVAILABLE] * 6
    with pytest.raises(ValueError, match="original account unavailable"):
        credentials.read("/pinned/oc", "/private/kubeconfig")
    assert credentials.naps == [10] and credentials.clock() - credentials.started <= 90 and max(credentials.limits) - credentials.started <= 90


def test_an_update_whose_api_hangs_ends_inside_the_run_deadline(account):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.started = credentials.clock()
    credentials.faults["cost"] = 30
    credentials.faults["patches"] += [{"applied": False, "error": "Unable to connect to the server: EOF"}] * 3
    credentials.faults["reads"] += [UNAVAILABLE] * 12
    with pytest.raises(ValueError, match="unavailable"):
        credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert credentials.clock() - credentials.started <= 90 and max(credentials.limits) - credentials.started <= 90


def test_a_patch_loop_that_cannot_fit_another_attempt_is_unproved_inside_the_deadline(account):
    current, unused, calls = account
    update = candidate()
    update["guard"] = credentials.read("/pinned/oc", "/private/kubeconfig")
    credentials.started = credentials.clock()
    credentials.faults["cost"] = 8
    credentials.faults["patches"] += [{"applied": False, "error": "Error from server (ServiceUnavailable): etcdserver: leader changed"}] * 3
    with pytest.raises(ValueError, match="bootstrap account update unproved"):
        credentials.update("/pinned/oc", "/private/kubeconfig", update)
    assert len([argv for argv, body in calls if argv[0] == "patch"]) == 2
    assert credentials.clock() - credentials.started <= 90
