"""Requests to one hardware controller (BMC): its trust, what its answers mean, and when something is sent again.

The answers of a BMC are data of others. Members can be missing or null, and references can lead anywhere.
"""

import json
import posixpath
import re
import time
import urllib.parse

from bootwright import http
from bootwright.call import Failure, NoAnswer, pause

ADDRESS = re.compile(r"(https://(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(?::[0-9]{1,5})?)"
                     r"(/redfish/v1/Systems/[^/?#%\\\s]+)")
# Seconds for one read with its repeats.
READ_LIMIT = 30
# The BMC did not do it now, because something else goes on. It can do it a moment later.
OCCUPIED = (409, 429, 503)
# iBMC answers a missing right for a setting with status 400 and the last of these.
NO_RIGHT = ("InsufficientPrivilege", "InsufficientPermission", "PropertyModificationNeedPrivilege")


class Rejected(Failure):
    """The BMC answered, but not with a success that makes sense."""

    def __init__(self, status, message):
        super().__init__("redfish.failed", message)
        self.status = status


def split_address(address):
    """The server and the path of the one system that `bmc.address` names, or `None` for any other form."""
    found = ADDRESS.fullmatch(address)
    if not found or found[2].rpartition("/")[2] in (".", ".."):
        return None
    return found[1], found[2]


def part(document, *names):
    """A member deep inside an answer, or `None`."""
    for name in names:
        document = document.get(name) if isinstance(document, dict) else None
    return document


def listed(value):
    return value if isinstance(value, list) else []


def message_ids(document):
    """The ids in an error or a task, never its free text. iBMC gives one object where the standard has a list."""
    entries = part(document, "error", "@Message.ExtendedInfo") or part(document, "Messages") or []
    found = [part(entry, "MessageId") for entry in (entries if isinstance(entries, list) else [entries])]
    found.append(part(document, "error", "code"))
    return [name[:64] for name in found if isinstance(name, str) and re.fullmatch(r"[A-Za-z0-9._]+", name)]


class Bmc:
    """One system behind its BMC. `system` is its path. `uuid` is its identity, when it is known already."""

    def __init__(self, address, uuid=None, verification="verified", ca=None, **login):
        found = split_address(address)
        if not found:
            raise Failure("input.invalid", "`bmc.address` is not `https://<host>[:<port>]/redfish/v1/Systems/<id>`.")
        server, self.system = found
        self.uuid = uuid
        if verification == "certificate":
            self.client = http.Client(server, certificate=ca or "", **login)
        else:
            self.client = http.Client(server, ca=ca, verify=verification == "verified", **login)
        self.name = "The BMC " + self.client.name
        # Whether the BMC got the last effect of `post` and refused it. Without that, a failure had no effect at all.
        self.answered = False

    def read(self, path, end=None):
        """The resource at `path`."""
        return self.fetch(path, end)[0]

    def fetch(self, path, end=None):
        """The resource at `path` and its ETag. A busy BMC is asked again, until `end` or for 30 seconds in all."""
        end = end or time.monotonic() + READ_LIMIT
        for delay in (2, 4, None):
            left = end - time.monotonic()
            if left <= 0:
                raise NoAnswer(self.name + " is too slow.", code="redfish.no-answer")
            try:
                document, headers = self._send("GET", path, timeout=left)
                return document, headers.get("etag") or document.get("@odata.etag")
            except (http.Unreachable, Rejected) as error:
                if isinstance(error, Rejected) and error.status not in http.BUSY:
                    raise
                if delay is None or time.monotonic() + delay >= end:
                    raise NoAnswer(error.message, code="redfish.no-answer") from None
            pause(delay)

    def post(self, path, body, ready, timeout=READ_LIMIT):
        """Asks for an effect, right after `ready()` read the state and said that it is needed.

        Gives the answer with its headers. It gives `None` when the effect is not needed, or when nobody knows
        whether the request arrived: then the caller reads what happened. It is sent at most three times: again only
        when it never left (REDFISH-18), or when the BMC was busy with something else (REDFISH-26).
        """
        self.answered = False
        for delay in (5, 10, None):
            if not ready():
                return None
            try:
                return self._send("POST", path, body, timeout=timeout)
            except http.Unreachable as error:
                if error.sent:
                    return None
                if delay is None:
                    raise
            except Rejected as error:
                self.answered = True
                if delay is None or error.status not in OCCUPIED:
                    raise
            pause(delay)

    def patch_boot(self, boot, etag):
        """Writes `Boot` of the system, once."""
        self._send("PATCH", self.system, {"Boot": boot}, {"If-Match": etag} if etag else {})

    def link(self, reference):
        """The path of a reference in an answer. It must stay on this BMC and with this system (REDFISH-16)."""
        text = reference.get("@odata.id") if isinstance(reference, dict) else reference
        if not isinstance(text, str) or not text:
            raise Failure("redfish.failed", self.name + " gave an answer that lacks a reference.")
        try:
            path = self.client.target(text)
        except (Failure, ValueError):
            raise Failure("redfish.failed", self.name + " refers to another server. That is not followed.") from None
        plain = "/" + posixpath.normpath(urllib.parse.unquote(urllib.parse.urlsplit(path).path)).lstrip("/")
        other = re.match(r"/redfish/v1/systems/([^/]+)", plain, re.IGNORECASE)
        if other and other[1].lower() != self.system.rpartition("/")[2].lower():
            raise Failure("redfish.failed", self.name + " refers to another system than the declared one.")
        return path

    def entries(self, collection, end=None):
        """The references in a collection. A list that is not complete proves nothing."""
        path = self.link(collection)
        document = self.read(path, end)
        members = document.get("Members")
        if (not isinstance(members, list) or document.get("Members@odata.count", len(members)) != len(members)
                or "Members@odata.nextLink" in document):
            raise NoAnswer("%s gives only a part of the list `%s`." % (self.name, _printable(path)))
        return members

    def members(self, collection, end=None):
        """The paths in a collection of this system or its managers."""
        return [self.link(member) for member in self.entries(collection, end)]

    def _send(self, method, path, body=None, headers=None, timeout=READ_LIMIT):
        """One request. Gives the object and the headers of a success."""
        try:
            answer = self.client.request(method, path, json=body, headers=headers, expect=range(100, 600),
                                         timeout=timeout)
        except http.Untrusted as error:
            raise Failure("redfish.not-trusted", error.message) from None
        except http.Unreachable as error:
            error.code = "redfish.no-answer"
            raise
        try:
            document = json.loads(answer.body)
        except ValueError:
            document = None
        said = message_ids(document)
        line = "%s answered `%s %s` with status %d%s" % (
            self.name, method, _printable(path), answer.status, " (%s)" % said[0] if said else "")
        if answer.status in (401, 403) or any(name.rpartition(".")[2] in NO_RIGHT for name in said):
            raise Failure("redfish.refused", line + ": the login is refused or lacks a right.")
        # iBMC answers a reset with status 200 and an `error` that says success.
        failed = part(document, "error") and not any(name.endswith(".Success") for name in said)
        if failed or not 200 <= answer.status < 300:
            raise Rejected(answer.status, line + ".")
        if not isinstance(document, dict):
            if method == "GET" and answer.status != 202:
                raise Rejected(answer.status, line + ", but with no Redfish resource.")
            document = {}
        return document, answer.headers


def _printable(path):
    return re.sub(r"[^!-~]", "?", path.partition("?")[0])[:128]
