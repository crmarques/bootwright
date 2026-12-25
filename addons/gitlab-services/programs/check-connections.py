"""Tries the database, Redis and every bucket as GitLab will use them, and gives the connection values.

It changes nothing on the cluster. In each bucket it writes one small object and deletes it.
"""

import base64
import contextlib
import json
import os
import re
import socket
import ssl
import subprocess

from bootwright import http, kube, run
from bootwright.call import Failure, NoAnswer
from programs import probe

NAMESPACE = "gitlab-services"
EXTENSIONS = {"amcheck", "btree_gist", "pg_trgm"}
REDIS = "redis.gitlab-services.svc"
# `psql` runs in the pod of the database, over the name that GitLab uses. It gets the login on its standard input, one
# line per value. The last line proves that it came to its end.
QUERY = r"""
umask 077
folder=$(mktemp -d) || exit 0
trap 'rm -f "$folder/client.crt" "$folder/client.key"; rmdir "$folder"' EXIT
value() { read -r line; printf %s "$line" | base64 -d; }
PGPASSWORD=$(value); export PGPASSWORD
value > "$folder/client.crt"
value > "$folder/client.key"
psql -XAtw -c 'select extname from pg_extension' \
  "host=postgres.gitlab-services.svc dbname=gitlabhq_production user=gitlab connect_timeout=15 \
  sslmode=verify-full sslrootcert=/trust/ca.crt sslcert=$folder/client.crt sslkey=$folder/client.key" 2>&1 && echo complete
exit 0
"""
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
# For a person. `redis-cli` does not compare the name, so `openssl` does it with the declared certificate.
DATABASE_BY_HAND = """
for part in %(login)s; do
  base64 --wrap 0 "$part" >> "$FILES/login"
  echo >> "$FILES/login"
done
query=$(cat "$FILES/query.sh")
said=$(kubectl --kubeconfig "%(cluster)s" exec --stdin --namespace gitlab-services \\
  statefulset/postgres -- sh -c "$query" < "$FILES/login")
for line in %(extensions)s complete; do
  grep -qx "$line" <<< "$said" || stop "The user gitlab cannot work with PostgreSQL. $line is missing: $said"
done
"""
ASK_REDIS = """ask() { redis-cli --tls --cacert /trust/ca.crt -h redis.gitlab-services.svc ping 2>&1; }
ask
REDISCLI_AUTH=$(cat)
export REDISCLI_AUTH
ask
exit 0
"""
REDIS_BY_HAND = """
openssl verify -no-CApath -no-CAstore -CAfile "%(trust)s" -untrusted "%(certificate)s" \\
  -purpose sslserver -verify_hostname redis.gitlab-services.svc "%(certificate)s"
query=$(cat "$FILES/ask.sh")
said=$(kubectl --kubeconfig "%(cluster)s" exec --stdin --namespace gitlab-services \\
  statefulset/redis -- sh -c "$query" < "%(password)s")
[[ $said == 'NOAUTH Authentication required.'*PONG ]] ||
  stop "Redis must refuse a client without the password and answer one with it. It says: $said"
"""
BUCKETS_BY_HAND = """
python3 -I "$FILES/probe.py" "%(gateway)s" "%(trust)s" \\
  "%(user)s" "%(key)s" \\
  %(buckets)s
"""


def program(call):
    prefix, gateway = call.inputs["values"]["bucketPrefix"], call.inputs["values"]["gateway"]
    buckets = {name: reference.partition("/")[2] for name, reference in call.inputs["objects"].items()}
    wrong = ["`%s` is `%s` and not `%s-%s`" % (name, bucket, prefix, name.lower())
             for name, bucket in sorted(buckets.items()) if bucket != "%s-%s" % (prefix, name.lower())]
    if wrong:
        raise Failure("input.invalid", "GitLab finds its buckets by their names, but the input %s." % ", ".join(wrong))
    if call.secret("database", "username") != "gitlab":
        raise Failure("input.invalid", "The user in the Secret of the input `database` must be `gitlab`.")

    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    call.step("Checking PostgreSQL")
    check_database(cluster, [
        call.secret("database", "password"), call.secret("clientTLS", "tls.crt"), call.secret("clientTLS", "tls.key")])
    call.step("Checking Redis")
    check_redis(cluster, call.secret("trust"), call.secret("redis"))
    call.step("Checking %d buckets on %s" % (len(buckets), gateway))
    login = call.secret("storage", "username"), call.secret("storage", "password")
    client = http.Client("https://" + gateway, ca=call.secret("trust"))
    run.each(lambda bucket: check_bucket(client, gateway, login, bucket), sorted(buckets.values()))

    call.output_secret("databasePassword", {
        "password": call.secret("database", "password"), "client.crt": call.secret("clientTLS", "tls.crt"),
        "client.key": call.secret("clientTLS", "tls.key"), "ca.crt": call.secret("trust")})
    call.output_secret("redisPassword", {"password": call.secret("redis")})
    call.output_secret("objectStorageConnection", {"connection": connection(login, gateway)})
    call.output_secret("backupStorageConfig", {"config": BACKUP % (*login, gateway, gateway)})


def connection(login, gateway):
    """What GitLab reads for its buckets."""
    fields = {"provider": "AWS", "region": probe.REGION, "aws_access_key_id": login[0], "aws_secret_access_key": login[1],
              "endpoint": "https://" + gateway, "path_style": True, "aws_signature_version": 4}
    return "".join("%s: %s\n" % (name, json.dumps(value)) for name, value in fields.items())


def remove(call):
    """The check has no effect."""


def runbook(call):
    gateway, prefix = call.inputs["values"]["gateway"], call.inputs["prefix"]
    login, trust = (call.secret("storage", "username"), call.secret("storage", "password")), call.secret_file("trust", "ca.crt")
    database = {"password": call.secret_file("database", "password"), "client.crt": call.secret_file("clientTLS", "tls.crt"),
                "client.key": call.secret_file("clientTLS", "tls.key")}
    redis = call.secret_file("redis", "token")
    words = {"cluster": call.inputs["cluster"]["kubeconfig"], "trust": trust, "password": redis,
             "certificate": call.secret_file("redisTLS", "tls.crt"), "gateway": gateway,
             "user": call.secret_file("storage", "username"), "key": call.secret_file("storage", "password"),
             "login": " ".join('"%s"' % file for file in database.values()), "extensions": " ".join(sorted(EXTENSIONS)),
             "buckets": " \\\n  ".join('"%s-%s"' % (call.inputs["values"]["bucketPrefix"], name.lower())
                                      for name in sorted(call.inputs["objects"]))}
    given = {"databasePassword": dict(database, **{"ca.crt": trust}), "redisPassword": {"password": redis},
             "objectStorageConnection": {"connection": "$FILES/connection"}, "backupStorageConfig": {"config": "$FILES/backup"}}
    names = {(output, part): re.sub("[^A-Z0-9]", "_", "%s_%s_%s" % (prefix, output.upper(), part.upper()))
             for output, parts in given.items() for part in parts}
    with open(probe.__file__, encoding="utf-8") as stream:
        code = stream.read()
    return {
        "programs": ["kubectl", "openssl", "python3"],
        "outputs": {output: {part: "${%s_FILE}" % names[output, part] for part in parts} for output, parts in given.items()},
        "instructions": [
            {"title": "Check PostgreSQL", "files": {"query.sh": QUERY}, "run": DATABASE_BY_HAND % words,
             "about": "The user of GitLab logs in from the pod of the database, with its password and its certificate."},
            {"title": "Check Redis", "files": {"ask.sh": ASK_REDIS}, "run": REDIS_BY_HAND % words,
             "about": "It refuses a client without the password and answers one with it."},
            {"title": "Check the buckets", "files": {"probe.py": code}, "run": BUCKETS_BY_HAND % words,
             "about": "Each bucket takes one small object, gives it back and deletes it."},
            {"title": "Save the connection values for GitLab", "makes": list(names.values()),
             "files": {"connection": connection(login, gateway), "backup": BACKUP % (*login, gateway, gateway)},
             "run": "\n".join('cat "%s" > "${%s_FILE}"' % (source, names[output, part])
                              for output, parts in given.items() for part, source in parts.items())}]}


def check_database(cluster, login):
    lines = "".join(base64.b64encode(value.encode("utf-8")).decode("ascii") + "\n" for value in login)
    argv = ["exec", "-i", "-n", NAMESPACE, "statefulset/postgres", "--", "sh", "-c", QUERY]
    said = cluster.command(argv, input=lines)
    found = set(said.split("\n"))
    if "complete" not in found:
        raise Failure("addons.not-ready", "The user `gitlab` cannot work with PostgreSQL: %s" % (said or "no answer."))
    if not EXTENSIONS <= found:
        raise Failure("addons.not-ready", "The database `gitlabhq_production` lacks the extensions %s." % (
            ", ".join(sorted(EXTENSIONS - found))))


def check_redis(cluster, trust, password):
    """No client in the image checks the name in a certificate, so this one does."""
    context = http.Client("https://" + REDIS, ca=trust).context
    password = password.encode("utf-8")
    try:
        with forwarded(cluster, "redis", 6379) as port, socket.create_connection(("127.0.0.1", port), 30) as plain, \
                context.wrap_socket(plain, server_hostname=REDIS) as connection, connection.makefile("rb") as answers:
            def ask(*words):
                connection.sendall(b"*%d\r\n" % len(words) + b"".join(b"$%d\r\n%s\r\n" % (len(word), word) for word in words))
                said = answers.readline().decode("utf-8", "replace").strip()
                if not said:
                    raise NoAnswer("Redis closes the connection without an answer.")
                return said

            said = [ask(b"PING"), ask(b"AUTH", password), ask(b"PING")]
    except ssl.SSLCertVerificationError as error:
        raise Failure("trust.tls-verification-failed", "The certificate that Redis shows cannot be trusted for %s: %s." % (
            REDIS, error.verify_message.rstrip("."))) from None
    except OSError as error:
        raise NoAnswer("Redis gives no answer: %s." % (error.strerror or type(error).__name__)) from None
    if not said[0].startswith("-NOAUTH"):
        raise Failure("addons.not-ready", "Redis does not refuse a client without a password. It says `%s`." % said[0])
    if said[1:] != ["+OK", "+PONG"]:
        raise Failure("addons.not-ready", "Redis does not take the declared password. It says `%s`." % "`, `".join(said[1:]))


@contextlib.contextmanager
def forwarded(cluster, service, port):
    """A port on 127.0.0.1 that leads to a service of the cluster."""
    argv = [cluster.client, "--kubeconfig", cluster.kubeconfig, "-n", NAMESPACE, "port-forward", "--address=127.0.0.1",
            "service/" + service, ":%d" % port]
    environment = {name: os.environ[name] for name in run.ENVIRONMENT if name in os.environ}
    process = subprocess.Popen(
        argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env=environment)
    try:
        said = process.stdout.readline()
        found = re.match(r"Forwarding from 127\.0\.0\.1:(\d+) ", said)
        if not found:
            raise NoAnswer("The cluster does not connect to the service `%s`: %s" % (service, said.strip() or "it says nothing."))
        yield int(found[1])
    finally:
        process.kill()
        process.communicate()


def check_bucket(client, gateway, login, bucket):
    def send(method, path, body):
        headers = probe.signed(method, gateway, path, body, login)
        return client.request(method, path, data=body or None, headers=headers, tries=3).body

    if not probe.works(send, bucket):
        raise Failure("addons.not-ready", "The bucket `%s` gives another content than was written." % bucket)
