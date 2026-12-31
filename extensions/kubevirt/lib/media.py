"""The boot medium of one machine: a CD-ROM on a volume of its own, filled by the upload service of the host cluster."""

import json
import os

from bootwright import http, kube, wait
from bootwright.call import Failure
from lib import host, machine
from lib.host import CDI, VM

# Seconds. CHANGE is how long a router can still show an old certificate. It is shorter than READY.
CLAIM, READY, UPLOAD, CHANGE = 300, 300, 1200, 240
TOKENS, UPLOADS = "upload.cdi.kubevirt.io/v1beta1", "/v1beta1/upload"


def insert(call, cluster, found, file):
    """Uploads the file into a new volume and adds it as a CD-ROM. The root disk stays first in the start order."""
    title = machine.medium(call)
    wait.until(call, "the claim `%s` of an earlier medium is gone" % title,
               lambda: cluster.get("v1", "PersistentVolumeClaim", title, host.namespace(call)) is None,
               limit=CLAIM, every=machine.EVERY, passes=(kube.Unavailable,), code="kubevirt.not-gone")
    storage = "%dGi" % (-(-os.path.getsize(file) // 2**30) + 1)
    storage_class = found["spec"]["dataVolumeTemplates"][0]["spec"]["storage"]["storageClassName"]
    cluster.apply([definition(call, storage, storage_class, reference(found))])
    phase(call, cluster, title, "UploadReady")
    upload(call, cluster, title, file)
    phase(call, cluster, title, "Succeeded")
    started = "/metadata/annotations/" + machine.STARTED.replace("/", "~1")
    # While the medium is in, a machine that turns itself off must stay off (PROVIDERS-64).
    cluster.patch(machine.existing(call, cluster), [
        {"op": "add", "path": started, "value": "true"},
        {"op": "replace", "path": "/spec/runStrategy", "value": "Manual"},
        {"op": "add", "path": "/spec/template/spec/domain/devices/disks/-",
         "value": {"name": machine.NAME, "bootOrder": 2, "cdrom": {"bus": "sata"}}},
        {"op": "add", "path": "/spec/template/spec/volumes/-",
         "value": {"name": machine.NAME, "dataVolume": {"name": title}}}])


def definition(call, storage, storage_class, owner):
    """A machine that is deleted by hand takes its medium with it."""
    found = dict(machine.volume(call, machine.medium(call), {"upload": {}}, storage, storage_class), apiVersion=CDI,
                 kind="DataVolume")
    found["metadata"].update(namespace=host.namespace(call), ownerReferences=[owner])
    return found


def token_request(call, title):
    return {"apiVersion": TOKENS, "kind": "UploadTokenRequest", "metadata": {"name": title, "namespace": host.namespace(call)},
            "spec": {"pvcName": title}}


def reference(found):
    return {"apiVersion": VM, "kind": found["kind"], "name": found["metadata"]["name"],
            "uid": found["metadata"]["uid"]}


def phase(call, cluster, title, wanted):
    def look():
        found = cluster.get(CDI, "DataVolume", title, host.namespace(call))
        if kube.field(found, "status.phase") == wanted:
            return True
        said = [one["message"] for one in kube.field(found, "status.conditions") or []
                if one.get("status") != "True" and one.get("message")]
        raise wait.NotYet("it is `%s`%s"
                          % (kube.field(found, "status.phase"), ": " + "; ".join(said) if said else ""))

    wait.until(call, "the volume `%s` is `%s`" % (title, wanted), look, limit=READY, every=machine.EVERY,
               passes=(kube.Unavailable,),
               code="kubevirt.upload-failed")


def upload(call, cluster, title, file):
    """PROVIDERS-47, as `virtctl image-upload` does it. Every try gets a new token: one is good for 5 minutes."""
    address = kube.field(cluster.get(CDI, "CDIConfig", "config"), "status.uploadProxyURL")
    end = call.remaining() - CHANGE

    def send():
        ingress = cluster.get("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed")
        if not address or not ingress:
            raise Failure("kubevirt.upload-failed",
                          "The host cluster gives no address for uploads, or not the authority of its ingress.")
        # The answer to an earlier try can be lost, and the file is there.
        if kube.field(cluster.get(CDI, "DataVolume", title, host.namespace(call)), "status.phase") == "Succeeded":
            return True
        service = http.Client("https://" + address.rpartition("://")[2], ca=ingress["data"]["ca-bundle.crt"], token=token(call, cluster, title))
        try:
            # It answers this only when it is ready, and works on the file after its answer. An old one works on it
            # before, and a router in between can give up meanwhile.
            late = service.request("HEAD", UPLOADS + "-async", expect=(200, 404)).status == 404
            with open(file, "rb") as medium:
                service.post(UPLOADS + ("" if late else "-async"), data=medium, timeout=UPLOAD,
                             headers={"Content-Type": "application/octet-stream"})
        except http.Untrusted as error:
            if call.remaining() < end:
                raise
            raise wait.NotYet(error.message) from None
        except http.Status as error:
            # 409: it has the file already, and the volume does not say so yet.
            if error.status in http.BUSY + (409,):
                raise wait.NotYet(error.message) from None
            raise Failure("kubevirt.upload-failed", error.message, error.detail) from None
        return True

    wait.until(call, "the medium of %s is uploaded" % call.unit, send, limit=READY, every=machine.EVERY,
               passes=(kube.Unavailable, http.Unreachable), code="kubevirt.upload-failed")


def token(call, cluster, title):
    """It opens only this one volume. The answer of the API is not in the log. With `--raw`, the client does not say that it
    sends JSON, and CDI answers 415."""
    found = cluster.command(["create", "-f", "-", "-o", "json"], input=json.dumps(token_request(call, title)))
    return json.loads(found)["status"]["token"]


def take_out(call, cluster, found):
    """Takes our medium out of the definition and gets rid of its volume (KUBEVIRT-15)."""
    title, running = machine.medium(call), machine.instance(cluster, found)
    changes = []
    if title in machine.cdroms(found).values():
        for path, entries in (("domain/devices/disks",
                               found["spec"]["template"]["spec"]["domain"]["devices"]["disks"]),
                              ("volumes", found["spec"]["template"]["spec"]["volumes"])):
            number = [one["name"] for one in entries].index(machine.NAME)
            changes.append({"op": "remove", "path": "/spec/template/spec/%s/%d" % (path, number)})
    if running and found["spec"]["runStrategy"] != "Always":
        changes.append({"op": "replace", "path": "/spec/runStrategy", "value": "Always"})
    if changes:
        cluster.patch(found, changes)
    if not running:
        machine.forget_instance(cluster, found)
    if running and title in [kube.field(one, "dataVolume.name") for one in running["spec"].get("volumes", [])]:
        # Without the volume no other node could take the running machine over. So it goes when this instance ends.
        volume = cluster.get(CDI, "DataVolume", title, host.namespace(call))
        if host.mine(call, volume) and volume["metadata"].get("ownerReferences") != [reference(running)]:
            cluster.patch(volume, [{"op": "add", "path": "/metadata/ownerReferences",
                                    "value": [reference(running)]}])
        return
    # The pod of somebody else can still hold the claim when the data volume is gone.
    for one in machine.volumes(call, cluster):
        if one["metadata"]["name"] == title and host.mine(call, one):
            machine.delete(call, cluster, one)
