"""OpenShift clusters, with the agent-based installer: one boot image for all members, which install each other."""

import os
import re
import shutil
import time

from bootwright import kube, wait as waiting
from bootwright.access_log import AccessLog
from bootwright.call import Failure, NoAnswer
from bootwright.network import spec
from lib import byhand, declaration, documents, installer, proof, shutdown, surroundings
from lib.byhand import runbook  # noqa: F401

# Seconds: until something must have read a boot image (CALLS-27), and how long the API may restart at the end.
UNREAD, SETTLE, EVERY = 900, 600, 15


def validate(call):
    if call.spec.get("managed", True):
        declaration.check(call)


def media(call):
    surroundings.check(call, installer.release_image(call))
    # All members start from the same image. A name for each shows in the access log who read it.
    machines = [one.machine for one in documents.members(call)]
    files = [os.path.join(call.inputs["folder"], installer.image(machine)) for machine in machines]
    folder = os.path.join(call.work, "install")
    os.mkdir(folder, 0o700)
    try:
        installer.build(call, folder)
        installer.save(call, folder)
        os.chmod(os.path.join(folder, installer.IMAGE), 0o600)
        shutil.move(os.path.join(folder, installer.IMAGE), files[0])
    finally:
        # An error here must not hide the reason of a failed build. The core removes the rest of `call.work`.
        shutil.rmtree(folder, ignore_errors=True)
    for file in files[1:]:
        os.link(files[0], file)
    return {"media": [{"machine": machine, "file": installer.image(machine)} for machine in machines],
            "apiURL": documents.api_url(call)}


def wait(call):
    """It needs nothing but the record. So it can run again after an interruption, while the members go on."""
    folder, kept = installer.restore(call)
    login = os.path.join(folder, installer.LOGIN)
    cluster, look = kube.Cluster(call, login), media_read(call)
    for milestone, budget in (("bootstrap-complete", installer.BOOTSTRAP),
                              ("install-complete", installer.INSTALL)):
        reason = installer.wait_for(call, folder, milestone, budget, look)
        if reason:
            texts = ["The install of %s stopped: %s." % (call.unit, reason)] + culprits(call, kept, cluster)
            raise Failure("openshift.install-failed", " ".join(texts))
    with open(login, encoding="utf-8") as stream:
        kubeconfig = installer.whole(stream.read())
    if certificate(kubeconfig) != certificate(kept[installer.LOGIN]):
        raise Failure("openshift.install-failed",
                      "The installer ended with the login of another cluster than %s." % call.unit)
    call.output_secret("kubeconfig", kubeconfig)
    # With an identity in the record, `read` compares the channel. So it is set before that (OPENSHIFT-143).
    found = waiting.until(call, "the API gives the identity of the cluster",
                          lambda: with_channel(call, cluster, proof.version(cluster)), limit=SETTLE, every=EVERY,
                          passes=(kube.Unavailable,))
    return {"clusterID": found["spec"]["clusterID"], "apiURL": documents.api_url(call),
            "appsDomain": "apps." + documents.domain(call)}


def media_read(call):
    """Ends the wait when nothing reads the image of a physical member. A virtual one gets it from its provider."""
    if not call.inputs.get("accessLog"):
        return None
    log, start = AccessLog(call.inputs["accessLog"], call.inputs["path"]), time.monotonic()
    machines = [one.machine for one in documents.members(call)
                if spec(call, "Machine", one.machine)["hardware"].get("hostRef")]

    def look():
        silent = [machine for machine in machines if not log.bytes_read(installer.image(machine))]
        if silent and time.monotonic() - start > UNREAD:
            raise Failure("calls.medium-not-read",
                          "Nothing read the boot image of %s within %d minutes after the start." % (
                ", ".join("Machine/" + machine for machine in silent), UNREAD // 60))

    return look


def culprits(call, kept, cluster):
    """Who holds up the install: the service of the installer says it, and once that is gone the cluster itself."""
    found = installer.hosts(kept, documents.rendezvous(call))
    if found is not None:
        return installer.not_ready(documents.members(call), found)
    try:
        texts = proof.lacks(call, cluster, proof.version(cluster))
        return ["%s%s." % (text[0].upper(), text[1:]) for text in texts]
    except Failure:
        return ["Neither the installer on %s nor the API gives an answer." % documents.rendezvous(call)]


def certificate(kubeconfig):
    """Each wait writes the file anew, so its bytes say nothing (OPENSHIFT-30)."""
    return re.findall(r"client-certificate-data:\s*(\S+)", kubeconfig)


def change(cluster, found, path, value):
    """Sets one field of the object that was read."""
    try:
        return cluster.patch(found, [{"op": "add", "path": path, "value": value}])
    except kube.Refused as error:
        if error.reason != "Invalid":
            raise
        raise waiting.NotYet("the `%s` changed meanwhile" % found["kind"]) from None


def with_channel(call, cluster, found):
    """The installer has no field for it."""
    channel = documents.channel(call)
    if found and found["spec"].get("channel") != channel:
        return change(cluster, found, "/spec/channel", channel)
    return found


def only_administrators(cluster):
    """OPENSHIFT-158. Whether nobody has rights on the objects of operators any more only because of a role in one
    namespace. The API drops the field when its release does not know it."""
    found = cluster.get("operators.coreos.com/v1", "OLMConfig", "cluster")
    if found is None:
        raise waiting.NotYet("there is no `OLMConfig` yet")
    disabled = "spec.features.roleAggregation.disable"
    if not kube.field(found, disabled):
        features = dict(kube.field(found, "spec.features") or {}, roleAggregation={"disable": True})
        found = change(cluster, found, "/spec", dict(found.get("spec") or {}, features=features))
    return bool(kube.field(found, disabled))


def create(call):
    """Sets what the installer has no field for, then waits for the proof of OPENSHIFT-27: the API still restarts then."""
    cluster = kube.Cluster(call, call.record["kubeconfig"])

    def look():
        found = proof.version(cluster)
        reason = proof.foreign(call, cluster, found)
        if reason:
            raise Failure("safety.foreign", reason)
        found = with_channel(call, cluster, found)
        closed = only_administrators(cluster)
        lacks = proof.lacks(call, cluster, found)
        if lacks:
            raise waiting.NotYet("; ".join(lacks))
        if not closed:
            call.note(byhand.OPEN % call.spec["version"])
        return True

    waiting.until(call, "%s is complete" % call.unit, look, limit=SETTLE, every=EVERY,
                  passes=(kube.Unavailable,), code="openshift.install-failed")


def read(call):
    if not call.spec.get("managed", True):
        return proof.of_others(call)
    # The login is saved before the first member starts. So without one, no member ever started.
    if not call.record.get("kubeconfig"):
        return call.answer("absent")
    cluster = kube.Cluster(call, call.record["kubeconfig"])
    found = proof.version(cluster)
    reason = proof.foreign(call, cluster, found)
    if reason:
        return call.answer("foreign", reason)
    lacks = proof.lacks(call, cluster, found)
    if not kube.field(found or {}, "spec.clusterID"):
        return call.answer("partial", "The install did not come far: %s." % "; ".join(lacks))
    # A cluster that was updated since is `partial` too, and `capture` needs its real values.
    outputs = {"clusterID": found["spec"]["clusterID"], "apiURL": documents.api_url(call),
               "appsDomain": "apps." + documents.domain(call),
               "kubernetesVersion": proof.release(cluster), "declared": proof.declared(call, cluster, found)}
    if lacks:
        return call.answer("partial", "%s is not as declared: %s." % (call.unit, "; ".join(lacks)), **outputs)
    return call.answer("present", **outputs)


def remove(call):
    """Shuts the members down from inside, because only a node of this cluster is proved ours. The core then waits
    until each machine is off, and touches none that stays on (MACHINES-113)."""
    if not call.spec.get("managed", True) or not call.record.get("kubeconfig"):
        return
    cluster = kube.Cluster(call, call.record["kubeconfig"])
    try:
        found = proof.version(cluster)
        reason = proof.foreign(call, cluster, found)
        if reason:
            raise Failure("safety.foreign", reason)
        if proof.ours(call, cluster, found):
            shutdown.members(call, cluster)
        else:
            call.note("No member was shut down: the cluster has neither the recorded identity nor our mark.")
    except NoAnswer as error:
        # So it is too when an earlier `remove` was interrupted, and its members are off since.
        call.note("No member was shut down: %s" % error)
