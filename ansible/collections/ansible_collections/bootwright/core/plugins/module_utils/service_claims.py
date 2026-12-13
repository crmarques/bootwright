"""Durable exclusive claims for the footprints of hosted services on one host."""

from __future__ import annotations

from contextlib import contextmanager
from dataclasses import asdict, dataclass
import hashlib
import ipaddress
import json
import os
import re

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, canonical_json, host_lock, hosted_area, private_files


LOCK = "hosted-services.lock"
FILE = ".service-claims.json"
FORMAT = "hosted-service-owner-v1"
ROOT_MARK = ".bootwright-service-owner"
UNIT_LABEL = "io.bootwright.service-owner"
LIMIT = 1 << 20
MAX_SOCKETS = 62
OWNER = re.compile(r"ctx-[0-9a-f]{32}")
CREATOR = re.compile(r"op-[0-9a-f]{32}")
UNIT = re.compile(r"bootwright-[a-z0-9][a-z0-9-]{0,242}[a-z0-9]")


class Refused(ValueError):
    """The claim is foreign, malformed, or disagrees with native state."""


@dataclass(frozen=True)
class Claim:
    """The original creator and all the native names the service excludes."""

    owner: str
    creator: str
    context: str
    unit: str
    root: str
    address: str
    ports: tuple

    def __post_init__(self):
        if (not isinstance(self.owner, str) or OWNER.fullmatch(self.owner) is None
                or not isinstance(self.creator, str) or CREATOR.fullmatch(self.creator) is None):
            raise Refused("invalid hosted-service claim owner or creator")
        if not isinstance(self.unit, str) or UNIT.fullmatch(self.unit) is None or not isinstance(self.root, str):
            raise Refused("invalid hosted-service claim target")
        components = self.root.rsplit("/", 4)
        if len(components) != 5:
            raise Refused("invalid hosted-service claim target")
        root, context, area, kind, name = components
        prefix = "bootwright-" + context + "-"
        service = area == "services" and self.unit.startswith(prefix)
        machine = area == "machines" and name == "bmc" and self.unit == prefix + "bmc-" + kind
        if root != hosted_area.ROOT or context != self.context or not (service or machine):
            raise Refused("invalid hosted-service claim target")
        hosted_area.names(context, (area, kind, name))
        if not isinstance(self.address, str) or self.address != str(ipaddress.ip_address(self.address)) or "%" in self.address:
            raise Refused("invalid hosted-service bind address")
        if (not isinstance(self.ports, tuple) or not 0 < len(self.ports) <= MAX_SOCKETS
                or any(not isinstance(port, int) or isinstance(port, bool) or not 1 <= port <= 65535 for port in self.ports)
                or self.ports != tuple(sorted(set(self.ports)))):
            raise Refused("invalid hosted-service bind ports")

    @property
    def area(self):
        return self.root.rsplit("/", 3)[-3:]

    @property
    def mode(self):
        return 0o700 if self.area[0] == "machines" else 0o755

    def conflicts(self, held):
        if self.unit == held.unit or self.root == held.root:
            return True
        first, second = ipaddress.ip_address(self.address), ipaddress.ip_address(held.address)
        first = getattr(first, "ipv4_mapped", None) or first
        second = getattr(second, "ipv4_mapped", None) or second
        return (first == second or first.is_unspecified or second.is_unspecified) and bool(set(self.ports).intersection(held.ports))


@dataclass(frozen=True)
class PublicationClaim:
    owner: str
    creator: str
    context: str
    root: str
    subject: str
    kind: str

    def __post_init__(self):
        if (not isinstance(self.owner, str) or OWNER.fullmatch(self.owner) is None
                or not isinstance(self.creator, str) or CREATOR.fullmatch(self.creator) is None
                or not isinstance(self.root, str)
                or any(not isinstance(name, str) or hosted_area.NAME.fullmatch(name) is None
                       for name in (self.context, self.subject))):
            raise Refused("invalid hosted publication ownership")
        base = hosted_area.ROOT + "/" + self.context
        if self.kind == "installer-work":
            if self.root != base + "/machines/" + self.subject + "/install":
                raise Refused("the installer work directory escapes its owned Machine")
            return
        if self.kind == "registry-mirror":
            if self.root != base + "/services/registry/" + self.subject + "/data/" + self.owner:
                raise Refused("the registry store escapes its declared incarnation")
            return
        child = {
            "package-tree": "/public/os/trees/",
            "installer-public": "/public/os/machines/",
            "installer-private": "/public/private/os/machines/",
            "mirror-files": "/public/mirror/",
        }.get(self.kind)
        prefix = base + "/services/artifact-server/"
        if child is None or not self.root.startswith(prefix):
            raise Refused("the publication root escapes its artifact server")
        server, separator, ignored = self.root[len(prefix):].partition("/")
        if not separator or hosted_area.NAME.fullmatch(server) is None or self.root != prefix + server + child + self.subject + "/" + self.owner:
            raise Refused("the publication path differs from its context, subject or kind")

    @property
    def mode(self):
        return {"installer-work": 0o700, "installer-private": 0o711}.get(self.kind, 0o755)


def for_request(request, creator):
    """Build a claim from the frozen resource and the engine's original apply."""
    identity = request["identity"]
    if request.get("version") == "machine-libvirt-v1":
        controller = request["controller"]
        root = os.path.join(hosted_area.ROOT, identity["context"], "machines", identity["object"], "bmc")
        return Claim(identity["ownershipId"], creator, identity["context"], controller["unit"], root,
                     controller["address"], (controller["port"],))
    ports = {listener["port"] for listener in request["listeners"]} if "listeners" in request else {request["port"]}
    return Claim(identity["ownershipId"], creator, identity["context"], request["unit"], request["contentRoot"],
                 request["bindAddress"], tuple(sorted(ports)))


def encoded(claims):
    ledger = {"claims": [asdict(claim) for claim in claims], "version": FORMAT}
    return canonical_json.canonical(ledger) + b"\n"


def ownership_label(claim):
    """The full owner and creator together with a digest of their frozen footprint."""
    return ".".join((claim.owner, claim.creator, hashlib.sha256(encoded([claim])).hexdigest()))


def root_mark(directory, claim):
    """Bind the service mark to a specific directory as well as its native footprint."""
    identity = os.fstat(directory)
    return ("%s\n%d:%d\n" % (ownership_label(claim), identity.st_dev, identity.st_ino)).encode("ascii")


def owns_root(directory, claim):
    try:
        return private_files.read(ROOT_MARK, 256, dir_fd=directory) == root_mark(directory, claim)
    except FileNotFoundError:
        return False


def read(directory):
    """Read one complete ledger beneath a held, proved hosted root."""
    try:
        data = private_files.read(FILE, LIMIT, dir_fd=directory)
    except FileNotFoundError:
        return []
    try:
        rows = json.loads(data)["claims"]
        if not isinstance(rows, list):
            raise ValueError("claim ledger must be an array")
        claims = [
            Claim(row["owner"], row["creator"], row["context"], row["unit"], row["root"], row["address"], tuple(row["ports"]))
            for row in rows
        ]
        if data != encoded(claims):
            raise ValueError("noncanonical claim ledger")
    except (KeyError, TypeError, ValueError, RecursionError) as error:
        raise Refused("invalid hosted-service claim ledger") from error
    return claims


def publish(directory, claims):
    data = encoded(claims)
    if len(data) > LIMIT:
        raise Refused("hosted-service claim ledger is full")
    atomic_publish.publish_at(directory, FILE, data, 0o600, ".service-claim-")


@contextmanager
def hosted_root(create=False, *, sync_parent=False):
    """Hold the private host-global directory that contains the service ledger."""
    root = hosted_area.ROOT
    name = os.path.basename(root)
    parent = os.open(os.path.dirname(root), hosted_area.FLAGS)
    try:
        descriptor = hosted_area.entered(parent, name, root, 0)
        try:
            if descriptor is None and create:
                descriptor, _made = hosted_area.created(parent, name, root, 0)
            if descriptor is not None and (create or sync_parent):
                os.fsync(parent)
            yield descriptor
        finally:
            if descriptor is not None:
                os.close(descriptor)
    finally:
        os.close(parent)


def matching(claims, expected):
    """Return the one exact claim, refusing every conflicting native name."""
    overlapping = [claim for claim in claims if expected.conflicts(claim)]
    if overlapping == [expected]:
        return True
    if overlapping:
        raise Refused("a hosted-service claim for this unit, directory or socket belongs to another creator")
    return False


def acquire(directory, expected, prove_absent, *, lock_root=host_lock.ROOT):
    """Check absence and durably bind a new footprint, or reopen an exact claim.

    The caller supplies the native absence proof. A false or unanswered proof
    leaves the ledger untouched. The footprint stays reserved until the inverse
    proves absence, including when the original creator loses its reply.
    """
    with host_lock.exclusive(LOCK, expected.creator, wait=host_lock.GRACE, root=lock_root):
        return acquire_locked(directory, expected, prove_absent)


def acquire_locked(directory, expected, prove_absent):
    """Admit a footprint while the caller holds the shared service lock."""
    claims = read(directory) if directory is not None else []
    if matching(claims, expected):
        os.fsync(directory)
        return False
    if not prove_absent():
        raise Refused("a hosted-service target is present without a matching claim")
    if directory is None:
        with hosted_root(create=True) as created:
            publish(created, [expected])
    else:
        publish(directory, [*claims, expected])
    return True


def release(directory, expected, prove_absent, *, lock_root=host_lock.ROOT):
    """Drop the exact claim after a fresh proof that its native footprint is gone."""
    with host_lock.exclusive(LOCK, expected.creator, wait=host_lock.GRACE, root=lock_root):
        return release_locked(directory, expected, prove_absent)


def release_locked(directory, expected, prove_absent):
    """Release a footprint while the caller holds the shared service lock."""
    claims = read(directory) if directory is not None else []
    if not matching(claims, expected):
        if directory is not None:
            os.fsync(directory)
        return False
    if not prove_absent():
        raise Refused("a hosted-service target remains present")
    publish(directory, [claim for claim in claims if claim != expected])
    return True
