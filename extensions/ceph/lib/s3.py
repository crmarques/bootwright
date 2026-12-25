"""What runs on the administration host itself: making and deleting a bucket, and the look at the endpoint.

`host.program` and `host.unit` send these functions there. So a key that they read never leaves that host.
"""

import hashlib
import hmac
import http.client
import json
import re
import socket
import time

from bootwright import run
from bootwright.call import Failure
from bootwright.http import Client


def make_bucket(command, host, port, region, bucket):
    """Makes a bucket for the user whose key `command` prints. Gives the status of the gateway, or 0, and a reason."""
    shown = run.command(command, timeout=180, check=False, quiet=True)
    if shown.code:
        return [0, "Ceph does not show the key of the owner (exit code %d)" % shown.code]
    key = json.loads(shown.out)["keys"][0]
    path, sent = "/" + bucket, time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    headers = {"host": "%s:%d" % (host, port), "x-amz-content-sha256": hashlib.sha256(b"").hexdigest(),
               "x-amz-date": sent}
    headers["authorization"] = authorization("PUT", path, headers, key["access_key"], key["secret_key"], region)
    connection = http.client.HTTPConnection(host, port, timeout=60)
    try:
        connection.request("PUT", path, headers=headers)
        answer = connection.getresponse()
        reason = re.search(r"<Code>(\w+)</Code>", answer.read(65536).decode("utf-8", "replace"))
        return [answer.status, reason.group(1) if reason else ""]
    except (OSError, http.client.HTTPException) as error:
        return [0, "%s:%d does not answer: %s" % (host, port, type(error).__name__)]
    finally:
        connection.close()


def authorization(method, path, headers, access, secret, region, service="s3"):
    """The header `Authorization` of an S3 request without a body and a query (AWS Signature Version 4)."""
    sent, names = headers["x-amz-date"], ";".join(sorted(headers))
    lines = ["%s:%s" % (name, headers[name]) for name in sorted(headers)]
    request = "\n".join([method, path, ""] + lines + ["", names, hashlib.sha256(b"").hexdigest()])
    scope = "%s/%s/%s/aws4_request" % (sent[:8], region, service)
    text = "\n".join(["AWS4-HMAC-SHA256", sent, scope, hashlib.sha256(request.encode()).hexdigest()])
    key = ("AWS4" + secret).encode()
    for part in scope.split("/"):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    return "AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s" % (
        access, scope, names, hmac.new(key, text.encode(), hashlib.sha256).hexdigest())


def delete_bucket(command):
    """Runs the deletion. With many objects it takes hours, so it is a unit of the host."""
    result = run.command(command, check=False)
    if result.code:
        raise Failure("ceph.command", "Ceph could not delete the bucket: %s" % (
            (result.err or result.out).strip().splitlines() or ["exit code %d" % result.code])[-1])


def check_endpoint(name, address, port, authority):
    """Why a client on this host cannot use the endpoint, or ""."""
    try:
        found = sorted({one[4][0] for one in socket.getaddrinfo(name, port, type=socket.SOCK_STREAM)})
    except socket.gaierror:
        return "the administration host cannot resolve the name `%s`" % name
    if found != [address]:
        return "on the administration host `%s` resolves to %s instead of the virtual IP %s" % (
            name, ", ".join(found), address)
    try:
        Client("https://%s:%d" % (name, port), ca=authority or None, timeout=20).get("/", expect=(200,))
    except Failure as failure:
        return failure.message
    return ""
