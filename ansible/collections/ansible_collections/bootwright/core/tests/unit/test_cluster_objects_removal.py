"""The uid-preconditioned online removal of receipted objects against scripted oc processes."""
from __future__ import annotations

import itertools
import json

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import cluster_objects_model as model
from ansible_collections.bootwright.core.plugins.module_utils import cluster_objects_native as native
from ansible_collections.bootwright.core.plugins.module_utils.cluster_objects_engine import Refused, Remover, removal_order

from ansible_collections.bootwright.core.tests.unit.test_cluster_objects import ScriptedOC, response

NAMESPACE = {"apiVersion": "v1", "kind": "Namespace", "name": "example", "namespace": "", "namespaced": False}
SUBSCRIPTION = {"apiVersion": "operators.coreos.com/v1alpha1", "kind": "Subscription", "name": "example",
                "namespace": "example", "namespaced": True}
CORE = {"resources": [{"name": "namespaces", "kind": "Namespace", "namespaced": False},
                      {"name": "namespaces/status", "kind": "Namespace", "namespaced": False}]}
OLM = {"resources": [{"name": "subscriptions", "kind": "Subscription", "namespaced": True}]}


def receipt(obj, uid, basis="created"):
    return dict(obj, uid=uid, desiredDigest="d" * 64, disposition="created", basis=basis)


def removal_request(*receipts):
    steps = [{"kind": "create", "create": dict(NAMESPACE, body={})}, {"kind": "create", "create": dict(SUBSCRIPTION, body={})}]
    return {"program": {"version": model.VERSION, "steps": steps, "checks": []}, "operation": "operation", "block": "block",
            "registered": "2026-01-01T00:00:00Z", "receipts": list(receipts), "deadline": 100}


def live(obj, uid, **extra):
    return dict({"apiVersion": obj["apiVersion"], "kind": obj["kind"], "metadata": {"name": obj["name"], "uid": uid}}, **extra)


def remover(request, oc, clock=None):
    # Each read of the clock advances it, so a scripted answer missing from a test ends at the deadline, not in a loop.
    clock = clock or itertools.count().__next__

    def write(action, obj, extra):
        return native.delete(dict(oc.base, object=obj, **extra))
    return Remover(request, oc.read, write, clock=clock, sleep=lambda seconds: None)


def test_delete_sends_delete_options_with_the_recorded_uid_precondition(tmp_path):
    oc = ScriptedOC(tmp_path, [response(CORE), response({"kind": "Status"}), response()])
    result = remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()
    assert result["changed"] and result["state"]["postcondition"]
    calls = oc.calls()
    assert calls[0]["argv"][3:] == ["get", "--raw", "/api/v1"]
    assert calls[1]["argv"][3:] == ["delete", "--raw", "/api/v1/namespaces/example", "-f", "-"]
    assert json.loads(calls[1]["stdin"]) == {"kind": "DeleteOptions", "apiVersion": "v1", "preconditions": {"uid": "uid-1"},
                                             "propagationPolicy": "Foreground"}
    assert "--ignore-not-found=true" in calls[2]["argv"]


def test_a_namespaced_object_reads_its_plural_from_discovery(tmp_path):
    oc = ScriptedOC(tmp_path, [response(OLM), response({"kind": "Status"}), response()])
    remover(removal_request(receipt(SUBSCRIPTION, "uid-2")), oc).remove()
    calls = oc.calls()
    assert calls[0]["argv"][3:] == ["get", "--raw", "/apis/operators.coreos.com/v1alpha1"]
    assert calls[1]["argv"][5] == "/apis/operators.coreos.com/v1alpha1/namespaces/example/subscriptions/example"


def test_an_ambiguous_kind_refuses_without_a_delete(tmp_path):
    twice = {"resources": [{"name": "namespaces", "kind": "Namespace", "namespaced": False},
                           {"name": "spaces", "kind": "Namespace", "namespaced": False}]}
    oc = ScriptedOC(tmp_path, [response(twice)])
    with pytest.raises(Refused):
        remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()
    assert [call["argv"][3] for call in oc.calls()] == ["get"]


def test_a_uid_precondition_conflict_reads_the_object_and_refuses_a_foreign_one(tmp_path):
    conflict = {"stderr": "Error from server (Conflict): Precondition failed: UID in precondition: uid-1, UID in object meta: uid-9\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(CORE), conflict, response(live(NAMESPACE, "uid-9"))])
    with pytest.raises(Refused, match="holds another uid"):
        remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()
    second = tmp_path / "second"
    second.mkdir()
    oc = ScriptedOC(second, [response(CORE), conflict, response()])
    assert remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()["state"]["postcondition"]


def test_a_lost_delete_reply_is_resolved_by_not_found(tmp_path):
    lost = {"stderr": "Unable to connect to the server: EOF\n", "code": 1}
    gone = {"stderr": "Error from server (NotFound): namespaces \"example\" not found\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(CORE), lost, response(CORE), gone, response()])
    result = remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()
    assert result["state"]["removed"] == [model.ref(NAMESPACE)] and not result["changed"]


def test_a_terminating_namespace_is_reported_from_its_conditions(tmp_path):
    terminating = live(NAMESPACE, "uid-1", status={"phase": "Terminating", "conditions": [
        {"type": "NamespaceContentRemaining", "status": "True"}, {"type": "NamespaceDeletionDiscoveryFailure", "status": "False"}]})
    oc = ScriptedOC(tmp_path, [response(CORE), response({"kind": "Status"}), response(terminating)])
    with pytest.raises(Refused, match="terminating: NamespaceContentRemaining$"):
        remover(removal_request(receipt(NAMESPACE, "uid-1")), oc, clock=lambda: 200).remove()


def test_removal_follows_the_declared_pre_delete_order_then_reverse_program_order():
    program = removal_request()["program"]
    secret = dict(NAMESPACE, kind="Secret", namespace="example", name="pull", namespaced=True)
    hub = {"apiVersion": "operator.open-cluster-management.io/v1", "kind": "MultiClusterHub", "name": "hub", "namespace": "example", "namespaced": True}
    program["steps"].insert(1, {"kind": "place", "place": {"namespace": "example", "name": "pull"}})
    program["steps"].append({"kind": "create", "create": dict(hub, body={})})
    receipts = [receipt(NAMESPACE, "a"), receipt(secret, "b"), receipt(SUBSCRIPTION, "c"), receipt(hub, "d")]
    order = removal_order(program, [{"kinds": [{"group": "operators.coreos.com", "kind": "Subscription"}]}], receipts)
    assert [item["kind"] for item in order] == ["Subscription", "MultiClusterHub", "Secret", "Namespace"]


def test_a_subscribed_subscription_keeps_its_program_position():
    program = removal_request()["program"]
    program["steps"][1] = {"kind": "subscribe", "subscribe": {"object": dict(SUBSCRIPTION, body={}), "approval": "exact", "csv": "example.v1"}}
    hub = {"apiVersion": "operator.open-cluster-management.io/v1", "kind": "MultiClusterHub", "name": "hub", "namespace": "example", "namespaced": True}
    program["steps"].append({"kind": "create", "create": dict(hub, body={})})
    order = removal_order(program, [], [receipt(SUBSCRIPTION, "c"), receipt(NAMESPACE, "a"), receipt(hub, "d")])
    assert [item["kind"] for item in order] == ["MultiClusterHub", "Subscription", "Namespace"]


def test_a_mark_recovered_receipt_refuses_before_any_delete(tmp_path):
    oc = ScriptedOC(tmp_path, [])
    with pytest.raises(Refused, match="no recorded uid"):
        remover(removal_request(receipt(SUBSCRIPTION, "c"), receipt(NAMESPACE, "a", basis="mark-recovered")), oc).remove()
    assert oc.calls() == []


def test_no_removal_result_holds_a_body_or_secret_value(tmp_path):
    secret = dict(NAMESPACE, kind="Secret", namespace="example", name="pull", namespaced=True)
    served = {"resources": [{"name": "secrets", "kind": "Secret", "namespaced": True}]}
    oc = ScriptedOC(tmp_path, [response(served), response({"kind": "Secret", "data": {"token": "c2VjcmV0"}}), response()])
    result = remover(removal_request(receipt(secret, "uid-s")), oc).remove()
    assert "c2VjcmV0" not in json.dumps(result) and "token" not in json.dumps(result)


def test_a_conflict_on_an_object_still_carrying_the_receipt_uid_waits_for_its_absence(tmp_path):
    # Deleting a Namespace already Terminating answers Conflict while its finalizers run; it is still ours.
    conflict = {"stderr": "Error from server (Conflict): Operation cannot be fulfilled on namespaces \"example\": "
                          "The system is ensuring all content is removed from this namespace.\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(CORE), conflict, response(live(NAMESPACE, "uid-1")), response(live(NAMESPACE, "uid-1")), response()])
    result = remover(removal_request(receipt(NAMESPACE, "uid-1")), oc).remove()
    assert result["state"]["postcondition"] and result["state"]["removed"] == [model.ref(NAMESPACE)]


UNSERVED = {"stderr": "Error from server (NotFound): the server could not find the requested resource\n", "code": 1}
NO_TYPE = {"stderr": "error: the server doesn't have a resource type \"Subscription\"\n", "code": 1}
OLM_V1 = {"versions": [{"groupVersion": "operators.coreos.com/v1", "version": "v1"}]}


def test_a_type_no_version_of_its_group_serves_reads_absent_without_a_delete(tmp_path):
    oc = ScriptedOC(tmp_path, [UNSERVED, UNSERVED, NO_TYPE, UNSERVED])
    result = remover(removal_request(receipt(SUBSCRIPTION, "uid-2")), oc).remove()
    assert result["state"]["postcondition"] and not result["changed"]
    assert [call["argv"][3:5] for call in oc.calls()] == [["get", "--raw"], ["get", "--raw"],
                                                          ["get", "Subscription.v1alpha1.operators.coreos.com"], ["get", "--raw"]]
    assert oc.calls()[1]["argv"][5] == "/apis/operators.coreos.com"


def test_an_object_whose_receipt_version_stopped_serving_is_deleted_through_a_served_version(tmp_path):
    oc = ScriptedOC(tmp_path, [UNSERVED, response(OLM_V1), response(OLM), response({"kind": "Status"}),
                               NO_TYPE, response(OLM_V1), response(OLM), response()])
    result = remover(removal_request(receipt(SUBSCRIPTION, "uid-2")), oc).remove()
    calls = oc.calls()
    assert result["state"]["postcondition"] and result["changed"]
    assert calls[2]["argv"][5] == "/apis/operators.coreos.com/v1"
    assert calls[3]["argv"][3:6] == ["delete", "--raw", "/apis/operators.coreos.com/v1/namespaces/example/subscriptions/example"]
    assert calls[7]["argv"][4] == "Subscription.v1.operators.coreos.com"


def test_a_removal_read_never_reports_removed_what_another_served_version_still_holds(tmp_path):
    oc = ScriptedOC(tmp_path, [NO_TYPE, response(OLM_V1), response(OLM), response(live(SUBSCRIPTION, "uid-2"))])
    result = Remover(removal_request(receipt(SUBSCRIPTION, "uid-2")), oc.read, None).observe()
    assert not result["state"]["postcondition"] and result["state"]["removed"] == []


def test_a_refused_removal_keeps_what_it_already_removed_in_its_state(tmp_path):
    foreign = {"stderr": "Error from server (Conflict): Precondition failed\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(OLM), response({"kind": "Status"}), response(), response(CORE), foreign, response(live(NAMESPACE, "uid-9"))])
    engine = remover(removal_request(receipt(NAMESPACE, "uid-1"), receipt(SUBSCRIPTION, "uid-2")), oc)
    with pytest.raises(Refused, match="holds another uid"):
        engine.remove()
    assert engine.state["removed"] == [model.ref(SUBSCRIPTION)] and not engine.state["postcondition"]


def test_a_removal_observation_reads_absent_or_another_uid_as_removed(tmp_path):
    oc = ScriptedOC(tmp_path, [response(), response(live(SUBSCRIPTION, "uid-other"))])
    result = Remover(removal_request(receipt(NAMESPACE, "uid-1"), receipt(SUBSCRIPTION, "uid-2")), oc.read, None).observe()
    assert result["state"]["postcondition"] and result["state"]["retired"] and not result["changed"]
    assert result["state"]["removed"] == [model.ref(NAMESPACE), model.ref(SUBSCRIPTION)]
    assert [call["argv"][3] for call in oc.calls()] == ["get", "get"]


def test_a_removal_observation_of_a_present_or_unread_object_proves_nothing(tmp_path):
    unread = {"stderr": "Error from server (ServiceUnavailable): try again\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(live(NAMESPACE, "uid-1")), unread])
    result = Remover(removal_request(receipt(NAMESPACE, "uid-1"), receipt(SUBSCRIPTION, "uid-2")), oc.read, None).observe()
    assert not result["state"]["postcondition"] and result["state"]["unknown"] and result["state"]["removed"] == []


POLICY = {"apiVersion": "nmstate.io/v1", "kind": "NodeNetworkConfigurationPolicy", "name": "bootwright-node-1",
          "namespace": "", "namespaced": False}
NMSTATE = {"resources": [{"name": "nodenetworkconfigurationpolicies", "kind": "NodeNetworkConfigurationPolicy", "namespaced": False}]}
ENACTED = {"apiVersion": "nmstate.io/v1beta1", "kind": "NodeNetworkConfigurationEnactment", "name": "node-1.bootwright-node-1",
           "namespace": "", "namespaced": False, "type": "Available", "status": "True",
           "failOn": [{"type": "Failing", "status": "True"}], "generation": "status.policyGeneration", "subject": "node node-1"}
ABSENT_STATE = {"interfaces": [{"name": "br-ex1", "type": "ovs-bridge", "state": "absent"}]}


POLICY_READ = response(live(POLICY, "uid-p", metadata={"name": POLICY["name"], "uid": "uid-p", "generation": 1}))


def revert_request(*receipts):
    request = removal_request(*receipts)
    request["program"]["steps"].append({"kind": "create", "create": dict(POLICY, body={})})
    request["program"]["reverts"] = [{"object": dict(POLICY), "path": "spec.desiredState", "value": ABSENT_STATE, "enacted": [ENACTED]}]
    return request


def enactment(generation, *conditions):
    return {"apiVersion": "nmstate.io/v1beta1", "kind": "NodeNetworkConfigurationEnactment",
            "metadata": {"name": ENACTED["name"], "uid": "uid-e"},
            "status": {"policyGeneration": generation, "conditions": [{"type": t, "status": s} for t, s in conditions]}}


def reverting(request, oc, clock=None):
    clock = clock or itertools.count().__next__

    def write(action, obj, extra):
        return {"delete": native.delete, "revert": native.revert}[action](dict(oc.base, object=obj, **extra))
    return Remover(request, oc.read, write, clock=clock, sleep=lambda seconds: None)


def test_a_policy_is_reverted_and_enacted_on_its_node_before_its_delete(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(enactment(1, ("Available", "True"))),
                               response(enactment(2, ("Available", "True"))),
                               response(NMSTATE), response({"kind": "Status"}), response()])
    result = reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert result["changed"] and result["state"]["postcondition"] and result["state"]["removed"] == [model.ref(POLICY)]
    calls = oc.calls()[1:]
    assert calls[0]["argv"][3:6] == ["patch", "NodeNetworkConfigurationPolicy.v1.nmstate.io", "bootwright-node-1"]
    assert calls[0]["argv"][6:7] == ["--type=json"]
    assert json.loads(calls[0]["argv"][8]) == [{"op": "test", "path": "/metadata/uid", "value": "uid-p"},
                                               {"op": "add", "path": "/spec/desiredState", "value": ABSENT_STATE}]
    assert calls[1]["argv"][3:5] == ["get", "NodeNetworkConfigurationEnactment.v1beta1.nmstate.io"]
    assert [call["argv"][3] for call in calls[3:]] == ["get", "delete", "get"]


def test_a_node_failing_the_revert_ends_unproved_naming_it_and_never_deletes(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(enactment(2, ("Failing", "True"), ("Available", "False")))])
    engine = reverting(revert_request(receipt(POLICY, "uid-p")), oc)
    with pytest.raises(Refused, match="^node node-1 did not take back NodeNetworkConfigurationPolicy//bootwright-node-1"):
        engine.remove()
    assert "delete" not in [call["argv"][3] for call in oc.calls()] and not engine.state["postcondition"]


def test_a_node_that_never_enacts_the_revert_ends_unproved_naming_it(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(enactment(1, ("Available", "True")))])
    with pytest.raises(Refused, match="deadline reached: node node-1 has not enacted"):
        reverting(revert_request(receipt(POLICY, "uid-p")), oc, clock=lambda: 200).remove()
    assert "delete" not in [call["argv"][3] for call in oc.calls()]


def test_an_absent_policy_is_neither_reverted_nor_deleted(tmp_path):
    gone = {"stderr": "Error from server (NotFound): nodenetworkconfigurationpolicies \"bootwright-node-1\" not found\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response()])
    result = reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert result["state"]["postcondition"] and not result["changed"] and [call["argv"][3] for call in oc.calls()] == ["get"]
    raced = tmp_path / "raced"
    raced.mkdir()
    oc = ScriptedOC(raced, [POLICY_READ, gone])
    result = reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert result["state"]["postcondition"] and not result["changed"] and [call["argv"][3] for call in oc.calls()] == ["get", "patch"]


def test_a_revert_of_a_policy_under_another_uid_refuses_without_a_delete(tmp_path):
    failed = {"stderr": "Error from server (UnprocessableEntity): the server rejected our request\n", "code": 1}
    oc = ScriptedOC(tmp_path, [response(live(POLICY, "uid-9"))])
    with pytest.raises(Refused, match="holds another uid"):
        reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert [call["argv"][3] for call in oc.calls()] == ["get"]
    raced = tmp_path / "raced"
    raced.mkdir()
    oc = ScriptedOC(raced, [POLICY_READ, failed, response(live(POLICY, "uid-9"))])
    with pytest.raises(Refused, match="holds another uid"):
        reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert [call["argv"][3] for call in oc.calls()] == ["get", "patch", "get"]


def reasoned(generation, *conditions):
    live = enactment(generation)
    live["status"]["conditions"] = [{"type": t, "status": s, "reason": r} for t, s, r in conditions]
    return live


def test_a_node_network_policy_without_a_revert_is_never_deleted(tmp_path):
    request = revert_request(receipt(POLICY, "uid-p"))
    request["program"]["reverts"] = []
    oc = ScriptedOC(tmp_path, [])
    with pytest.raises(Refused, match="^NodeNetworkConfigurationPolicy//bootwright-node-1 has no frozen revert"):
        reverting(request, oc).remove()
    assert oc.calls() == []


def test_a_failing_node_records_the_enactment_it_did_not_take_back(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(reasoned(2, ("Failing", "True", "FailedToConfigure"), ("Available", "False", "")))])
    engine = reverting(revert_request(receipt(POLICY, "uid-p")), oc)
    with pytest.raises(Refused, match="failure condition Failing [(]FailedToConfigure[)]$"):
        engine.remove()
    assert engine.state["unenacted"] == {"object": model.ref(POLICY), "enactment": model.ref(ENACTED), "subject": "node node-1",
                                         "reason": "failure condition Failing (FailedToConfigure)"}


def test_a_failure_condition_without_a_reason_names_only_its_type(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(enactment(2, ("Failing", "True")))])
    with pytest.raises(Refused, match="failure condition Failing$"):
        reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()


def test_an_aborted_enactment_ends_unproved_at_once_naming_its_node(tmp_path):
    request = revert_request(receipt(POLICY, "uid-p"))
    request["program"]["reverts"][0]["enacted"][0]["failOn"] = [{"type": "Failing", "status": "True"}, {"type": "Aborted", "status": "True"}]
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(reasoned(2, ("Aborted", "True", "MaxUnavailableLimitReached")))])
    with pytest.raises(Refused, match="^node node-1 did not take back .*failure condition Aborted"):
        reverting(request, oc, clock=lambda: 0).remove()
    assert "delete" not in [call["argv"][3] for call in oc.calls()]


def test_a_repeated_removal_reads_the_enactment_again_and_proceeds_once_it_enacts(tmp_path):
    oc = ScriptedOC(tmp_path, [POLICY_READ, {"stdout": "2"}, response(reasoned(2, ("Failing", "False", ""), ("Available", "True", "SuccessfullyConfigured"))),
                               response(NMSTATE), response({"kind": "Status"}), response()])
    result = reverting(revert_request(receipt(POLICY, "uid-p")), oc).remove()
    assert result["state"]["postcondition"] and "unenacted" not in result["state"]


def test_a_revert_path_outside_the_spec_is_refused_before_any_process(tmp_path):
    oc = ScriptedOC(tmp_path, [])
    with pytest.raises(ValueError):
        native.revert(dict(oc.base, object=POLICY, uid="uid-p", path="metadata.annotations", value={}))
    assert oc.calls() == []


RETRIGGER = {"path": "spec.maxUnavailable", "values": [1, "100%"]}
UNMATCHED = {"type": "Ignored", "status": "True", "reason": "NoMatchingNode"}


class Nmstate:
    """kubernetes-nmstate as its handler reconciles: a policy is applied again, and its conditions recomputed, only when its generation moves."""

    def __init__(self, healthy):
        self.healthy, self.node, self.present, self.conditions, self.reconcile = healthy, True, True, [], True
        self.spec, self.generation, self.enacted, self.writes = {"desiredState": {"interfaces": []}}, 1, (1, "Available"), []

    def read(self, obj, fields):
        if obj["kind"] == POLICY["kind"]:
            if not self.present:
                return {"answered": True, "object": None}
            live = {"metadata": {"name": POLICY["name"], "uid": "uid-p", "generation": self.generation}, "spec": dict(self.spec),
                    "status": {"conditions": list(self.conditions)}}
            return {"answered": True, "object": live}
        generation, condition = self.enacted
        return {"answered": True, "object": enactment(generation, (condition, "True")) if self.node else None}

    def recomputed(self):
        if not self.node:
            return [{"type": "Ignored", "status": "True", "reason": "NoMatchingNode"}]
        return [] if self.healthy else [{"type": "Degraded", "status": "True", "reason": "FailedToConfigure"}]

    def write(self, action, obj, extra):
        self.writes.append((action, extra.get("path"), extra.get("value")))
        if action == "delete":
            self.present = False
            return {"accepted": True}
        member = extra["path"].split(".", 1)[1]
        if self.spec.get(member) != extra["value"]:
            self.spec[member], self.generation = extra["value"], self.generation + 1
            if self.reconcile:
                self.conditions = self.recomputed()
            if self.node:
                self.enacted = (self.generation, "Available" if self.healthy else "Failing")
        return {"accepted": True, "generation": self.generation}


def retriggered_request():
    request = revert_request(receipt(POLICY, "uid-p"))
    request["program"]["reverts"][0]["retrigger"] = dict(RETRIGGER)
    request["program"]["reverts"][0]["enacted"][0]["unmatched"] = dict(UNMATCHED)
    return request


def nmstate_remover(request, cluster, clock=None):
    return Remover(request, cluster.read, cluster.write, clock=clock or itertools.count().__next__, sleep=lambda seconds: None)


def test_a_repeated_removal_has_nmstate_apply_a_rolled_back_revert_again_once_the_node_is_corrected():
    cluster = Nmstate(healthy=False)
    with pytest.raises(Refused, match="failure condition Failing$"):
        nmstate_remover(retriggered_request(), cluster).remove()
    assert [write[0] for write in cluster.writes] == ["revert"] and cluster.enacted == (2, "Failing")
    cluster.healthy, cluster.writes = True, []
    result = nmstate_remover(retriggered_request(), cluster).remove()
    assert result["state"]["postcondition"] and result["state"]["retriggered"] == [model.ref(POLICY)] and not cluster.present
    assert cluster.writes == [("revert", "spec.desiredState", ABSENT_STATE), ("revert", "spec.maxUnavailable", 1), ("delete", None, None)]


def test_a_revert_failing_again_after_its_retrigger_stops_without_a_second_one():
    cluster = Nmstate(healthy=False)
    with pytest.raises(Refused):
        nmstate_remover(retriggered_request(), cluster).remove()
    cluster.spec["maxUnavailable"], cluster.writes = 1, []
    engine = nmstate_remover(retriggered_request(), cluster)
    with pytest.raises(Refused, match="did not take back .*failure condition Failing$"):
        engine.remove()
    assert cluster.writes == [("revert", "spec.desiredState", ABSENT_STATE), ("revert", "spec.maxUnavailable", "100%")]
    assert engine.state["retriggered"] == [model.ref(POLICY)] and engine.state["unenacted"]["subject"] == "node node-1"


def test_a_node_gone_from_the_cluster_ends_the_removal_naming_it_without_a_delete():
    cluster = Nmstate(healthy=True)
    cluster.node = False
    engine = nmstate_remover(retriggered_request(), cluster)
    with pytest.raises(Refused, match="^node node-1 no longer matches NodeNetworkConfigurationPolicy//bootwright-node-1: "
                                      "failure condition Ignored [(]NoMatchingNode[)]$"):
        engine.remove()
    assert engine.state["unenacted"] == {"object": model.ref(POLICY), "enactment": model.ref(ENACTED), "subject": "node node-1",
                                         "reason": "failure condition Ignored (NoMatchingNode)", "unmatched": True}
    assert "delete" not in [write[0] for write in cluster.writes] and "retriggered" not in engine.state


def test_a_node_removed_after_a_failed_revert_is_found_unmatched_once_the_retrigger_has_nmstate_recompute_the_conditions():
    cluster = Nmstate(healthy=False)
    with pytest.raises(Refused, match="failure condition Failing$"):
        nmstate_remover(retriggered_request(), cluster).remove()
    cluster.node, cluster.writes = False, []
    assert cluster.conditions == [{"type": "Degraded", "status": "True", "reason": "FailedToConfigure"}]
    engine = nmstate_remover(retriggered_request(), cluster)
    with pytest.raises(Refused, match="^node node-1 no longer matches .*failure condition Ignored [(]NoMatchingNode[)]$"):
        engine.remove()
    assert cluster.writes == [("revert", "spec.desiredState", ABSENT_STATE), ("revert", "spec.maxUnavailable", 1)]
    assert engine.state["retriggered"] == [model.ref(POLICY)] and engine.state["unenacted"]["unmatched"] is True
    assert "delete" not in [write[0] for write in cluster.writes]


def test_a_node_removed_after_a_failed_revert_retriggers_only_once_and_waits_out_a_policy_that_never_recomputes():
    cluster = Nmstate(healthy=False)
    with pytest.raises(Refused):
        nmstate_remover(retriggered_request(), cluster).remove()
    cluster.node, cluster.writes = False, []
    cluster.reconcile = False
    engine = nmstate_remover(retriggered_request(), cluster, clock=itertools.count(0, 40).__next__)
    with pytest.raises(Refused, match="deadline reached: node node-1 has not enacted"):
        engine.remove()
    assert cluster.writes == [("revert", "spec.desiredState", ABSENT_STATE), ("revert", "spec.maxUnavailable", 1)]


def test_an_absent_enactment_of_a_policy_still_matching_its_node_waits_out_the_budget():
    cluster = Nmstate(healthy=True)
    cluster.node = False
    request = retriggered_request()
    del request["program"]["reverts"][0]["enacted"][0]["unmatched"]
    with pytest.raises(Refused, match="deadline reached: node node-1 has not enacted"):
        nmstate_remover(request, cluster).remove()
