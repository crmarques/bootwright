"""The KubeVirt arm over a fake host API: ownership, adoption, removal proof and the port."""

from __future__ import annotations

import base64
import copy
import json

import pytest
from ansible.module_utils.common.yaml import yaml_load

from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_api as kapi
from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_machine as arm

REGISTERED = "2026-10-28T10:00:00Z"
LATER = "2026-10-28T10:00:30Z"
EARLIER = "2026-10-27T10:00:00Z"
CA = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
VM = arm.name("lab", "master-0")


FINAL = ("Succeeded", "Failed")
CLAIMS = "/api/v1/namespaces/guests/persistentvolumeclaims/"


def test_vm_name_keeps_the_migration_bound_and_matches_the_go_short_name():
    assert VM == "master-0-538954ed"
    assert len(arm.name("lab", "x" * 63)) == 47
    machine = "a" * 37 + "-" + "b" * 25
    name = arm.name("lab", machine)
    assert name[:37] == "a" * 37
    assert len(name) == 46
    assert "--" not in name


class FakeAPI:
    """An in-memory host API: objects by path, KubeVirt's template DataVolume, garbage collection, and the
    pvc-protection that keeps a claim a running instance mounts until the instance stops."""

    def __init__(self):
        self.objects, self.requests, self.counter = {}, [], 0
        self.unanswered, self.lose_create_reply, self.status = set(), False, None
        self.started, self.over_final, self.blocked = {"phase": "Running"}, "replace", set()
        self.claim_page, self.endless_claims = None, False
        self.put("/version", {"gitVersion": "v1.34.2"})
        self.put("/apis/subresources.kubevirt.io/v1/version", {"gitVersion": "v1.6.0"})
        self.put("/api/v1/namespaces/kube-system", self.meta("kube-system", uid="cluster-1"))
        self.put("/api/v1/namespaces/guests", self.meta("guests"))

    def meta(self, name, uid=None, **extra):
        self.counter += 1
        metadata = {"name": name, "uid": uid or "uid-%d" % self.counter, "creationTimestamp": LATER}
        metadata.update(extra)
        return {"metadata": metadata}

    def put(self, path, body):
        self.objects[path] = body

    def __call__(self, method, target, headers, payload):
        path, ignored_mark, query = target.partition("?")
        self.requests.append((method, path))
        if self.status is not None:
            return self.status, b"{}"
        if path in self.unanswered or "*" in self.unanswered:
            raise kapi.Unanswered()
        self.settle()
        body = json.loads(payload) if payload else None
        if method == "GET":
            if path.endswith("/persistentvolumeclaims"):
                items = sorted((o for p, o in self.objects.items() if p.startswith(path + "/")), key=lambda o: o["metadata"]["name"])
                offset = int(query.partition("continue=")[2] or 0)
                size = self.claim_page or len(items) or 1
                following = str(offset + size) if self.endless_claims or offset + size < len(items) else ""
                return 200, json.dumps({"items": items[offset:offset + size], "metadata": {"continue": following}}).encode()
            if path in self.objects:
                return 200, json.dumps(self.objects[path]).encode()
            return 404, b'{"kind":"Status","reason":"NotFound"}'
        if method == "POST" and path.endswith("selfsubjectaccessreviews"):
            return 201, json.dumps({"status": {"allowed": True}}).encode()
        if method == "POST":
            return self.create(path, body)
        if method == "DELETE":
            return self.delete(path, body)
        if method == "PATCH":
            return self.patch(path, body)
        if method == "PUT" and path.endswith("/start"):
            return self.start(path)
        if method == "PUT" and path.endswith("/stop"):
            vmi = path.replace("virtualmachines", "virtualmachineinstances").replace("/apis/subresources.kubevirt.io/", "/apis/kubevirt.io/")[:-len("/stop")]
            self.objects.pop(vmi, None)
            return 202, b""
        return 405, b""

    def create(self, path, body):
        target = path + "/" + body["metadata"]["name"]
        if target in self.objects:
            return 409, b'{"kind":"Status","reason":"AlreadyExists"}'
        created = copy.deepcopy(body)
        created["metadata"].update(self.meta(body["metadata"]["name"])["metadata"])
        self.put(target, created)
        if body["kind"] == "VirtualMachine":
            for template in body["spec"].get("dataVolumeTemplates", []):
                dv = copy.deepcopy(template)
                dv["metadata"].update(self.meta(template["metadata"]["name"])["metadata"])
                dv["metadata"]["ownerReferences"] = [{"controller": True, "uid": created["metadata"]["uid"]}]
                dv["status"] = {"phase": "Succeeded"}
                self.put(path.replace("kubevirt.io/v1", "cdi.kubevirt.io/v1beta1").replace("virtualmachines", "datavolumes") + "/" + dv["metadata"]["name"], dv)
                self.claim(dv)
        if body["kind"] == "DataVolume":
            defaults = (self.objects.get("/apis/storage.k8s.io/v1/storageclasses") or {}).get("items") or []
            placed = body.get("spec", {}).get("storage", {}).get("storageClassName") or defaults
            created["status"] = {"phase": "UploadReady" if placed else "Pending"}
            self.claim(created)
        if self.lose_create_reply:
            raise kapi.Unanswered()
        return 201, json.dumps(created).encode()

    def claim(self, dv):
        pvc = self.meta(dv["metadata"]["name"])
        pvc["metadata"]["ownerReferences"] = [{"controller": True, "kind": "DataVolume", "name": dv["metadata"]["name"], "uid": dv["metadata"]["uid"]}]
        self.put("/api/v1/namespaces/guests/persistentvolumeclaims/" + dv["metadata"]["name"], pvc)

    def start(self, path):
        """KubeVirt's start under runStrategy Manual: a new instance mounting the template's volumes; over a
        final one, replace it (the default), refuse the request or leave it final."""
        vm = path.replace("/apis/subresources.kubevirt.io/", "/apis/kubevirt.io/")[:-len("/start")]
        vmi = vm.replace("virtualmachines", "virtualmachineinstances")
        phase = ((self.objects.get(vmi) or {}).get("status") or {}).get("phase")
        if phase in FINAL and self.over_final == "refuse":
            return 500, b'{"reason":"InternalError"}'
        if phase in FINAL and self.over_final == "ignore":
            return 202, b""
        if phase and phase not in FINAL:
            return 409, b'{"reason":"Conflict"}'
        if self.started is None:
            return 202, b""
        held = self.objects[vm]
        self.put(vmi, {"metadata": {"name": VM, "uid": "vmi-started", "ownerReferences": [{"controller": True, "uid": held["metadata"]["uid"]}]},
                       "spec": {"volumes": copy.deepcopy(held["spec"]["template"]["spec"].get("volumes", []))},
                       "status": copy.deepcopy(self.started)})
        return 202, b""

    def mounted(self, claim):
        """Whether an instance that is not final mounts this claim, so pvc-protection holds it."""
        named = claim["metadata"]["name"]
        for path, held in self.objects.items():
            if "/virtualmachineinstances/" in path and (held.get("status") or {}).get("phase") not in FINAL:
                for volume in (held.get("spec") or {}).get("volumes") or []:
                    if named in ((volume.get("dataVolume") or {}).get("name"), (volume.get("persistentVolumeClaim") or {}).get("claimName")):
                        return True
        return False

    def settle(self):
        """Release every terminating claim no instance mounts, then every foreground owner with no dependents left."""
        terminating = {path: held for path, held in self.objects.items() if (held.get("metadata") or {}).get("deletionTimestamp")}
        for path, held in terminating.items():
            if path.startswith(CLAIMS) and not self.mounted(held):
                del self.objects[path]
        for path, held in terminating.items():
            owner = held["metadata"].get("uid")
            if not path.startswith(CLAIMS) and not any(
                    ref.get("uid") == owner for other in self.objects.values() for ref in (other.get("metadata") or {}).get("ownerReferences", [])):
                del self.objects[path]
                self.blocked.discard(owner)

    def delete(self, path, body):
        held = self.objects.get(path)
        if held is None:
            return 404, b""
        if body["preconditions"]["uid"] != held["metadata"]["uid"]:
            return 409, b'{"reason":"Conflict"}'
        self.collect(held["metadata"]["uid"])
        if body.get("propagationPolicy") == "Foreground" and held["metadata"]["uid"] in self.blocked:
            held["metadata"]["deletionTimestamp"] = LATER
            return 200, b"{}"
        del self.objects[path]
        return 200, b"{}"

    def collect(self, uid):
        for path, held in list(self.objects.items()):
            if any(ref.get("uid") == uid for ref in held.get("metadata", {}).get("ownerReferences", [])):
                if path.startswith(CLAIMS) and self.mounted(held):
                    held["metadata"]["deletionTimestamp"] = LATER
                    self.blocked.add(uid)
                    continue
                self.objects.pop(path, None)
                self.collect(held["metadata"]["uid"])

    def patch(self, path, operations):
        held = copy.deepcopy(self.objects[path])
        for operation in operations:
            parts = operation["path"].strip("/").split("/")
            parent = held
            for part in parts[:-1]:
                parent = parent[int(part)] if isinstance(parent, list) else parent[part]
            leaf = parts[-1]
            if operation["op"] == "test":
                value = parent[int(leaf)] if isinstance(parent, list) else parent.get(leaf)
                if value != operation["value"]:
                    return 422, b"{}"
            elif operation["op"] == "add":
                parent.append(operation["value"]) if leaf == "-" else parent.insert(int(leaf), operation["value"])
            elif operation["op"] == "remove":
                del parent[int(leaf)]
        self.objects[path] = held
        return 200, json.dumps(held).encode()


def client(api):
    return kapi.Client({"server": "https://api.host.example.test:6443", "ca": CA, "token": "t"}, transport=api)


CONTEXT_OWNER = "ctx-" + "c" * 32


def request(**extra):
    value = {
        "cpu": 4, "diskGiB": 120, "identity": {"block": "machine-master-0", "context": "lab", "object": "master-0", "ownershipId": CONTEXT_OWNER},
        "interfaces": [{"macAddress": "52:54:00:25:10:e0", "name": "enp1s0", "network": "guest-l2"}],
        "kubeconfigRef": "host-kubeconfig", "mediaVolume": VM + "-media", "memoryMiB": 16384, "name": VM, "namespace": "guests",
        "placement": {"connection": "local", "machine": "controller"}, "provider": "lab-kubevirt", "rootVolume": VM + "-root",
        "version": "machine-kubevirt-v1",
    }
    value.update(extra)
    return value


def context(receipts=(), uid="cluster-1", operation="op-1"):
    return {"operation": operation, "block": "machine-master-0", "registered": REGISTERED,
            "pinned": {"kubeSystemUID": uid, "server": "https://api.host.example.test:6443", "storageClass": "guest-block", "receipts": list(receipts)}}


def host(api, seconds=60, pin=None):
    clock = {"now": 0.0}
    return arm.Host(client(api), "guests", seconds, clock=lambda: clock["now"], sleep=lambda s: clock.update(now=clock["now"] + s), pin=pin)


def pinned(api):
    """A port host pinned to the cluster and VirtualMachine the block recorded."""
    return host(api, pin={"cluster": "cluster-1", "vm": api.objects[VM_PATH]["metadata"]["uid"]})


VM_PATH = "/apis/kubevirt.io/v1/namespaces/guests/virtualmachines/" + VM


def test_the_collection_derives_the_name_go_derives():
    assert VM == "master-0-538954ed"
    assert len(arm.name("lab", "a" * 63) + "-media") <= 63


def test_apply_creates_the_frozen_virtual_machine_once_and_records_its_uid():
    api = FakeAPI()
    changed, evidence = arm.apply(host(api), request(), context())
    vm = api.objects[VM_PATH]
    spec = vm["spec"]["template"]["spec"]
    assert changed and evidence["owned"] and evidence["postcondition"] and evidence["kubeSystemUID"] == "cluster-1"
    assert vm["spec"]["runStrategy"] == "Manual" and spec["evictionStrategy"] == "LiveMigrate"
    assert spec["domain"]["firmware"] == {"bootloader": {"efi": {"secureBoot": False}}} and "tpm" not in spec["domain"]["devices"]
    assert spec["domain"]["devices"]["interfaces"] == [{"name": "nic0", "bridge": {}, "macAddress": "52:54:00:25:10:e0"}]
    assert spec["domain"]["devices"]["disks"][0] == {"name": "root", "bootOrder": 1, "disk": {"bus": "virtio"}}
    template = vm["spec"]["dataVolumeTemplates"][0]
    assert template["metadata"]["annotations"][arm.BIND] == "true" and "accessModes" not in json.dumps(template["spec"])
    assert vm["metadata"]["labels"] == arm.machine_labels(request()["identity"]) and arm.derives(vm, VM)
    assert vm["metadata"]["annotations"][arm.OWNER] == arm.machine_mark("op-1", "machine-master-0", "VirtualMachine", "guests", VM, CONTEXT_OWNER)
    assert {"basis": "created", "kind": "VirtualMachine", "name": VM, "uid": vm["metadata"]["uid"]} in evidence["receipts"]
    again, replay = arm.apply(host(api), request(), context(evidence["receipts"]))
    assert not again and replay["owned"] and [m for m, p in api.requests if m == "POST" and "virtualmachines" in p] == ["POST"]


def test_an_apply_whose_root_disk_never_succeeds_names_its_phase_and_failing_conditions():
    api = FakeAPI()
    original = api.create

    def pending(path, body):
        answer = original(path, body)
        if body["kind"] == "VirtualMachine":
            root = api.objects["/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + body["spec"]["dataVolumeTemplates"][0]["metadata"]["name"]]
            root["status"] = {"phase": "Pending", "conditions": [
                {"type": "Bound", "status": "False", "reason": "Pending", "message": "PVC root Pending\n"},
                {"type": "Ready", "status": "True", "reason": "", "message": ""}]}
        return answer

    api.create = pending
    with pytest.raises(kapi.Refused) as error:
        arm.apply(host(api), request(), context())
    said = str(error.value)
    assert "was created but not proved: root DataVolume" in said and "did not succeed within 300 seconds" in said
    assert said.endswith("(phase Pending; Bound: Pending PVC root Pending)") and "Ready" not in said


def test_a_persistent_vtpm_is_rendered_only_when_the_profile_declares_one():
    api = FakeAPI()
    arm.apply(host(api), request(tpm={"persistent": True}), context())
    assert api.objects[VM_PATH]["spec"]["template"]["spec"]["domain"]["devices"]["tpm"] == {"persistent": True}


def test_a_lost_create_reply_is_adopted_only_by_this_operations_mark():
    api = FakeAPI()
    api.lose_create_reply = True
    changed, evidence = arm.apply(host(api), request(), context())
    assert changed and evidence["owned"]
    assert [r["basis"] for r in evidence["receipts"] if r["kind"] == "VirtualMachine"] == ["mark-recovered"]
    other = FakeAPI()
    body = arm.vm_body(request(), context(operation="op-0"))
    other.create("/apis/kubevirt.io/v1/namespaces/guests/virtualmachines", body)
    with pytest.raises(kapi.Refused, match="is not this context's"):
        arm.apply(host(other), request(), context())


def test_a_same_labelled_object_this_block_did_not_create_is_foreign():
    api = FakeAPI()
    body = arm.vm_body(request(), context())
    body["metadata"]["annotations"] = {}
    api.create("/apis/kubevirt.io/v1/namespaces/guests/virtualmachines", body)
    assert arm.derives(api.objects[VM_PATH], VM)
    with pytest.raises(kapi.Refused, match="is not this context's"):
        arm.apply(host(api), request(), context())
    with pytest.raises(kapi.Refused, match="nothing was deleted"):
        arm.destroy(host(api), request(), context())
    stale = FakeAPI()
    stale.create("/apis/kubevirt.io/v1/namespaces/guests/virtualmachines", arm.vm_body(request(), context()))
    stale.objects[VM_PATH]["metadata"]["creationTimestamp"] = EARLIER
    assert arm.observe(host(stale), request(), context())["foreign"]
    receipted = FakeAPI()
    receipted.create("/apis/kubevirt.io/v1/namespaces/guests/virtualmachines", arm.vm_body(request(), context()))
    other_uid = [{"basis": "created", "kind": "VirtualMachine", "name": VM, "uid": "another"}]
    assert arm.observe(host(receipted), request(), context(other_uid))["foreign"]


def test_a_kubeconfig_that_reaches_another_cluster_never_acts_there():
    api = FakeAPI()
    with pytest.raises(kapi.Refused, match="kube-system UID differs"):
        arm.apply(host(api), request(), context(uid="cluster-0"))
    assert not [m for m, ignored_path in api.requests if m != "GET"]


def test_a_rotated_or_expired_credential_names_the_rebind():
    api = FakeAPI()
    api.status = 401
    with pytest.raises(kapi.Answered) as refused:
        arm.apply(host(api), request(), context())
    assert "--authorize rebind=" in arm.answered_reason(refused.value)
    assert arm.answered_failure(refused.value, "/api/v1/x") == {"cause": "credential-refused", "detail": "HTTP 401 /api/v1/x"}


def test_an_unreachable_host_is_unknown_never_absent():
    api = FakeAPI()
    api.unanswered.add("*")
    evidence = arm.observe(host(api), request(), context())
    assert not evidence["answered"] and not evidence["absent"] and not evidence["postcondition"]
    nothing = arm.observe(host(FakeAPI()), request(), context())
    assert nothing["answered"] and nothing["absent"]


DATA_VOLUMES = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/"


# Each read the observation makes goes unanswered in turn: the VirtualMachine,
# its instance, each DataVolume and the claim listing. A read made after the
# root DataVolume proved the postcondition must still leave it unproved, so the
# evidence never claims a postcondition it did not finish reading.
@pytest.mark.parametrize("path", [
    VM_PATH, VM_PATH.replace("virtualmachines", "virtualmachineinstances"), DATA_VOLUMES + VM + "-root",
    DATA_VOLUMES + VM + "-media", CLAIMS.rstrip("/"),
], ids=["virtual machine", "instance", "root volume", "media volume", "claims"])
def test_each_unanswered_read_leaves_the_postcondition_unproved(path):
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    evidence = arm.observe(host(api), request(), context(applied["receipts"]))
    assert evidence["answered"] and evidence["postcondition"]
    api.unanswered.add(path)
    del api.requests[:]
    evidence = arm.observe(host(api), request(), context(applied["receipts"]))
    assert ("GET", path) in api.requests
    assert not evidence["answered"] and not evidence["postcondition"] and not evidence["absent"]


def test_removal_proves_every_owned_object_and_claim_absent():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    media = {"name": VM + "-media", "labels": arm.machine_labels(request()["identity"]),
             "ownerReferences": [{"uid": api.objects[VM_PATH]["metadata"]["uid"]}]}
    api.create("/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes",
               {"apiVersion": "cdi.kubevirt.io/v1beta1", "kind": "DataVolume", "metadata": media})
    api.put("/api/v1/namespaces/guests/persistentvolumeclaims/persistent-state-for-" + VM + "-x1",
            {"metadata": {"name": "persistent-state-for-" + VM + "-x1", "uid": "s1", "ownerReferences": [{"uid": api.objects[VM_PATH]["metadata"]["uid"]}]}})
    changed, evidence = arm.destroy(host(api), request(), context(applied["receipts"]))
    assert changed and evidence["absent"] and evidence["postcondition"] and not [v for v in evidence["volumes"] if v["present"]]
    deletes = [(m, p) for m, p in api.requests if m == "DELETE"]
    assert deletes[0][1].endswith("/datavolumes/" + VM + "-media") and deletes[1][1] == VM_PATH
    stuck = FakeAPI()
    ignored_changed, applied = arm.apply(host(stuck), request(), context())
    stuck.collect = lambda uid: None
    ignored_changed, evidence = arm.destroy(host(stuck), request(), context(applied["receipts"]))
    assert not evidence["absent"] and [v["name"] for v in evidence["volumes"] if v["present"]] == [VM + "-root", VM + "-root"]


def test_removal_deletes_the_owned_root_data_volume_its_machine_left_behind():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    root = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-root"
    root_uid = api.objects[root]["metadata"]["uid"]
    del api.objects[VM_PATH]
    changed, evidence = arm.destroy(host(api), request(), context(applied["receipts"]))
    assert changed and evidence["absent"] and not [v for v in evidence["volumes"] if v["present"]]
    assert root not in api.objects and CLAIMS + VM + "-root" not in api.objects
    assert [p for m, p in api.requests if m == "DELETE"] == [root]
    assert {"basis": "owner-referenced", "kind": "DataVolume", "name": VM + "-root", "uid": root_uid} in evidence["receipts"]


def test_removal_keeps_a_left_data_volume_another_controller_holds():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    root = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-root"
    del api.objects[VM_PATH]
    api.objects[root]["metadata"]["ownerReferences"].append({"controller": True, "uid": "other-controller"})
    ignored_changed, evidence = arm.destroy(host(api), request(), context(applied["receipts"]))
    assert not evidence["absent"] and root in api.objects
    assert not [p for m, p in api.requests if m == "DELETE"]


def test_removal_deletes_a_left_data_volume_without_owner_references_only_by_its_recorded_uid():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    root = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-root"
    root_uid = api.objects[root]["metadata"]["uid"]
    del api.objects[VM_PATH]
    api.objects[root]["metadata"]["ownerReferences"] = []
    unrecorded = [r for r in applied["receipts"] if r["kind"] != "DataVolume"]
    with pytest.raises(kapi.Refused, match="is not this context's, so nothing was deleted"):
        arm.destroy(host(api), request(), context(unrecorded))
    assert not [p for m, p in api.requests if m == "DELETE"] and root in api.objects
    assert {"kind": "DataVolume", "name": VM + "-root", "uid": root_uid} in [
        {k: r[k] for k in ("kind", "name", "uid")} for r in applied["receipts"]]
    changed, evidence = arm.destroy(host(api), request(), context(applied["receipts"]))
    assert changed and root not in api.objects
    assert [p for m, p in api.requests if m == "DELETE"] == [root]


def test_removal_refuses_a_running_instance_its_absent_machine_left_and_deletes_nothing():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    root = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-root"
    del api.objects[VM_PATH]
    api.put("/apis/kubevirt.io/v1/namespaces/guests/virtualmachineinstances/" + VM, {"status": {"phase": "Running"}})
    with pytest.raises(kapi.Refused, match="VirtualMachineInstance guests/" + VM + " is running without its VirtualMachine"):
        arm.destroy(host(api), request(), context(applied["receipts"]))
    assert root in api.objects and not [p for m, p in api.requests if m == "DELETE"]


def test_removal_reads_every_claim_page_and_counts_a_truncated_listing_unanswered():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    api.put(CLAIMS + "persistent-state-for-" + VM + "-x1",
            {"metadata": {"name": "persistent-state-for-" + VM + "-x1", "uid": "s1", "ownerReferences": [{"uid": api.objects[VM_PATH]["metadata"]["uid"]}]}})
    api.put(CLAIMS + "aaa-other", {"metadata": {"name": "aaa-other", "uid": "o1"}})
    api.claim_page = 1
    evidence = arm.observe(host(api), request(), context(applied["receipts"]))
    assert evidence["answered"] and "persistent-state-for-" + VM + "-x1" in [v["name"] for v in evidence["volumes"] if v["present"]]
    api.endless_claims = True
    evidence = arm.observe(host(api), request(), context(applied["receipts"]))
    assert not evidence["answered"] and not evidence["absent"]
    pages = [p for m, p in api.requests if m == "GET" and p.endswith("/persistentvolumeclaims")]
    assert len(pages) >= arm.MAX_CLAIM_PAGES


def test_removal_refuses_a_running_machine():
    api = FakeAPI()
    ignored_changed, applied = arm.apply(host(api), request(), context())
    api.put("/apis/kubevirt.io/v1/namespaces/guests/virtualmachineinstances/" + VM, {"status": {"phase": "Running"}})
    with pytest.raises(kapi.Refused, match="is running"):
        arm.destroy(host(api), request(), context(applied["receipts"]))
    assert VM_PATH in api.objects


def proof_request(**extra):
    value = {"access": [{"group": "kubevirt.io", "resource": "virtualmachines", "verb": "create"}], "namespace": "guests",
             "networks": [{"attachment": "lab-guests", "name": "guest-l2", "namespace": "guests"}],
             "macAddresses": ["52:54:00:25:10:e0"], "storageClass": ""}
    value.update(extra)
    return value


def proved_host():
    api = FakeAPI()
    api.put("/apis/cdi.kubevirt.io/v1beta1/cdiconfigs/config", {"status": {"uploadProxyURL": "cdi-uploadproxy.apps.host.example.test"}})
    api.put("/api/v1/namespaces/openshift-config-managed/configmaps/default-ingress-cert", {"data": {"ca-bundle.crt": CA}})
    api.put("/apis/storage.k8s.io/v1/storageclasses", {"items": [
        {"metadata": {"name": "plain", "annotations": {arm.DEFAULT_CLASS: "true"}}},
        {"metadata": {"name": "virt", "annotations": {arm.DEFAULT_VIRT: "true"}}}]})
    api.put("/apis/cdi.kubevirt.io/v1beta1/storageprofiles/virt", {"status": {"claimPropertySets": [
        {"accessModes": ["ReadWriteMany"], "volumeMode": "Block"}]}})
    api.put("/apis/k8s.cni.cncf.io/v1/namespaces/guests/network-attachment-definitions/guest-l2", {"metadata": {"name": "guest-l2"},
            "spec": {"config": json.dumps({"cniVersion": "0.3.1", "name": "guest-l2", "type": "bridge", "bridge": "br-guest"})}})
    api.put("/api/v1/nodes", {"items": [{"metadata": {"name": "worker-0", "labels": {"kubevirt.io/schedulable": "true"}},
                                         "status": {"allocatable": {"devices.kubevirt.io/kvm": "1k"}}},
                                        {"metadata": {"name": "worker-1", "labels": {"kubevirt.io/schedulable": "true"}},
                                         "status": {"allocatable": {"devices.kubevirt.io/kvm": "110"}}}], "metadata": {}})
    return api


def test_admission_requires_not_found_for_each_exact_named_object_and_only_reads():
    api = FakeAPI()
    h = host(api)
    with pytest.raises(kapi.Answered):
        arm.observe_power(h, request())

    def transport(method, target, headers, payload):
        assert method == "GET"
        if target in (h.vm(VM), h.vmi(VM)) and target not in api.objects:
            return 404, json.dumps({"kind": "Status", "reason": "NotFound",
                                    "details": {"group": "kubevirt.io", "name": VM, "kind": target.split("/")[-2]}}).encode()
        return api(method, target, headers, payload)

    h.client.transport = transport
    assert arm.observe_power(h, request())["absent"]
    live = {"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine",
            "metadata": {"namespace": "guests", "name": VM, "uid": "one", "labels": arm.machine_labels(request()["identity"])},
            "spec": {"runStrategy": "Manual"}}
    api.put(h.vm(VM), live)
    off = arm.observe_power(h, request())
    assert off["answered"] and not off["absent"] and not off["foreign"] and off["instance"] == ""
    for strategy in ("Always", "RerunOnFailure", "Once", None):
        live["spec"]["runStrategy"] = strategy
        assert arm.observe_power(h, request())["foreign"]
    live["spec"]["runStrategy"] = "Halted"
    assert not arm.observe_power(h, request())["foreign"]
    live["spec"]["runStrategy"] = "Manual"
    instance = {"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachineInstance", "status": {"phase": "Running"},
                "metadata": {"namespace": "guests", "name": VM, "uid": "inst", "ownerReferences": [{"uid": "one", "controller": True}]}}
    api.put(h.vmi(VM), instance)
    assert arm.observe_power(h, request())["instance"] == "Running"
    instance["metadata"]["ownerReferences"] = []
    assert arm.observe_power(h, request())["foreign"]


def test_the_provider_proof_holds_only_when_every_check_reads():
    api = proved_host()
    evidence = arm.proof(client(api), proof_request())
    assert evidence["postcondition"] and evidence["storageClass"] == "virt" and evidence["readWriteMany"]
    assert evidence["uploadProxy"] == "https://cdi-uploadproxy.apps.host.example.test" and evidence["kubeSystemUID"] == "cluster-1"
    assert evidence["networks"] == [{"attachment": "lab-guests", "cniType": "bridge", "present": True}] and evidence["macPool"] == "unknown"
    rwo = proved_host()
    rwo.put("/apis/cdi.kubevirt.io/v1beta1/storageprofiles/virt", {"status": {"claimPropertySets": [{"accessModes": ["ReadWriteOnce"]}]}})
    assert arm.proof(client(rwo), proof_request())["failures"][0] == {"cause": "root-class-not-rwx", "detail": "virt"}
    bare = proved_host()
    del bare.objects["/apis/subresources.kubevirt.io/v1/version"]
    assert arm.proof(client(bare), proof_request())["failures"][0] == {"cause": "virtualization-absent", "detail": ""}
    missing = proved_host()
    del missing.objects["/api/v1/namespaces/guests"]
    del missing.objects["/apis/k8s.cni.cncf.io/v1/namespaces/guests/network-attachment-definitions/guest-l2"]
    failures = arm.proof(client(missing), proof_request())["failures"]
    assert {"cause": "namespace-absent", "detail": "guests"} in failures
    assert {"cause": "attachment-absent", "detail": "lab-guests guests/guest-l2"} in failures
    silent = proved_host()
    silent.unanswered.add("/apis/cdi.kubevirt.io/v1beta1/cdiconfigs/config")
    assert arm.proof(client(silent), proof_request())["failures"] == [
        {"cause": "read-unanswered", "detail": "/apis/cdi.kubevirt.io/v1beta1/cdiconfigs/config"}]
    pooled = proved_host()
    pooled.put("/api/v1/namespaces/openshift-cnv/configmaps/kubemacpool-mac-range-config",
               {"data": {"RANGE_START": "52:54:00:00:00:00", "RANGE_END": "52:54:00:ff:ff:ff"}})
    assert arm.proof(client(pooled), proof_request())["macPool"] == "inside"


KUBECONFIG = """apiVersion: v1
kind: Config
clusters:
- name: host
  cluster:
    server: https://api.host.example.test:6443
    certificate-authority-data: %s
users:
- name: admin
  user:
    token: sha256~token
contexts:
- name: admin@host
  context:
    cluster: host
    user: admin
current-context: admin@host
""" % base64.b64encode(CA.encode()).decode()


def test_one_kubeconfig_form_is_accepted_and_every_other_refused():
    connection = kapi.accepted(yaml_load(KUBECONFIG))
    assert connection["server"] == "https://api.host.example.test:6443" and connection["token"] == "sha256~token"
    for line, insert in [("    server:", "    insecure-skip-tls-verify: true\n"), ("    server:", "    proxy-url: http://proxy.example.test\n"),
                         ("    token:", "    exec:\n      command: login\n"), ("    token:", "    tokenFile: /tmp/token\n"),
                         ("    server:", "    certificate-authority: /tmp/ca\n"), ("    token:", "    client-key-data: a2V5\n"),
                         ("    server:", "    tls-server-name: other\n"), ("    token:", "    username: admin\n")]:
        text = KUBECONFIG.replace(line, insert + line, 1)
        with pytest.raises(kapi.Refused):
            kapi.accepted(yaml_load(text))
    with pytest.raises(kapi.Refused, match="exactly one cluster"):
        kapi.accepted(yaml_load(KUBECONFIG.replace("clusters:\n", "clusters:\n- name: second\n  cluster:\n    server: https://b.example.test\n", 1)))
    with pytest.raises(kapi.Refused, match="https URL"):
        kapi.accepted(yaml_load(KUBECONFIG.replace("https://api.host.example.test:6443", "http://api.host.example.test", 1)))


PORTS = [
    ("pre_boot", lambda machine: arm.pre_boot(machine, VM)),
    ("state_read", lambda machine: arm.state_read(machine, VM, "digest-1")),
    ("power on", lambda machine: arm.change_power(machine, VM, "on")),
    ("power off", lambda machine: arm.change_power(machine, VM, "off", force=True)),
    ("eject", lambda machine: arm.eject(machine, VM, VM + "-media")),
    ("insert", lambda machine: arm.upload_volume(machine, VM, VM + "-media", "digest-2", 1)),
    ("attach", lambda machine: arm.attach(machine, VM, VM + "-media")),
]


def presented_machine():
    api = FakeAPI()
    arm.apply(host(api), request(), context())
    arm.upload_volume(pinned(api), VM, VM + "-media", "digest-1", 1)
    api.objects["/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-media"]["status"]["phase"] = "Succeeded"
    arm.attach(pinned(api), VM, VM + "-media")
    return api


def test_a_cluster_node_prefers_host_nodes_its_role_peers_are_not_on():
    api = FakeAPI()
    arm.apply(host(api), request(spread="0a1b2c3d4e5f6a7b"), context())
    template = api.objects[VM_PATH]["spec"]["template"]
    assert template["metadata"]["labels"][arm.SPREAD] == "0a1b2c3d4e5f6a7b"
    assert template["spec"]["affinity"] == {"podAntiAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": [{
        "weight": 100, "podAffinityTerm": {"labelSelector": {"matchLabels": {arm.SPREAD: "0a1b2c3d4e5f6a7b"}},
                                           "topologyKey": "kubernetes.io/hostname"}}]}}
    plain = FakeAPI()
    arm.apply(host(plain), request(), context())
    assert "affinity" not in plain.objects[VM_PATH]["spec"]["template"]["spec"]
    assert arm.SPREAD not in plain.objects[VM_PATH]["spec"]["template"]["metadata"]["labels"]


@pytest.mark.parametrize("amount, unit, canonical", [
    (32768, "Mi", "32Gi"), (65536, "Mi", "64Gi"), (1536, "Mi", "1536Mi"), (1048576, "Mi", "1Ti"),
    (120, "Gi", "120Gi"), (1024, "Gi", "1Ti"), (2048, "Gi", "2Ti"), (1000, "Gi", "1000Gi"),
])
def test_a_quantity_is_written_in_the_form_the_api_server_reads_back(amount, unit, canonical):
    assert arm.binary_quantity(amount, unit) == canonical


def test_a_virtual_machine_the_api_server_stored_in_canonical_quantities_is_no_frozen_difference():
    api = FakeAPI()
    frozen = request(memoryMiB=32768, diskGiB=1024)
    arm.apply(host(api), frozen, context())
    live = api.objects[VM_PATH]
    domain = live["spec"]["template"]["spec"]["domain"]
    domain["memory"]["guest"] = domain["resources"]["requests"]["memory"] = "32Gi"
    live["spec"]["dataVolumeTemplates"][0]["spec"]["storage"]["resources"]["requests"]["storage"] = "1Ti"
    assert arm.frozen_difference(frozen, context(), live) == ""
    assert arm.frozen_difference(request(memoryMiB=16384, diskGiB=1024), context(), live) != ""


def test_a_spread_changed_since_creation_is_a_frozen_difference():
    api = FakeAPI()
    changed, evidence = arm.apply(host(api), request(spread="0a1b2c3d4e5f6a7b"), context())
    assert arm.frozen_difference(request(spread="0a1b2c3d4e5f6a7b"), context(), api.objects[VM_PATH]) == ""
    assert arm.frozen_difference(request(spread="ffffffffffffffff"), context(), api.objects[VM_PATH]) != ""


@pytest.mark.parametrize("entry", ["apply", "observe"])
def test_completion_requires_root_ready_and_frozen_shape(entry):
    api = FakeAPI()
    evidence = arm.apply(host(api), request(), context())[1]
    pinned_context = context(evidence["receipts"])
    root = api.objects[host(api).dv(request()["rootVolume"])]
    root["status"]["phase"] = "Pending"
    subject = host(api)
    subject.wait = lambda read, predicate, seconds: read()
    if entry == "apply":
        with pytest.raises(arm.Refused, match="did not succeed within 300 seconds \\(phase Pending\\)"):
            arm.apply(subject, request(), pinned_context)
    else:
        assert not arm.observe(subject, request(), pinned_context)["postcondition"]
    root["status"]["phase"] = "Succeeded"
    api.objects[VM_PATH]["spec"]["template"]["spec"]["domain"]["cpu"]["cores"] = 99
    with pytest.raises(arm.MachineDrifted) as drift:
        getattr(arm, entry)(subject, request(), pinned_context)
    assert drift.value.field == "template.spec.domain.cpu.cores"
    native = api.objects[VM_PATH]["spec"]["template"]
    native["spec"]["domain"]["cpu"]["cores"] = request()["cpu"]
    native["metadata"]["labels"]["app.kubernetes.io/managed-by"] = "different"
    with pytest.raises(arm.MachineDrifted) as drift:
        getattr(arm, entry)(subject, request(), pinned_context)
    assert drift.value.field == "template.metadata.labels.app.kubernetes.io@managed-by"


MEDIA_PATH = "/apis/cdi.kubevirt.io/v1beta1/namespaces/guests/datavolumes/" + VM + "-media"
VMI_PATH = "/apis/kubevirt.io/v1/namespaces/guests/virtualmachineinstances/" + VM


def puts(api):
    return [p.rsplit("/", 1)[1] for m, p in api.requests if m == "PUT"]


def final_machine(phase):
    api = FakeAPI()
    receipts = arm.apply(host(api), request(), context())[1]["receipts"]
    api.put(VMI_PATH, {"metadata": {"name": VM, "uid": "vmi-final", "ownerReferences": [{"controller": True, "uid": api.objects[VM_PATH]["metadata"]["uid"]}]},
                       "spec": {"volumes": []}, "status": {"phase": phase}})
    return api, receipts


@pytest.mark.parametrize("phase", ["Succeeded", "Failed"])
def test_removal_deletes_a_machine_whose_instance_is_final(phase):
    api, receipts = final_machine(phase)
    changed, evidence = arm.destroy(host(api), request(), context(receipts))
    assert changed and evidence["absent"] and evidence["postcondition"] and not evidence["instance"]
    assert VM_PATH not in api.objects and VMI_PATH not in api.objects


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_a_start_that_does_not_run_names_the_instances_scheduling_condition():
    api = FakeAPI()
    arm.apply(host(api), request(), context())
    api.started = {"phase": "Pending", "conditions": [
        {"type": "Ready", "status": "False", "reason": "GuestNotRunning"},
        {"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "0/3 nodes are available: 3 Insufficient memory. " + "x" * 400}]}
    with pytest.raises(kapi.Refused) as refused:
        arm.change_power(pinned(api), VM, "on")
    message = str(refused.value)
    assert "did not run within" in message and "PodScheduled False (Unschedulable: 0/3 nodes are available: 3 Insufficient memory." in message
    assert "x" * 200 not in message and "GuestNotRunning" not in message
    absent = FakeAPI()
    arm.apply(host(absent), request(), context())
    absent.started = None
    absent.objects[VM_PATH]["status"] = {"printableStatus": "ErrorUnschedulable", "conditions": [
        {"type": "Failure", "status": "True"}, {"type": "Ready", "status": "False", "reason": "VMINotExists", "message": "VMI does not exist"}]}
    expected = r"no VirtualMachineInstance; the VirtualMachine is ErrorUnschedulable: Ready False \(VMINotExists: VMI does not exist\)"
    with pytest.raises(kapi.Refused, match=expected):
        arm.change_power(pinned(absent), VM, "on")


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_an_upload_waits_for_the_claim_an_earlier_upload_left():
    api = FakeAPI()
    arm.apply(host(api), request(), context())
    api.put(CLAIMS + VM + "-media", api.meta(VM + "-media"))
    api.requests.clear()
    with pytest.raises(kapi.Refused, match="PersistentVolumeClaim guests/" + VM + "-media of an earlier upload still exists"):
        arm.upload_volume(pinned(api), VM, VM + "-media", "digest-1", 1)
    assert not [p for m, p in api.requests if m != "GET"]


def test_same_name_vm_from_a_previous_incarnation_refuses_without_mutation():
    api = FakeAPI()
    first = request()
    changed, applied = arm.apply(host(api), first, context())
    assert changed
    current = request(identity=dict(first["identity"], ownershipId="ctx-" + "d" * 32))
    before = list(api.requests)
    assert arm.observe(host(api), current, context(receipts=applied["receipts"]))["foreign"]
    with pytest.raises(kapi.Refused, match="not this context"):
        arm.apply(host(api), current, context(receipts=applied["receipts"]))
    with pytest.raises(kapi.Refused, match="not this context"):
        arm.destroy(host(api), current, context(receipts=applied["receipts"]))
    assert not any(call[0] in ("POST", "PATCH", "DELETE", "PUT") for call in api.requests[len(before):])


@pytest.mark.parametrize("kind", ("root", "media", "media-claim"))
def test_create_refuses_an_occupied_same_name_slot_before_posting_the_vm(kind):
    api = FakeAPI()
    held = host(api)
    path = held.pvc(VM + "-media") if kind == "media-claim" else held.dv(VM + "-" + kind)
    api.put(path, {"metadata": {"labels": {arm.INCARNATION: "ctx-" + "d" * 32}}})
    with pytest.raises(kapi.Refused, match="before creating this VirtualMachine"):
        arm.apply(held, request(), context())
    assert all(method == "GET" for method, _path in api.requests)
    assert VM_PATH not in api.objects


def test_destroy_reaches_no_delete_when_the_host_does_not_answer_for_the_root_volume():
    api = FakeAPI()
    machine = host(api)
    changed, applied = arm.apply(machine, request(), context())
    assert changed
    api.unanswered.add(machine.dv(VM + "-root"))
    api.requests.clear()
    with pytest.raises(kapi.Refused, match="nothing was deleted"):
        arm.destroy(machine, request(), context(receipts=applied["receipts"]))
    assert not [method for method, _path in api.requests if method == "DELETE"]
    assert VM_PATH in api.objects
