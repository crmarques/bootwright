"""Checks the name and the certificate of the server before anything is installed. It changes nothing."""

import ipaddress
import socket
import ssl

from bootwright import http, kube
from bootwright.call import Failure

# Every name of the applications domain leads to the applications of the cluster, also through a load balancer before it.
PROBE = "bootwright-check."
CERTIFICATE = """
openssl verify -no-CApath -no-CAstore -CAfile "%(trust)s" -untrusted "%(certificate)s" \\
  -purpose sslserver -verify_hostname "%(host)s" "%(certificate)s"
public=$(openssl x509 -in "%(certificate)s" -noout -pubkey)
own=$(openssl pkey -in "%(key)s" -passin pass: -pubout)
[ "$public" = "$own" ] || stop 'The certificate does not fit its key.'
"""
ADDRESS = """
addresses() { getent ahosts "$1" | cut -d ' ' -f 1 | sort -u; }
found=$(addresses "%(host)s") ||
  stop 'The name of the server has no address. Correct the DNS record.'
fits=no
for right in %(right)s; do
  there=$(addresses "$right") || continue
  [ "$found" != "$there" ] || fits=yes
done
[ "$fits" = yes ] ||
  stop 'The name of the server does not lead to the applications of the cluster. Correct the DNS record.' \\
    "It leads to $found"
"""


def program(call):
    host = call.inputs["values"]["host"]
    call.step("Checking the certificate for %s" % host)
    try:
        handshake(host, call.secret_file("tls", "tls.crt"), call.secret_file("tls", "tls.key"), call.secret("trustBundle"))
    except ssl.SSLError as error:
        reason = getattr(error, "verify_message", "") or "it does not fit its key (%s)" % (error.reason or type(error).__name__)
        raise Failure("trust.tls-verification-failed", "The certificate of the input `tls` cannot be used for %s with"
                      " `trustBundle`: %s." % (host, reason.rstrip("."))) from None

    call.step("Checking the address of %s" % host)
    target = call.objects[call.inputs["target"]]
    declared, domain = kube.field(target, "spec.endpoints.ingress.address"), kube.field(target, "facts.appsDomain")
    right = [{str(ipaddress.ip_address(declared))}] if declared else []
    if domain:
        right.append(addresses(PROBE + domain))
    found = addresses(host)
    if not found or found not in right:
        raise Failure("input.invalid", "The name %s leads to %s and not to %s, the address for applications of `%s`."
                      " Correct the DNS record." % (
                          host, shown(found), " or ".join(map(shown, right)) or "any known address", call.inputs["target"]))


def remove(call):
    """The check has no effect."""


def runbook(call):
    target = call.objects[call.inputs["target"]]
    declared, domain = kube.field(target, "spec.endpoints.ingress.address"), kube.field(target, "facts.appsDomain")
    words = {"host": call.inputs["values"]["host"], "certificate": call.secret_file("tls", "tls.crt"),
             "key": call.secret_file("tls", "tls.key"), "trust": call.secret_file("trustBundle", "ca.crt"),
             "right": " ".join('"%s"' % one for one in (declared, domain and PROBE + domain) if one)}
    return {"programs": ["openssl", "getent"], "instructions": [
        {"title": "Check the certificate", "run": CERTIFICATE % words,
         "about": "It names the server, fits its key and is signed by an authority that the clients trust."},
        {"title": "Check the DNS record", "run": ADDRESS % words,
         "about": "The name of the server leads to the applications of this cluster."}]}


def handshake(host, certificate, key, trust):
    """A client that trusts `trust` meets a server with this certificate, in memory. So every client judges the same."""
    server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    # With a password it never asks a person for one.
    server.load_cert_chain(certificate, key, password="")
    client = http.Client("https://" + host, ca=trust).context
    to_client, to_server = ssl.MemoryBIO(), ssl.MemoryBIO()
    ends = [client.wrap_bio(to_client, to_server, server_hostname=host), server.wrap_bio(to_server, to_client, server_side=True)]
    while ends:
        for end in list(ends):
            try:
                end.do_handshake()
                ends.remove(end)
            except ssl.SSLWantReadError:
                pass


def addresses(name):
    try:
        return {entry[4][0] for entry in socket.getaddrinfo(name, 443, type=socket.SOCK_STREAM)}
    except socket.gaierror:
        return set()


def shown(found):
    return ", ".join(sorted(found)) or "no address"
