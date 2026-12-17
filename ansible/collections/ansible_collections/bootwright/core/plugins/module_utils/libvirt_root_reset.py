"""Blank one kept machine's root disk under the frozen request, and read its mark.

The domain, its MACs and UUID, its controller and every data disk stay as the
apply left them. The reset publishes an empty root image with the staged
destroy and step sealed on its inode before the new image becomes visible.
"""

from __future__ import annotations

import errno
import os
import re
import stat
from xml.etree import ElementTree

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, libvirt_disks, private_files, substrate_libvirt

MARK_NAME = libvirt_disks.RESET_MARK
MARK_LIMIT = 256
# A mark is `<operation>/<step>`: the staged destroy's operation identity and the step's block identity.
MARK = re.compile(r"op-[0-9a-f]{32}/[a-z0-9](?:[a-z0-9-]{0,251}[a-z0-9])?\Z")
NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\Z")
SHUT_OFF = "shut off"
# The media pool every libvirt request names; a Machine's disks lie in its own directory beneath it, as the apply derives it.
IMAGES = libvirt_disks.IMAGES + "/"
ROOT_IMAGE = "root.qcow2"
ROOT_TARGET = "vda"


class Refused(Exception):
    """A reset the observed machine does not admit, named for the operator."""


def mark_of(removal, step):
    mark = "%s/%s" % (removal, step)
    if not MARK.fullmatch(mark):
        raise ValueError("root reset mark")
    return mark


def root_disk(request):
    disks = request.get("disks") or []
    if not disks or disks[0].get("name") != "root":
        raise ValueError("root disk")
    return disks[0]


def read_mark(request):
    """Read the installed image's bounded reset witness."""
    path = root_disk(request)["path"]
    try:
        disk = os.open(path, private_files.OPEN_READ)
    except FileNotFoundError:
        return ""
    try:
        try:
            content = os.getxattr(disk, MARK_NAME)
        except OSError as error:
            if error.errno == errno.ENODATA:
                return ""
            raise
    finally:
        os.close(disk)
    text = content.decode("ascii", "replace")
    return text if len(content) <= MARK_LIMIT and MARK.fullmatch(text) else ""


def observe(runner, request, *, creator=""):
    """The domain identity and state, the root disk and its mark, changing nothing."""
    identity = request["identity"]
    metadata = substrate_libvirt.domain_metadata(
        runner, request["uri"], request["domain"], identity["context"], identity["object"], request["uuid"], request.get("disks"),
        ownership_id=identity.get("ownershipId", ""), creator=creator, media_pool=request.get("poolPath", ""))
    root = root_disk(request)
    disk_proof = libvirt_disks.run(request, creator, "proved", images=IMAGES.rstrip("/"))
    return {
        "absent": metadata["answered"] and not metadata["present"] and not disk_proof["held"],
        "answered": metadata["answered"],
        "disks": [{"name": root["name"], "present": os.path.lexists(root["path"]), "sizeGiB": substrate_libvirt.disk_size_gib(runner, root["path"])}],
        "domain": request["domain"] if metadata["present"] else "",
        "mark": read_mark(request),
        "owned": substrate_libvirt.machine_custody(runner, request, metadata, creator),
        "state": substrate_libvirt.domain_state(runner, request["uri"], request["uuid"]) if metadata["owned"] else "",
        "uuid": metadata["uuid"],
    }


def completed(observation, request, mark):
    """Whether the root disk reads blank under this mark: present at its frozen size, its own domain shut off."""
    root = root_disk(request)
    disk = observation["disks"][0]
    return (observation["answered"] and observation["owned"] and observation["state"] == SHUT_OFF and observation["mark"] == mark
            and disk["present"] and disk["sizeGiB"] == root["sizeGiB"])


def root_source(runner, uri, name):
    """The file the domain's root target reads, or the empty string when its definition names no one file there."""
    code, output = substrate_libvirt.virsh(runner, uri, "dumpxml", name)
    if code != 0:
        return ""
    try:
        definition = ElementTree.fromstring(output)
    except ElementTree.ParseError:
        return ""
    found = [item for item in definition.findall("./devices/disk[@device='disk']")
             if item.find("target") is not None and item.find("target").get("dev") == ROOT_TARGET]
    if len(found) != 1 or found[0].get("type") != "file" or found[0].find("source") is None:
        return ""
    return found[0].find("source").get("file", "")


def prove_target(runner, request):
    """Refuse a root disk that is not the one the apply created for this context's Machine.

    The disk directory is the one the apply derives from the frozen context and
    Machine and resolves to itself; the root image is `root.qcow2` in it, a
    regular file or absent, never a link; and the domain's root target reads
    exactly that image.
    """
    identity = request.get("identity") or {}
    context, machine = identity.get("context"), identity.get("object")
    if not isinstance(context, str) or not isinstance(machine, str) or not NAME.fullmatch(context) or not NAME.fullmatch(machine):
        raise Refused("the frozen request names no context and Machine of its own, so its root disk was not reset")
    directory = request.get("directory")
    if directory != IMAGES + context + "/machines/" + machine:
        raise Refused("the frozen disk directory is not the Machine's own, so its root disk was not reset")
    root = root_disk(request)
    if root.get("path") != os.path.join(directory, ROOT_IMAGE) or root.get("target") != ROOT_TARGET:
        raise Refused("the frozen root disk is not the Machine's own image, so it was not reset")
    if os.path.realpath(directory) != directory:
        raise Refused("the disk directory resolves elsewhere, so the root disk was not reset")
    try:
        mode = os.lstat(root["path"]).st_mode
    except FileNotFoundError:
        mode = None
    if mode is not None and not stat.S_ISREG(mode):
        raise Refused("the root disk is not a regular file, so it was not reset")
    if root_source(runner, request["uri"], request["domain"]) != root["path"]:
        raise Refused("the domain's root target does not read the frozen root disk, so it was not reset")


def admitted(runner, request, *, creator="", inventory=None):
    """The observation a reset starts from, once the domain is this Machine's own, shut off, over its own root image."""
    prove_target(runner, request)
    before = observe(runner, request, creator=creator)
    if not before["answered"]:
        raise Refused("the hypervisor did not answer for the domain, so its root disk was not reset")
    if not before["domain"] or not before["owned"]:
        raise Refused("the domain is not this context's own Machine, so its root disk was not reset")
    if before["state"] != SHUT_OFF:
        raise Refused("the domain is not shut off, so its root disk was not reset")
    if not substrate_libvirt.unused_images(inventory() if inventory else runner, request, retiring=False):
        raise Refused("the hypervisor did not prove the images unused by other domains, so its root disk was not reset")
    if substrate_libvirt.domain_state(runner, request["uri"], request["uuid"]) != SHUT_OFF:
        raise Refused("the domain is not shut off, so its root disk was not reset")
    return before


def reset(runner, request, removal, step, *, creator="", lock_root=host_lock.ROOT,
          create_image=libvirt_disks.make_image, hold=libvirt_disks.hold_image, inventory=None):
    """Replace the owned root image atomically and record which removal blanked it."""
    mark = mark_of(removal, step)
    path, sizes, owner = libvirt_disks.claim(request, creator, IMAGES.rstrip("/"))
    lock = host_lock.hold(libvirt_disks.LOCK, creator, root=lock_root)
    try:
        with libvirt_disks.disk_directory(path, owner) as (_parent, directory, _name):
            if directory is None:
                raise Refused("the Machine disk directory is missing, so its root disk was not reset")
            return reset_owned(runner, request, creator, directory, lock, sizes, owner, mark, create_image, hold, inventory)
    finally:
        host_lock.release(lock)


def reset_owned(runner, request, creator, directory, lock, sizes, owner, mark, create_image, hold, inventory):
    before = admitted(runner, request, creator=creator, inventory=inventory)
    if completed(before, request, mark):
        return before, False

    def verify_replacement():
        admitted(runner, request, creator=creator, inventory=inventory)

    libvirt_disks.publish_image(directory, lock, ROOT_IMAGE, sizes[ROOT_IMAGE], owner, verify_replacement=verify_replacement,
                                reset_mark=mark, create_image=create_image, hold=hold)
    created = observe(runner, request, creator=creator)
    if not created["owned"] or created["state"] != SHUT_OFF:
        raise Refused("the domain did not stay owned and shut off, so the reset could not be verified")
    if created["disks"][0]["sizeGiB"] != sizes[ROOT_IMAGE]:
        raise Refused("the blank root disk does not read at its frozen size")
    return created, True
