"""Bounded host observation and readiness proof for one managed network service.

The observation is identical for every managed service; only the readiness
probe differs, because only the answer a daemon gives is kind-specific.
"""

from __future__ import annotations

import hashlib
import ipaddress
import os
import socket
import ssl
import stat
import struct
import time

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process, host_sockets, hosted_area, owned_service_directory, service_claims, service_firewall, unit_content,
)
from ansible_collections.bootwright.core.plugins.module_utils.systemd_dropins import vendor_dropins

SYSTEMCTL = "/usr/bin/systemctl"
PODMAN = "/usr/bin/podman"
UNIT_DIRECTORY = "/etc/containers/systemd/"
QUADLET_SEARCH = ("/run/containers/systemd", "/usr/share/containers/systemd")
MAX_QUADLET_ENTRIES = 4096

MAX_OUTPUT = 4096
MAX_STATUS = 128
MAX_HEADERS = 8192
PROBE_REASON = 120
PROBE_TIMEOUT = 5
DNS_A, DNS_AAAA = 1, 28
UNIT_STATES = ("active", "activating", "deactivating", "inactive", "failed")
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
# COMMAND_SECONDS bounds one systemctl or podman read of a service observation. No request or task carries a
# budget; a read answers in seconds, and a podman read may wait behind another podman call's storage lock.
COMMAND_SECONDS = 300
# MAX_RUN_FILE bounds one file a unit runs from as the observation reads it: a unit, a daemon configuration, a
# certificate, key or password file. A larger file proves nothing.
MAX_RUN_FILE = 1 << 24
TRANSPORTS = {"DNSServer": ("tcp", "udp"), "NTPServer": ("udp",), "Proxy": ("tcp",), "Registry": ("tcp",)}


def probe_failure(error):
    """Why a readiness probe did not answer, bounded to one line.

    The exception class alone cannot tell a refused port from an address this
    host does not hold, and those need opposite repairs, so the system's own
    number and message are carried with it. A timeout is socket.timeout, which
    Python 3.10 made TimeoutError but the 3.9 floor still names timeout, so it
    is named TimeoutError on every interpreter.
    """
    name = "TimeoutError" if isinstance(error, socket.timeout) else type(error).__name__
    number = getattr(error, "errno", None)
    detail = getattr(error, "strerror", None) or str(error)
    if number is not None:
        return ("%s(%d): %s" % (name, number, detail))[:PROBE_REASON]
    if detail:
        return ("%s: %s" % (name, detail))[:PROBE_REASON]
    return name


def command_runner():
    """The bounded run a service or artifact server observation hands its helpers, in run_command's call shape."""
    return bounded_process.runner(COMMAND_SECONDS)


def invoke(runner, argv):
    """Run one pinned executable with an exact argument vector and no shell."""
    if not argv or not os.path.isabs(argv[0]):
        raise ValueError("executable")
    code, out, _err = runner(argv, check_rc=False, environ_update=ENVIRONMENT)
    return code, out[:MAX_OUTPUT].strip()


def podman(runner, arguments):
    """Run podman, reading a host that has none as holding no container.

    Read-only preview can precede the service's first apply. Ownership
    checks after installation still require a working runtime.
    """
    try:
        code, out, _err = runner(
            [PODMAN] + arguments, check_rc=False, environ_update=ENVIRONMENT, handle_exceptions=False
        )
    except FileNotFoundError:
        return 127, ""
    return code, out[:MAX_OUTPUT].strip()


class Unanswered(OSError):
    """A read the host did not answer, which proves neither presence nor absence."""


def systemd_properties(runner, unit, properties):
    options = ["--property=" + key for key in properties]
    code, output = invoke(runner, [SYSTEMCTL, "show", *options, unit + ".service"])
    fields = [line.split("=", 1) for line in output.splitlines()]
    if code not in (0, 4) or len(fields) != len(properties) or any(len(field) != 2 for field in fields):
        raise Unanswered("systemctl show")
    values = dict(fields)
    if values.keys() != set(properties):
        raise Unanswered("systemctl show")
    return values


def named_unit(runner, unit):
    """Answer whether systemd knows this name, including an overriding non-Quadlet unit."""
    values = systemd_properties(runner, unit, ("LoadState", "ActiveState"))
    if (values.get("LoadState") not in ("stub", "loaded", "not-found", "bad-setting", "error", "merged", "masked")
            or values.get("ActiveState") not in (*UNIT_STATES, "reloading", "maintenance")):
        raise Unanswered("systemctl show")
    return values["LoadState"] != "not-found" or values["ActiveState"] != "inactive"


def has_path(path):
    """Report any occupied name, including a dangling symlink."""
    try:
        os.lstat(path)
    except FileNotFoundError:
        return False
    return True


def pending_removal(claim):
    """An unpublished content directory is still held while its removal is pending."""
    parent = os.path.dirname(claim.root)
    return has_path(quadlet_path(claim, retiring=True)) or any(
        has_path(os.path.join(parent, entry)) for entry in owned_service_directory.removal_names(claim))


def footprint_absent(runner, claim, transports, read_sockets=None):
    """Prove the hosted service's exact unit, content root, container and listener names are all free."""
    hosted_area.prove(claim.context, claim.area[:-1])
    if has_path(claim.root) or has_path(UNIT_DIRECTORY + claim.unit + ".container") or named_unit(runner, claim.unit):
        return False
    if pending_removal(claim) or quadlet_overrides(claim):
        return False
    code, _output = podman(runner, ["container", "exists", claim.unit])
    if code not in (0, 1):
        raise Unanswered("podman container exists")
    if code == 1 and firewall_owner(runner, claim) is not None:
        return False
    return code == 1 and not host_sockets.foreign_sockets(claim.address, claim.ports, transports, read_sockets or host_sockets.table_lines)


def firewall_owner(runner, claim):
    """The managed service's firewall service: None when absent, else whether it carries the claim's mark."""
    if claim.area[0] != "services":
        return None
    return service_firewall.owner(runner, claim.unit, service_claims.ownership_label(claim))


def content_root_owner(claim):
    """Read an existing directory's mark through its held parent and directory."""
    area = claim.area
    held, paths, _created = hosted_area.walk(claim.context, area[:-1], hosted_area.ROOT, 0, False)
    try:
        if paths[-1] != os.path.dirname(claim.root):
            return None
        return owned_service_directory.proved(held[-1], area[-1], claim)
    finally:
        for descriptor in held:
            os.close(descriptor)


def quadlet_path(claim, *, retiring=False):
    name = "." + claim.unit + ".retiring" if retiring else claim.unit + ".container"
    return os.path.join(UNIT_DIRECTORY, name)


def quadlet_overrides(claim):
    """Refuse a competing definition or an applicable Quadlet source override."""
    dropins = {"container.d", claim.unit + ".container.d"}
    dropins.update(claim.unit[:index + 1] + ".container.d" for index, value in enumerate(claim.unit) if value == "-")
    pending = [UNIT_DIRECTORY, *QUADLET_SEARCH]
    seen = set()
    count = 0
    while pending:
        path = pending.pop()
        try:
            info = os.stat(path)
        except FileNotFoundError:
            continue
        identity = (info.st_dev, info.st_ino)
        if identity in seen:
            continue
        seen.add(identity)
        with os.scandir(path) as entries:
            for entry in entries:
                count += 1
                if count > MAX_QUADLET_ENTRIES:
                    raise Unanswered("Quadlet source search exceeds the read bound")
                if entry.name == claim.unit + ".container" and entry.path != quadlet_path(claim):
                    return True
                if entry.name in dropins:
                    with os.scandir(entry.path) as overrides:
                        for item in overrides:
                            count += 1
                            if count > MAX_QUADLET_ENTRIES:
                                raise Unanswered("Quadlet source search exceeds the read bound")
                            if item.name.endswith(".conf"):
                                return True
                elif not entry.name.endswith(".d") and entry.name != "users" and entry.is_dir():
                    pending.append(entry.path)
    return False


def quadlet_file_owner(claim, owner=0, *, retiring=False):
    """Return ownership for a single, regular root-owned Quadlet definition."""
    path = quadlet_path(claim, retiring=retiring)
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    except FileNotFoundError:
        return None
    with os.fdopen(descriptor, "rb") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_uid != owner or info.st_mode & 0o022:
            return False
        if info.st_size > MAX_RUN_FILE:
            raise Unanswered("unit definition exceeds the read bound")
        data = stream.read(MAX_RUN_FILE + 1)
    if len(data) != info.st_size:
        raise Unanswered("unit definition changed during ownership read")
    label = ("Label=" + service_claims.UNIT_LABEL + "=").encode("ascii")
    section, found = b"", []
    for line in data.splitlines():
        if line.strip().startswith(b"["):
            section = line.strip()
        if line.strip().startswith(label):
            found.append((section, line))
    return found == [(b"[Container]", label + service_claims.ownership_label(claim).encode("ascii"))]


def container_identity(runner, claim):
    """Read the running container's native ID or refuse an unmarked container."""
    code, _output = podman(runner, ["container", "exists", claim.unit])
    if code == 1:
        return None
    if code != 0:
        raise Unanswered("podman container exists")
    specification = '{{.ID}}\n{{.Name}}\n{{with index .Config.Labels "%s"}}{{.}}{{else}}-{{end}}' % service_claims.UNIT_LABEL
    code, output = podman(runner, ["inspect", "--type", "container", "--format", specification, claim.unit])
    if code != 0 or not output:
        raise Unanswered("podman inspect")
    fields = output.splitlines()
    if len(fields) != 3 or len(fields[0]) != 64 or set(fields[0]) - set("0123456789abcdef"):
        raise Unanswered("podman inspect")
    if fields[1:] != [claim.unit, service_claims.ownership_label(claim)]:
        raise service_claims.Refused("the container has an unmarked or foreign owner")
    return fields[0]


def container_owner(runner, claim):
    """Answer whether the container is present and proves the entire claim."""
    return True if container_identity(runner, claim) is not None else None


def systemctl_effect(runner, *arguments):
    code, _output = invoke(runner, [SYSTEMCTL, *arguments])
    if code:
        raise Unanswered("systemctl " + arguments[0])


def stop_owned_unit(runner, claim):
    unit = claim.unit + ".service"
    state = systemd_properties(runner, claim.unit, ("ActiveState",))["ActiveState"]
    if state not in ("inactive", "failed"):
        if state not in ("active", "activating", "deactivating", "reloading"):
            raise Unanswered("systemctl show")
        systemctl_effect(runner, "stop", unit)
        return True
    return False


def remove_owned_unit(runner, claim):
    """Retire a marked Quadlet under the host claim, retaining its mark through reload."""
    changed = stop_owned_unit(runner, claim)
    container = container_identity(runner, claim)
    if container is not None:
        code, _output = podman(runner, ["rm", "--force", "--ignore", container])
        if code or container_identity(runner, claim) is not None:
            raise Unanswered("podman rm")
        changed = True
    filed, retiring = quadlet_file_owner(claim), quadlet_file_owner(claim, retiring=True)
    if filed is None and retiring is None:
        return changed
    directory = os.open(UNIT_DIRECTORY, hosted_area.FLAGS)
    try:
        current = os.path.basename(quadlet_path(claim))
        stage = os.path.basename(quadlet_path(claim, retiring=True))
        if filed is True and retiring is None:
            owned_service_directory.rename_exclusive(directory, current, stage)
        elif filed is not None or retiring is not True:
            raise service_claims.Refused("the service's Quadlet cannot be retired")
        os.fsync(directory)
        systemctl_effect(runner, "daemon-reload")
        state = systemd_properties(runner, claim.unit, ("ActiveState",))["ActiveState"]
        if state == "failed":
            code, _output = invoke(runner, [SYSTEMCTL, "reset-failed", claim.unit + ".service"])
            if code and named_unit(runner, claim.unit):
                raise Unanswered("systemctl reset-failed")
        if named_unit(runner, claim.unit):
            raise service_claims.Refused("the retired Quadlet is still loaded")
        if quadlet_file_owner(claim, retiring=True) is not True:
            raise service_claims.Refused("the retiring Quadlet has no matching owner mark")
        os.unlink(stage, dir_fd=directory)
        os.fsync(directory)
        return True
    finally:
        os.close(directory)


def prove_ownership(runner, directory, claim, transports, read_sockets=None):
    """Return whether the exact claim and any of its marked native resources are held."""
    if directory is None or not service_claims.matching(service_claims.read(directory), claim):
        if footprint_absent(runner, claim, transports, read_sockets):
            if directory is not None:
                os.fsync(directory)
            return False, False
        raise service_claims.Refused("a hosted-service target is present without a matching claim")
    content = content_root_owner(claim)
    definition = quadlet_file_owner(claim)
    retired = quadlet_file_owner(claim, retiring=True)
    container = container_owner(runner, claim)
    firewall = firewall_owner(runner, claim)
    loaded = named_unit(runner, claim.unit)
    if quadlet_overrides(claim):
        raise service_claims.Refused("a Quadlet override applies to the claimed service")
    if definition is not None and retired is not None:
        raise service_claims.Refused("the service has both a current and a retiring Quadlet definition")
    unit_mark = definition is True or retired is True
    if loaded:
        properties = systemd_properties(runner, claim.unit, ("SourcePath", "DropInPaths", "LoadState", "FragmentPath"))
        unloaded = retired is True and properties["LoadState"] == "not-found" and not properties["FragmentPath"]
        if (properties["SourcePath"] != quadlet_path(claim) and not unloaded) or not vendor_dropins(properties["DropInPaths"]):
            raise service_claims.Refused("the loaded service uses a different or overridden definition")
    if (False in (content, definition, retired, container, firewall) or loaded and not unit_mark
            or container is True and (content is not True or not unit_mark)):
        raise service_claims.Refused("the hosted-service target has an unmarked or foreign resource")
    if container is not True and host_sockets.foreign_sockets(claim.address, claim.ports, transports, read_sockets or host_sockets.table_lines):
        raise service_claims.Refused("another process holds a hosted-service socket")
    return True, any(value is True for value in (content, definition, retired, container, firewall))


def unit_state(runner, unit_path, service):
    """Report the unit's state; a unit with no definition is reported only while systemd still lists it failed, which a removal must take back.

    systemd answers `inactive` for a unit it has never heard of, so a failed
    call or an empty answer is a systemd that did not answer, never no unit.
    """
    code, shown = invoke(runner, [SYSTEMCTL, "show", "--property=ActiveState", "--value", service])
    if code != 0 or not shown:
        raise Unanswered("systemctl show")
    if not os.path.exists(unit_path):
        return "failed" if shown == "failed" else ""
    return shown if shown in UNIT_STATES else ""


def container_image(runner, name):
    """Report the exact image a present container was created from, or the empty string for none.

    podman inspect exits 125 both for no such container and for its own
    failures, so presence is read first and a present container whose image
    cannot be read is unanswered.
    """
    if not container_present(runner, name):
        return ""
    code, output = podman(runner, ["inspect", "--type", "container", "--format", "{{.ImageName}}", name])
    if code != 0 or not output:
        raise Unanswered("podman inspect")
    return output.splitlines()[0].strip()


def container_present(runner, name):
    """Whether the container exists: podman container exists exits 0 or 1, and any other code is no answer."""
    code, _output = podman(runner, ["container", "exists", name])
    if code not in (0, 1, 127):
        raise Unanswered("podman container exists")
    return code == 0


def container_content(runner, name):
    """Report the content digest the container was started with, or None when that cannot be read."""
    code, output = podman(runner, ["inspect", "--type", "container", "--format",
                                   '{{index .Config.Labels "%s"}}' % unit_content.LABEL, name])
    if code != 0 or not output:
        return None
    return output.splitlines()[0].strip()


def read_regular(path):
    """The bytes of a regular file of at most MAX_RUN_FILE, read without following a link."""
    descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    with os.fdopen(descriptor, "rb") as stream:
        if not stat.S_ISREG(os.fstat(stream.fileno()).st_mode):
            raise OSError("not a regular file")
        data = stream.read(MAX_RUN_FILE + 1)
    if len(data) > MAX_RUN_FILE:
        raise OSError("larger than a unit runs from")
    return data


def started_content(runner, name, unit_path, paths):
    """Prove the exact startup files."""
    started = container_content(runner, name)
    return startup_snapshot(unit_path, paths, started)


def startup_snapshot(unit_path, paths, started, capture=None):
    """Verify optional settings against the startup digest of one container."""
    if not all(os.path.isabs(path) for path in [unit_path] + list(paths)):
        raise ValueError("path")
    if started is None:
        return False, "", None
    selected = None
    try:
        unit = read_regular(unit_path).decode("utf-8")
        files = {}
        for path in paths:
            data = read_regular(path)
            files[path] = hashlib.sha256(data).hexdigest()
            if path == capture:
                selected = data
    except (OSError, UnicodeDecodeError):
        return False, "", None
    if started != unit_content.content_digest(unit, files):
        return False, "", None
    return True, unit, selected


def started_after(runner, name, unit_path, paths):
    """Whether the daemon started from the unit and files now on the host."""
    matches, unused_unit, unused_content = started_content(runner, name, unit_path, paths)
    return matches


def observe(runner, request, runs_from=()):
    """Bounded read-only observation of everything this capability owns.

    `runs_from` names the files the daemon reads at its start besides its unit
    definition, which is always compared.
    """
    unit_path = UNIT_DIRECTORY + request["unit"] + ".container"
    service = request["unit"] + ".service"
    return {
        "unit": unit_state(runner, unit_path, service),
        "container": container_image(runner, request["unit"]),
        "containerPresent": container_present(runner, request["unit"]),
        "contentRoot": os.path.isdir(request["contentRoot"]),
        "startedAfterFiles": started_after(runner, request["unit"], unit_path, runs_from),
    }


def foreign_on(request, ports, transports, observation, read=None):
    """Every socket another daemon holds on the ports this service binds.

    A unit that is active, or a container that exists, may hold the socket
    itself: Quadlet runs its containers with --rm, so a present container is a
    running one. Only a service with neither proves the socket foreign.
    """
    if observation.get("unit") == "active" or observation.get("containerPresent"):
        return []
    return host_sockets.foreign_sockets(request["bindAddress"], ports, transports, read or host_sockets.table_lines)


def foreign(request, observation, read=None):
    """Every socket another daemon holds where this managed service binds."""
    return foreign_on(request, [int(request["port"])], TRANSPORTS[request["kind"]], observation, read)


def probe_addresses(request, listener=None):
    """Every address readiness must answer on for a listener, or for the service when none is named."""
    return sorted({endpoint["address"] for endpoint in request.get("endpoints", [])
                   if listener is None or endpoint["listener"] == listener})


def probe_targets(request):
    """Every address readiness must answer on, matching the Go contract."""
    return probe_addresses(request)


def read_status_line(sock, host):
    """Ask one listener for its root and read the bounded, printable status line it answers with."""
    sock.sendall(b"GET / HTTP/1.0\r\nHost: " + host.encode("idna") + b"\r\nConnection: close\r\n\r\n")
    data = bytearray()
    while len(data) < MAX_STATUS and b"\n" not in data:
        part = sock.recv(1)
        if not part:
            break
        data.extend(part)
    line = bytes(data).split(b"\r\n")[0].decode("ascii", "replace")
    return "".join(c for c in line if 0x20 <= ord(c) < 0x7F)


def probe_http(address, port):
    """Prove a proxy answers: any well-formed status line is a live listener."""
    with socket.create_connection((address, port), timeout=PROBE_TIMEOUT) as raw:
        raw.settimeout(PROBE_TIMEOUT)
        line = read_status_line(raw, address)
    if not line.startswith("HTTP/1."):
        raise ValueError("status line")
    return line


def registry_head(stream):
    """The status line and headers of one response, bounded, without its body."""
    data = bytearray()
    while b"\r\n\r\n" not in data:
        if len(data) >= MAX_HEADERS:
            raise ValueError("response headers")
        part = stream.recv(MAX_HEADERS - len(data))
        if not part:
            raise ValueError("truncated response")
        data.extend(part)
    lines = bytes(data).split(b"\r\n\r\n", 1)[0].decode("latin-1").split("\r\n")
    headers = {}
    for line in lines[1:]:
        name, _separator, value = line.partition(":")
        headers[name.strip().lower()] = value.strip()
    return "".join(c for c in lines[0] if 0x20 <= ord(c) < 0x7F), headers


class Refused(ValueError):
    """A definite answer that repeating the probe would not change."""


CERTIFICATE_MISMATCH = "certificate-mismatch"


def probe_registry(address, port, token, expected, hostname):
    """Prove a registry answers its API over TLS to the bound client credential.

    The credential goes only to a listener presenting the certificate the
    operation bound: its SHA-256 is compared here, before anything is sent, and
    again in Go. Another certificate answers certificate-mismatch with the one
    presented, which Go refuses, and a probe given no expected certificate or
    no credential sends nothing. Only an authenticated 200 with the
    distribution API header proves the registry serves and accepts the
    credential; any other status is refused at once, never retried.
    """
    if not token or not expected:
        raise Refused("no bound certificate or credential to prove")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    host = "[%s]" % hostname if ":" in hostname else hostname
    with socket.create_connection((address, port), timeout=PROBE_TIMEOUT) as raw:
        raw.settimeout(PROBE_TIMEOUT)
        with context.wrap_socket(raw, server_hostname=hostname) as secured:
            presented = secured.getpeercert(binary_form=True) or b""
            if not presented:
                raise Refused("no certificate")
            fingerprint = hashlib.sha256(presented).hexdigest()
            if fingerprint != expected:
                return CERTIFICATE_MISMATCH, fingerprint
            secured.sendall(("GET /v2/ HTTP/1.1\r\nHost: %s:%d\r\nAuthorization: Basic %s\r\nConnection: close\r\n\r\n"
                             % (host, port, token)).encode("ascii"))
            status, headers = registry_head(secured)
    parts = status.split(" ", 2)
    if len(parts) < 2 or not parts[0].startswith("HTTP/1."):
        raise ValueError("status line")
    if parts[1] != "200":
        raise Refused("status %s" % parts[1][:3])
    if headers.get("docker-distribution-api-version") != "registry/2.0":
        raise Refused("not a distribution API")
    return status, fingerprint


def dns_query(name, record_type=1):
    header = struct.pack(">HHHHHH", 0x4257, 0x0100, 1, 0, 0, 0)
    labels = b"".join(bytes([len(part)]) + part.encode("idna") for part in name.split("."))
    return header + labels + b"\x00" + struct.pack(">HH", record_type, 1)


def dns_answers(payload, response):
    """Count the answers a reply carries without decoding its record data."""
    if len(response) < 12 or response[:2] != payload[:2]:
        raise ValueError("response")
    return struct.unpack(">H", response[6:8])[0]


def skip_name(response, offset):
    """The offset after one name, whose labels may end in a compression pointer."""
    while True:
        if offset >= len(response):
            raise ValueError("response")
        length = response[offset]
        if length & 0xC0 == 0xC0:
            return offset + 2
        offset += 1 + length
        if length == 0:
            return offset


def dns_addresses(payload, response, record_type):
    """The addresses of the given type a reply carries, normalized."""
    dns_answers(payload, response)
    questions, answers = struct.unpack(">HH", response[4:8])
    offset = 12
    for index in range(questions):
        offset = skip_name(response, offset) + 4
    found = []
    for index in range(answers):
        offset = skip_name(response, offset)
        if offset + 10 > len(response):
            raise ValueError("response")
        kind, _klass, _ttl, length = struct.unpack(">HHIH", response[offset:offset + 10])
        data = response[offset + 10:offset + 10 + length]
        offset += 10 + length
        if len(data) != length:
            raise ValueError("response")
        if kind == record_type:
            family = socket.AF_INET6 if record_type == DNS_AAAA else socket.AF_INET
            found.append(ipaddress.ip_address(socket.inet_ntop(family, data)).compressed)
    return found


def dns_expected(records):
    """Every address each name must answer, by record type, merged across the records that name it."""
    expected = {}
    for record in records:
        for address in record["addresses"]:
            value = ipaddress.ip_address(address)
            kind = DNS_AAAA if value.version == 6 else DNS_A
            expected.setdefault((record["name"], kind), set()).add(value.compressed)
    return expected


def dns_exchange(address, port, payload):
    datagram = socket.socket(socket.AF_INET6 if ":" in address else socket.AF_INET, socket.SOCK_DGRAM)
    datagram.settimeout(PROBE_TIMEOUT)
    try:
        datagram.sendto(payload, (address, port))
        return datagram.recv(512)
    finally:
        datagram.close()


def dns_stream_read(stream, count, deadline):
    data = bytearray()
    while len(data) < count:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise socket.timeout("DNS TCP readiness deadline")
        stream.settimeout(remaining)
        part = stream.recv(count - len(data))
        if not part:
            raise ValueError("truncated DNS answer")
        data.extend(part)
    return bytes(data)


def dns_tcp_exchange(address, port, payload):
    deadline = time.monotonic() + PROBE_TIMEOUT
    with socket.create_connection((address, port), timeout=PROBE_TIMEOUT) as stream:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise socket.timeout("DNS TCP readiness deadline")
        stream.settimeout(remaining)
        stream.sendall(struct.pack(">H", len(payload)) + payload)
        length = struct.unpack(">H", dns_stream_read(stream, 2, deadline))[0]
        return dns_stream_read(stream, length, deadline)


def probe_dns(address, port, records):
    """Prove every declared address over both transports."""
    if not records:
        raise ValueError("records")
    expected = dns_expected(records)
    for exchange in (dns_exchange, dns_tcp_exchange):
        missing = []
        for (name, kind), declared in sorted(expected.items()):
            payload = dns_query(name, kind)
            answered = set(dns_addresses(payload, exchange(address, port, payload), kind))
            missing.extend("%s %s" % (name, value) for value in sorted(declared - answered))
        if missing:
            raise ValueError("unanswered " + ", ".join(missing))
    return "answers=%d" % sum(len(values) for values in expected.values())


def probe_ntp(address, port):
    """Prove a time service replies; an unsynchronized stratum is not failure."""
    request = bytearray(48)
    request[0] = 0x1B
    client = socket.socket(socket.AF_INET6 if ":" in address else socket.AF_INET, socket.SOCK_DGRAM)
    client.settimeout(PROBE_TIMEOUT)
    try:
        client.sendto(bytes(request), (address, port))
        response = client.recv(48)
    finally:
        client.close()
    if len(response) < 48 or (response[0] & 0x7) != 4:
        raise ValueError("mode")
    return "stratum=%d" % response[1]
