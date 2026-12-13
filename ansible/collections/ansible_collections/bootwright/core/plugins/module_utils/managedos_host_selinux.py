"""Make one provided RHEL host enforce the targeted SELinux policy with the OS's own tools, recording its prior state first."""

from __future__ import annotations

import base64
import binascii
import json
import os
import re
import stat

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, bounded_process
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

CONFIG = "/etc/selinux/config"
KERNEL_CMDLINE = "/etc/kernel/cmdline"
DEFAULT_GRUB = "/etc/default/grub"
AUTORELABEL = "/.autorelabel"
ENFORCE = "/sys/fs/selinux/enforce"
POLICY_STORE = "/etc/selinux/targeted/policy"
CMDLINE = "/proc/cmdline"
BOOT_ID = "/proc/sys/kernel/random/boot_id"
RECORD_DIRECTORY = "/etc/bootwright"
RECORD_NAME = "host-selinux.json"
SETENFORCE = "/usr/sbin/setenforce"
SESTATUS = "/usr/sbin/sestatus"
GRUBBY = "/usr/sbin/grubby"
FIXFILES = "/usr/sbin/fixfiles"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
COMMAND_TIMEOUT = 120
MAX_CONFIG = 64 * 1024
MAX_OUTPUT = 256 * 1024
MAX_RECORD = 1 << 20
DEFAULT_MODE = 0o644
TARGETED = "targeted"
DIGEST = re.compile(r"[0-9a-f]{64}")
BOOT = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
KERNEL_ARGUMENT = re.compile(r"(?:selinux|enforcing)=[0-9]{1,3}")
POLICY = re.compile(r"[a-z][a-z0-9_-]{0,63}")
GRUB_CMDLINE = re.compile(rb"\s*GRUB_CMDLINE_LINUX(?:_DEFAULT)?=")
GRUB_DISABLING = re.compile(rb"(?<=[\s\"'=])(?:selinux|enforcing)=0(?=[\s\"']|$)")
OPERATIONS = ("apply", "complete", "observe")
STATES = ("absent", "partial", "complete", "reboot", "unknown")
REFUSALS = ("selinux-policy", "selinux-config", "selinux-unproved", "selinux-unavailable")
RUNTIMES = ("enforcing", "permissive", "disabled")
MODES = RUNTIMES
DISABLING = ("selinux", "enforcing")
# none: no relabel is owed; owed: one is owed and not yet proved scheduled; scheduled: fixfiles scheduled it in relabelBoot, after
# the configuration named permissive targeted and no boot entry disabled SELinux; done: a later boot that loaded targeted ran it.
RELABELS = ("none", "owed", "scheduled", "done")
RECORD_KEYS = frozenset(("request", "file", "mode", "uid", "gid", "label", "runtime", "policy", "boot", "kernelArguments",
                         "relabel", "relabelBoot"))


class Refused(Exception):
    """A closed refusal; the detail is a closed name and never a value from the host."""

    def __init__(self, reason, detail=""):
        super().__init__(reason)
        self.reason = reason
        self.detail = detail


def settings(data):
    """The SELINUX and SELINUXTYPE values a configuration names, None for each it does not."""
    found = {"SELINUX": None, "SELINUXTYPE": None}
    for line in (data or b"").decode("utf-8", "replace").splitlines():
        key, equals, value = line.strip().partition("=")
        if equals and key.strip() in found:
            found[key.strip()] = value.strip()
    return found["SELINUX"], found["SELINUXTYPE"]


def rewritten(data, mode="enforcing"):
    """The configuration with SELINUX set to mode and SELINUXTYPE=targeted; every other line stays as it is."""
    wanted = {"SELINUX": b"SELINUX=" + mode.encode("ascii") + b"\n", "SELINUXTYPE": b"SELINUXTYPE=targeted\n"}
    lines, written = [], set()
    for line in (data or b"").splitlines(keepends=True):
        key, equals = line.decode("utf-8", "replace").strip().partition("=")[:2]
        key = key.strip()
        if equals and key in wanted:
            if key not in written:
                lines.append(wanted[key])
                written.add(key)
            continue
        lines.append(line if line.endswith(b"\n") else line + b"\n")
    for key in ("SELINUX", "SELINUXTYPE"):
        if key not in written:
            lines.append(wanted[key])
    return b"".join(lines)


def disabling(arguments):
    """The kernel arguments that disable SELinux or its enforcement."""
    return sorted({argument for argument in arguments if argument.partition("=")[0] in DISABLING and argument.partition("=")[2] == "0"})


def kernel_cmdline_disabling(data):
    """The disabling arguments /etc/kernel/cmdline, which kernel-install gives each newly installed kernel, names."""
    return disabling((data or b"").decode("utf-8", "replace").split())


def kernel_cmdline_cleared(data):
    lines = (data or b"").decode("utf-8", "replace").splitlines()
    kept = [" ".join(word for word in line.split() if word not in disabling(line.split())) for line in lines]
    return ("\n".join(kept) + "\n").encode("utf-8")


def grub_disabling(data):
    """The disabling arguments the GRUB_CMDLINE_LINUX lines of /etc/default/grub name for a regenerated boot configuration."""
    found = []
    for line in (data or b"").splitlines():
        if GRUB_CMDLINE.match(line):
            found.extend(match.decode("ascii") for match in GRUB_DISABLING.findall(line))
    return disabling(found)


def grub_cleared(data):
    lines = []
    for line in (data or b"").splitlines(keepends=True):
        if GRUB_CMDLINE.match(line):
            line = GRUB_DISABLING.sub(b"", line)
            line = re.sub(rb"(?<=[\"'=]) +| +(?=[\"'])|(?<= ) +", b"", line)
        lines.append(line)
    return b"".join(lines)


def prior_of(record):
    """The state a record keeps of the host before Bootwright changed it, as the controller-side evidence keeps it."""
    mode = settings(record["file"])[0]
    return {"mode": mode if mode in MODES else None, "policy": record["policy"], "runtime": record["runtime"],
            "kernelArguments": list(record["kernelArguments"])}


KEPT_FILES = ((KERNEL_CMDLINE, kernel_cmdline_disabling, kernel_cmdline_cleared), (DEFAULT_GRUB, grub_disabling, grub_cleared))


class Host:
    """One host's SELinux files and commands; every dependency is injectable."""

    def __init__(self, run=None, root="/", owner=0):
        self.run = run if run is not None else self.bounded
        self.root = root
        self.owner = owner
        self.record = self.path(RECORD_DIRECTORY, RECORD_NAME)

    def path(self, *parts):
        return os.path.join(self.root, *(part.lstrip("/") for part in parts))

    @staticmethod
    def bounded(argv, timeout):
        """The exit code and standard output of one command, or None when it could not start or outran its time."""
        try:
            result = bounded_process.run(argv, timeout=timeout, limit=MAX_OUTPUT, environment=dict(ENVIRONMENT), cwd="/")
        except bounded_process.Failure:
            return None
        return result.code, result.stdout.decode("utf-8", "replace")

    def succeed(self, argv, detail):
        answer = self.run(argv, COMMAND_TIMEOUT)
        if answer is None or answer[0] != 0:
            raise Refused("selinux-unavailable", detail)
        return answer[1]

    def small(self, path, limit=4096):
        try:
            with open(self.path(path), "rb") as stream:
                return stream.read(limit)
        except FileNotFoundError:
            return None
        except OSError as failure:
            raise Refused("selinux-unavailable", "read") from failure

    def runtime(self):
        value = self.small(ENFORCE)
        if value is None:
            return "disabled"
        value = value.strip()
        if value not in (b"0", b"1"):
            raise Refused("selinux-unavailable", "read")
        return "enforcing" if value == b"1" else "permissive"

    def loaded_policy(self):
        """The policy the running kernel loaded, as sestatus reports it; None while SELinux is disabled."""
        if self.runtime() == "disabled":
            return None
        for line in self.succeed([SESTATUS], "policy").splitlines():
            key, colon, value = line.partition(":")
            if colon and key.strip() == "Loaded policy name" and POLICY.fullmatch(value.strip()):
                return value.strip()
        raise Refused("selinux-unavailable", "policy")

    def boot(self):
        value = (self.small(BOOT_ID) or b"").decode("ascii", "replace").strip()
        if not BOOT.fullmatch(value):
            raise Refused("selinux-unavailable", "read")
        return value

    def booted_disabling(self):
        return disabling((self.small(CMDLINE) or b"").decode("utf-8", "replace").split())

    def entry_disabling(self):
        """The disabling arguments of every boot entry grubby lists, the rescue entry included."""
        arguments = []
        for line in self.succeed([GRUBBY, "--info=ALL"], "kernel").splitlines():
            key, value = line.partition("=")[::2]
            if key.strip() == "args":
                arguments.extend(value.strip().strip('"').split())
        return disabling(arguments)

    def persistent_disabling(self):
        """The disabling arguments the boot entries, or the files a later kernel or boot configuration takes its arguments from, keep."""
        found = set(self.entry_disabling())
        for path, read, unused in KEPT_FILES:
            found.update(read(self.read_file(path, "kernel")["data"]))
        return sorted(found)

    def targeted_installed(self):
        store = self.path(POLICY_STORE)
        try:
            return os.path.isdir(store) and not os.path.islink(store) and any(name.startswith("policy.") for name in os.listdir(store))
        except OSError as failure:
            raise Refused("selinux-unavailable", "read") from failure

    def relabel_pending(self):
        return os.path.lexists(self.path(AUTORELABEL))

    def read_file(self, path, detail="config"):
        """The file's bytes, mode, owner, group and SELinux label; a link, other file or one too large refuses."""
        refusal = "selinux-config" if path == CONFIG else "selinux-unavailable"
        try:
            descriptor = os.open(self.path(path), os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        except FileNotFoundError:
            return {"data": None, "mode": DEFAULT_MODE, "uid": self.owner, "gid": self.owner, "label": None}
        except OSError as failure:
            raise Refused(refusal if os.path.islink(self.path(path)) else "selinux-unavailable", detail) from failure
        try:
            status = os.fstat(descriptor)
            if not stat.S_ISREG(status.st_mode) or status.st_size > MAX_CONFIG:
                raise Refused(refusal, detail)
            data = os.read(descriptor, MAX_CONFIG + 1)
            if len(data) > MAX_CONFIG:
                raise Refused(refusal, detail)
            try:
                label = os.getxattr(descriptor, "security.selinux")
            except OSError:
                label = None
        except OSError as failure:
            raise Refused("selinux-unavailable", detail) from failure
        finally:
            os.close(descriptor)
        return {"data": data, "mode": stat.S_IMODE(status.st_mode), "uid": status.st_uid, "gid": status.st_gid, "label": label}

    def read_config(self):
        return self.read_file(CONFIG)

    def write_file(self, path, data, current):
        try:
            atomic_publish.publish(os.path.dirname(self.path(path)), os.path.basename(path), data, current["mode"],
                                   prefix=".host-selinux-", owner=(current["uid"], current["gid"]), label=current["label"])
        except (OSError, ValueError) as failure:
            raise Refused("selinux-unavailable", "config" if path == CONFIG else "kernel") from failure

    def read_record(self):
        """The record of the state before an unfinished apply, None when there is none; an unreadable one refuses."""
        unreadable = Refused("selinux-unavailable", "record")
        try:
            descriptor = os.open(self.record, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        except FileNotFoundError:
            return None
        except OSError:
            raise unreadable from None
        try:
            status = os.fstat(descriptor)
            if not stat.S_ISREG(status.st_mode) or status.st_uid != self.owner or status.st_mode & 0o077 or status.st_size > MAX_RECORD:
                raise unreadable
            data = os.read(descriptor, MAX_RECORD + 1)
        except OSError:
            raise unreadable from None
        finally:
            os.close(descriptor)
        try:
            value = json.loads(data.decode("utf-8")) if len(data) <= MAX_RECORD else None
        except (ValueError, UnicodeError):
            raise unreadable from None
        return checked(value, unreadable)

    def publish_record(self, value):
        """Publish one record atomically and durably as root-only canonical JSON."""
        stored = dict(value, file=None if value["file"] is None else base64.b64encode(value["file"]).decode("ascii"))
        try:
            directory = os.path.dirname(self.record)
            os.makedirs(directory, 0o700, exist_ok=True)
            atomic_publish.publish(directory, RECORD_NAME, canonical(stored), 0o600, prefix=".host-selinux-")
        except (OSError, ValueError) as failure:
            raise Refused("selinux-unavailable", "record") from failure
        return checked(json.loads(canonical(stored).decode("utf-8")), Refused("selinux-unavailable", "record"))

    def write_record(self, current, runtime, boot, arguments, digest):
        """Record the prior state before any change, and whether a relabel is owed: SELinux was disabled or loaded another policy."""
        policy = self.loaded_policy() if runtime != "disabled" else settings(current["data"])[1]
        policy = policy if policy and POLICY.fullmatch(policy) else None
        return self.publish_record({
            "request": digest, "file": current["data"], "mode": current["mode"], "uid": current["uid"], "gid": current["gid"],
            "label": None if current["label"] is None else current["label"].rstrip(b"\0").decode("utf-8", "replace"),
            "runtime": runtime, "policy": policy, "boot": boot, "kernelArguments": arguments,
            "relabel": "owed" if runtime == "disabled" or policy != TARGETED else "none", "relabelBoot": None,
        })

    def update_record(self, record, **changes):
        return self.publish_record(dict(record, **changes))

    def remove_record(self):
        try:
            os.unlink(self.record)
            descriptor = os.open(os.path.dirname(self.record), os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
            try:
                os.fsync(descriptor)
            finally:
                os.close(descriptor)
        except OSError as failure:
            raise Refused("selinux-unavailable", "record") from failure

    def unproved(self):
        """The first part of the enforcing targeted state the host does not hold, or None; every part is read, so an unanswered read refuses."""
        mode, policy = settings(self.read_config()["data"])
        checks = (("runtime", self.runtime() == "enforcing"), ("config", mode == "enforcing" and policy == TARGETED),
                  ("policy", self.loaded_policy() == TARGETED and self.targeted_installed()),
                  ("kernel", not self.booted_disabling() and not self.persistent_disabling()))
        return next((name for name, holds in checks if not holds), None)

    def observe(self):
        """What the host holds; a read the host did not answer is `unknown`, never no effect."""
        try:
            outstanding = self.read_record() is not None
            missing = self.unproved()
        except Refused:
            return {"changed": False, "rebooted": False, "state": "unknown", "postcondition": False}
        holds = missing is None and not outstanding
        state = "complete" if holds else "partial" if outstanding else "absent"
        return {"changed": False, "rebooted": False, "state": state, "postcondition": holds}

    def relabel(self, record, boot):
        """Settle the record's relabel: True while one is owed. A relabel scheduled in an earlier boot is done once no /.autorelabel
        remains and this boot loaded targeted, the policy the configuration named when it was scheduled; otherwise it is owed again.
        An owed relabel first sets permissive targeted and clears the disabling arguments, so the relabel boot labels for targeted
        and a kill before the record names it scheduled costs one more relabel; fixfiles then schedules it in this boot."""
        if record["relabel"] in ("none", "done"):
            if self.loaded_policy() == TARGETED:
                return record, False
            record = self.update_record(record, relabel="owed", relabelBoot=None)
        pending = self.relabel_pending()
        if record["relabel"] == "scheduled" and record["relabelBoot"] != boot and not pending:
            if self.loaded_policy() == TARGETED:
                return self.update_record(record, relabel="done"), False
            record = self.update_record(record, relabel="owed", relabelBoot=None)
        self.configure("permissive")
        if not pending:
            self.succeed([FIXFILES, "-F", "onboot"], "relabel")
            if not self.relabel_pending():
                raise Refused("selinux-unavailable", "relabel")
        if record["relabel"] != "scheduled" or record["relabelBoot"] != boot:
            record = self.update_record(record, relabel="scheduled", relabelBoot=boot)
        return record, True

    def clear_kernel_arguments(self):
        """grubby removes the arguments from every boot entry, the rescue entry included; a file a later kernel or a regenerated boot
        configuration still takes them from is corrected in place, keeping its mode, owner and label."""
        if self.entry_disabling():
            self.succeed([GRUBBY, "--update-kernel=ALL", "--remove-args=" + " ".join(DISABLING)], "kernel")
        for path, read, cleared in KEPT_FILES:
            current = self.read_file(path, "kernel")
            if read(current["data"]):
                self.write_file(path, cleared(current["data"]), current)

    def configure(self, mode):
        """Name mode and the targeted policy in the configuration, then clear the disabling kernel arguments."""
        current = self.read_config()
        wanted = rewritten(current["data"], mode)
        if wanted != (current["data"] or b""):
            self.write_file(CONFIG, wanted, current)
        self.clear_kernel_arguments()

    def converge(self, digest, after_reboot):
        if not self.targeted_installed():
            raise Refused("selinux-policy")
        record, boot = self.read_record(), self.boot()
        if record is None:
            if after_reboot:
                raise Refused("selinux-unproved", "reboot")
            if self.unproved() is None:
                prior = {"mode": "enforcing", "policy": TARGETED, "runtime": "enforcing", "kernelArguments": []}
                return {"changed": False, "rebooted": False, "state": "complete", "postcondition": True, "prior": prior}
            record = self.write_record(self.read_config(), self.runtime(), boot, self.persistent_disabling(), digest)
        if after_reboot and boot == record["boot"]:
            raise Refused("selinux-unproved", "reboot")
        record, relabelling = self.relabel(record, boot)
        if not relabelling:
            self.configure("enforcing")
        if relabelling or self.booted_disabling() or self.runtime() == "disabled":
            if after_reboot:
                raise Refused("selinux-unproved", "relabel" if relabelling else "kernel" if self.booted_disabling() else "runtime")
            return {"changed": True, "rebooted": False, "state": "reboot", "postcondition": False}
        if self.runtime() == "permissive":
            self.succeed([SETENFORCE, "1"], "enforce")
        return self.prove(record, rebooted=after_reboot)

    def apply(self, digest):
        return self.converge(digest, after_reboot=False)

    def complete(self):
        return self.converge(None, after_reboot=True)

    def prove(self, record, rebooted):
        if record is not None and record["relabel"] not in ("none", "done"):
            raise Refused("selinux-unproved", "relabel")
        missing = self.unproved()
        if missing is not None:
            raise Refused("selinux-unproved", missing)
        if record is not None:
            self.remove_record()
        return {"changed": True, "rebooted": rebooted, "state": "complete", "postcondition": True, "prior": prior_of(record)}


def checked(value, unreadable):
    if not isinstance(value, dict) or set(value) != RECORD_KEYS or not isinstance(value["request"], str) or not DIGEST.fullmatch(value["request"]):
        raise unreadable
    for key in ("mode", "uid", "gid"):
        if type(value[key]) is not int or value[key] < 0 or key == "mode" and value[key] > 0o7777:  # pylint: disable=unidiomatic-typecheck
            raise unreadable
    arguments = value["kernelArguments"]
    if value["runtime"] not in RUNTIMES or not isinstance(value["boot"], str) or not BOOT.fullmatch(value["boot"]):
        raise unreadable
    if value["relabel"] not in RELABELS or (value["relabelBoot"] is None) != (value["relabel"] in ("none", "owed")):
        raise unreadable
    if value["relabelBoot"] is not None and (not isinstance(value["relabelBoot"], str) or not BOOT.fullmatch(value["relabelBoot"])):
        raise unreadable
    if not isinstance(arguments, list) or not all(isinstance(item, str) and KERNEL_ARGUMENT.fullmatch(item) for item in arguments):
        raise unreadable
    if value["policy"] is not None and (not isinstance(value["policy"], str) or not POLICY.fullmatch(value["policy"])):
        raise unreadable
    data, label = value["file"], value["label"]
    if data is not None:
        try:
            data = base64.b64decode(data, validate=True) if isinstance(data, str) else None
        except (binascii.Error, ValueError):
            data = None
        if data is None or len(data) > MAX_CONFIG:
            raise unreadable
    if label is not None and (not isinstance(label, str) or not label or len(label) > 4096 or "\0" in label):
        raise unreadable
    return dict(value, file=data)


def execute(operation, digest, host=None):
    if operation not in OPERATIONS or not isinstance(digest, str) or not DIGEST.fullmatch(digest) or os.geteuid() != 0:
        raise Refused("selinux-unavailable", "authority")
    host = host if host is not None else Host()
    if operation == "observe":
        return host.observe()
    return host.apply(digest) if operation == "apply" else host.complete()
