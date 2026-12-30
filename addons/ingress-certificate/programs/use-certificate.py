"""Lets the default ingress controller of the cluster show the certificate of the input (CLUSTER-ADDONS-65).

The controller belongs to the cluster. The program changes only `spec.defaultCertificate` of it.
"""

import re
import socket
import ssl

from bootwright import http, kube, wait
from bootwright.call import Failure

SECRET = "apps-certificate"  # as in addon.yaml
CONTROLLER = "operator.openshift.io/v1", "IngressController", "default", "openshift-ingress-operator"
PODS = "apps/v1", "Deployment", "router-default", "openshift-ingress"
# What the cluster gives to every program that asks for the trust of the cluster: its own authorities and the declared ones.
TRUST = "v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed"
PEM = re.compile("-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", re.DOTALL)
PORT = 443
# No route has this name, so the controller shows its own certificate.
PROBE = "bootwright-check."


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    domain, trust = until(call, "the cluster says its domain and whom it trusts", lambda: said(cluster))
    fits(call, PROBE + domain, trust)
    until(call, "the controller uses the certificate", lambda: use(cluster))
    until(call, "all pods of the controller have the certificate", lambda: rolled(cluster, True))
    own = ssl.PEM_cert_to_DER_cert(PEM.search(call.secret("tls", "tls.crt")).group())
    until(call, "%s shows the certificate" % (PROBE + domain), lambda: shows(PROBE + domain, own))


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


def until(call, what, look):
    return wait.until(call, what, look, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")


def said(cluster):
    domain = kube.field(cluster.get(*CONTROLLER), "status.domain")
    # Between the authorities stand their names, and those are not always ASCII.
    trust = "\n".join(PEM.findall(((cluster.get(*TRUST) or {}).get("data") or {}).get("ca-bundle.crt") or ""))
    if not domain or not trust:
        raise wait.NotYet("the default ingress controller has no domain yet" if not domain else "there is no ConfigMap trusted-ca-bundle yet")
    return domain, trust


def fits(call, host, trust):
    """A client that trusts what the cluster trusts meets a server with this certificate, in memory. So nothing changes when the name,
    the key, the dates or the authority is wrong."""
    try:
        server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        # With a password it never asks a person for one.
        server.load_cert_chain(call.secret_file("tls", "tls.crt"), call.secret_file("tls", "tls.key"), password="")
        to_client, to_server = ssl.MemoryBIO(), ssl.MemoryBIO()
        ends = [http.Client("https://" + host, ca=trust).context.wrap_bio(to_client, to_server, server_hostname=host),
                server.wrap_bio(to_server, to_client, server_side=True)]
        while ends:
            for end in list(ends):
                try:
                    end.do_handshake()
                    ends.remove(end)
                except ssl.SSLWantReadError:
                    pass
    except ssl.SSLError as error:
        reason = getattr(error, "verify_message", "") or "it does not fit its key (%s)" % (error.reason or type(error).__name__)
        raise Failure("trust.tls-verification-failed", "The certificate of the input `tls` is no good for `*.%s`: %s. The names in it must have"
                      " this one, and `trustBundleRefs` of the cluster its authority." % (host.partition(".")[2], reason.rstrip("."))) from None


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


def shows(host, own):
    # The bytes of the certificate are compared, so no authority and no name counts. The handshake proves the key.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    try:
        with socket.create_connection((host, PORT), 10) as plain, context.wrap_socket(plain, server_hostname=host) as connection:
            shown = connection.getpeercert(binary_form=True)
    except OSError as error:
        raise wait.NotYet("%s port %d does not answer this computer: %s" % (host, PORT, error)) from None
    if shown != own:
        raise wait.NotYet("%s shows another certificate than the input `tls`" % host)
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

look
host=%(probe)s$(jq -er .status.domain "$FILES/router")
kube --namespace openshift-config-managed get configmaps/trusted-ca-bundle \\
  --output 'jsonpath={.data.ca-bundle\\.crt}' > "$FILES/trust"
openssl verify -no-CApath -no-CAstore -partial_chain -CAfile "$FILES/trust" \\
  -untrusted "%(certificate)s" \\
  -purpose sslserver -verify_hostname "$host" \\
  "%(certificate)s" ||
  stop "The certificate is no good for *.${host#*.}, or the cluster does not trust its authority."
public=$(openssl x509 -in "%(certificate)s" -noout -pubkey)
own=$(openssl pkey -in "%(key)s" -passin pass: -pubout)
[ "$public" = "$own" ] || stop 'The certificate does not fit its key.'
retry 60 use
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
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "secret": SECRET, "probe": PROBE, "port": PORT, "limit": LIMIT,
             "certificate": call.secret_file("tls", "tls.crt"), "key": call.secret_file("tls", "tls.key")}
    return {"programs": ["jq", "kubectl", "openssl"], "instructions": [{
        "title": "Give the applications the certificate", "files": {"rolled.jq": ROLLED % SECRET}, "run": USE % words,
        "about": "The block first looks whether the certificate is for the applications of this cluster, fits its key, and has an "
                 "authority that the cluster trusts. Then the default ingress controller gets it, and its pods start again one after "
                 "the other."}]}
