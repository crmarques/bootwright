#!/usr/bin/python
# GNU General Public License v3.0+ (see COPYING or https://www.gnu.org/licenses/gpl-3.0.txt)
"""Prove and maintain one owned hosted publication directory."""

from __future__ import annotations

DOCUMENTATION = r"""
module: hosted_publication_owner
short_description: Guard one installation work area or publication
description:
  - Verify the frozen subject, current context incarnation, original creator,
    and directory inode before touching a managed OS publication.
options:
  request:
    description: The frozen installation shared package tree or artifact mirror request.
    type: dict
    required: true
  creator:
    description: The original apply operation.
    type: str
    required: true
  kind:
    description: The specific directory this request is allowed to claim.
    choices:
      - package-tree
      - installer-public
      - installer-private
      - installer-work
      - mirror-files
      - registry-mirror
    type: str
    required: true
  state:
    description:
      - Observe, claim, rebuild or remove the owned directory.
      - C(labeled) relabels an artifact mirror and each entry of its manifest
        like the served root, one held entry at a time and never through a link.
      - An artifact mirror's removal unlinks only its manifest's files and
        directories, and refuses with C(mirror-files-foreign) before any removal
        when it holds any other entry.
    choices:
      - proved
      - present
      - rebuilt
      - clean-staging
      - labeled
      - absent
    type: str
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Prove the frozen package tree publication
  bootwright.core.hosted_publication_owner:
    request: "{{ bootwright_os_tree_request }}"
    creator: "{{ bootwright_os_tree_values.creator }}"
    kind: package-tree
    state: proved
"""

RETURN = r"""
exists:
  description: Whether the exact publication directory exists.
  returned: success
  type: bool
retiring:
  description: Whether a removal still needs to settle.
  returned: when the proved publication is being retired
  type: bool
refused:
  description: C(mirror-files-foreign) when an artifact mirror holds an entry its manifest does not name.
  returned: failure
  type: str
"""

from contextlib import ExitStack, contextmanager
import os
import stat

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process, host_lock, hosted_area, infra_service, owned_service_directory, service_claims,
)


LABEL_ENVIRONMENT = {"LC_ALL": "C", "PATH": "/usr/bin:/usr/sbin"}


def manifest_for(request, kind):
    if kind != "mirror-files":
        return None
    return owned_service_directory.manifest_tree([entry["path"] for entry in request["files"]])


def claim_for(request, creator, kind):
    identity = request["identity"]
    context, owner = identity["context"], identity["ownershipId"]
    object_key = {"mirror-files": "environment", "package-tree": "profile", "registry-mirror": "registry"}.get(kind, "object")
    subject = identity[object_key]
    if kind == "mirror-files":
        root = request["root"]
    elif kind == "registry-mirror":
        root = hosted_area.ROOT + "/" + context + "/services/registry/" + subject + "/data/" + owner
    elif kind == "installer-work":
        root = hosted_area.ROOT + "/" + context + "/machines/" + subject + "/install"
    elif kind == "installer-private":
        root = request["private"]["path"]
    else:
        publication, leaf = ("publication", "tree") if kind == "package-tree" else ("image", "install.iso")
        root, slash, actual = request[publication]["path"].rpartition("/")
        if not slash or actual != leaf:
            raise service_claims.Refused("the frozen publication file differs from its expected name")
    return service_claims.PublicationClaim(owner, creator, context, root, subject, kind)


def open_child(stack, parent, name, *, create=False, mode=0o755, owner=0):
    made = False
    try:
        child = os.open(name, hosted_area.FLAGS, dir_fd=parent)
    except FileNotFoundError:
        if not create:
            return None
        try:
            os.mkdir(name, mode, dir_fd=parent)
            made = True
        except FileExistsError:
            pass
        child = os.open(name, hosted_area.FLAGS, dir_fd=parent)
    stack.callback(os.close, child)
    info = os.fstat(child)
    if info.st_uid != owner or info.st_mode & 0o022 or owned_service_directory.mount_id(child) != owned_service_directory.mount_id(parent):
        raise service_claims.Refused("a publication ancestor is not a directory only root may write")
    if made:
        os.fchmod(child, mode)
        os.fsync(child)
        os.fsync(parent)
    return child


@contextmanager
def parent_for(claim, create):
    with ExitStack() as stack:
        components = claim.root[len(hosted_area.ROOT) + 1:].split("/")
        if claim.kind == "installer-work":
            expected = os.path.dirname(claim.root)
            held, paths, _made = hosted_area.walk(claim.context, components[1:-1], hosted_area.ROOT, 0, create)
            for descriptor in held:
                stack.callback(os.close, descriptor)
            yield held[-1] if paths[-1] == expected else None
            return
        service_parts, name = components[:3], components[3]
        hosted = hosted_area.target(claim.context, service_parts[1:])
        held, paths, _made = hosted_area.walk(claim.context, service_parts[1:], hosted_area.ROOT, 0, False)
        for descriptor in held:
            stack.callback(os.close, descriptor)
        if paths[-1] != hosted:
            yield None
            return
        instance = open_child(stack, held[-1], name)
        if instance is None:
            yield None
            return
        root = hosted + "/" + name
        with service_claims.hosted_root() as ledger:
            entries = service_claims.read(ledger) if ledger is not None else []
        matching = [entry for entry in entries if entry.owner == claim.owner and entry.root == root]
        if len(matching) != 1 or not service_claims.owns_root(instance, matching[0]):
            raise service_claims.Refused("the hosting service does not belong to this context incarnation")
        parent = open_child(stack, instance, components[4])
        if claim.kind == "registry-mirror":
            store = None if parent is None else open_child(stack, parent, claim.owner)
            if store is None:
                raise service_claims.Refused("the owned Registry's store is not available")
            prove_registry_mount(matching[0], claim.root, directory_identity(store))
            yield parent
            return
        for part in components[5:-1]:
            if parent is None:
                break
            parent = open_child(stack, parent, part, create=create, mode=claim.mode)
        yield parent


def directory_identity(descriptor):
    info = os.fstat(descriptor)
    return info.st_dev, info.st_ino


def container_storage_identity(pid):
    with ExitStack() as stack:
        process = os.open("/proc/%d" % pid, hosted_area.FLAGS)
        stack.callback(os.close, process)
        volume = os.open("root/var/lib/registry", hosted_area.FLAGS, dir_fd=process)
        stack.callback(os.close, volume)
        return directory_identity(volume)


def prove_registry_mount(claim, root, store):
    runner = infra_service.command_runner()
    container = infra_service.container_identity(runner, claim)
    if container is None:
        raise service_claims.Refused("the registry has no owned container")
    template = '{{println .State.Pid}}{{range .Mounts}}{{if eq .Destination "/var/lib/registry"}}{{println .Source}}{{end}}{{end}}'
    args = ["inspect", "--type", "container", "--format", template, container]
    status, output = infra_service.podman(runner, args)
    lines = output.strip().splitlines()
    if status or len(lines) != 2 or lines[1] != root or not lines[0].isascii() or not lines[0].isdecimal():
        raise service_claims.Refused("the owned registry does not mount the frozen incarnation directory")
    pid = int(lines[0])
    if not 0 < pid <= 4194304 or container_storage_identity(pid) != store:
        raise service_claims.Refused("the running Registry does not hold the proved directory inode")
    if infra_service.container_identity(runner, claim) != container or infra_service.podman(runner, args) != (status, output):
        raise service_claims.Refused("the Registry container or mount changed during proof")


def remove_tree_stage(parent, name, claim):
    if claim.kind != "package-tree":
        raise service_claims.Refused("only a package tree has an owned tree stage")
    with ExitStack() as stack:
        root = open_child(stack, parent, name)
        if root is None:
            return False, False
        if not service_claims.owns_root(root, claim):
            raise service_claims.Refused("the tree stage does not carry this owner proof")
        stage = open_child(stack, root, "tree.staging")
        if stage is None:
            return False, True
        owned_service_directory.remove_entries(stage, owned_service_directory.mount_id(stage))
        os.rmdir("tree.staging", dir_fd=root)
        os.fsync(root)
        return True, True


def label(entry, reference):
    """Relabel one held entry like the reference through chcon, which reaches the held inode and never a path."""
    argv = ["/usr/bin/chcon", "--reference=/proc/self/fd/%d" % reference, "/proc/self/fd/%d" % entry]
    try:
        result = bounded_process.run(argv, timeout=30, limit=4096, environment=LABEL_ENVIRONMENT, pass_fds=(reference, entry))
    except bounded_process.Failure:
        raise service_claims.Refused("chcon could not label an artifact mirror entry") from None
    if result.code != 0:
        raise service_claims.Refused("chcon could not label an artifact mirror entry")


def label_entry(stack, above, leaf, directory_entry, owner):
    """Hold one manifest entry without following a link, or None when it is absent."""
    try:
        info = os.stat(leaf, dir_fd=above, follow_symlinks=False)
    except FileNotFoundError:
        return None
    if directory_entry and stat.S_ISDIR(info.st_mode):
        return open_child(stack, above, leaf, owner=owner)
    if directory_entry or not stat.S_ISREG(info.st_mode):
        raise owned_service_directory.ForeignEntry("an artifact mirror entry is not the kind its manifest names")
    held = os.open(leaf, os.O_PATH | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=above)
    stack.callback(os.close, held)
    info = os.fstat(held)
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise owned_service_directory.ForeignEntry("an artifact mirror file is not the kind its manifest names or has another link")
    return held


def label_mirror(parent, claim, manifest, owner=0):
    """Label the mirror's ancestors below the served root, its root and each manifest entry the fill published."""
    files, directories = manifest
    with ExitStack() as stack:
        mirror = open_child(stack, parent, "..", owner=owner)
        served = open_child(stack, mirror, "..", owner=owner)
        root = open_child(stack, parent, os.path.basename(claim.root), owner=owner)
        if root is None or not service_claims.owns_root(root, claim):
            raise service_claims.Refused("the artifact mirror does not carry this owner and creator")
        changed = owned_service_directory.converge_manifest(root, owned_service_directory.mount_id(parent), manifest, owner)
        for ancestor in (mirror, parent, root):
            label(ancestor, served)
        held = {"": root}
        for path in sorted(files | directories, key=lambda path: (path.count("/"), path)):
            above, _slash, leaf = path.rpartition("/")
            if held.get(above) is None:
                continue
            held[path] = label_entry(stack, held[above], leaf, path in directories, owner)
            if held[path] is not None:
                label(held[path], served)
        return changed


def retiring(parent, claim):
    for entry in owned_service_directory.removal_names(claim):
        try:
            os.stat(entry, dir_fd=parent, follow_symlinks=False)
        except FileNotFoundError:
            continue
        return True
    return False


def converge_label(claim, manifest):
    if claim.kind != "mirror-files" or manifest is None:
        raise service_claims.Refused("only an artifact mirror labels its manifest entries")
    with parent_for(claim, False) as parent:
        if parent is None:
            raise service_claims.Refused("the artifact mirror's served directory is not available")
        changed = label_mirror(parent, claim, manifest)
    return {"changed": changed, "exists": True}


def converge(claim, state, manifest=None):
    if claim.kind == "mirror-files" and manifest is None:
        raise service_claims.Refused("an artifact mirror is changed only through its manifest")
    if state == "labeled":
        return converge_label(claim, manifest)
    if claim.kind == "registry-mirror":
        if state != "proved":
            raise service_claims.Refused("mirror fills may only prove the Registry's storage")
        with parent_for(claim, False) as parent:
            if parent is None:
                raise service_claims.Refused("the owned Registry's store is not available")
        return {"changed": False, "exists": True}
    create = state in ("present", "rebuilt")
    with parent_for(claim, create) as parent:
        if parent is None:
            if create:
                raise service_claims.Refused("the declared artifact server has not published its served root")
            return {"changed": False, "exists": False}
        name = os.path.basename(claim.root)
        pending = retiring(parent, claim)
        if state == "proved":
            exists = owned_service_directory.proved(parent, name, claim)
            if exists is False:
                raise service_claims.Refused("the publication directory does not carry this owner and creator")
            answer = {"changed": False, "exists": exists is True}
            if pending:
                answer["retiring"] = True
            return answer
        if state == "clean-staging":
            changed, exists = remove_tree_stage(parent, name, claim)
            return {"changed": changed, "exists": exists}
        changed = False
        if pending or state in ("rebuilt", "absent"):
            changed = owned_service_directory.retire(parent, name, claim, manifest=manifest)
            if state == "absent":
                return {"changed": changed, "exists": False}
        return {"changed": owned_service_directory.publish(parent, name, claim) or changed, "exists": True}


def main():
    module = AnsibleModule(argument_spec={
        "request": {"type": "dict", "required": True, "no_log": True},
        "creator": {"type": "str", "required": True},
        "kind": {
            "type": "str", "required": True,
            "choices": [
                "package-tree", "installer-public", "installer-private",
                "installer-work", "mirror-files", "registry-mirror",
            ],
        },
        "state": {"type": "str", "required": True, "choices": ["proved", "present", "rebuilt", "clean-staging", "labeled", "absent"]},
    }, supports_check_mode=True)
    state = module.params["state"]
    if module.check_mode and state != "proved":
        module.fail_json(msg="check mode permits only proving a managed OS publication")
    try:
        claim = claim_for(module.params["request"], module.params["creator"], module.params["kind"])
        manifest = manifest_for(module.params["request"], module.params["kind"])
        if state == "proved":
            result = converge(claim, state, manifest)
        else:
            with host_lock.exclusive(service_claims.LOCK, claim.creator, wait=host_lock.GRACE):
                result = converge(claim, state, manifest)
    except owned_service_directory.ForeignEntry:
        module.fail_json(msg="the artifact mirror holds an entry its manifest does not name", refused="mirror-files-foreign")
    except (KeyError, TypeError, ValueError, OSError, host_lock.Busy):
        module.fail_json(msg="the managed OS publication has no safe, matching owner proof")
    else:
        module.exit_json(**result)


if __name__ == "__main__":
    main()
