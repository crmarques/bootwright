"""Waits until the controller answers on its address with its certificate (CLUSTER-ADDONS-32). It changes nothing."""

import ipaddress
import re
import socket
import ssl
import time

from bootwright import kube, wait
from bootwright.call import Failure

PORT = 443
# After so many seconds without any connection, the step no longer waits for one.
SILENT = 300
SPACE = "openshift-ingress"
# The operator puts this label on the Service of a controller. The pool selects it.
LABEL = "ingresscontroller.operator.openshift.io/owning-ingresscontroller"
# No route has this name, so the controller shows the certificate for every route without its own.
PROBE = "bootwright-check."
FIRST = re.compile(r"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", re.DOTALL)

FIND = """import ipaddress
import json
import sys

service, pool, *wanted = sys.argv[1:]
with open(service) as stream:
    status = json.load(stream).get("status", {})
with open(pool) as stream:
    ranges = json.load(stream)["spec"]["addresses"]
given = status.get("loadBalancer", {}).get("ingress") or []
found = [ipaddress.ip_address(one["ip"]) for one in given if one.get("ip")]
if not found:
    sys.exit("The Service has no address yet.")
for address in found:
    for one in ranges:
        first, _, last = one.partition("-")
        whole = None if last else ipaddress.ip_network(first, False)
        low = whole[0] if whole else ipaddress.ip_address(first.strip())
        high = whole[-1] if whole else ipaddress.ip_address(last.strip())
        if low.version == address.version and low <= address <= high:
            break
    else:
        sys.exit("%s is not in the pool." % address)
for address in map(ipaddress.ip_address, wanted):
    if address not in found:
        sys.exit("%s is not the address %s." % (found[0], address))
print(found[0])
"""
BY_HAND = """
kube() { kubectl --kubeconfig "%(cluster)s" "$@"; }
address() {
  kube get services "router-%(name)s" --namespace openshift-ingress \\
    --output json > "$FILES/service" || return 1
  kube get ipaddresspools.metallb.io "%(pool)s" --namespace metallb-system \\
    --output json > "$FILES/pool" || return 1
  python3 -I "$FILES/find.py" "$FILES/service" "$FILES/pool" %(address)s
}
available() {
  kube get ingresscontrollers.operator.openshift.io "%(name)s" \\
    --namespace openshift-ingress-operator --output json > "$FILES/controller" || return 1
  said=$(jq -r '[.status.conditions[]? | select(.type == "Available")][0]
    | if .status == "True" then "" else .message // "it did not report yet" end' \\
    "$FILES/controller")
  [ -z "$said" ] || { echo "The controller is not available: $said"; return 1; }
}
print() { openssl x509 -noout -fingerprint -sha256 -in "$1"; }
silent=$((SECONDS + 300))
answers() { # ADDRESS
  if ! timeout 10 bash -c ": < /dev/tcp/$1/%(port)d" 2> /dev/null; then
    echo "$1 does not answer this computer."
    [ ! -e "$FILES/reached" ] && [ "$SECONDS" -ge "$silent" ] || return 1
    echo "Is the segment closed for this computer? Then look from inside of it."
    return 0
  fi
  touch "$FILES/reached"
  case $1 in *:*) at="[$1]" ;; *) at=$1 ;; esac
  openssl s_client -connect "$at:%(port)d" -servername "bootwright-check.%(domain)s" \\
    < /dev/null > "$FILES/shown" 2> "$FILES/errors" ||
    { echo "$1 breaks the connection off."; return 1; }
  shown=$(print "$FILES/shown") || return 1
  [ "$shown" = "$(print "%(certificate)s")" ] ||
    { echo "$1 shows another certificate than the declared one."; return 1; }
}
address=$(retry 1200 address)
retry 1200 available
retry 1200 answers "$address"
"""


def program(call):
    cluster, values = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), call.inputs["values"]
    own = ssl.PEM_cert_to_DER_cert(FIRST.search(call.secret("tls", "tls.crt")).group())

    def until(what, look):
        return wait.until(call, what, look, every=kube.EVERY, passes=(kube.Unavailable,))

    address = until("the controller has an address", lambda: address_of(cluster, values))
    until("the controller is available", lambda: available(cluster, values["name"]))
    end, reached = time.monotonic() + SILENT, False

    def shown():
        nonlocal reached
        try:
            plain = connect(address)
        except wait.NotYet:
            if reached or time.monotonic() < end:
                raise
            call.note("Nobody has seen %s answer. The controller is available and has this address, but this computer gets no"
                      " connection to it. When the segment is closed for this computer, look from inside of it." % address)
            return True
        reached = True
        return answers(plain, address, PROBE + values["domain"], own)

    until("%s answers with the certificate" % address, shown)


def remove(call):
    """The check has no effect."""


def runbook(call):
    values = call.inputs["values"]
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "certificate": call.secret_file("tls", "tls.crt"),
             "name": values["name"], "domain": values["domain"], "pool": values["addressPool"], "port": PORT,
             "address": '"%s"' % values["address"] if values.get("address") else ""}
    return {"programs": ["jq", "kubectl", "openssl", "python3"], "instructions": [{
        "title": "Look for the answer of the controller", "files": {"find.py": FIND}, "run": BY_HAND % words,
        "about": "Its Service gets an address of the pool. The router answers there with the declared certificate."}]}


def address_of(cluster, values):
    """The address of the Service. One that is wrong stays wrong: MetalLB does not take it back by itself."""
    service, pool = "router-" + values["name"], values["addressPool"]
    given = cluster.get("metallb.io/v1beta1", "IPAddressPool", pool, "metallb-system")
    if given is None:
        raise wait.NotYet("there is no pool `%s`" % pool)
    found = cluster.get("v1", "Service", service, SPACE)
    if found is None:
        condition = kube.condition_of(controller(cluster, values["name"]) or {"metadata": {}}, "Admitted") or {}
        raise wait.NotYet("the controller is not admitted: %s" % condition.get("message") if condition.get("status") == "False"
                          else "the cluster did not make the Service %s yet" % service)
    addresses = [ipaddress.ip_address(one["ip"]) for one in kube.field(found, "status.loadBalancer.ingress") or [] if one.get("ip")]
    if not addresses:
        raise wait.NotYet(why(given["spec"], pool, found["metadata"].get("labels") or {}, values["name"])
                          or "the Service %s has no address yet" % service)
    for address in addresses:
        if not any(holds(one, address) for one in given["spec"]["addresses"]):
            raise Failure("addons.not-ready", "The Service %s has the address %s, which is not in the pool `%s`. Another pool gave it."
                          " Give that one `serviceSelectors` or `autoAssign: false`, then delete the Service." % (service, address, pool))
    wanted = values.get("address")
    if wanted and ipaddress.ip_address(wanted) not in addresses:
        raise Failure("addons.not-ready", "The Service %s has the address %s, not %s. Let the pool `%s` hold only this one." % (
            service, addresses[0], wanted, pool))
    return str(addresses[0])


def why(spec, pool, labels, name):
    """What in the pool keeps it from giving an address, as far as the pool shows it."""
    if spec.get("autoAssign") is False:
        return "the pool `%s` has `autoAssign: false`, so the controller gets nothing from it" % pool
    selectors = kube.field(spec, "serviceAllocation.serviceSelectors") or []
    if selectors and not any((one.get("matchLabels") or {}).items() <= labels.items() for one in selectors):
        return "no entry of `serviceSelectors` of the pool `%s` fits the label `%s: %s`" % (pool, LABEL, name)
    return ""


def holds(given, address):
    first, _, last = given.partition("-")
    if last:
        low, high = ipaddress.ip_address(first.strip()), ipaddress.ip_address(last.strip())
    else:
        whole = ipaddress.ip_network(first, strict=False)
        low, high = whole[0], whole[-1]
    return low.version == address.version and low <= address <= high


def available(cluster, name):
    found = controller(cluster, name)
    if not kube.holds(found, "Available"):
        condition = found and kube.condition_of(found, "Available") or {}
        raise wait.NotYet(condition.get("message") or "the cluster did not report on it yet")
    return True


def controller(cluster, name):
    return cluster.get("operator.openshift.io/v1", "IngressController", name, "openshift-ingress-operator")


def connect(address):
    try:
        return socket.create_connection((address, PORT), 10)
    except OSError as error:
        raise wait.NotYet("%s port %d does not answer this computer: %s" % (address, PORT, error)) from None


def answers(plain, address, host, own):
    # The bytes of the certificate are compared, so no authority and no name counts. The handshake proves the key.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    try:
        with plain, context.wrap_socket(plain, server_hostname=host) as connection:
            shown = connection.getpeercert(binary_form=True)
    except OSError as error:
        raise wait.NotYet("%s port %d breaks the connection off: %s" % (address, PORT, error)) from None
    if shown != own:
        raise wait.NotYet("%s shows another certificate than the input `tls`" % address)
    return True
