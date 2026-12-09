"""Every closed cause a KubeVirt provider proof failure names, each produced by the check that owns it."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.action import substrate_kubevirt_api as api_action
from ansible_collections.bootwright.core.plugins.action import substrate_kubevirt_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_machine as arm
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_api import Refused, Unanswered
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_causes import HOST_CAUSES, failure
from ansible_collections.bootwright.core.tests.unit.plugins.action.test_kubevirt_proof import (
    CUDN, DERIVED, NAD, NODES, PROFILE, DenyingAPI, ProofAPI, config, derived_host, node, run)
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils.test_kubevirt_machine import proved_host

CDI = "/apis/cdi.kubevirt.io/v1beta1/cdiconfigs/config"
INGRESS = "/api/v1/namespaces/openshift-config-managed/configmaps/default-ingress-cert"
CLASSES = "/apis/storage.k8s.io/v1/storageclasses"
REVIEW = "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"
ACCESS = [{"group": "kubevirt.io", "resource": "virtualmachines", "verb": "create"}]


def without(*paths):
    api = proved_host()
    for path in paths:
        del api.objects[path]
    return run(api)[0]


def answering(path, status, **extra):
    api = ProofAPI(proved_host())
    api.answers[path] = status
    return run(api, **extra)[0]


def put(path, body, **extra):
    api = proved_host()
    api.put(path, body)
    return run(api, **extra)[0]


def silent(path):
    api = proved_host()
    api.unanswered.add(path)
    return run(api)[0]


def unbounded():
    api = ProofAPI(proved_host())
    api.pages = [[node("a")], None]
    return run(api)[0]


def derived(path=None, body=None, remove=None, **members):
    api = derived_host(**members)
    if path:
        api.put(path, body)
    if remove:
        del api.objects[remove]
    return run(api, networks=[DERIVED])[0]


def bridge(members):
    api = proved_host()
    api.put(NAD + "guest-l2", members)
    return run(api)[0]


def ambiguous():
    marked = {"metadata": {"name": "x", "annotations": {arm.DEFAULT_VIRT: "true"}}}
    return put(CLASSES, {"items": [marked, dict(marked, metadata={"name": "y", "annotations": {arm.DEFAULT_VIRT: "true"}})]})


SCENARIOS = {
    "read-unanswered": (lambda: silent(CDI), "/apis/cdi.kubevirt.io/v1beta1/cdiconfigs/config"),
    "read-refused": (lambda: answering(CDI, 400), "HTTP 400 " + CDI),
    "credential-refused": (lambda: answering(CDI, 401), "HTTP 401 " + CDI),
    "not-kubernetes": (lambda: put("/version", {"build": 1}), ""),
    "virtualization-absent": (lambda: without("/apis/subresources.kubevirt.io/v1/version"), ""),
    "cluster-identity-absent": (lambda: without("/api/v1/namespaces/kube-system"), ""),
    "namespace-absent": (lambda: without("/api/v1/namespaces/guests"), "guests"),
    "cdi-config-absent": (lambda: without(CDI), ""),
    "upload-proxy-unpublished": (lambda: put(CDI, {"status": {}}), ""),
    "ingress-ca-unpublished": (lambda: put(INGRESS, {"data": {}}), ""),
    "storage-classes-absent": (lambda: without(CLASSES), ""),
    "default-class-ambiguous": (ambiguous, "x, y"),
    "default-class-absent": (lambda: put(CLASSES, {"items": [{"metadata": {"name": "x"}}]}), ""),
    "storage-profile-absent": (lambda: without(PROFILE), "virt"),
    "claim-sets-absent": (lambda: put(PROFILE, {"status": {}}), "virt"),
    "root-class-not-rwx": (lambda: put(PROFILE, {"status": {"claimPropertySets": [{"accessModes": ["ReadWriteOnce"]}]}}), "virt"),
    "nodes-absent": (lambda: without(NODES), ""),
    "nodes-unbounded": (unbounded, ""),
    "nodes-unschedulable": (lambda: put(NODES, {"items": [node("a", kvm="0")], "metadata": {}}), ""),
    "permission-unread": (lambda: answering(REVIEW, 400, access=ACCESS), "create virtualmachines HTTP 400"),
    "permission-denied": (lambda: run(DenyingAPI(proved_host(), ("virtualmachines", "create")), access=ACCESS)[0], "create virtualmachines in guests"),
    "attachment-absent": (lambda: without(NAD + "guest-l2"), "lab-guests guests/guest-l2"),
    "attachment-config-invalid": (lambda: bridge({"spec": {"config": "[1]"}}), "lab-guests guests/guest-l2"),
    "attachment-not-localnet": (lambda: derived(topology="layer2"), "storage guests/storage-net type ovn-k8s-cni-overlay"),
    "attachment-ipam-enabled": (lambda: derived(subnets="10.0.0.0/24"), "storage guests/storage-net type ovn-k8s-cni-overlay"),
    "attachment-not-bridge": (lambda: bridge(config(type="macvlan")), "lab-guests guests/guest-l2 type macvlan"),
    "network-unread": (lambda: unread_network(), "storage storage-net"),
    "network-absent": (lambda: derived(remove=CUDN), "storage storage-net"),
    "network-not-created": (lambda: derived(CUDN, {"status": {"conditions": [{"type": "NetworkCreated", "status": "False"}]}}), "storage storage-net False"),
}


def unread_network():
    api = derived_host()
    api.unanswered.add(CUDN)
    return run(api, networks=[DERIVED])[0]


@pytest.mark.parametrize("cause", sorted(SCENARIOS))
def test_each_failure_names_its_cause_and_a_bounded_detail(cause):
    scenario, detail = SCENARIOS[cause]
    found = {entry["cause"]: entry["detail"] for entry in scenario()["failures"]}
    assert found.get(cause) == detail
    for entry in scenario()["failures"]:
        assert set(entry) == {"cause", "detail"} and entry["cause"] in HOST_CAUSES


def test_every_cause_the_proof_can_name_has_a_scenario_and_a_published_form():
    assert set(SCENARIOS) | {"template-snapshot-unproved"} == set(HOST_CAUSES)
    assert len(HOST_CAUSES) == len(set(HOST_CAUSES))
    for cause in HOST_CAUSES:
        published, unmet = protocol.completion({"subject": "host", "digest": "a" * 64, "observation": {"failures": [failure(cause, "x")]}})
        assert published["failures"] == [{"cause": cause, "detail": "x"}] and unmet == "the KubeVirt provider was not proved: " + cause


def test_a_template_snapshot_that_cannot_be_proved_names_its_cause_and_where():
    assert api_action.snapshot_failure(Refused("the template snapshot was captured online"), "guests/golden") == {
        "cause": "template-snapshot-unproved", "detail": "guests/golden"}
    assert api_action.snapshot_failure(Unanswered(), "guests/golden")["cause"] == "read-unanswered"


def test_an_out_of_bound_detail_is_withheld_and_the_cause_stays():
    for hostile in ("\x1b[31m" * 4096, "x" * 161, "café", "line\nbreak"):
        entry = failure("read-refused", hostile)
        assert entry["cause"] == "read-refused" and entry["detail"] == "<withheld: %d bytes>" % len(hostile.encode())
    assert failure("read-refused", "x" * 160)["detail"] == "x" * 160


def test_the_protocol_refuses_an_unknown_cause_an_extra_member_and_a_sentence():
    for bad in ({"cause": "invented", "detail": ""}, {"cause": "read-refused", "detail": "", "extra": 1}, "the namespace guests does not exist"):
        with pytest.raises(ValueError):
            protocol.completion({"subject": "host", "digest": "a" * 64, "observation": {"failures": [bad]}})
    with pytest.raises(ValueError):
        failure("invented")
    published, unmet = protocol.completion({"subject": "host", "digest": "a" * 64, "observation": {
        "failures": [{"cause": "read-refused", "detail": "\x1b[31m" * 4096}]}})
    assert published["failures"] == [{"cause": "read-refused", "detail": "<withheld: 20480 bytes>"}] and "\x1b" not in unmet and "withheld" not in unmet
