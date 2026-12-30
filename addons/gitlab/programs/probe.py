"""Tries a bucket: one small object is written, read and deleted.

The program of the step uses it, and a person who follows the runbook runs the same file. So it needs only the standard
library:

    python3 -I probe.py GATEWAY CA_FILE USERNAME_FILE PASSWORD_FILE BUCKET...
"""

import contextlib
import hashlib
import hmac
import http.client
import secrets
import ssl
import sys
import time

REGION = "us-east-1"


def works(send, bucket):
    """Whether the bucket gives back what was written. `send` gets a method, a path and a body, and gives the body of
    the answer. It raises for every answer that is no success."""
    path, body = "/%s/bootwright-probe-%s" % (bucket, secrets.token_hex(8)), secrets.token_hex(16).encode("ascii")
    try:
        send("PUT", path, body)
        found = send("GET", path, b"")
    except BaseException:
        # Nobody knows whether it was written. The first error counts, not that of the clean-up.
        with contextlib.suppress(Exception):
            send("DELETE", path, b"")
        raise
    send("DELETE", path, b"")
    return found == body


def signed(method, host, path, body, login, now=None):
    """The headers of a request to S3 in Signature Version 4."""
    now = now or time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    digest = hashlib.sha256(body).hexdigest()
    headers = {"host": host, "x-amz-content-sha256": digest, "x-amz-date": now}
    names, scope = ";".join(headers), [now[:8], REGION, "s3", "aws4_request"]
    request = "\n".join([method, path, "", *("%s:%s" % one for one in headers.items()), "", names, digest])
    text = "\n".join(["AWS4-HMAC-SHA256", now, "/".join(scope), hashlib.sha256(request.encode("utf-8")).hexdigest()])
    key = ("AWS4" + login[1]).encode("utf-8")
    for part in scope + [text]:
        key = hmac.new(key, part.encode("utf-8"), hashlib.sha256).digest()
    return dict(headers, Authorization="AWS4-HMAC-SHA256 Credential=%s, SignedHeaders=%s, Signature=%s" % (
        "/".join([login[0]] + scope), names, key.hex()))


def main(gateway, trust, username, password, *buckets):
    login = []
    for file in (username, password):
        with open(file, encoding="utf-8", newline="") as stream:
            login.append(stream.read())
    # It judges a certificate as the helper `http` of the program does.
    context = ssl.create_default_context(cafile=trust)
    context.verify_flags &= ~ssl.VERIFY_X509_STRICT
    context.verify_flags |= getattr(ssl, "VERIFY_X509_PARTIAL_CHAIN", 0x80000)

    def send(method, path, body):
        connection = http.client.HTTPSConnection(gateway, timeout=30, context=context)
        with contextlib.closing(connection):
            connection.request(method, path, body or None, signed(method, gateway, path, body, login))
            answer = connection.getresponse()
            found = answer.read()
        if answer.status not in (200, 204):
            raise http.client.HTTPException("the gateway answers %s with status %d" % (method, answer.status))
        return found

    for bucket in buckets:
        try:
            if not works(send, bucket):
                sys.exit("The bucket %s gives another content than was written." % bucket)
        except (OSError, http.client.HTTPException) as error:
            sys.exit("The bucket %s does not work: %s." % (bucket, str(error) or type(error).__name__))


if __name__ == "__main__":
    main(*sys.argv[1:])
