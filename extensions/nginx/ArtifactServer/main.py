"""The artifact server: one nginx container on the controller, which systemd runs from a Quadlet file.

The unit file carries the owner mark for `conf/` and `log/` too. So it is written first and removed last.
"""

import collections
import hashlib
import json
import os
import re
import shutil
import ssl
import stat

from bootwright import http, run, wait
from bootwright.call import Failure
from lib import firewall, parts
from lib.byhand import runbook  # noqa: F401

PROCESSES = "/proc"
# Seconds that nginx has to answer, and between two questions.
START, EVERY = 120, 2

# `file` is the text of the unit file, `container` what podman says, `service` what systemd says, `opened` the owner of
# the firewalld service, `folders` those of `conf` and `log` that exist.
Found = collections.namedtuple("Found", "file container service opened folders")


def validate(call):
    name = (call.spec.get("config") or {}).get("image", "")
    match = parts.IMAGE_NAME.fullmatch(name)
    if not match or not (match["tag"] or match["digest"]):
        call.finding("spec.config.image", "`%s` is no full image name with registry, and a tag or a digest" % name)
    elif match["tag"] == "latest" and not match["digest"]:
        call.finding("spec.config.image", "the content behind the tag `latest` can change: name another tag or a digest")


def read(call):
    at = parts.place(call)
    try:
        found = look(call, at)
    except Failure as failure:
        if failure.code != "safety.foreign":
            raise
        return call.answer("foreign", failure.message)
    if not any(found):
        return call.answer("absent")
    configuration = text_of(os.path.join(at.conf, "nginx.conf")) or ""
    port = re.search(r"^\s*listen (\d+) ssl;", configuration, re.M)
    if not found.file or not port or len(found.folders) < 2:
        return call.answer("partial", "A part of the file server is missing.")
    if not works(found.container):
        return call.answer("partial", "The unit `%s` does not run." % at.unit)
    port = int(port[1])
    if firewall.runs() and not firewall.is_open(at.unit, port, parts.addresses(call).values()):
        return call.answer("partial", "The firewall does not have the opening for port %d." % port)
    wait_ready(call, port)
    return call.answer("present", declared={"ArtifactServer.spec.port": port,
                                            "ArtifactServer.spec.config.image": image_of(found.file)})


def create(call):
    at, port = parts.place(call), call.spec["port"]
    found = look(call, at)
    check_certificate(call)
    check_port(at.unit, port)
    image = pull(call, found.file)
    # The pull can take minutes. Podman replaces a container of the same name, whoever made it.
    found = look(call, at)

    call.step("Writes the unit file and the configuration")
    files = {"nginx.conf": parts.configuration(call, port), "tls.crt": parts.chain(call),
             "tls.key": parts.tls(call, "tls.key")}
    # The key is not in it: no digest of a secret may be written (SECRETS-2), and the certificate changes with it.
    started = parts.unit_file(call, at, image, "") + files["nginx.conf"] + files["tls.crt"]
    content = hashlib.sha256(started.encode()).hexdigest()
    unit = parts.unit_file(call, at, image, content)
    write(call, at.file, unit, 0o644)
    for folder in (at.conf, at.log):
        if not os.path.isdir(folder):
            os.mkdir(folder, 0o700)
        os.chmod(folder, 0o700)
    for name, text in files.items():
        write(call, os.path.join(at.conf, name), text, 0o600)

    if firewall.runs():
        call.step("Opens port %d in the firewall" % port)
        firewall.open_port(call, at.unit, port, parts.addresses(call).values())
    else:
        call.note("firewalld does not run, so port %d is not opened there." % port, code="services.firewall-off")

    try:
        if not works(found.container) or found.container["Labels"].get("bootwright.io/content") != content:
            call.step("Starts the unit `%s`" % at.unit)
            run.command(["systemctl", "daemon-reload"])
            run.command(["systemctl", "restart", at.unit + ".service"])
        wait_ready(call, port)
    except Failure as failure:
        log = run.command(["journalctl", "--unit=" + at.unit, "--lines=20", "--no-pager", "--output=cat"], check=False)
        message = "The file server `%s` does not serve: %s" % (at.unit, failure.message)
        raise Failure("nginx.start", message, log.out) from None
    return {"urls": parts.urls(call, port), "accessLog": os.path.join(at.log, "access.log")}


def remove(call):
    at = parts.place(call)
    found = look(call, at)
    call.step("Removes the unit `%s`" % at.unit)
    if found.opened:
        firewall.close(at.unit)
    if found.service:
        run.command(["systemctl", "stop", at.unit + ".service"])
    # Systemd removes the container when it stops the unit. One is left when systemd did not know the unit.
    container = container_of(call, at.unit)
    if container and found.container and container["Id"] == found.container["Id"]:
        run.command([call.tool("podman"), "rm", "--force", container["Id"]])
    for folder in found.folders:
        shutil.rmtree(folder)
    if found.file:
        os.unlink(at.file)
    if found.file or found.service:
        run.command(["systemctl", "daemon-reload"])


# What is there, and whose it is.


def look(call, at):
    """Every part that exists. It fails with `safety.foreign` when one of them is not ours."""
    check_paths(at)
    file = text_of(at.file)
    if file is not None and file.split("\n")[0] != parts.OWNER + call.mark:
        raise foreign("The unit file `%s` belongs to somebody else." % at.file)

    container = container_of(call, at.unit)
    if container and (container["Labels"] or {}).get("bootwright.io/owner") != call.mark:
        raise foreign("The container `%s` belongs to somebody else." % at.unit)

    shown = run.command(["systemctl", "show", "--property=LoadState,SourcePath,FragmentPath", at.unit + ".service"]).out
    service = dict(line.split("=", 1) for line in shown.splitlines() if "=" in line)
    if service["LoadState"] == "not-found":
        service = None
    elif service.get("SourcePath") != at.file:
        raise foreign("The unit `%s` comes from another file, `%s`." % (at.unit, service.get("FragmentPath")))

    opened = firewall.owner(at.unit)
    if opened is not None and opened != call.mark:
        raise foreign("The firewalld service `%s` belongs to somebody else." % at.unit)

    folders = [folder for folder in (at.conf, at.log) if os.path.lexists(folder)]
    if folders and file is None and not container:
        raise foreign("The folder `%s` is there, but no unit file says whose it is." % folders[0])
    return Found(file, container, service, opened, folders)


def check_paths(at):
    """Nothing on the way may be a link, or a place where another account can put one."""
    for path in (parts.UNITS, at.file, parts.SERVICES, os.path.dirname(at.folder), at.folder, os.path.join(at.folder, "served"),
                 at.conf, at.log):
        try:
            info = os.lstat(path)
        except FileNotFoundError:
            continue
        right = stat.S_ISREG if path == at.file else stat.S_ISDIR
        if not right(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o022:
            raise foreign("`%s` is a link, or another account can change it." % path)


def foreign(message):
    return Failure("safety.foreign", message)


def container_of(call, unit):
    answer = run.command([call.tool("podman"), "ps", "--all", "--filter", "name=^%s$" % unit, "--format", "json"]).out
    return next(iter(json.loads(answer)), None)


def works(container):
    return bool(container) and container["State"] == "running"


def check_port(unit, port):
    """Refuses a port that another program holds. The processes of our unit are known by their control group."""
    for line in run.command(["ss", "-H", "-l", "-t", "-n", "-p", "sport = :%d" % port]).out.splitlines():
        holders = re.findall(r'"([^"]*)",pid=(\d+)', line)
        others = [name for name, process in holders
                  if "/%s.service" % unit not in (text_of(os.path.join(PROCESSES, process, "cgroup")) or "")]
        if others or not holders:
            name = others[0] if others else "unknown"
            raise foreign("The program `%s` holds port %d of the controller." % (name, port))


# Its parts.


def pull(call, unit):
    """Pulls the image and gives its name with the digest. An earlier try already turned the tag into a digest."""
    declared = call.spec["config"]["image"]
    match = parts.IMAGE_NAME.fullmatch(declared)
    podman, image = call.tool("podman"), None
    if match["digest"]:
        image = match["repository"] + "@" + match["digest"]
    elif unit and image_of(unit) == declared:
        image = value_of(unit, "Image=")
    if image and run.command([podman, "image", "exists", image], check=False).code == 0:
        return image
    call.step("Pulls the image `%s`" % (image or declared))
    pull = run.command([podman, "pull", "--tls-verify=true", image or declared], code="nginx.image",
                       env={"TMPDIR": "/var/tmp"})  # the usual place is in memory
    pulled = pull.out.split()[-1]
    if image:
        return image
    digest = run.command([podman, "image", "inspect", "--format={{.Digest}}", pulled], code="nginx.image").out.strip()
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise Failure("nginx.image", "Podman gives no digest for the image `%s`." % declared, digest)
    return match["repository"] + "@" + digest


def image_of(unit):
    """The image as declared, while the unit still names the digest that was made from it. Else the one of the unit."""
    declared, _, pinned = (value_of(unit, parts.IMAGE) or "").partition(" ")
    image = value_of(unit, "Image=")
    return declared if pinned == image else image


def value_of(unit, start):
    return next((line[len(start):] for line in unit.splitlines() if line.startswith(start)), None)


def text_of(path):
    """The content of a file, or `None` when there is none."""
    try:
        with open(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), encoding="utf-8", newline="") as stream:
            return stream.read()
    except (FileNotFoundError, NotADirectoryError):
        return None


def write(call, path, text, mode):
    if text_of(path) != text or stat.S_IMODE(os.stat(path).st_mode) != mode:
        call.host(call.spec["machineRef"]).write(path, text, mode)


def clients(call, port):
    """Per endpoint, a client that trusts the declared authority only."""
    return {name: http.Client(url, ca=parts.tls(call, "ca.crt"), timeout=10) for name, url in parts.urls(call, port).items()}


def wait_ready(call, port):
    ask = clients(call, port).values()
    wait.until(call, "nginx answers through each endpoint",
               lambda: all(client.get("/ready", expect=(200,)) for client in ask), limit=START, every=EVERY, passes=(http.Unreachable,), code="safety.unknown")


def check_certificate(call):
    """parts.SERVICES-42, by a TLS handshake in memory for each endpoint. So it is judged like later by a real client."""
    secret, name = call.spec["tls"]["secretRef"], None
    server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    try:
        server.load_cert_chain(call.secret_file(secret, "tls.crt"), call.secret_file(secret, "tls.key"))
        for name, client in clients(call, call.spec["port"]).items():
            # Installers and hardware controllers do not look at the common name.
            client.context.hostname_checks_common_name = False
            certificate = handshake(server, client.context, client.host)
            # The extension `basicConstraints` with the value `CA:TRUE`.
            if re.search(rb"\x06\x03\x55\x1d\x13(\x01\x01\xff)?\x04.\x30.\x01\x01\xff", certificate, re.S):
                raise Failure("services.certificate",
                              "The certificate of the Secret `%s` is itself an authority." % secret)
    except ssl.SSLError as error:
        reason = getattr(error, "verify_message", None) or error.reason or "it cannot be read"
        where = " for the endpoint `%s`" % name if name else ""
        raise Failure("services.certificate", "The certificate of the Secret `%s` does not fit%s: %s." % (
            secret, where, reason)) from None


def handshake(server, client, host):
    """Connects both sides without a network and gives the certificate that the client accepted."""
    to_server, to_client = ssl.MemoryBIO(), ssl.MemoryBIO()
    client = client.wrap_bio(to_client, to_server, server_hostname=host)
    server = server.wrap_bio(to_server, to_client, server_side=True)
    for side in (client, server, client, server):
        try:
            side.do_handshake()
        except ssl.SSLWantReadError:
            pass
    return client.getpeercert(binary_form=True)
