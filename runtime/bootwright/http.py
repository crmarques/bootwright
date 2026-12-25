"""An HTTPS client that sends a login to one server only, follows no redirect, and says exactly what went wrong."""

import base64
import hashlib
import http.client
import json
import os
import re
import socket
import ssl
import time
import urllib.parse

from bootwright import run
from bootwright.call import Failure, NoAnswer, pause

MAX_BODY = 64 << 20
# A read may be repeated after these: the server is there, but busy. A login that was refused never may.
BUSY = (429, 500, 502, 503, 504)


class Unreachable(NoAnswer):
    """No answer came. `kind` is `name`, `route`, `refused`, `timeout` or `lost`. `sent` says whether the
    server may have got the request: when it is false, a change can be sent again."""

    def __init__(self, kind, sent, message):
        super().__init__(message)
        self.kind, self.sent = kind, sent


class Untrusted(NoAnswer):
    """The certificate of the server cannot be trusted. Nothing was sent, and waiting does not help."""

    def __init__(self, message):
        super().__init__(message, code="trust.tls-verification-failed")


class Status(Failure):
    """The server answered with a status that was not expected. `answer` holds it."""

    def __init__(self, message, answer, code="build.failed"):
        super().__init__(code, message, answer.text)
        self.answer, self.status = answer, answer.status


class LoginRefused(Status):
    """Status 401 or 403. Do not try again: many servers lock the account."""


class Answer:
    """`status`, `headers` (names in lower case), `body` (bytes) and `text`."""

    def __init__(self, status, headers, body):
        self.status, self.headers, self.body = status, headers, body

    @property
    def text(self):
        return self.body.decode("utf-8", "replace")

    def json(self):
        try:
            return json.loads(self.body)
        except ValueError:
            raise NoAnswer("The server answered with status %d and something that is no JSON." % self.status, self.text) from None


class Client:
    """Requests to one server.

    `ca` is the text of a bundle in PEM. It replaces the authorities of the system, which count only with `None`.
    `certificate` is one certificate in PEM: the server must show exactly this one, whatever its name, its dates and its
    issuer are. `verify=False` checks nothing: only for a server that the input declares so. The environment is never
    asked for a proxy. The login is `user` with `password`, or `token`. `timeout` limits a request with its whole answer.
    """

    def __init__(self, url, ca=None, verify=True, certificate=None, user=None, password=None, token=None, timeout=30):
        parts = urllib.parse.urlsplit(url)
        if parts.scheme != "https" or not parts.hostname or parts.username is not None:
            raise ValueError("an address such as https://host.example.com:8443/path is needed, without a login")
        self.host, self.port = parts.hostname, parts.port or 443
        self.base, self.timeout = parts.path.rstrip("/"), timeout
        self.name = "%s:%d" % (self.host, self.port)
        if certificate is not None and (ca is not None or not verify):
            raise ValueError("`certificate` goes neither with `ca` nor with `verify=False`")
        self.certificate = _one_certificate(certificate) if certificate is not None else None
        self.context = _trust(ca, verify and certificate is None)
        self.headers = {"Accept": "application/json", "User-Agent": "bootwright"}
        if token is not None:
            self.headers["Authorization"] = "Bearer " + token
        elif user is not None:
            self.headers["Authorization"] = "Basic " + _basic(user, password)

    def get(self, path="", **more):
        return self.request("GET", path, **more)

    def post(self, path, **more):
        return self.request("POST", path, **more)

    def request(self, method, path="", json=None, data=None, headers=None, expect=(200, 201, 202, 204), timeout=None, tries=1):
        """Sends one request and gives its `Answer`.

        `path` goes below the address of the client. It can also be a whole address, as servers give them in answers,
        but only one of the same server. A status that is not in `expect` raises `Status`. With `tries` above 1, a
        request is sent again after a pause when no answer came or the server is busy: only for a request that changes
        nothing, or sets the same again. `data` is bytes or an open file, which goes out in pieces, so not with `tries`.
        """
        for number in range(tries, 0, -1):
            try:
                return self._checked(self._exchange(method, path, json, data, headers, timeout), method, path, expect)
            except (Unreachable, Status) as error:
                if number == 1 or isinstance(error, Status) and error.status not in BUSY:
                    raise
            pause(2 * (tries - number + 1))

    def target(self, path):
        """The path of a request on this server. It refuses the address of another one."""
        parts = urllib.parse.urlsplit(path)
        if parts.scheme or parts.netloc:
            if (parts.scheme or "https", parts.hostname, parts.port or 443) != ("https", self.host, self.port):
                raise Failure("build.failed", "%s refers to another server. The request was not sent." % self.name)
            return urllib.parse.urlunsplit(("", "", parts.path or "/", parts.query, ""))
        return (self.base + "/" + path.lstrip("/") if path else self.base) or "/"

    def _checked(self, answer, method, path, expect):
        if answer.status in expect:
            return answer
        said = "%s answered `%s %s` with status %d" % (self.name, method, urllib.parse.urlsplit(path).path or "/", answer.status)
        if answer.status in (401, 403):
            raise LoginRefused("%s: the login is refused or lacks a right." % said, answer)
        if 300 <= answer.status < 400:
            raise Status("%s: it refers to another address, and that is not followed." % said, answer)
        raise Status(said + ".", answer)

    def _exchange(self, method, path, body, data, headers, timeout):
        end = time.monotonic() + (timeout or self.timeout)
        sending = dict(self.headers, **(headers or {}))
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            sending.setdefault("Content-Type", "application/json")
        if hasattr(data, "fileno"):
            # Without it, Python marks the end of the body in another way, which not every server takes.
            sending["Content-Length"] = str(os.fstat(data.fileno()).st_size)
        target, sent = self.target(path), False
        connection = http.client.HTTPSConnection(self.host, self.port, context=self.context)
        try:
            connection.sock = self._connect(self.context, end)
            shown = connection.sock.getpeercert(binary_form=True)
            if self.certificate and shown != self.certificate:
                raise Untrusted("%s shows another certificate than the declared one: %s." % (self.name, _describe(shown)))
            # From here on nobody knows whether the server got it.
            sent = True
            connection.request(method, target, data, sending)
            answer = connection.getresponse()
            blocks, size = [], 0
            while True:
                block = answer.read1(1 << 20)
                if not block:
                    break
                size += len(block)
                if size > MAX_BODY:
                    raise Failure("build.failed", "The answer of %s is larger than %d MiB." % (self.name, MAX_BODY >> 20))
                blocks.append(block)
            if answer.length:
                raise http.client.IncompleteRead(b"")
            return Answer(answer.status, {name.lower(): value for name, value in answer.getheaders()}, b"".join(blocks))
        except (OSError, http.client.HTTPException) as error:
            raise self._error(error, sent) from None
        finally:
            connection.close()

    def _connect(self, context, end):
        """A connection that ends at `end`. Only a name with several addresses can take longer until then."""
        plain = socket.create_connection((self.host, self.port), max(0.001, end - time.monotonic()))
        try:
            plain.settimeout(max(0.001, end - time.monotonic()))
            safe = context.wrap_socket(plain, server_hostname=self.host)
        except BaseException:
            plain.close()
            raise
        safe.end = end
        return safe

    def _shown(self):
        """The certificate that was refused. It needs another connection, and that sends nothing."""
        try:
            with self._connect(_trust(None, False), time.monotonic() + 10) as connection:
                return _describe(connection.getpeercert(binary_form=True))
        except OSError:
            return "nothing any more"

    def _error(self, error, sent):
        if isinstance(error, ssl.SSLCertVerificationError):
            return Untrusted("The certificate of %s cannot be trusted: %s. It shows: %s." % (self.name, error.verify_message, self._shown()))
        if isinstance(error, socket.gaierror):
            return Unreachable("name", sent, "The name `%s` cannot be resolved." % self.host)
        if isinstance(error, (socket.timeout, TimeoutError)):
            return Unreachable("timeout", sent, "%s did not answer in time." % self.name)
        if isinstance(error, ConnectionRefusedError):
            return Unreachable("refused", sent, "%s refuses the connection: nothing listens there." % self.name)
        if isinstance(error, OSError) and not isinstance(error, (ConnectionError, ssl.SSLError)) and error.errno:
            return Unreachable("route", sent, "%s cannot be reached: %s." % (self.name, error.strerror))
        return Unreachable("lost", sent, "The connection to %s broke: %s." % (self.name, type(error).__name__))


class _Socket(ssl.SSLSocket):
    """One whose reads and writes all end at the same time. Else each of them could take the whole time again."""

    end = None

    def _left(self):
        if self.end is not None:
            left = self.end - time.monotonic()
            if left <= 0:
                raise socket.timeout("timed out")
            self.settimeout(left)

    def recv_into(self, *arguments):
        self._left()
        return super().recv_into(*arguments)

    def send(self, *arguments):
        self._left()
        return super().send(*arguments)


def _describe(certificate):
    """Subject, issuer and dates of a certificate (TRUST-7)."""
    try:
        found = run.command(["openssl", "x509", "-inform", "DER", "-noout", "-subject", "-issuer", "-dates"], input=certificate, timeout=10, quiet=True)
        return ", ".join(found.out.split("\n")).strip(", ")
    except Failure:
        return "the certificate with the SHA-256 fingerprint " + hashlib.sha256(certificate).hexdigest()


def _basic(user, password):
    return base64.b64encode(("%s:%s" % (user, password)).encode("utf-8")).decode("ascii")


def _one_certificate(text):
    """The bytes of the only certificate in a text."""
    found = re.findall(r"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", text, re.DOTALL)
    if len(found) != 1:
        raise Failure("input.invalid", "Exactly one certificate in PEM is needed.")
    _trust(found[0], True)
    return ssl.PEM_cert_to_DER_cert(found[0])


def _trust(ca, verify):
    if ca is not None and not ca.strip():
        # An empty one would mean the authorities of the system, and nobody declared these (TRUST-7).
        raise Failure("input.invalid", "The declared authority is empty.")
    if not verify:
        context = ssl.create_default_context()
        context.sslsocket_class = _Socket
        context.check_hostname = False
        context.verify_mode = ssl.CERT_NONE
        return context
    try:
        context = ssl.create_default_context(cadata=ca)
    except ssl.SSLError:
        raise Failure("input.invalid", "The declared authority is no certificate in PEM.") from None
    context.sslsocket_class = _Socket
    # Newer versions of Python refuse certificates that only lack an extension. All versions shall judge alike.
    context.verify_flags &= ~ssl.VERIFY_X509_STRICT
    if ca:
        # Every declared certificate is an anchor, also one that is not signed by itself.
        context.verify_flags |= getattr(ssl, "VERIFY_X509_PARTIAL_CHAIN", 0x80000)
    return context
