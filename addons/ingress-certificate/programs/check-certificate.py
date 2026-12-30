"""Proves the certificate before anything is written, and gives it with all its authorities (CLUSTER-ADDONS-65).

OpenShift gives the file of the ingress to its own parts and to every pod as the trust for the ingress. Many clients accept only a root
there, and only a root is still good after a renewal.
"""

import os
import re

from bootwright import kube, run, wait
from bootwright.call import Failure, write_private
from programs import controller

# What the cluster gives to every program that asks for the trust of the cluster: its own authorities and the declared ones.
TRUST = "v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed"
PEM = re.compile("-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", re.DOTALL)
# Only what the cluster trusts counts, and not what this computer trusts.
ONLY = ["-no-CApath", "-no-CAstore", "-CAfile"]


def program(call):
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    host = controller.until(call, "the cluster says its domain", lambda: controller.host(cluster))
    trust = controller.until(call, "the cluster says whom it trusts", lambda: trusted(cluster))
    call.output_secret("certificate", {"tls.crt": whole(call, host, trust), "tls.key": call.secret("tls", "tls.key")})


def remove(call):
    """It changed nothing."""


def trusted(cluster):
    # Between the authorities stand their names, and those are not always ASCII.
    found = PEM.findall(((cluster.get(*TRUST) or {}).get("data") or {}).get("ca-bundle.crt") or "")
    if not found:
        raise wait.NotYet("there is no ConfigMap trusted-ca-bundle yet")
    return "\n".join(found) + "\n"


def whole(call, host, trust):
    """The certificate, what stands between, and the root. `openssl` finds them in the input and in the trust, and brings them in order."""
    given, key = call.secret_file("tls", "tls.crt"), call.secret_file("tls", "tls.key")
    own, roots, chain = (os.path.join(call.private, name) for name in ("own.pem", "roots.pem", "chain.p12"))
    write_private(own, PEM.search(call.secret("tls", "tls.crt")).group() + "\n")
    write_private(roots, trust)
    # Without `-partial_chain`, only a root ends the chain.
    done = run.command(["openssl", "verify", *ONLY, roots, "-untrusted", given, "-purpose", "sslserver", "-verify_hostname", host, own], check=False)
    if done.code != 0:
        said = re.search(r" lookup: (.+)", done.err + done.out)
        refuse(host, said[1] if said else "`openssl` cannot verify it")
    # The file has the key too, and no password, like the file of the key itself.
    done = run.command(["openssl", "pkcs12", "-export", "-chain", *ONLY, roots, "-untrusted", given, "-in", own, "-inkey", key, "-passin", "pass:",
                        "-keypbe", "NONE", "-certpbe", "NONE", "-nomac", "-passout", "pass:", "-out", chain], check=False)
    if done.code != 0:
        refuse(host, "it does not fit its key")
    return "\n".join(PEM.findall(run.command(["openssl", "pkcs12", "-in", chain, "-nokeys", "-passin", "pass:"], quiet=True).out)) + "\n"


def refuse(host, reason):
    raise Failure("trust.tls-verification-failed", "The certificate of the input `tls` is no good for `*.%s`: %s. The names in it must have this"
                  " one, and `trustBundleRefs` of the cluster the root of its authority." % (host.partition(".")[2], reason))


# --- The same by hand ------------------------------------------------------------------------------------------------

CHECK = """\
%(host)skubectl --kubeconfig "%(cluster)s" --namespace openshift-config-managed \\
  get configmaps/trusted-ca-bundle --output 'jsonpath={.data.ca-bundle\\.crt}' > "$FILES/trust"
openssl x509 -in "%(certificate)s" > "$FILES/own"
openssl verify -no-CApath -no-CAstore -CAfile "$FILES/trust" \\
  -untrusted "%(certificate)s" -purpose sslserver \\
  -verify_hostname "$host" "$FILES/own" ||
  stop "The certificate is no good for *.$domain, or the cluster does not trust its root."
openssl pkcs12 -export -chain -no-CApath -no-CAstore -CAfile "$FILES/trust" \\
  -untrusted "%(certificate)s" -in "$FILES/own" \\
  -inkey "%(key)s" -passin pass: \\
  -keypbe NONE -certpbe NONE -nomac -passout pass: -out "$FILES/chain" ||
  stop 'The certificate does not fit its key.'
openssl pkcs12 -in "$FILES/chain" -nokeys -passin pass: > "$FILES/shown"
sed -n '/^-----BEGIN/,/^-----END/p' "$FILES/shown" \\
  > "%(whole)s"
cat "%(key)s" > "%(same)s"
"""


def runbook(call):
    names = {part: re.sub("[^A-Z0-9]", "_", "%s_CERTIFICATE_%s" % (call.inputs["prefix"], part.upper())) for part in ("tls.crt", "tls.key")}
    outputs = {part: "${%s_FILE}" % name for part, name in names.items()}
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "certificate": call.secret_file("tls", "tls.crt"),
             "key": call.secret_file("tls", "tls.key"), "whole": outputs["tls.crt"], "same": outputs["tls.key"]}
    return {"programs": ["kubectl", "openssl"], "outputs": {"certificate": outputs}, "instructions": [{
        "title": "Check the certificate", "makes": [*names.values()],
        "run": CHECK % dict(words, host=controller.HOST % {"cluster": words["cluster"], "probe": controller.PROBE}),
        "about": "It must be for the applications of this cluster, fit its key, and lead to a root that the cluster trusts. The block saves it "
                 "with its authorities, the root at the end: OpenShift gives them to every pod as the trust for the ingress."}]}
