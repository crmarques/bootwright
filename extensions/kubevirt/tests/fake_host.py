"""A host cluster with KubeVirt and CDI, as far as this extension sees it, with the quirks that real ones showed."""

import copy
import json
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parents[1] / "openshift" / "tests")]

import fake_api  # noqa: E402
from bootwright import kube  # noqa: E402

VM, CDI = "kubevirt.io/v1", "cdi.kubevirt.io/v1beta1"
SPACE, CLASS, NETWORK = "virtual-clusters", "ceph-block", "machine-network"
KINDS = {
    "v1": [("nodes", "Node", False), ("persistentvolumeclaims", "PersistentVolumeClaim", True)],
    VM: [("virtualmachines", "VirtualMachine", True), ("virtualmachineinstances", "VirtualMachineInstance",
                                                       True)],
    CDI: [("datavolumes", "DataVolume", True), ("cdiconfigs", "CDIConfig", False),
          ("storageprofiles", "StorageProfile", False)],
    "upload.cdi.kubevirt.io/v1beta1": [("uploadtokenrequests", "UploadTokenRequest", True)],
    "storage.k8s.io/v1": [("storageclasses", "StorageClass", False)],
    "k8s.ovn.org/v1": [("clusteruserdefinednetworks", "ClusterUserDefinedNetwork", False)],
    "k8s.cni.cncf.io/v1": [("network-attachment-definitions", "NetworkAttachmentDefinition", True)]}
TOKENS = "/apis/upload.cdi.kubevirt.io/v1beta1/namespaces/%s/uploadtokenrequests" % SPACE


class Host(fake_api.Api):
    def __init__(self, folder, key, cert):
        super().__init__(folder, key, cert, copy.deepcopy(KINDS))
        # What went wrong for real, for example a volume that a running machine lost.
        self.accidents, self.uploaded = [], {}
        # The volume of each token, what the upload service answers before it works, and whether it is so old that it has
        # only the slow way.
        self.tokens, self.trouble, self.old = {}, [], False
        # The authority of the ingress after the next token: its certificate changes in the middle of a try.
        self.authority = None
        # Why no node takes a machine, and whether a disk ever gets ready.
        self.unschedulable, self.disk_phase = "", "Succeeded"
        # The seconds that a guest needs to end in order.
        self.shutdown = 0
        # Whether the next start is done and its answer gets lost. The guest installs and turns itself off meanwhile.
        # With `another` it is not done, and an instance of somebody else with this name ends meanwhile.
        self.silent = False
        # Whether KubeVirt needs a moment before it starts a machine with `Always` again.
        self.late = False
        # The claims that the pod of somebody else holds, for example for a backup.
        self.held = set()
        # Whether the process of a machine does not end at its signal, and the seconds until its node then kills it.
        self.hangs, self.left = False, 0
        self.make("v1", "Node", "worker-1", labels={"kubevirt.io/schedulable": "true"},
                  status={"allocatable": {"devices.kubevirt.io/kvm": "1k"}})
        self.make("v1", "Namespace", "openshift-config-managed")
        self.make("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed",
                  data={"ca-bundle.crt": pathlib.Path(cert).read_text()})
        self.make(CDI, "CDIConfig", "config", status={"uploadProxyURL": self.server.url[len("https://"):]})
        self.make("storage.k8s.io/v1", "StorageClass", CLASS)
        self.make(CDI, "StorageProfile", CLASS,
                  status={"claimPropertySets": [{"accessModes": ["ReadWriteMany"], "volumeMode": "Block"}]})
        self.make("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", NETWORK,
                  status={"conditions": [{"type": "NetworkCreated", "status": "True"}]})

    def make(self, version, kind, name, namespace=None, labels=None, annotations=None, owner=None, **fields):
        metadata = {"name": name, "labels": labels or {}, "annotations": annotations or {}}
        if namespace:
            metadata["namespace"] = namespace
        if owner:
            metadata["ownerReferences"] = [{"apiVersion": owner["apiVersion"], "kind": owner["kind"],
                                            "name": owner["metadata"]["name"],
                                            "uid": owner["metadata"]["uid"]}]
        return self.put(dict({"apiVersion": version, "kind": kind, "metadata": metadata}, **fields))

    def answer(self, handler, method, path, body):
        if path.startswith("/v1beta1/upload"):
            if self.trouble and self.trouble[0][0] == method:
                return self.trouble.pop(0)[1]
            return self.upload(handler, method, path, body)
        # Seen on a real cluster: this part of the API gives 406 for JSON alone.
        if "/subresources.kubevirt.io/" in path and "*/*" not in handler.headers["Accept"]:
            return self.status(406, "NotAcceptable")
        # Seen with CDI 1.65: `create --raw` sends no type, and this part of the API then takes nothing.
        if path.startswith(TOKENS) and not (handler.headers["Content-Type"] or "").startswith("application/json"):
            return self.status(415, "UnsupportedMediaType", "415: Unsupported Media Type")
        return super().answer(handler, method, path, body)

    def _answer(self, method, path, query, body, content):
        if path == TOKENS:
            token = "token-%d-of-an-upload" % (len(self.tokens) + 1)
            self.tokens["Bearer " + token] = json.loads(body)["spec"]["pvcName"]
            if self.authority:
                self.find("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed")["data"]["ca-bundle.crt"] = self.authority
            return dict(json.loads(body), status={"token": token})
        if method == "PUT" and "/subresources.kubevirt.io/" in path:
            *_, space, _, name, verb = path.split("/")
            return self.start(name, space) if verb == "start" else self.stop(name, space, json.loads(body))
        gone = self.objects.get(path) if method == "DELETE" else None
        if gone and json.loads(body or b"{}").get("propagationPolicy") == "Foreground" and self.receives(gone):
            # Seen with CDI 1.65: the pod that takes the file then waits for its own second volume, and this waits for the pod.
            gone["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
            return {}
        found = super()._answer(method, path, query, body, content)
        if gone and path not in self.objects:
            self.collect(gone)
        self.control()
        return found

    def upload(self, handler, method, path, body):
        """The upload service. It refuses what the real one refuses, and a volume has the file only after its answer."""
        if self.old and path.endswith("-async"):
            return 404, {}, b""
        volume = self.tokens.get(handler.headers["Authorization"])
        if not volume:
            return 401, {}, b""
        phase = self.find(CDI, "DataVolume", volume, SPACE)["status"]
        if phase["phase"] != "UploadReady":
            return 503, {}, b"already finished uploading"
        if method == "POST":
            self.uploaded[volume] = body
            phase["phase"] = "Succeeded"
        return 200, {}, b""

    def control(self):
        """What the controllers of the host cluster do after each change."""
        # Seen with Kubernetes 1.35: a claim goes only when no pod holds it. Its data volume does not wait for that.
        used = self.held.union(*[self.disks(one) for one in self.objects.values() if one["kind"] == "VirtualMachineInstance"])
        for one in [one for one in self.objects.values() if one["kind"] == "PersistentVolumeClaim"]:
            if one["metadata"].get("deletionTimestamp") and one["metadata"]["name"] not in used:
                self.drop(one)
        for one in list(self.objects.values()):
            name, space = one["metadata"]["name"], one["metadata"].get("namespace")
            if one["kind"] == "VirtualMachine":
                for template in one["spec"].get("dataVolumeTemplates", []):
                    if not self.find(CDI, "DataVolume", template["metadata"]["name"], space):
                        self.make(CDI, "DataVolume", template["metadata"]["name"], space,
                                  annotations=template["metadata"].get("annotations"), owner=one,
                                  spec=template["spec"])
                if one["spec"]["runStrategy"] == "Always" and not self.running(name, space) and not self.late:
                    self.run(one)
        for one in [one for one in self.objects.values() if one["kind"] == "DataVolume"
                    and "status" not in one and not self.find("v1", "PersistentVolumeClaim", one["metadata"]["name"], SPACE)]:
            one["status"] = {"phase": "UploadReady" if "upload" in one["spec"]["source"] else self.disk_phase}
            claim = self.make("v1", "PersistentVolumeClaim", one["metadata"]["name"], one["metadata"]["namespace"],
                              annotations=one["metadata"]["annotations"], owner=one, status={"phase": "Bound"})
            claim["metadata"]["finalizers"] = ["kubernetes.io/pvc-protection"]

    def receives(self, one):
        """Whether this volume waits for a file, or one that belongs to this object."""
        return kube.field(one, "status.phase") == "UploadReady" or any(
            self.receives(other) for other in self.objects.values() if other["kind"] == "DataVolume"
            and one["metadata"]["uid"] in [owner["uid"] for owner in other["metadata"].get("ownerReferences", [])])

    @staticmethod
    def disks(instance):
        return [one["dataVolume"]["name"] for one in instance["spec"]["volumes"]]

    def collect(self, gone):
        """Deletes what belonged to an object that is gone, and notes what a running machine loses."""
        if gone["kind"] == "VirtualMachine" and self.running(gone["metadata"]["name"],
                                                             gone["metadata"]["namespace"]):
            self.accidents.append("a running machine was deleted")
        for one in list(self.objects.values()):
            if gone["kind"] in ("DataVolume",
                                "PersistentVolumeClaim") and one["kind"] == "VirtualMachineInstance":
                if gone["metadata"]["name"] in self.disks(one):
                    self.accidents.append("a running machine lost its volume")
            if gone["metadata"]["uid"] in [owner["uid"] for owner in one["metadata"].get("ownerReferences",
                [])]:
                if one["metadata"].get("finalizers"):
                    one["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
                    continue
                self.drop(one)
                self.collect(one)

    def running(self, name, space=SPACE):
        found = self.find(VM, "VirtualMachineInstance", name, space)
        return found if found and found["status"]["phase"] not in ("Succeeded", "Failed") else None

    def start(self, name, space):
        machine = self.find(VM, "VirtualMachine", name, space)
        if self.running(name, space):
            return self.status(409, "Conflict", "VM is already running")
        if machine["spec"]["runStrategy"] == "Always":
            return self.status(409, "Conflict", "Always does not support manual start requests")
        if self.silent == "another":
            self.silent = False
            self.make(VM, "VirtualMachineInstance", name, space, status={"phase": "Succeeded"}, spec={"volumes": []})
            return self.status(503, "ServiceUnavailable")
        self.run(machine)
        if self.silent:
            self.silent = False
            self.shuts_down(self.running(name, space))
            return self.status(503, "ServiceUnavailable")
        return {}

    def run(self, machine):
        old = self.find(VM, "VirtualMachineInstance", machine["metadata"]["name"], machine["metadata"]["namespace"])
        if old:
            self.drop(old)
            self.collect(old)
        status = {"phase": "Running"}
        if self.unschedulable:
            status = {"phase": "Scheduling", "conditions": [
                {"type": "Ready", "status": "False", "reason": "GuestNotRunning",
                 "message": "Guest VM is not reported as running"},
                {"type": "PodScheduled", "status": "False", "reason": "Unschedulable",
                 "message": self.unschedulable}]}
        self.make(VM, "VirtualMachineInstance", machine["metadata"]["name"], machine["metadata"]["namespace"],
                  owner=machine, status=status,
                  spec={"volumes": copy.deepcopy(machine["spec"]["template"]["spec"]["volumes"])})

    def stop(self, name, space, options):
        running, machine = self.running(name, space), self.find(VM, "VirtualMachine", name, space)
        if machine["spec"]["runStrategy"] == "Always":
            machine["spec"]["runStrategy"] = "Halted"
            if not running:
                return {}
        elif not running:
            return self.status(409, "Conflict", "VM is not running")
        # Seen with KubeVirt 1.8: without a number in the definition, it kills the guest after 30 seconds.
        grace = options.get("gracePeriod", machine["spec"]["template"]["spec"].get("terminationGracePeriodSeconds", 30))
        if options.get("gracePeriod") != 0 and grace < self.shutdown:
            self.accidents.append("a system was killed while it ended in order")
        if self.hangs:
            # Seen with KubeVirt 1.8: the node kills it only when the time of its pod is over, whatever the stop asked for.
            running["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
            self.left = machine["spec"]["template"]["spec"].get("terminationGracePeriodSeconds", 30) + 30
        else:
            self.ends(running)
        return {}

    def passes(self, seconds):
        self.left -= seconds
        for one in [one for one in self.objects.values() if one["kind"] == "VirtualMachineInstance"]:
            if one["metadata"].get("deletionTimestamp") and self.left <= 0:
                self.ends(one)

    def shuts_down(self, running):
        """The guest turns itself off. Seen with KubeVirt 1.8: without `Always`, its instance stays, and its pod holds
        the claims."""
        if self.find(VM, "VirtualMachine", running["metadata"]["name"], running["metadata"]["namespace"])["spec"]["runStrategy"] == "Always":
            return self.ends(running)
        running["status"]["phase"] = "Succeeded"

    def ends(self, running):
        self.drop(running)
        self.collect(running)
        self.control()
