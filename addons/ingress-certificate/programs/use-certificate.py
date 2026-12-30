"""Lets the default ingress controller of the cluster show the certificate of the input (CLUSTER-ADDONS-65).

It changes only `spec.defaultCertificate` of the controller.
"""

import socket
import ssl

from bootwright import kube, wait
from bootwright.call import Failure
from programs.controller import CONTROLLER, HOST, PROBE, host, until

SECRET = "apps-certificate"  # as in addon.yaml
PODS = "apps/v1", "Deployment", "router-default", "openshift-ingress"
PORT = 443


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    name = until(call, "the cluster says its domain", lambda: host(cluster))
    until(call, "the controller uses the certificate", lambda: use(cluster))
    until(call, "all pods of the controller have the certificate", lambda: rolled(cluster, True))
    end = "-----END CERTIFICATE-----"
    own = ssl.PEM_cert_to_DER_cert(call.secret("tls", "tls.crt").partition(end)[0] + end)
    until(call, "%s shows the certificate" % name, lambda: shows(name, own))


def read(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    if named(cluster.get(*CONTROLLER)) != SECRET:
        return call.answer("absent")
    try:
        rolled(cluster, True)
    except wait.NotYet as error:
        return call.answer("partial", str(error))
    return call.answer("present")


def remove(call):
    """Then OpenShift makes its own certificate again. The Secret goes after this, when no pod needs it."""
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])

    def look():
        found = cluster.get(*CONTROLLER)
        if named(found) == SECRET:
            change(cluster, found, {"op": "remove", "path": "/spec/defaultCertificate"})
        return found is None or rolled(cluster, False)

    until(call, "the controller has the certificate of OpenShift again", look)


def named(controller):
    return kube.field(controller, "spec.defaultCertificate.name")


def use(cluster):
    found = cluster.get(*CONTROLLER)
    if named(found) not in (None, SECRET):
        raise Failure("safety.foreign", "The default ingress controller already has the certificate `%s` of somebody else. Take"
                      " `spec.defaultCertificate` out of IngressController/default when nobody needs it." % named(found))
    if named(found) != SECRET:
        change(cluster, found, {"op": "add", "path": "/spec/defaultCertificate", "value": {"name": SECRET}})
    return True


def change(cluster, found, operation):
    try:
        cluster.patch(found, [operation])
    except kube.Refused as error:
        if error.reason != "Invalid":
            raise
        raise wait.NotYet("somebody else changed the controller in between") from None


def rolled(cluster, wanted):
    """Whether every pod of the controller has the certificate, or none any more."""
    found = cluster.get(*PODS) or {"metadata": {}, "spec": {}}
    names = [kube.field(one, "secret.secretName") for one in kube.field(found, "spec.template.spec.volumes") or []]
    if not names or (SECRET in names) != wanted:
        raise wait.NotYet("the cluster did not change the pods of the controller yet")
    status, all_ = found.get("status") or {}, found["spec"]["replicas"]
    new = min(status.get(one, 0) for one in ("updatedReplicas", "availableReplicas"))
    if status.get("observedGeneration") != found["metadata"].get("generation") or new != all_ or status.get("replicas") != all_:
        raise wait.NotYet("%d of %d pods of the controller are changed" % (new, all_))
    return True


def shows(name, own):
    # The bytes of the certificate are compared, so no authority and no name counts. The handshake proves the key.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    try:
        with socket.create_connection((name, PORT), 10) as plain, context.wrap_socket(plain, server_hostname=name) as connection:
            shown = connection.getpeercert(binary_form=True)
    except OSError as error:
        raise wait.NotYet("%s port %d does not answer this computer: %s" % (name, PORT, error)) from None
    if shown != own:
        raise wait.NotYet("%s shows another certificate than the input `tls`" % name)
    return True


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMIT = 1200  # seconds, as in addon.yaml
USE = """\
kube() { kubectl --kubeconfig "%(cluster)s" "$@"; }
router=ingresscontrollers.operator.openshift.io/default
look() { kube --namespace openshift-ingress-operator get "$router" --output json > "$FILES/router"; }
use() {
  look
  now=$(jq -r '.spec.defaultCertificate.name // empty' "$FILES/router")
  [ "$now" != %(secret)s ] || return 0
  [ -z "$now" ] || stop "The default ingress controller already has the certificate $now."
  jq '[{op: "test", path: "/metadata/resourceVersion", value: .metadata.resourceVersion},
    {op: "add", path: "/spec/defaultCertificate", value: {name: "%(secret)s"}}]' \\
    "$FILES/router" > "$FILES/change"
  kube --namespace openshift-ingress-operator patch "$router" \\
    --type json --patch-file "$FILES/change"
}
rolled() {
  kube --namespace openshift-ingress get deployments/router-default --output json > "$FILES/pods"
  jq -e --from-file "$FILES/rolled.jq" "$FILES/pods" > "$FILES/said" ||
    { echo 'Not every pod of the controller has the certificate yet.'; return 1; }
}
print() { openssl x509 -noout -fingerprint -sha256 -in "$1"; }
shows() {
  openssl s_client -connect "$host:%(port)d" -servername "$host" \\
    < /dev/null > "$FILES/shown" 2> "$FILES/errors" ||
    { echo "$host does not answer this computer."; return 1; }
  shown=$(print "$FILES/shown")
  [ "$shown" = "$(print "%(certificate)s")" ] ||
    { echo "$host shows another certificate than the declared one."; return 1; }
}

%(host)sretry 60 use
retry %(limit)d rolled
retry %(limit)d shows
"""
ROLLED = """\
.metadata.generation as $generation | .spec.replicas as $all | .status as $status
| any(.spec.template.spec.volumes[]; .secret.secretName == "%s")
  and $status.observedGeneration == $generation
  and ([$status.replicas, $status.updatedReplicas, $status.availableReplicas] | all(. == $all))
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the block below ends only when all this is true
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "secret": SECRET, "port": PORT, "limit": LIMIT,
             "certificate": call.secret_file("tls", "tls.crt")}
    words["host"] = HOST % dict(words, probe=PROBE)
    return {"programs": ["jq", "kubectl", "openssl"], "instructions": [{
        "title": "Give the applications the certificate", "files": {"rolled.jq": ROLLED % SECRET}, "run": USE % words,
        "about": "The default ingress controller gets it, and its pods start again one after the other."}]}
