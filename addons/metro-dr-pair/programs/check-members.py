"""Checks what a pair needs before anything of it is written (METRO-DR-3). It changes nothing.

Both members keep the records of the pair in an object store of their own. The operators on the hub, and on each member, reach
these stores only when they trust the certificate there. They would say that a bucket is missing.
"""

import re

from bootwright import http, kube, wait
from bootwright.call import Failure

STORE = "route.openshift.io/v1", "Route", "s3", "openshift-storage"
# What the cluster gives to every program that asks for the trust of the cluster: its own authorities and the declared ones.
TRUST = "v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed"
PEM = re.compile("-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", re.DOTALL)
README = "`Trust` in the README of `metro-dr-pair` says how"


def program(call):
    same(call)
    clusters, members = everybody(call)
    stores = {name: ask(call, "`%s` has an object store" % name, lambda name=name: store(name, clusters[name])) for name in members}
    for name, cluster in clusters.items():
        trust = ask(call, "`%s` says whom it trusts" % name, lambda cluster=cluster: trusted(cluster))
        for owner, host in stores.items():
            ask(call, "`%s` can use the object store of `%s`" % (name, owner), lambda: reach(name, owner, host, trust))


def remove(call):
    """The check has no effect."""


def same(call):
    members, group = call.inputs["values"]["members"], call.objects[call.inputs["objects"]["pair"]]["spec"]["clusterRefs"]
    if sorted(members) != sorted(group):
        raise Failure("input.invalid", "The input `members` names %s, and the group of `pair` has %s. Both must be the same two clusters."
                      % (" and ".join(members), " and ".join(group)))


def everybody(call):
    """Each hub and each member that is not lost, and the names of these members."""
    logins = {name.partition("/")[2]: one["kubeconfig"] for name, one in call.inputs["clusters"].items()}
    clusters = {name: kube.Cluster(call, login) for name, login in sorted(logins.items())}
    return clusters, [name for name in call.inputs["values"]["members"] if name in clusters]


def ask(call, what, look):
    return wait.until(call, what, look, passes=(kube.Unavailable, http.Unreachable), code="addons.not-ready")


def store(name, cluster):
    host = kube.field(cluster.get(*STORE), "spec.host")
    if not host:
        raise wait.NotYet("Route/s3 in openshift-storage is not there. Its add-on needs `multiCloudGateway: true` on both members")
    return host


def trusted(cluster):
    text = ((cluster.get(*TRUST) or {}).get("data") or {}).get("ca-bundle.crt") or ""
    # Between the authorities stand their names, and those are not always ASCII.
    return "\n".join(PEM.findall(text))


def reach(name, owner, host, trust):
    try:
        answer = http.Client("https://" + host, ca=trust).get("/", expect=range(100, 600))
    except http.Untrusted as error:
        raise Failure(error.code, "`%s` does not trust the object store of `%s`. %s %s." % (name, owner, error.message, README)) from None
    if answer.status >= 500:
        raise wait.NotYet("%s answers with the status %d" % (host, answer.status))
    return True


# --- The same by hand ------------------------------------------------------------------------------------------------

PORT, LIMIT = 443, 900  # seconds, as in addon.yaml
CHECK = """\
look() { # LOGIN NAMESPACE NAME FIELD
  kubectl --kubeconfig "$1" --namespace "$2" get "$3" --output "jsonpath={$4}"
}
stores() { # of each member, where its store is
  local host
%(stores)s
}
uses() { # NAME LOGIN: whether this cluster trusts the object store of each member
  local owner host
  look "$2" openshift-config-managed configmaps/trusted-ca-bundle '.data.ca-bundle\\.crt' > "$FILES/trust"
  while read -r owner host; do
    openssl s_client -connect "$host:%(port)d" -servername "$host" -verify_hostname "$host" \\
      -CAfile "$FILES/trust" -no-CApath -no-CAstore -partial_chain -verify_return_error \\
      < /dev/null > "$FILES/said" 2>&1 || {
      grep -m 1 -i 'verif' "$FILES/said" || tail -n 1 "$FILES/said"
      echo "$1 cannot use the object store of $owner. See Trust in the README of metro-dr-pair."
      return 1
    }
  done < "$FILES/stores"
}
retry %(limit)d stores
"""
STORES = """\
  host=$(look "%s" openshift-storage routes.route.openshift.io/s3 .spec.host)
  [ -n "$host" ] || { echo "The store of %s has no address yet."; return 1; }
  echo "%s $host" %s "$FILES/stores"\
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the last block of the pair ends only when it works
    same(call.real)
    logins = {name.partition("/")[2]: one["kubeconfig"] for name, one in sorted(call.inputs["clusters"].items())}
    members = call.real.inputs["values"]["members"]
    text = CHECK % {"port": PORT, "limit": LIMIT, "stores": "\n".join(
        STORES % (logins[name], name, name, ">>" if number else ">") for number, name in enumerate(members))}
    text += "".join('retry %d uses %s "%s"\n' % (LIMIT, name, login) for name, login in logins.items())
    return {"programs": ["kubectl", "openssl"], "instructions": [{
        "title": "Check the object stores of both clusters", "run": text,
        "about": "The hubs and both clusters must trust the certificate of each store. The block changes nothing."}]}
