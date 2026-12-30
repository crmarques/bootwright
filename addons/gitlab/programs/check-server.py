"""Checks what GitLab would only show after its long start, and gives what it reads (GITLAB-37, GITLAB-38).

It changes nothing on the clusters. In each bucket it writes one small object and deletes it.
"""

import base64
import binascii
import ipaddress
import json
import re
import socket
import ssl

from bootwright import http, kube, run
from bootwright.call import Failure
from programs import keys, probe

SPACE, KEYS, FILE = "gitlab-system", "gitlab-rails-secret", "secrets.yml"
SERVERS = {"databaseTLS": "postgres.gitlab-system.svc", "redisTLS": "redis.gitlab-system.svc"}
USER = "gitlab"  # of the database
# Every name of the applications domain leads to the applications of the cluster, also through a load balancer before it.
PROBE = "bootwright-check."
# What the backup tool of GitLab reads: it is `s3cmd`.
BACKUP = """[default]
access_key = %s
secret_key = %s
host_base = %s
host_bucket = %s
use_https = True
check_ssl_certificate = True
check_ssl_hostname = True
"""


def program(call):
    values = call.inputs["values"]
    host, prefix, gateway = values["host"], values["bucketPrefix"], values["gateway"]
    buckets = {name: reference.partition("/")[2] for name, reference in call.inputs["objects"].items()}
    wrong = ["`%s` is `%s` and not `%s-%s`" % (name, bucket, prefix, name.lower())
             for name, bucket in sorted(buckets.items()) if bucket != "%s-%s" % (prefix, name.lower())]
    if wrong:
        raise Failure("input.invalid", "GitLab finds its buckets by their names, but the input %s." % ", ".join(wrong))
    if len(call.secret("encryptionKey")) < keys.SHORTEST:
        raise Failure("input.invalid", "The Secret of the input `encryptionKey` is shorter than %d characters." % keys.SHORTEST)

    call.step("Checking the certificates")
    trust = call.secret("trustBundle")
    for name, server in dict(tls=host, **SERVERS).items():
        meets(call, name, server, trust)
    meets(call, "clientTLS", SERVERS["databaseTLS"], trust, client=True)

    call.step("Checking the address of %s" % host)
    right, what = leads(call, members(call)[0])
    right = [there for there in map(addresses, right) if there]
    found = addresses(host)
    if not found or found not in right:
        raise Failure("input.invalid", "The name %s leads to %s and not to %s, %s. Correct the DNS record." % (
            host, shown(found), " or ".join(map(shown, right)) or "any known address", what))

    call.step("Checking %d buckets on %s" % (len(buckets), gateway))
    login = call.secret("storage", "username"), call.secret("storage", "password")
    client = http.Client("https://" + gateway, ca=trust)
    run.each(lambda bucket: check_bucket(client, gateway, login, bucket), sorted(buckets.values()))

    call.step("Looking for the keys of GitLab")
    call.output_secret("encryptionKeys", {FILE: known(call) or keys.document(
        call.secret("encryptionKey"), run.command(["openssl", "genrsa", "2048"], quiet=True).out)})
    call.output_secret("databaseLogin", {
        "password": call.secret("database"), "client.crt": call.secret("clientTLS", "tls.crt"),
        "client.key": call.secret("clientTLS", "tls.key"), "ca.crt": trust})
    call.output_secret("objectStorage", {"connection": connection(login, gateway)})
    call.output_secret("backupStorage", {"config": BACKUP % (*login, gateway, gateway)})


def remove(call):
    """The check has no effect."""


def members(call):
    """The cluster on which GitLab runs, then the others of its group. One that is lost is not among the clusters of the call."""
    target = call.inputs["target"]
    first = target if target.startswith("KubernetesCluster/") else "KubernetesCluster/" + call.objects[target]["spec"]["primaryRef"]
    return [first] + sorted(set(call.inputs["clusters"]) - {first})


def leads(call, cluster):
    """Where the name of the server must lead: each right one as an address or a name, and what they are."""
    address = call.inputs["values"].get("address")
    if address:
        return [address], "the input `address`"
    declared = kube.field(call.objects[cluster], "spec.endpoints.ingress.address")
    domain = kube.field(call.objects[cluster], "facts.appsDomain")
    return [one for one in (declared, domain and PROBE + domain) if one], "the address for applications of `%s`" % cluster


def known(call):
    """The keys that a member has. The operator can have added one that the token does not give, after an upgrade."""
    for name in members(call):
        found = kube.Cluster(call, call.inputs["clusters"][name]["kubeconfig"]).get("v1", "Secret", KEYS, SPACE)
        text = ((found or {}).get("data") or {}).get(FILE)
        if text:
            try:
                return base64.b64decode(text, validate=True).decode("utf-8")
            except (binascii.Error, UnicodeDecodeError):
                raise Failure("build.failed", "Secret/%s in %s of `%s` is not valid." % (KEYS, SPACE, name)) from None
    return None


def meets(call, name, server, trust, client=False):
    """Whether the certificate of an input works: for the server with this name, or for the user of the database."""
    pair = call.secret_file(name, "tls.crt"), call.secret_file(name, "tls.key")
    other = (call.secret_file("databaseTLS", "tls.crt"), call.secret_file("databaseTLS", "tls.key")) if client else pair
    try:
        shown_name = handshake(server, other, trust, pair if client else None)
    except ssl.SSLError as error:
        reason = getattr(error, "verify_message", "") or "it does not fit its key (%s)" % (error.reason or type(error).__name__)
        raise Failure("trust.tls-verification-failed", "The certificate of the input `%s` cannot be used for %s with `trustBundle`: %s." % (
            name, "the database" if client else server, reason.rstrip("."))) from None
    if client and shown_name != USER:
        raise Failure("input.invalid", "The common name of the certificate of the input `%s` must be `%s`. It is `%s`." % (name, USER, shown_name))


def handshake(host, pair, trust, own=None):
    """A client that trusts `trust` meets a server with this certificate, in memory. So every client judges the same. With `own`, the
    server also wants the certificate of the client. Gives the common name in it."""
    server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    # With a password it never asks a person for one.
    server.load_cert_chain(*pair, password="")
    context = http.Client("https://" + host, ca=trust).context
    if own:
        server.verify_mode = ssl.CERT_REQUIRED
        server.load_verify_locations(cadata=trust)
        context.load_cert_chain(*own, password="")
    to_client, to_server = ssl.MemoryBIO(), ssl.MemoryBIO()
    here, there = context.wrap_bio(to_client, to_server, server_hostname=host), server.wrap_bio(to_server, to_client, server_side=True)
    ends = [here, there]
    while ends:
        for end in list(ends):
            try:
                end.do_handshake()
                ends.remove(end)
            except ssl.SSLWantReadError:
                pass
    return next((value for part in (there.getpeercert() or {}).get("subject", ()) for name, value in part if name == "commonName"), "")


def addresses(name):
    """Those of a name. An address stands for itself."""
    try:
        return {str(ipaddress.ip_address(name))}
    except ValueError:
        pass
    try:
        return {entry[4][0] for entry in socket.getaddrinfo(name, 443, type=socket.SOCK_STREAM)}
    except socket.gaierror:
        return set()


def shown(found):
    return ", ".join(sorted(found)) or "no address"


def connection(login, gateway):
    """What GitLab reads for its buckets."""
    fields = {"provider": "AWS", "region": probe.REGION, "aws_access_key_id": login[0], "aws_secret_access_key": login[1],
              "endpoint": "https://" + gateway, "path_style": True, "aws_signature_version": 4}
    return "".join("%s: %s\n" % (name, json.dumps(value)) for name, value in fields.items())


def check_bucket(client, gateway, login, bucket):
    def send(method, path, body):
        headers = probe.signed(method, gateway, path, body, login)
        return client.request(method, path, data=body or None, headers=headers, tries=3).body

    if not probe.works(send, bucket):
        raise Failure("addons.not-ready", "The bucket `%s` gives another content than was written." % bucket)


# --- The same by hand ------------------------------------------------------------------------------------------------

CERTIFICATES = """
fits() { # CERTIFICATE KEY PURPOSE...
  local certificate=$1 key=$2 public own
  shift 2
  openssl verify -no-CApath -no-CAstore -CAfile "%(trust)s" -untrusted "$certificate" \\
    -purpose "$@" "$certificate"
  public=$(openssl x509 -in "$certificate" -noout -pubkey)
  own=$(openssl pkey -in "$key" -passin pass: -pubout)
  [ "$public" = "$own" ] || stop 'The certificate does not fit its key.'
}
fits %(tls)s \\
  sslserver -verify_hostname "%(host)s"
fits %(databaseTLS)s \\
  sslserver -verify_hostname postgres.gitlab-system.svc
fits %(redisTLS)s \\
  sslserver -verify_hostname redis.gitlab-system.svc
fits %(clientTLS)s sslclient
name=$(openssl x509 -in "%(client)s" -noout -subject -nameopt multiline |
  sed -n 's/^ *commonName *= //p')
[ "$name" = gitlab ] ||
  stop "The common name of the client certificate must be gitlab. It is $name"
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
  stop 'The name of the server leads to another place. Correct the DNS record.' \\
    "It leads to $found"
"""
BUCKETS = """
python3 -I "$FILES/probe.py" "%(gateway)s" "%(trust)s" \\
  "%(user)s" "%(key)s" \\
  %(buckets)s
"""
SAVE = """
for one in %(members)s; do
  kubectl --kubeconfig "$one" --namespace gitlab-system get secret gitlab-rails-secret \\
    --ignore-not-found --output 'jsonpath={.data.secrets\\.yml}' |
    base64 --decode > "%(keys)s"
  [ ! -s "%(keys)s" ] || break
done
if [ ! -s "%(keys)s" ]; then
  openssl genrsa -out "$FILES/signing" 2048 2> /dev/null
  python3 -I "$FILES/keys.py" \\
    "%(token)s" "$FILES/signing" \\
    > "%(keys)s"
fi
"""


def runbook(call):
    values, prefix, clusters = call.inputs["values"], call.inputs["prefix"], members(call.real)
    pairs = {name: '"%s" \\\n  "%s"' % (call.secret_file(name, "tls.crt"), call.secret_file(name, "tls.key"))
             for name in ("tls", "clientTLS", *SERVERS)}
    gateway, trust = values["gateway"], call.secret_file("trustBundle", "ca.crt")
    login = call.secret("storage", "username"), call.secret("storage", "password")
    given = {"databaseLogin": {"password": call.secret_file("database"), "client.crt": call.secret_file("clientTLS", "tls.crt"),
                               "client.key": call.secret_file("clientTLS", "tls.key"), "ca.crt": trust},
             "objectStorage": {"connection": "$FILES/connection"}, "backupStorage": {"config": "$FILES/backup"}, "encryptionKeys": {FILE: ""}}
    names = {(output, part): re.sub("[^A-Z0-9]", "_", "%s_%s_%s" % (prefix, output.upper(), part.upper()))
             for output, parts in given.items() for part in parts}
    words = dict(pairs, host=values["host"], trust=trust, client=call.secret_file("clientTLS", "tls.crt"),
                 right=" ".join('"%s"' % one for one in leads(call, clusters[0])[0]), gateway=gateway,
                 user=call.secret_file("storage", "username"), key=call.secret_file("storage", "password"),
                 buckets=" \\\n  ".join('"%s-%s"' % (values["bucketPrefix"], name.lower()) for name in sorted(call.inputs["objects"])),
                 members=" ".join('"%s"' % call.inputs["clusters"][name]["kubeconfig"] for name in clusters),
                 token=call.secret_file("encryptionKey"), keys="${%s_FILE}" % names["encryptionKeys", FILE])
    code = {}
    for module in (probe, keys):
        with open(module.__file__, encoding="utf-8") as stream:
            code[module] = stream.read()
    return {
        "programs": ["base64", "getent", "kubectl", "openssl", "python3"],
        "outputs": {output: {part: "${%s_FILE}" % names[output, part] for part in parts} for output, parts in given.items()},
        "instructions": [
            {"title": "Check the certificates", "run": CERTIFICATES % words,
             "about": "Each one names its server or its user, fits its key, and is signed by an authority that the others trust."},
            {"title": "Check the DNS record", "run": ADDRESS % words,
             "about": "The name of the server leads to the load balancer before the clusters. Without one, it leads to the applications of "
                      "the cluster."},
            {"title": "Check the buckets", "files": {"probe.py": code[probe]}, "run": BUCKETS % words,
             "about": "Each bucket takes one small object, gives it back and deletes it."},
            {"title": "Save the logins of GitLab",
             "makes": [name for (output, _), name in names.items() if output != "encryptionKeys"],
             "files": {"connection": connection(login, gateway), "backup": BACKUP % (*login, gateway, gateway)},
             "run": "\n".join('cat "%s" > "${%s_FILE}"' % (source, names[output, part])
                              for output, parts in given.items() for part, source in parts.items() if source)},
            {"title": "Save the keys of GitLab", "makes": [names["encryptionKeys", FILE]], "files": {"keys.py": code[keys]}, "run": SAVE % words,
             "about": "They encrypt logins and tokens in the database. A cluster of the group that has them already gives them. Else they "
                      "come from the token `encryptionKey`."}]}
