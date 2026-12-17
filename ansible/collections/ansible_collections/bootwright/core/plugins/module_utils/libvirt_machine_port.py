"""The machine port of a libvirt domain: media, boot and power through virsh.

The port is the hypervisor on the controller (MACHINES-72). The pinned serial
carries the frozen domain request and the operation that created the domain,
so every entry point proves the owner mark, the UUID, the disks and the one
CD-ROM against the live definition before it changes anything. Media is a
file of the provider's media pool named for the domain and the media
identity (MACHINES-70, MACHINES-71); the boot order is the definition's own,
disk first and CD-ROM second (MACHINES-69), so no entry point selects a boot
device.
"""

from __future__ import annotations

import base64
import binascii
import json
import os
import shutil
import tempfile
import time

from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt as native

URI = "qemu:///system"
REQUEST_VERSION = "machine-libvirt-v1"
START_SECONDS = 90
STOP_SECONDS = 300
POLL_SECONDS = 2


class Refused(ValueError):
    """A port refusal as one printable line."""


class PortRefused(Refused):
    """A port refusal the consumer names to its runner by code."""

    def __init__(self, code, message):
        super().__init__(message)
        self.code = code


def decode(value):
    try:
        return base64.b64decode(value or "", validate=True).decode("utf-8")
    except (binascii.Error, UnicodeDecodeError) as failure:
        raise PortRefused("identity-mismatch", "the machine port carries no readable pin") from failure


def target(endpoint, uuid_base64, serial_base64, uri_file):
    """The frozen request and creator the port pins, refused unless they name one owned domain."""
    uuid = decode(uuid_base64)
    try:
        pin = json.loads(decode(serial_base64))
    except ValueError:
        pin = None
    if not isinstance(pin, dict) or set(pin) != {"request", "creator"} or not isinstance(pin["request"], dict):
        raise PortRefused("identity-mismatch", "the machine port lacks the domain its allocation recorded")
    request, creator = pin["request"], pin["creator"]
    if (request.get("version") != REQUEST_VERSION or request.get("uri") != URI or request.get("uuid") != uuid
            or not native.NATIVE_UUID.fullmatch(uuid) or endpoint != "libvirt:" + str(request.get("domain", ""))
            or not isinstance(creator, str) or not native.CREATOR_ID.fullmatch(creator)):
        raise PortRefused("identity-mismatch", "the machine port does not name the domain its allocation recorded")
    try:
        with open(uri_file, encoding="utf-8") as source:
            uri = source.read(256)
    except OSError as failure:
        raise Refused("the machine port's connection could not be read") from failure
    if uri != URI:
        raise Refused("the machine port reaches the hypervisor only as %s" % URI)
    return request, creator


def prove(runner, request, creator):
    """The live observation of the owned domain, refused unless every custody proof holds."""
    seen = native.observe_machine(runner, request, creator=creator)
    if not seen.get("answered"):
        raise Refused("the hypervisor did not answer for domain %s, so nothing was done" % request["domain"])
    if (not seen.get("owned") or seen.get("uuid") != request["uuid"] or seen.get("custodyDrift")
            or seen.get("attached") or "mediaDrive" not in seen):
        raise PortRefused("identity-mismatch", "domain %s is not the one this context's machine block recorded, so nothing was done"
                          % request["domain"])
    if seen.get("state") not in native.DOMAIN_STATES:
        raise Refused("the state of domain %s could not be read, so nothing was done" % request["domain"])
    return seen


def power_of(state):
    return "Off" if state == "shut off" else "On"


def own_media(request, identity):
    return os.path.join(request["poolPath"], native.media_name(request["domain"], identity))


def media_state(request, seen, identity):
    current = seen.get("media", "")
    if not current:
        return "none"
    try:
        return "own" if identity and current == own_media(request, identity) else "foreign"
    except ValueError:
        return "foreign"


def state_read(runner, request, creator, media_identity="", media=True):
    seen = prove(runner, request, creator)
    power = power_of(seen["state"])
    result = {"power": power, "power_state": power.lower(), "media": "", "media_state": "unknown"}
    if media:
        result["media"] = seen.get("media", "")
        result["media_state"] = media_state(request, seen, media_identity)
        result["media_present"] = bool(result["media"])
    return result


def pre_boot(runner, request, creator, require_tpm=False, expected=(), firmware=None, root_disk=None, root_volume=None):
    if firmware:
        raise Refused("firmware settings are applied only to a bare-metal Machine, and this machine's substrate created it; "
                      "remove the firmware declaration")
    if root_disk or root_volume:
        raise Refused("a virtual machine has no physical root drive to prove; omit root_disk")
    seen = prove(runner, request, creator)
    if not seen["mediaDrive"]:
        raise Refused("domain %s has no CD-ROM, which an earlier release did not create; destroy and apply the Machine to recreate it"
                      % request["domain"])
    macs = sorted(nic["macAddress"].lower() for nic in request["interfaces"])
    if expected and sorted(mac.lower() for mac in expected) != macs:
        raise PortRefused("identity-mismatch", "domain %s does not present the interfaces its realization derived" % request["domain"])
    if require_tpm and not request.get("tpm"):
        raise PortRefused("tpm-absent", "domain %s presents no TPM" % request["domain"])
    if seen["state"] != "shut off":
        raise PortRefused("machine-running", "this machine is running, and an installation erases its disk; stop it explicitly before installing over it")
    definition, owned = native.definition_fields(runner, URI, request["domain"], request["identity"], request["uuid"], creator=creator)
    if not owned or not definition or definition.get("bootOrder") != ["hd", "cdrom"] or definition.get("deviceBootOrder"):
        raise PortRefused("identity-mismatch", "domain %s no longer boots its disk first and its CD-ROM second" % request["domain"])
    return {"power": "Off", "power_state": "off"}


def change_media(runner, request, running, *arguments):
    flags = ("--live", "--config") if running else ("--config",)
    code, _out, err = native.virsh_reason(runner, URI, "change-media", request["uuid"], native.MEDIA_TARGET, *arguments, *flags)
    if code != 0:
        raise Refused("virsh change-media on domain %s failed: %s" % (request["domain"], err.strip()[:256]))


def copy_image(source, destination):
    """Write the image under its derived name in one rename, so the pool never holds a partial file."""
    folder = os.path.dirname(destination)
    if not os.path.isfile(source) or os.path.islink(source):
        raise Refused("the image to insert is not a regular file")
    handle, staging = tempfile.mkstemp(prefix=".bootwright-", suffix=".part", dir=folder)
    try:
        with os.fdopen(handle, "wb") as written, open(source, "rb") as read:
            shutil.copyfileobj(read, written, 1 << 20)
            written.flush()
            os.fsync(written.fileno())
        os.chmod(staging, 0o644)
        os.replace(staging, destination)
        directory = os.open(folder, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    except BaseException:
        if os.path.lexists(staging):
            os.unlink(staging)
        raise


def remove_file(path):
    if os.path.lexists(path):
        os.unlink(path)


def media_insert(runner, request, creator, image_path, media_identity):
    if not media_identity:
        raise Refused("an insert names no media identity")
    wanted = own_media(request, media_identity)
    seen = prove(runner, request, creator)
    if not seen["mediaDrive"]:
        raise Refused("domain %s has no CD-ROM; destroy and apply the Machine to recreate it" % request["domain"])
    if seen["state"] != "shut off":
        raise PortRefused("machine-running", "this machine is running; media is inserted only into a stopped machine")
    current = seen.get("media", "")
    if current and current != wanted:
        change_media(runner, request, False, "--eject")
        remove_file(current)
    copy_image(image_path, wanted)
    if seen.get("media", "") != wanted:
        change_media(runner, request, False, wanted, "--insert")
    after = prove(runner, request, creator)
    if after.get("media") != wanted or after["state"] != "shut off":
        raise Refused("domain %s does not present the inserted image after the insert" % request["domain"])
    return {"media": wanted, "media_state": "own"}


def media_eject(runner, request, creator, media_identity):
    if not media_identity:
        raise Refused("an eject names no media identity, so nothing was done")
    wanted = own_media(request, media_identity)
    seen = prove(runner, request, creator)
    current = seen.get("media", "")
    if current and current != wanted:
        raise Refused("domain %s presents media other than the recorded insertion, so nothing was done" % request["domain"])
    if current:
        change_media(runner, request, seen["state"] != "shut off", "--eject")
        if prove(runner, request, creator).get("media"):
            raise Refused("domain %s still presents media after the eject" % request["domain"])
    remove_file(wanted)
    return {"media": "", "media_state": "none"}


def wait_state(runner, request, creator, wanted, seconds, clock=time.monotonic, sleep=time.sleep):
    deadline = clock() + seconds
    while True:
        state = prove(runner, request, creator)["state"]
        if state == wanted or clock() >= deadline:
            return state
        sleep(POLL_SECONDS)


def virsh_power(runner, request, command):
    code, _out, err = native.virsh_reason(runner, URI, command, request["uuid"])
    if code != 0:
        raise Refused("virsh %s on domain %s failed: %s" % (command, request["domain"], err.strip()[:256]))


def start(runner, request, creator, **wait):
    if wait_state(runner, request, creator, "running", 0, **wait) != "running":
        virsh_power(runner, request, "start")
        if wait_state(runner, request, creator, "running", START_SECONDS, **wait) != "running":
            raise Refused("domain %s did not run within %d seconds of its start" % (request["domain"], START_SECONDS))
    return {"power": "On", "power_state": "on"}


def boot_media(runner, request, creator, **wait):
    seen = prove(runner, request, creator)
    if seen["state"] != "shut off":
        raise PortRefused("machine-running", "this machine is running, so it was not booted from its media")
    if not seen.get("media"):
        raise Refused("domain %s presents no media to boot" % request["domain"])
    return start(runner, request, creator, **wait)


def boot_disk(runner, request, creator, power_on=False, **wait):
    seen = prove(runner, request, creator)
    if seen.get("media"):
        raise Refused("domain %s still presents media, so it was not pointed at its disk" % request["domain"])
    if power_on:
        return start(runner, request, creator, **wait)
    power = power_of(seen["state"])
    return {"power": power, "power_state": power.lower()}


def power(runner, request, creator, verb, force=False, **wait):
    if verb == "on":
        return start(runner, request, creator, **wait)
    if verb != "off":
        raise Refused("this port changes a libvirt domain's power only to on or off")
    if prove(runner, request, creator)["state"] != "shut off":
        virsh_power(runner, request, "destroy" if force else "shutdown")
        if wait_state(runner, request, creator, "shut off", STOP_SECONDS, **wait) != "shut off":
            raise Refused("domain %s is still running %d seconds after it was asked to stop; stop it with --force"
                          % (request["domain"], STOP_SECONDS))
    return {"power": "Off", "power_state": "off"}
