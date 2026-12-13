"""The one file lifecycle of a systemd unit a provider host block owns.

A unit is owned by its first line, a mark naming it and the ownership identity
of the context that installed it. Its file is a regular root file of mode 0644
with one link, enabled by one symbolic link in one wants directory, and never
carries a drop-in directory; anything else at either path is foreign and is
never replaced or removed.

converge publishes the file only when its bytes differ, through a stage of the
unit's own name in the unit directory, enables it through `systemctl enable
--no-reload` only when the link is missing and proves the link it left,
syncs each directory it changed, and reloads systemd only when a file or link
changed or systemd still holds an older definition (NeedDaemonReload), so an
apply cut off between publication and reload completes on the next one and an
unchanged apply reloads nothing. remove disables it through `systemctl disable --no-reload`, then unlinks the file, and
reloads on the same rule. Both first remove any stage a killed publication of
this unit left. Starting, stopping and restarting stay with the caller, whose
unit decides them.
"""

from __future__ import annotations

import hashlib
import os
import stat
from typing import NamedTuple

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish

SYSTEMD = "/etc/systemd/system"
SYSTEMCTL = "/usr/bin/systemctl"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
READ = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
MAX_UNIT = 1 << 16


class Unit(NamedTuple):
    """One owned unit: its name, its mark line, its whole content and the wants directory that enables it."""

    name: str
    mark: bytes
    content: bytes
    wants: str
    root: str = SYSTEMD
    owner: int = 0


class Files(NamedTuple):
    present: bool
    owned: bool
    current: bool
    enabled: bool


def unit(name, mark, content, wants, root=SYSTEMD, owner=0):
    """The validated unit: the content starts with its mark line, which names the unit."""
    if not isinstance(name, str) or "/" in name or not name.endswith(".service") or len(name) > 255:
        raise ValueError("an owned unit is one service name")
    if not mark.endswith(b"\n") or mark.count(b"\n") != 1 or name.encode() not in mark or not content.startswith(mark):
        raise ValueError("an owned unit starts with the mark line that names it")
    if len(content) > MAX_UNIT or "/" in wants or not wants.endswith(".wants"):
        raise ValueError("an owned unit is bounded and enabled through one wants directory")
    if any(line.startswith((b"Alias=", b"Also=")) for line in content.splitlines()):
        raise ValueError("an owned unit names no Alias= or Also=, so systemctl enable leaves exactly its one link")
    return Unit(name, mark, content, wants, root, owner)


def stage_prefix(name):
    """The hidden stage prefix of this unit alone, so a sweep never takes another unit's publication."""
    return ".bootwright-unit-%s-" % hashlib.sha256(name.encode()).hexdigest()[:16]


def command(runner, arguments):
    return runner(arguments, check_rc=False, environ_update=ENVIRONMENT)


def require(runner, arguments, message):
    code, _output, _error = command(runner, arguments)
    if code != 0:
        raise ValueError(message)


def safe_directory(path, owner):
    """Whether the directory exists; one that is not a root directory writable only by root is refused."""
    try:
        info = os.lstat(path)
    except FileNotFoundError:
        return False
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != owner or stat.S_IMODE(info.st_mode) & 0o022:
        raise ValueError("unsafe systemd unit directory %s" % path)
    return True


def inspect(owned):
    """What the unit's files prove, read without following a link: present, owned by the mark, current and enabled."""
    for directory in (owned.root, os.path.join(owned.root, owned.wants)):
        safe_directory(directory, owned.owner)
    path = os.path.join(owned.root, owned.name)
    present, mine, current = False, True, False
    try:
        fd = os.open(path, READ)
    except FileNotFoundError:
        pass
    else:
        try:
            info = os.fstat(fd)
            present = True
            content = os.read(fd, max(MAX_UNIT, len(owned.content)) + 1)
            mine = (stat.S_ISREG(info.st_mode) and info.st_uid == owned.owner and info.st_nlink == 1
                    and stat.S_IMODE(info.st_mode) == 0o644 and content.startswith(owned.mark))
            current = mine and content == owned.content
        finally:
            os.close(fd)
    link = os.path.join(owned.root, owned.wants, owned.name)
    enabled = os.path.lexists(link)
    if enabled:
        present = True
        info = os.lstat(link)
        mine = mine and stat.S_ISLNK(info.st_mode) and info.st_uid == owned.owner and os.readlink(link) == path
    if os.path.lexists(path + ".d"):
        present, mine = True, False
    return Files(present, mine, current, enabled)


def stale(runner, name, filed=False):
    """Whether systemd holds an older definition of the unit than its files, or none of a unit whose file exists.

    A unit first published by an attempt cut off before its reload is loaded
    as not found, which NeedDaemonReload does not report. An unanswered read
    refuses."""
    code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=NeedDaemonReload", "--value", name])
    if code not in (0, 4):
        raise ValueError("systemd did not answer for unit %s; check systemctl status and repeat" % name)
    if output.strip() == "yes" or not filed:
        return output.strip() == "yes"
    code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=LoadState", "--value", name])
    if code not in (0, 4):
        raise ValueError("systemd did not answer for unit %s; check systemctl status and repeat" % name)
    return output.strip() == "not-found"


def sweep(held, prefix):
    """Remove the stages a killed publication left under this unit's own prefix, never following a link."""
    removed = False
    for entry in os.listdir(held):
        if entry.startswith(prefix):
            info = os.stat(entry, dir_fd=held, follow_symlinks=False)
            if stat.S_ISREG(info.st_mode):
                os.unlink(entry, dir_fd=held)
                removed = True
    if removed:
        os.fsync(held)
    return removed


def publish(owned):
    """Replace the unit file with exactly its content through its own stage, syncing the directory after the rename."""
    held = os.open(owned.root, DIRECTORY)
    try:
        sweep(held, stage_prefix(owned.name))
        atomic_publish.publish(held, owned.name, owned.content, 0o644, stage_prefix(owned.name))
    finally:
        os.close(held)


def link(runner, owned):
    """Enable the unit through systemctl, without a reload, then prove the one link it left is the owned one."""
    require(runner, [SYSTEMCTL, "enable", "--no-reload", owned.name], "systemctl enable %s failed; check its [Install] section and repeat" % owned.name)
    files = inspect(owned)
    if not files.enabled or not files.owned:
        raise ValueError("systemctl enable %s did not leave exactly the owned link under %s; remove it and repeat" % (owned.name, owned.wants))
    fsync_directory(os.path.join(owned.root, owned.wants))


def unlink(runner, owned):
    """Disable the unit through systemctl, without a reload, then prove its link gone.

    systemctl reads the unit file to disable it, so an owned link whose file a
    cut-off removal already took is unlinked directly."""
    link_path = os.path.join(owned.root, owned.wants, owned.name)
    if os.path.lexists(os.path.join(owned.root, owned.name)):
        require(runner, [SYSTEMCTL, "disable", "--no-reload", owned.name], "systemctl disable %s failed; repeat" % owned.name)
    else:
        os.unlink(link_path)
    if os.path.lexists(link_path):
        raise ValueError("systemctl disable %s left its link under %s; remove it and repeat" % (owned.name, owned.wants))
    fsync_directory(os.path.dirname(link_path))


def fsync_directory(path):
    held = os.open(path, DIRECTORY)
    try:
        os.fsync(held)
    finally:
        os.close(held)


def reload(runner, owned, changed):
    """Reload systemd once when a file or link changed or systemd still holds an older definition."""
    if changed or stale(runner, owned.name, os.path.lexists(os.path.join(owned.root, owned.name))):
        require(runner, [SYSTEMCTL, "daemon-reload"], "systemctl daemon-reload failed; check systemd and repeat")
        return True
    return False


def converge(runner, owned, files=None):
    """Hold the unit's file and link as owned, reloading only on change; answers whether a file or link changed.

    A unit present and not owned refuses before any change."""
    files = files or inspect(owned)
    if files.present and not files.owned:
        raise ValueError("unit %s or its enablement is not this context's; remove it and repeat" % owned.name)
    changed = False
    if not files.current:
        publish(owned)
        changed = True
    if not files.enabled:
        link(runner, owned)
        changed = True
    if not changed:
        held = os.open(owned.root, DIRECTORY)
        try:
            sweep(held, stage_prefix(owned.name))
        finally:
            os.close(held)
    reload(runner, owned, changed)
    return changed


def remove(runner, owned, files=None):
    """Disable the owned unit and then unlink its file, reload on the same rule and clear a failed state; answers whether anything changed.

    A unit present and not owned refuses before any change; an absent one with no older definition loaded changes nothing."""
    files = files or inspect(owned)
    if files.present and not files.owned:
        raise ValueError("unit %s or its enablement is not this context's, so it is never removed" % owned.name)
    changed = False
    if files.enabled:
        unlink(runner, owned)
        changed = True
    if os.path.lexists(os.path.join(owned.root, owned.name)):
        os.unlink(os.path.join(owned.root, owned.name))
        changed = True
    if safe_directory(owned.root, owned.owner):
        held = os.open(owned.root, DIRECTORY)
        try:
            changed = sweep(held, stage_prefix(owned.name)) or changed
            os.fsync(held)
        finally:
            os.close(held)
    reload(runner, owned, changed)
    return reset_failed(runner, owned.name) or changed


def reset_failed(runner, name):
    """systemd keeps a failed unit loaded until reset-failed, which a later observation would read as foreign."""
    code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=ActiveState", "--value", name])
    if code not in (0, 4):
        raise ValueError("systemd did not answer for unit %s; check systemctl status and repeat" % name)
    if output.strip() != "failed":
        return False
    code, _output, error = command(runner, [SYSTEMCTL, "reset-failed", name])
    if code != 0 and "not loaded" not in error:
        raise ValueError("systemctl reset-failed %s failed; repeat" % name)
    return code == 0
