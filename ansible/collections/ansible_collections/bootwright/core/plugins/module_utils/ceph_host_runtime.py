"""Per-host Ceph preparation from the exact frozen image, without any session.

The ordinary native worker ships this module. Each phase is journaled under
root-owned markers scoped by the original apply's owner, the cluster FSID and
the host, so an interrupted call resumes from what it proved. Facts come from
the pulled image's own contained processes, never from an operator report.
The registry credential stays in the invocation-local broker. Podman receives
an empty authfile; secrets never enter argv, logs, journals or evidence.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import base64
import concurrent.futures
import contextlib
import functools
import hashlib
import inspect
import json
import os
from pathlib import Path
import re
import shutil
import signal
import stat
import tempfile
import threading
import time
import uuid

from ansible_collections.bootwright.core.plugins.module_utils.ceph_native import journal_key
from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_host_device_probe, ceph_host_image_probe, ceph_host_label_probe, ceph_host_route_probe as probe, ceph_native,
    ceph_native_observe as observe, ceph_tunnel, ceph_tunnel_custody as custody, ceph_pull_broker,
    file_identity, firewalld_owned, native_diagnostics, physical_erase_worker, physical_machine_identity, private_files, registry_auth,
)

ROOT = "/var/lib/bootwright/ceph-host"
PACKAGE_ROOT = "/var/lib/bootwright/ceph-packages"
VERSION = "ceph-host-v1"
PROFILE_VERSION = "ceph-runtime-profile-v1"
PROFILE_FIELDS = frozenset(("version", "scope", "image", "host", "imageID", "uid", "gid", "policy", "sshAlgorithms", "label", "cephadmSHA256",
                            "artifacts"))
ROUTE_VERSION = "ceph-host-route-v1"
DEVICES_VERSION = "ceph-device-identities-v1"
BINDING_VERSION = "ceph-physical-device-binding-v1"
EVIDENCE_VERSION = "ceph-host-evidence-v1"
PROFILE = "runtime-profile.json"
PAYLOAD = "cephadm-payload"
ROUTE = "route.json"
DEVICES = "device-identities.json"
BINDING = "physical-device-binding.json"
SHARED_LABEL = "system_u:object_r:container_file_t:s0"
SENTINEL = b"bootwright-contained-public-label-probe-v1\n"
# Podman adds HOSTNAME to a started container's environment unless one is set, so the probe pins both.
PROBE_HOSTNAME = "bootwright-probe"
PROBE_ENV = frozenset(("HOME=/tmp", "PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "HOSTNAME=" + PROBE_HOSTNAME))
# The read-only relabelled bind the probe requests, plus the defaults podman records beside it.
BIND_OPTIONS = frozenset(("ro", "z", "rprivate", "nosuid", "nodev", "rbind"))
IMAGE = re.compile(r"[a-zA-Z0-9][a-zA-Z0-9./:_-]+@sha256:[0-9a-f]{64}\Z")
IDENTIFIER = re.compile(r"[0-9a-f]{64}\Z")
DEVICE_ID = re.compile(r"[A-Za-z0-9_.:+/-]{1,512}\Z")
# A physical OSD path of this form names the disk its Machine declares by serial number; it is resolved here and
# never reaches a native tool, which receives the stable by-id alias the binding records instead.
SERIAL_PREFIX = "/dev/disk/by-serial/"
SERIAL = re.compile(r"[A-Za-z0-9._:+-]{1,128}\Z")
ALIAS = re.compile(r"/dev/disk/by-id/[A-Za-z0-9_.:+-]{1,200}\Z")
OBSERVED_WWN = re.compile(r"[A-Za-z0-9._:-]{1,256}\Z")
KERNEL_DISK = re.compile(r"/dev/(?:sd[a-z]+|nvme[0-9]+n[0-9]+)\Z")
MAX_BLOCK_ENTRIES = 4096
# The physical erase worker's own sysfs serial resolution, under this host's refusal names.
SERIAL_REFUSALS = {"disk-serial-absent": "device-serial-absent", "disk-serial-ambiguous": "device-serial-ambiguous",
                   "whole-block-device": "device-serial-mismatch"}
MAX_PAYLOAD = 8 << 20
MAX_PROBE = 4 << 20
ENCODED_PAYLOAD_LIMIT = (MAX_PAYLOAD + 2) // 3 * 4
MAX_PROBE_POLICY = 64 << 10
# JSON escapes a policy byte as up to six bytes. The other members and six
# artifact rows fit within a fixed envelope.
PROFILE_PROBE_LIMIT = ENCODED_PAYLOAD_LIMIT + 6 * MAX_PROBE_POLICY + 4096
PULL_ATTEMPTS = 3
PULL_SECONDS = 1200
PULL_MINIMUM = 60
PULL_RESERVE = 120
PULL_PAUSE = 15
PULL_CONCURRENCY = 3
# How long a batch interrupted in this thread waits for its pulls to stop: a broker's exit (1 s for its listener and 31 s
# for its connections), each process and pause ending within a second of the cancellation. The images launcher's
# signal comes CANCEL_RESERVE (ceph_host_worker) before its supervisor's deadline to leave this wait its time.
PULL_CANCEL_SECONDS = 1 + 31 + 3
PHASES = frozenset(("images", "profile", "route", "device_identity", "host_devices", "host_observe", "fips_observe",
                    "host_release", "host_release_observe", "listener_narrow", "listener_observe", "listener_widen"))
# The listener narrowing phases (CEPH-101) read the frozen narrowing from the envelope; each firewalld call has its own bound.
LISTENER_PHASES = frozenset(("listener_narrow", "listener_observe", "listener_widen"))
LISTENER_SECONDS = 30
LISTENER_OUTPUT = 1 << 20
MAX_NARROWINGS = 2
ARTIFACTS = ("/usr/sbin/cephadm", "/usr/share/ceph/mgr/cephadm/ssh.py", "/usr/share/ceph/mgr/cephadm/module.py",
             "/usr/share/ceph/mgr/cephadm/serve.py", "/usr/bin/ceph", "/usr/bin/ceph-authtool")
SOURCE_PATHS = ARTIFACTS[1:4]

EXPECTED_CASES = {
    "correctKey": (1, 1, 1, 1, 1, 0), "wrongKey": (1, 0, 0, 0, 0, 0),
    "unknownTarget": (0, 0, 0, 0, 0, 0), "unavailableProxy": (0, 0, 0, 0, 0, 0),
    "missingNativeConfig": (0, 0, 0, 0, 0, 0),
}
UDEV_FIELDS = frozenset(("ID_VENDOR", "ID_MODEL", "ID_MODEL_ENC", "ID_SERIAL_SHORT", "ID_SCSI_SERIAL", "ID_SERIAL", "ID_WWN", "ID_WWN_WITH_EXTENSION"))
Refusal = ceph_native.Refusal


def require(condition, reason="image-profile"):
    ceph_native.require(condition, reason)


def canonical(value):
    return ceph_native.canonical(value)


def identity(info):
    return tuple(getattr(info, key) for key in ("st_dev", "st_ino", "st_uid", "st_gid", "st_mode", "st_nlink", "st_size", "st_mtime_ns", "st_ctime_ns"))


def module_source(module):
    value = getattr(module, "_BOOTWRIGHT_SOURCE", None)
    return value if isinstance(value, str) else inspect.getsource(module)


def scope(request, host):
    return {"version": VERSION, "host": host, "cluster": ceph_native.marker_identity(request)}


@contextlib.contextmanager
def journal(request, host, *, create=False, root=None, markers=None):
    """The host block's own durable markers, never the cluster block's."""
    durable = markers or ceph_native.Markers(request, root=root or ROOT, owner_record=ceph_native.HOST_OWNER_RECORD)
    if create:
        durable.create()
    require(durable.owned(), "ownership")
    held = contextlib.nullcontext(True) if markers is not None else observe.fixed_directory(durable.path)
    # The wrapped context closes its descriptors on any exit; the proof after the yield is deliberately success-only.
    # pylint: disable-next=contextmanager-generator-missing-cleanup
    with held as directory:
        require(directory is not None, "ownership")
        record = durable.read("scope.json")
        expected = scope(request, host)
        require(record is None and create or canonical(record) == canonical(expected), "ownership")
        if record is None:
            durable.write("scope.json", expected)
        yield durable


def prepared(request, host, root=None, markers=None):
    """A read-only probe: None when this host was never prepared for the cluster."""
    durable = markers or ceph_native.Markers(request, root=root or ROOT, owner_record=ceph_native.HOST_OWNER_RECORD)
    if not durable.owned():
        return None
    record = durable.read("scope.json")
    require(canonical(record) == canonical(scope(request, host)), "ownership")
    return durable


@contextlib.contextmanager
def owned_scratch(parent, prefix):
    """A failed consumer keeps its private directory under the owned markers."""
    path = tempfile.mkdtemp(prefix=prefix, dir=parent)
    before = os.stat(path, follow_symlinks=False)
    yield path
    after = os.stat(path, follow_symlinks=False)
    require(stat.S_ISDIR(after.st_mode) and (after.st_dev, after.st_ino, after.st_uid, after.st_gid, after.st_mode) ==
            (before.st_dev, before.st_ino, before.st_uid, before.st_gid, before.st_mode))
    shutil.rmtree(path)


def discard_residue(parent, prefix, *, retained=(), reserved=()):
    """Keep proved records and remove killed-pull scratch, refusing unproved reserved names."""
    directory = os.open(parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        names = os.listdir(directory)
        require(all(not name.startswith(reserved) or name in retained for name in names), "ownership")
        for name in names:
            if name.startswith(prefix) and name not in retained:
                info = os.stat(name, dir_fd=directory, follow_symlinks=False)
                require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.geteuid(), "ownership")
                shutil.rmtree(os.path.join(parent, name))
    finally:
        os.close(directory)


@contextlib.contextmanager
def authfile(directory):
    """Override native ambient authentication with a proved empty authfile."""
    try:
        # The wrapped context removes the file on any exit; the proof after the yield is deliberately success-only.
        # pylint: disable-next=contextmanager-generator-missing-cleanup
        with registry_auth.lent(os.path.join(directory, "auth.json"), {"auths": {}}) as path:
            yield path
    except registry_auth.Refused:
        raise ceph_native.Refusal("material") from None


def signature_policy(image):
    """Accept only the frozen repository; every other reference is rejected."""
    return canonical({"default": [{"type": "reject"}], "transports": {"docker": {image.split("@", 1)[0]: [{"type": "insecureAcceptAnything"}]}}})


@contextlib.contextmanager
def empty_mounts(directory):
    """Prevent Podman from copying ambient host subscription credentials."""
    path = os.path.join(directory, "mounts.conf")
    fd = os.open(path, os.O_RDONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o400)
    try:
        original = os.fstat(fd)
        fields = ("st_dev", "st_ino", "st_uid", "st_gid", "st_mode", "st_nlink", "st_size", "st_mtime_ns", "st_ctime_ns")
        expected = tuple(getattr(original, field) for field in fields)
        require(stat.S_ISREG(original.st_mode) and original.st_uid == os.geteuid() and
                stat.S_IMODE(original.st_mode) == 0o400 and original.st_nlink == 1 and original.st_size == 0)

        def prove():
            require(all(tuple(getattr(info, field) for field in fields) == expected
                        for info in (os.fstat(fd), os.stat(path, follow_symlinks=False))))

        prove()
        yield path, prove
        prove()
    finally:
        os.close(fd)


def crypto_policy(value):
    require(isinstance(value, str) and value.isascii() and len(value) <= MAX_PROBE_POLICY)
    try:
        policy = ceph_tunnel.crypto_policy(value)
    except Exception:
        raise Refusal("image-profile") from None
    require(isinstance(policy, str) and bool(policy))
    return policy


def ssh_algorithms(value):
    """The image AsyncSSH's algorithm names per native directive, as the contained probe reported them."""
    try:
        return ceph_tunnel.supported_algorithms(value)
    except Exception:
        raise Refusal("image-profile") from None


def dropped_algorithms(profile):
    """The manager policy's names that cephadm's configuration leaves out, because the image's AsyncSSH lacks them (CEPH-91)."""
    if profile["sshAlgorithms"] is None:
        return {}
    try:
        return ceph_tunnel.native_directives(profile["policy"], profile["sshAlgorithms"])[1]
    except ceph_tunnel.TunnelRefusal:
        return {}


def oversized_payload(size):
    return ceph_native.NativeFailure("cephadm-payload-size", "/usr/sbin/cephadm",
                                     "measured %d bytes, exceeding the %d-byte payload bound" % (size, MAX_PAYLOAD))


def decode_payload(encoded):
    require(isinstance(encoded, str) and 0 < len(encoded) <= ENCODED_PAYLOAD_LIMIT)
    try:
        data = base64.b64decode(encoded, validate=True)
    except (ValueError, TypeError):
        raise Refusal("image-profile") from None
    require(0 < len(data) <= MAX_PAYLOAD and base64.b64encode(data).decode() == encoded)
    return data


def validate_probe(value, user):
    require(isinstance(value, dict) and set(value) == {"version", "uid", "gid", "cephUID", "cephGID", "machine", "artifacts", "cephadm", "cryptoPolicy",
                                                       "sshAlgorithms"})
    ssh_algorithms(value["sshAlgorithms"])
    require(value["version"] == "ceph-host-image-v1" and value["machine"] == "x86_64")
    require(type(value["cephUID"]) is int and type(value["cephGID"]) is int and 0 < value["cephUID"] == value["cephGID"] < 65536)
    require(type(value["uid"]) is int and type(value["gid"]) is int and (value["uid"], value["gid"]) == tuple(user))
    require(isinstance(value["artifacts"], dict) and set(value["artifacts"]) == set(ARTIFACTS))
    for path, artifact in value["artifacts"].items():
        require(isinstance(artifact, dict) and set(artifact) == {"sha256", "bytes", "mode", "uid", "gid"})
        require(all(type(artifact[key]) is int for key in ("bytes", "mode", "uid", "gid")))
        require(0 < artifact["bytes"] < 1 << 63 and artifact["uid"] == artifact["gid"] == 0)
        require(artifact["mode"] in (0o644, 0o755))
        if artifact["bytes"] <= ceph_host_image_probe.MAX_ARTIFACT:
            require(ceph_native.digest(artifact["sha256"]))
        else:
            require(path == "/usr/sbin/cephadm" and artifact["sha256"] == "")
    artifact = value["artifacts"]["/usr/sbin/cephadm"]
    require(artifact["mode"] == 0o755)
    if artifact["bytes"] > MAX_PAYLOAD:
        require(value["cephadm"] == "")
        raise oversized_payload(artifact["bytes"])
    payload = decode_payload(value["cephadm"])
    require(artifact["sha256"] == hashlib.sha256(payload).hexdigest() and artifact["bytes"] == len(payload))
    crypto_policy(value["cryptoPolicy"])
    return value


def inspect_image(image, command, reason="image-platform"):
    """A pull counts only once the exact digest and linux/amd64 are proved."""
    require(isinstance(image, str) and IMAGE.fullmatch(image) is not None and not image.endswith("0" * 64), reason)
    output = command(["/usr/bin/podman", "image", "inspect", image], 30, 256 << 10)
    try:
        value = json.loads(output, object_pairs_hook=ceph_native.unique_object)
    except (ValueError, TypeError, UnicodeError):
        raise Refusal(reason) from None
    require(isinstance(value, list) and len(value) == 1 and isinstance(value[0], dict), reason)
    item = value[0]
    require(item.get("Os") == "linux" and item.get("Architecture") == "amd64", reason)
    require(isinstance(item.get("Id"), str) and IDENTIFIER.fullmatch(item["Id"]) is not None, reason)
    require(isinstance(item.get("RepoDigests"), list) and image in item["RepoDigests"], reason)
    require(type(item.get("Size")) is int and 0 < item["Size"] <= 16 << 30, reason)
    return {"id": item["Id"], "size": item["Size"]}


def confinement(value, seconds):
    """Prove the probe's private namespaces and resource limits as created."""
    host, config = value.get("HostConfig"), value.get("Config")
    require(isinstance(host, dict) and isinstance(config, dict))
    require(config.get("OpenStdin") is False and config.get("Tty") is False)
    require(type(config.get("Timeout")) is int and config["Timeout"] == seconds)
    require(type(config.get("StopTimeout")) is int and config["StopTimeout"] == 1)
    require("EffectiveCaps" in value and "BoundingCaps" in value and value["EffectiveCaps"] in (None, []) and value["BoundingCaps"] in (None, []))
    require(isinstance(host.get("CapDrop"), list) and len(host["CapDrop"]) <= 64 and len(set(host["CapDrop"])) == len(host["CapDrop"]))
    require(all(isinstance(cap, str) and (cap == "ALL" or re.fullmatch(r"CAP_[A-Z0-9_]+", cap)) for cap in host["CapDrop"]))
    require(all(host.get(field) == "private" for field in ("PidMode", "IpcMode", "UTSMode")))
    cgroups = [host[field] for field in ("CgroupMode", "CgroupnsMode") if field in host]
    require(bool(cgroups) and all(mode == "private" for mode in cgroups))
    require(all(type(host.get(field)) is int and host[field] == expected for field, expected in
                (("Memory", 512 << 20), ("MemorySwap", 512 << 20), ("PidsLimit", 64), ("CpuPeriod", 100000), ("CpuQuota", 100000))))
    require(host.get("Devices") == [] and not host.get("VolumesFrom") and not host.get("GroupAdd") and not host.get("PortBindings"))
    tmpfs = host.get("Tmpfs")
    require(isinstance(tmpfs, dict) and set(tmpfs) == {"/tmp"} and isinstance(tmpfs["/tmp"], str) and len(tmpfs["/tmp"]) <= 1024)
    options = tmpfs["/tmp"].split(",")
    require(len(options) == len(set(options)))
    options = set(options)
    require(options <= {"rw", "noexec", "nosuid", "nodev", "size=16m", "size=16777216", "mode=1777", "mode=01777", "rprivate", "tmpcopyup"})
    require({"rw", "noexec", "nosuid", "nodev"} <= options)
    require(len(options & {"size=16m", "size=16777216"}) == len(options & {"mode=1777", "mode=01777"}) == 1)


def contained_argv(label, mounts_file, hooks, image_id, user, script, arguments=(), *, mounts=(), sysctls=()):
    """No network, no credential mounts, a closed environment, a read-only root, no capabilities, bounded resources."""
    argv = ["/usr/bin/podman", "create", "--pull=never", "--label", label, "--default-mounts-file=" + mounts_file,
            "--hooks-dir=" + hooks, "--network=none", "--read-only", "--cap-drop=all",
            "--read-only-tmpfs=false", "--health-cmd=none", "--image-volume=ignore", "--unsetenv-all",
            "--log-driver=none", "--restart=no", "--uts=private", "--hostname=" + PROBE_HOSTNAME, "--cgroupns=private",
            "--security-opt=no-new-privileges", "--pids-limit=64", "--memory=512m", "--memory-swap=512m",
            "--cpus=1", "--ipc=private", "--pid=private", "--user=" + str(user[0]) + ":" + str(user[1]),
            "--timeout=60", "--stop-timeout=1", "--workdir=/tmp",
            "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=16m,mode=1777"]
    argv += ["--env=" + value for value in sorted(PROBE_ENV)]
    argv += ["--sysctl=" + key + "=" + value for key, value in sysctls]
    argv += ["--volume=" + source + ":" + target + ":ro,z" for source, target in mounts]
    return argv + ["--entrypoint=/usr/bin/python3", image_id, "-I", "-B", "-c", script, *arguments]


def pull_thread_ready(ready, mask):
    """Workers inherit the registration mask, then restore their original signal state before any pull."""
    while not ready.wait(0.1):
        pass
    signal.pthread_sigmask(signal.SIG_SETMASK, mask)


@contextlib.contextmanager
def pull_registration(ready, mask):
    """Defer the deadline until every thread and future is registered, restoring the caller even on interruption."""
    try:
        signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGALRM})
        yield
    finally:
        try:
            ready.set()
        finally:
            signal.pthread_sigmask(signal.SIG_SETMASK, mask)


class HostRuntime:
    """One host's preparation; the controller supplies only fixed phases."""

    def __init__(self, request, host, command=None, *, clock=time.monotonic, pause=time.sleep, markers=None, packages=None):
        self.request = ceph_native.host_scope(request)
        self.host = next((item for item in self.request["hosts"] if item["name"] == host), None)
        require(self.host is not None, "request")
        physical_hardware(self.host)
        self.run = command or ceph_native.bounded_command
        self.clock = clock
        self.pause = pause
        self.markers = markers
        self.packages = packages or ceph_native.Markers(self.request, root=PACKAGE_ROOT, owner_record=ceph_native.HOST_OWNER_RECORD)

    def command(self, argv, timeout, limit, reason="native-command", *, environment=None, secrets=(), coordinate=None, cancel=None):
        options = {"environment": environment} if environment else {}
        if cancel is not None:
            options["cancel"] = cancel
        code, output = self.run(argv, timeout=timeout, limit=limit, **options)
        if code != 0:
            raise ceph_native.NativeFailure(reason, self.request["image"] if coordinate is None else coordinate,
                                            getattr(output, "stderr", b"") or output, secrets=secrets)
        return output

    def rest(self, seconds, cancel=None):
        """Pause between attempts; a cancellation ends the default real pause at once."""
        if cancel is not None and self.pause is time.sleep:
            cancel.wait(seconds)
        else:
            self.pause(seconds)

    def journal(self, create=False):
        return journal(self.request, self.host["name"], create=create, markers=self.markers)

    def scope(self):
        return scope(self.request, self.host["name"])

    def pull(self, durable, private, deadline, *, trust=None):
        """Fill the content-addressed image cache with only the frozen digest."""
        image = self.request["image"]
        attempts = 0
        while attempts < PULL_ATTEMPTS and durable.read("pull-attempt-%d.json" % (attempts + 1)) is not None:
            record = durable.read("pull-attempt-%d.json" % (attempts + 1))
            require(canonical(record) == canonical({"scope": self.scope(), "attempt": attempts + 1}), "image-pull")
            attempts += 1
        discard_residue(durable.path, "pull-", reserved=("pull-attempt-",),
                        retained=tuple("pull-attempt-%d.json" % number for number in range(1, attempts + 1)))
        completed = durable.read("pulled.json")
        if completed is not None:
            require(attempts > 0, "image-pull")
            current = inspect_image(image, self.command)
            require(canonical(completed) == canonical({"scope": self.scope(), "imageID": current["id"]}), "image-platform")
            return False
        if attempts:
            try:
                current = inspect_image(image, self.command)
            except Refusal:
                current = None
            if current is not None:
                durable.write("pulled.json", {"scope": self.scope(), "imageID": current["id"]})
                return True
        ceph_native.registry_material(self.request, private)
        material = json.loads(private, object_pairs_hook=ceph_native.unique_object)
        secrets = (material["password"],)
        broker = None
        try:
            with owned_scratch(durable.path, "pull-") as scratch, authfile(scratch) as auth, \
                    ceph_pull_broker.Broker(scratch, self.request, private, deadline, self.command, trust=trust) as broker:
                policy = os.path.join(scratch, "policy.json")
                private_files.write(policy, signature_policy(image))
                argv = ["/usr/bin/podman", "pull", "--signature-policy", policy, "--tls-verify=true", "--authfile", auth,
                        "--cert-dir", broker.cert_directory, image]
                # Each invocation has its own budget; the retained records only show that an attempt began.
                tried = 0
                while True:
                    seconds = min(PULL_SECONDS, deadline - self.clock() - PULL_RESERVE)
                    require(seconds >= PULL_MINIMUM, "image-pull")
                    tried += 1
                    durable.write("pull-attempt-%d.json" % tried, {"scope": self.scope(), "attempt": tried})
                    try:
                        self.command(argv, seconds, 256 << 10, "image-pull", environment=broker.environment, secrets=secrets)
                        break
                    except Refusal:
                        if tried >= PULL_ATTEMPTS:
                            raise
                        self.pause(PULL_PAUSE)
        except ceph_native.NativeFailure as error:
            if broker is not None and broker.failure_cause:
                error.native_error["cause"] = native_diagnostics.redact(broker.failure_cause + "; " + error.native_error["cause"])
            raise
        current = inspect_image(image, self.command)
        durable.write("pulled.json", {"scope": self.scope(), "imageID": current["id"]})
        return True

    def pull_auxiliary(self, durable, private, deadline, names, *, trust=None):
        """Pre-pull one batch of this host's frozen auxiliary digests at once, so no native deploy pulls one.

        Each pull keeps its own broker, scratch and journal records; the first refusal in name order is raised once every
        pull of the batch has returned, so no pull outlives the call. The worker's deadline signal reaches only this
        thread, so an exception while it waits cancels every pull: each stops its process and leaves its broker before
        the exception goes on.
        """
        references = auxiliary_names(self.request, names)
        require(0 < len(references) <= PULL_CONCURRENCY, "request")
        discard_residue(durable.path, "auxiliary-scratch-")
        cancel = threading.Event()
        ready = threading.Event()
        mask = signal.pthread_sigmask(signal.SIG_BLOCK, [])
        pool = concurrent.futures.ThreadPoolExecutor(max_workers=PULL_CONCURRENCY, initializer=pull_thread_ready, initargs=(ready, mask))
        futures = []
        try:
            with pull_registration(ready, mask):
                for name, reference in references:
                    futures.append(pool.submit(self.pull_reference, durable, private, deadline, name, reference, trust=trust, cancel=cancel))
            concurrent.futures.wait(futures)
        except BaseException:
            cancel.set()
            ready.set()
            concurrent.futures.wait(futures, timeout=PULL_CANCEL_SECONDS)
            raise
        finally:
            pool.shutdown(wait=True)
        changed = False
        for future in futures:
            changed = future.result() or changed
        return changed

    def pull_reference(self, durable, private, deadline, name, reference, *, trust=None, cancel=None):
        """The frozen-image pull of one auxiliary reference, journaled under its own name with its own broker.

        A set ``cancel`` stops its running command and refuses any further one, so the broker's exit follows at once.
        """
        attempt_name, pulled_name = "auxiliary-" + name + "-attempt-%d.json", "auxiliary-" + name + "-pulled.json"
        command = functools.partial(self.command, cancel=cancel)
        inspect = functools.partial(command, coordinate=reference)
        attempts = 0
        while attempts < PULL_ATTEMPTS and durable.read(attempt_name % (attempts + 1)) is not None:
            record = durable.read(attempt_name % (attempts + 1))
            require(canonical(record) == canonical({"scope": self.scope(), "image": reference, "attempt": attempts + 1}), "image-pull")
            attempts += 1
        completed = durable.read(pulled_name)
        if completed is not None:
            require(attempts > 0, "image-pull")
            require(isinstance(completed, dict) and completed.get("image") == reference, "image-platform")
            current = inspect_image(reference, inspect)
            require(canonical(completed) == canonical({"scope": self.scope(), "image": reference, "imageID": current["id"]}), "image-platform")
            return False
        if attempts:
            try:
                current = inspect_image(reference, inspect)
            except Refusal:
                current = None
            if current is not None:
                durable.write(pulled_name, {"scope": self.scope(), "image": reference, "imageID": current["id"]})
                return True
        ceph_native.registry_material(self.request, private)
        material = json.loads(private, object_pairs_hook=ceph_native.unique_object)
        secrets = (material["password"],)
        broker = None
        try:
            with owned_scratch(durable.path, "auxiliary-scratch-") as scratch, authfile(scratch) as auth, \
                    ceph_pull_broker.Broker(scratch, self.request, private, deadline, command, image=reference,
                                            trust=trust) as broker:
                policy = os.path.join(scratch, "policy.json")
                private_files.write(policy, signature_policy(reference))
                argv = ["/usr/bin/podman", "pull", "--signature-policy", policy, "--tls-verify=true", "--authfile", auth,
                        "--cert-dir", broker.cert_directory, reference]
                # Each invocation has its own budget; the retained records only show that an attempt began.
                tried = 0
                while True:
                    seconds = min(PULL_SECONDS, deadline - self.clock() - PULL_RESERVE)
                    require(seconds >= PULL_MINIMUM and (cancel is None or not cancel.is_set()), "image-pull")
                    tried += 1
                    durable.write(attempt_name % tried, {"scope": self.scope(), "image": reference, "attempt": tried})
                    try:
                        command(argv, seconds, 256 << 10, "image-pull", environment=broker.environment, secrets=secrets, coordinate=reference)
                        break
                    except Refusal:
                        if tried >= PULL_ATTEMPTS or cancel is not None and cancel.is_set():
                            raise
                        self.rest(PULL_PAUSE, cancel)
        except ceph_native.NativeFailure as error:
            if broker is not None and broker.failure_cause:
                error.native_error["cause"] = native_diagnostics.redact(broker.failure_cause + "; " + error.native_error["cause"])
            raise
        current = inspect_image(reference, inspect)
        durable.write(pulled_name, {"scope": self.scope(), "image": reference, "imageID": current["id"]})
        return True

    def prove_container(self, identifier, image_id, label, *, user, script, arguments=(), mounts=(), sysctls=()):
        output = self.command(["/usr/bin/podman", "container", "inspect", identifier], 20, 256 << 10)
        try:
            value = json.loads(output, object_pairs_hook=ceph_native.unique_object)
        except (ValueError, TypeError, UnicodeError):
            raise Refusal("image-profile") from None
        require(isinstance(value, list) and len(value) == 1 and isinstance(value[0], dict))
        item = value[0]
        key, expected = label.split("=", 1)
        require(item.get("Id") == identifier and item.get("Image") == image_id)
        require(isinstance(item.get("Config"), dict) and isinstance(item["Config"].get("Labels"), dict))
        require(item["Config"]["Labels"].get(key) == expected)
        config, host = item["Config"], item.get("HostConfig")
        require(isinstance(host, dict))
        require(config.get("User") == str(user[0]) + ":" + str(user[1]))
        require(config.get("Entrypoint") == ["/usr/bin/python3"] and config.get("Cmd") == ["-I", "-B", "-c", script, *arguments])
        require(config.get("WorkingDir") == "/tmp" and config.get("Hostname") == PROBE_HOSTNAME)
        require(isinstance(config.get("Env"), list) and len(config["Env"]) == len(PROBE_ENV) and set(config["Env"]) == PROBE_ENV)
        require(host.get("ReadonlyRootfs") is True and host.get("Privileged") is False and not host.get("CapAdd"))
        require(host.get("NetworkMode") == "none" and host.get("SecurityOpt") == ["no-new-privileges"])
        # Podman's inspect reports no sysctls, so the created command must name exactly the requested ones.
        created = config.get("CreateCommand")
        require(isinstance(created, list) and all(isinstance(argument, str) for argument in created))
        require([argument for argument in created if argument.startswith("--sysctl")] == ["--sysctl=" + name + "=" + setting for name, setting in sysctls])
        require(host.get("Sysctls") in (None, {}, dict(sysctls)))
        observed = item.get("Mounts")
        require(isinstance(observed, list) and len(observed) == len(mounts))
        if not mounts:
            require(not host.get("Binds"))
        else:
            require(len(mounts) in (1, 2) and len(set(mounts)) == len(mounts))
            # Podman drops z from the recorded options once the start has relabelled the source.
            state = item.get("State")
            required = {"ro"} if isinstance(state, dict) and state.get("Status") in ("running", "exited", "stopped") else {"ro", "z"}
            binds = host.get("Binds")
            require(isinstance(binds, list) and len(binds) == len(mounts) and all(isinstance(bind, str) for bind in binds))
            for bind, (source, destination) in zip(sorted(binds), sorted(mounts)):
                prefix = source + ":" + destination + ":"
                require(bind.startswith(prefix))
                options = bind[len(prefix):].split(",")
                require(len(options) == len(set(options)) and required <= set(options) <= BIND_OPTIONS)
            require(all(isinstance(mount, dict) and mount.get("Type") == "bind" and mount.get("RW") is False for mount in observed))
            require(sorted((mount.get("Source"), mount.get("Destination")) for mount in observed) == sorted(mounts))
        confinement(item, 60)

    def remove_container(self, identifier, image_id, label, **proof):
        """Our own created identifier is removed and proved absent even when its proof refused; the refusal is kept."""
        require(IDENTIFIER.fullmatch(identifier) is not None)
        refused = None
        try:
            self.prove_container(identifier, image_id, label, **proof)
        except Refusal as error:
            refused = error
        self.command(["/usr/bin/podman", "container", "rm", "--force", "--time=1", identifier], 20, 4096)
        absent = self.command(["/usr/bin/podman", "container", "ls", "--all", "--no-trunc", "--filter=id=" + identifier, "--format={{.ID}}"], 20, 4096)
        require(absent == b"")
        if refused is not None:
            raise refused

    def contained(self, image_id, user, script, arguments=(), *, mounts=(), sysctls=(), proof=lambda: None, limit=MAX_PROBE):
        """Run one fixed script in the frozen image and remove its container."""
        identifier = None
        label = "bootwright.ceph.host.probe=" + uuid.uuid4().hex
        details = {"user": user, "script": script, "arguments": tuple(arguments), "mounts": tuple(mounts), "sysctls": tuple(sysctls)}
        with tempfile.TemporaryDirectory(prefix="bootwright-host-probe-") as directory, empty_mounts(directory) as (mounts_file, prove_mounts):
            Path(directory, "hooks").mkdir(mode=0o700)
            try:
                argv = contained_argv(label, mounts_file, directory + "/hooks", image_id, user, script, arguments, mounts=mounts, sysctls=sysctls)
                proof()
                prove_mounts()
                identifier = self.command(argv, 30, 1024).decode("ascii").strip()
                prove_mounts()
                require(IDENTIFIER.fullmatch(identifier) is not None)
                self.prove_container(identifier, image_id, label, **details)
                proof()
                prove_mounts()
                output = self.command(["/usr/bin/podman", "start", "--attach", identifier], 60, limit)
                prove_mounts()
                proof()
                require(0 < len(output) <= limit)
                try:
                    return json.loads(output, object_pairs_hook=ceph_native.unique_object)
                except (ValueError, TypeError, UnicodeError):
                    raise Refusal("image-profile") from None
            finally:
                if identifier is not None:
                    self.remove_container(identifier, image_id, label, **details)

    def label(self, image_id, user, parent):
        """Prove the shared read-only label through the image's own ceph account."""
        ceph_native.prove_selinux(self.host)
        with owned_scratch(parent, "label-") as scratch:
            shared = os.path.join(scratch, "shared")
            os.mkdir(shared, 0o755)
            path = os.path.join(shared, "proof")
            private_files.write(path, SENTINEL)
            os.chmod(path, 0o644)
            fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
            try:
                before = os.fstat(fd)
                observed = self.contained(image_id, user, module_source(ceph_host_label_probe), mounts=((shared, "/run/bootwright-label"),), limit=4096)
                require(isinstance(observed, dict) and set(observed) == {"read", "readOnly", "uid", "gid"})
                require(observed["read"] is True and observed["readOnly"] is True and type(observed["uid"]) is int and type(observed["gid"]) is int)
                require((observed["uid"], observed["gid"]) == tuple(user))
                fields = ("st_dev", "st_ino", "st_uid", "st_gid", "st_mode", "st_nlink", "st_size", "st_mtime_ns")
                final = os.fstat(fd)
                require(tuple(getattr(before, key) for key in fields) == tuple(getattr(final, key) for key in fields))
                require(identity(final) == identity(os.stat(path, follow_symlinks=False)))
                require(os.getxattr(fd, "security.selinux").rstrip(b"\x00") == SHARED_LABEL.encode())
                os.lseek(fd, 0, os.SEEK_SET)
                require(os.read(fd, len(SENTINEL) + 1) == SENTINEL)
                return SHARED_LABEL
            finally:
                os.close(fd)

    def facts(self, image_id):
        """Two contained probes, as root and as the image's ceph account, must agree."""
        probes = []
        for user in ((0, 0), None):
            if user is None:
                user = probes[0]["cephUID"], probes[0]["cephGID"]
            probe_result = self.contained(image_id, user, module_source(ceph_host_image_probe),
                                          arguments=(str(MAX_PAYLOAD),), limit=PROFILE_PROBE_LIMIT)
            probes.append(validate_probe(probe_result, user))
        require({key: value for key, value in probes[0].items() if key not in ("uid", "gid")} ==
                {key: value for key, value in probes[1].items() if key not in ("uid", "gid")})
        return probes[0]

    def images(self, private, pull):
        """One long pull call: the frozen Ceph digest when ``pull`` names no image, else one batch of auxiliary digests at once.

        The call's deadline is the share of the images step's budget the controller has left, never more than the launcher's.
        """
        ceph_native.prove_fips(self.request, self.host)
        require(isinstance(pull, dict) and set(pull) == {"names", "seconds", "ceiling"} and isinstance(pull["names"], list), "request")
        seconds, ceiling = pull["seconds"], pull["ceiling"]
        require(type(ceiling) is int and type(seconds) is int and 0 < seconds <= ceiling, "request")
        deadline = self.clock() + seconds
        expected = {"registryJSON"} | ({"registryCA"} if "registryTrustBundleRef" in self.request else set())
        require(isinstance(private, dict) and set(private) == expected, "material")
        trust = private.get("registryCA")
        with self.journal(create=True) as durable:
            if not pull["names"]:
                return {"changed": self.pull(durable, private["registryJSON"], deadline, trust=trust)}
            return {"changed": self.pull_auxiliary(durable, private["registryJSON"], deadline, pull["names"], trust=trust)}

    def pulled(self, durable, names):
        """Every digest this host's pull calls recorded is the one it holds; the Ceph image's inspection answers."""
        original = inspect_image(self.request["image"], self.command)
        require(canonical(durable.read("pulled.json")) == canonical({"scope": self.scope(), "imageID": original["id"]}), "image-platform")
        for name, reference in auxiliary_names(self.request, names):
            current = inspect_image(reference, functools.partial(self.command, coordinate=reference))
            expected = {"scope": self.scope(), "image": reference, "imageID": current["id"]}
            require(canonical(durable.read("auxiliary-" + name + "-pulled.json")) == canonical(expected), "image-platform")
        return original

    def profile(self, names):
        """Prove the pulled image's runtime facts in contained probes, once its pull calls recorded every digest of the host."""
        ceph_native.prove_fips(self.request, self.host)
        with self.journal() as durable:
            original = self.pulled(durable, names)
            existing = durable.read(PROFILE)
            if existing is not None:
                changed = self.refresh(durable, original)
                cephadm_payload(durable)
                return {"changed": changed}
            probe_result = self.facts(original["id"])
            require(inspect_image(self.request["image"], self.command) == original, "image-platform")
            user = (probe_result["cephUID"], probe_result["cephGID"])
            label = self.label(original["id"], user, durable.path)
            require(inspect_image(self.request["image"], self.command) == original, "image-platform")
            payload = decode_payload(probe_result["cephadm"])
            payload_digest = hashlib.sha256(payload).hexdigest()
            write_payload(durable, payload)
            durable.write(PROFILE, {"version": PROFILE_VERSION, "scope": self.scope(), "image": self.request["image"], "host": self.host["name"],
                                    "imageID": original["id"], "uid": user[0], "gid": user[1], "policy": crypto_policy(probe_result["cryptoPolicy"]),
                                    "sshAlgorithms": ssh_algorithms(probe_result["sshAlgorithms"]), "label": label, "cephadmSHA256": payload_digest,
                                    "artifacts": {path: probe_result["artifacts"][path]["sha256"] for path in ARTIFACTS}})
            self.current(durable)
            return {"changed": True}

    def current(self, durable):
        """Re-prove the retained profile against the image the host holds now."""
        return current_profile(self.request, self.host["name"], durable, self.command)

    def refresh(self, durable, original):
        """A profile an earlier build stored gains the image AsyncSSH's algorithms from the same read-only probes (CEPH-94).

        The probes must reproduce every fact the profile already holds; the label proof and the payload stay as recorded.
        """
        profile = self.current(durable)
        if profile["sshAlgorithms"] is not None:
            return False
        require(original["id"] == profile["imageID"], "image-platform")
        probe_result = self.facts(original["id"])
        require(inspect_image(self.request["image"], self.command) == original, "image-platform")
        require((probe_result["cephUID"], probe_result["cephGID"]) == (profile["uid"], profile["gid"]), "image-profile")
        require(crypto_policy(probe_result["cryptoPolicy"]) == profile["policy"], "image-profile")
        require({path: probe_result["artifacts"][path]["sha256"] for path in ARTIFACTS} == profile["artifacts"], "image-profile")
        require(hashlib.sha256(decode_payload(probe_result["cephadm"])).hexdigest() == profile["cephadmSHA256"], "image-profile")
        record = durable.read(PROFILE)
        require(set(record) == PROFILE_FIELDS - {"sshAlgorithms"}, "runtime-profile")
        durable.write(PROFILE, dict(record, sshAlgorithms=ssh_algorithms(probe_result["sshAlgorithms"])))
        require(self.current(durable)["sshAlgorithms"] is not None, "runtime-profile")
        return True

    def reprofile(self):
        """The cluster update's host phase: only the profile refresh, on a host whose preparation already completed."""
        ceph_native.prove_fips(self.request, self.host)
        with self.journal() as durable:
            require(durable.read(PROFILE) is not None, "runtime-profile")
            original = inspect_image(self.request["image"], self.command)
            changed = self.refresh(durable, original)
            cephadm_payload(durable)
            return {"changed": changed}

    def route_record(self, profile):
        return {"version": ROUTE_VERSION, "scope": self.scope(), "imageID": profile["imageID"],
                "sources": {path: profile["artifacts"][path] for path in SOURCE_PATHS},
                "cases": {name: dict(zip(probe.COUNTERS, values)) for name, values in EXPECTED_CASES.items()}}

    def route(self):
        with self.journal() as durable:
            profile = self.current(durable)
            expected = self.route_record(profile)
            existing = durable.read(ROUTE)
            if existing is not None:
                require(canonical(existing) == canonical(expected), "route-probe")
                return {"changed": False}
            user = (profile["uid"], profile["gid"])
            prepared_keys = self.contained(profile["imageID"], user, module_source(probe), ("prepare",), limit=probe.MAX_OUTPUT)
            require(isinstance(prepared_keys, dict) and set(prepared_keys) == {"schema", "ok", "synthetic"}, "route-probe")
            require(prepared_keys["schema"] == probe.PREPARE_SCHEMA and prepared_keys["ok"] is True, "route-probe")
            try:
                synthetic = probe.validate_synthetic(prepared_keys["synthetic"], user[0], user[1])
            except probe.Refusal:
                raise Refusal("route-probe") from None
            with tempfile.TemporaryDirectory(prefix="bootwright-route-probe-") as directory:
                with staged(directory, synthetic, user[0], user[1]) as (mounts, prove):
                    observed = self.contained(profile["imageID"], user, module_source(probe), ("exercise",), mounts=mounts,
                                              sysctls=(("net.ipv4.ip_unprivileged_port_start", "0"),), proof=prove, limit=probe.MAX_OUTPUT)
            cases = route_cases(observed)
            require(inspect_image(self.request["image"], self.command)["id"] == profile["imageID"], "image-platform")
            require(canonical(dict(expected, cases=cases)) == canonical(expected), "route-probe")
            durable.write(ROUTE, expected)
            return {"changed": True}

    def block_device(self, device):
        """Bind the declared path to one disk with its frozen media identity, its device number, serial and size."""
        by_serial = device["path"].startswith(SERIAL_PREFIX)
        actual = serial_disk(device["serial"]) if by_serial else os.path.realpath(device["path"])
        columns = "PATH,TYPE,SERIAL,SIZE,ROTA,MAJ:MIN" + (",WWN,RO,RM" if device.get("wwn") or by_serial else "")
        output = self.command(["/usr/bin/lsblk", "--json", "--bytes", "--paths", "--nodeps", "--output", columns, actual],
                              30, 65536, "device-identity")
        try:
            observed = json.loads(output, object_pairs_hook=ceph_native.unique_object)
        except (ValueError, TypeError, UnicodeError):
            raise Refusal("device-identity") from None
        require(isinstance(observed, dict) and isinstance(observed.get("blockdevices"), list) and len(observed["blockdevices"]) == 1, "device-identity")
        item = observed["blockdevices"][0]
        require(isinstance(item, dict) and item.get("path") == actual and item.get("type") == "disk", "device-identity")
        pair = item.get("maj:min")
        require(isinstance(pair, str) and re.fullmatch(r"[0-9]+:[0-9]+", pair) is not None, "device-identity")
        if by_serial:
            require(KERNEL_DISK.fullmatch(actual) is not None and item.get("ro") in (False, 0) and item.get("rm") in (False, 0)
                    and item.get("serial") == device["serial"] and type(item.get("size")) is int and item["size"] == device["sizeBytes"],
                    "device-serial-mismatch")
            require(item.get("wwn") is None or isinstance(item["wwn"], str) and OBSERVED_WWN.fullmatch(item["wwn"]) is not None, "device-identity")
        if device.get("wwn"):
            require(actual != device["path"] and re.fullmatch(r"/dev/(?:sd[a-z]+|nvme[0-9]+n[0-9]+)", actual) is not None, "device-identity")
            require(item.get("wwn") == device["wwn"] and item.get("ro") in (False, 0) and item.get("rm") in (False, 0), "device-identity")
            require(isinstance(item.get("serial"), str) and 0 < len(item["serial"]) <= 128
                    and all(33 <= ord(c) <= 126 for c in item["serial"]), "device-identity")
            require(type(item.get("size")) is int and 0 < item["size"] < 1 << 63, "device-identity")
        rotational = item.get("rota")
        require(type(rotational) in (bool, int) and rotational in (0, 1)
                and (device.get("wwn") or by_serial or bool(rotational) == device.get("rotational", False)), "device-identity")
        require(str(item.get("serial", "")).strip() == device["serial"]
                and type(item.get("size")) is int and item["size"] == device["sizeBytes"], "device-identity")
        major, minor = (int(value) for value in pair.split(":"))
        require(major > 0 and minor >= 0, "device-identity")
        # The Machine's root disk, declared by serial, has no WWN admission could compare; no selected disk may be it,
        # by udev's serial or by the sysfs reading the installer proved the root by (udev rewrites characters such as /).
        root_wwn = self.host.get("rootWWN")
        require(not root_wwn or item.get("wwn") != root_wwn, "device-root")
        root = self.host.get("rootSerial")
        require(not root or item.get("serial") != root and sysfs_serial(actual) != root, "device-root")
        result = {"path": device["path"], "serial": item["serial"], "sizeBytes": item["size"],
                  "rotational": int(rotational), "major": major, "minor": minor}
        if device.get("wwn"):
            result.update(wwn=device["wwn"], kernelPath=actual)
        elif by_serial:
            raw = self.command(["/usr/bin/udevadm", "info", "--query=property", "--name=" + actual], 30, 128 << 10, "device-identity")
            result.update(wwn=item.get("wwn") or "", kernelPath=actual, alias=stable_alias(raw, actual, device["serial"], (major, minor)))
        return result

    def udev(self, observed):
        name = observed["kernelPath"] if observed["path"].startswith(SERIAL_PREFIX) else observed["path"]
        raw = self.command(["/usr/bin/udevadm", "info", "--query=property", "--name=" + name], 30, 128 << 10, "device-identity")
        return properties(raw, observed)

    def device_identity(self):
        with self.journal() as durable:
            profile = self.current(durable)
            existing = durable.read(DEVICES)
            observations = [(device, self.block_device(device)) for device in self.host["devices"]]
            inputs = [(device, observed, self.udev(observed)) for device, observed in observations]
            if self.host.get("physical"):
                candidates = [self.physical_row(observed, environment) for unused, observed, environment in inputs]
                binding = {"version": BINDING_VERSION, "scope": self.scope(), "devices": candidates}
                retained = durable.read(BINDING)
                require(retained == binding or retained is None and existing is None, "device-identity")
                if retained is None:
                    durable.write(BINDING, binding)
            rows = []
            for device, observed, environment in inputs:
                if existing is None:
                    result = self.contained(profile["imageID"], (profile["uid"], profile["gid"]), module_source(ceph_host_device_probe),
                                            (canonical({"path": observed["path"], "environment": environment}).decode("ascii"),), limit=4096)
                    require(isinstance(result, dict) and set(result) == {"version", "deviceID", "dependencyInput"}, "device-identity")
                    require(result["version"] == "ceph-host-device-id-v1" and result["dependencyInput"] == "ceph_volume.util.disk.UdevData.environment",
                            "device-identity")
                    require(result["deviceID"] == native_form(environment), "device-identity")
                    require(canonical(self.block_device(device)) == canonical(observed) and self.udev(observed) == environment, "device-identity")
                    identifier = result["deviceID"]
                else:
                    identifier = native_form(environment)
                value = {"host": self.host["name"], "path": device["path"], "serial": observed["serial"], "deviceID": identifier}
                if "kernelPath" in observed:
                    value.update(wwn=observed["wwn"], kernelPath=observed["kernelPath"], sizeBytes=observed["sizeBytes"],
                                 rotational=bool(observed["rotational"]))
                if "alias" in observed:
                    value["alias"] = observed["alias"]
                rows.append(row(value, self.request, self.host["name"]))
            if self.host.get("physical"):
                require(len({entry["kernelPath"] for entry in rows}) == len({entry["deviceID"] for entry in rows}) == len(rows), "device-identity")
            record = {"version": DEVICES_VERSION, "scope": self.scope(), "imageID": profile["imageID"], "devices": rows}
            if existing is not None:
                require(canonical(existing) == canonical(record), "device-identity")
                return {"changed": False}
            require(inspect_image(self.request["image"], self.command)["id"] == profile["imageID"], "image-platform")
            durable.write(DEVICES, record)
            return {"changed": True}

    def physical_row(self, observed, environment):
        value = {"host": self.host["name"], "path": observed["path"], "serial": observed["serial"],
                 "deviceID": native_form(environment), "wwn": observed["wwn"], "kernelPath": observed["kernelPath"],
                 "sizeBytes": observed["sizeBytes"], "rotational": bool(observed["rotational"])}
        if "alias" in observed:
            value["alias"] = observed["alias"]
        return value

    def physical_readback(self, values):
        if not self.host.get("physical"):
            return values
        physical_hardware(self.host)
        paths = []
        for device, retained in zip(self.host["devices"], values):
            try:
                observed = self.block_device(device)
            except Refusal as error:
                # A bound disk whose serial no longer resolves as it did has changed since its binding.
                if str(error) in SERIAL_REFUSALS.values() or str(error) == "device-alias":
                    raise Refusal("device-identity") from None
                raise
            environment = self.udev(observed)
            current = self.physical_row(observed, environment)
            require(current == retained, "device-identity")
            paths.append(observed["kernelPath"])
        require(len(paths) == len(set(paths)), "device-identity")
        return values

    def host_devices(self):
        """Read-only: this host's retained identities for the cluster's OSD checks."""
        durable = prepared(self.request, self.host["name"], markers=self.markers)
        require(durable is not None, "device-identity")
        return {"devices": self.physical_readback(retained_devices(self.request, self.host["name"], durable))}

    def fips_observe(self):
        """Read-only: the FIPS mode of a provided host, which has no installation proof."""
        return ceph_native.observe_fips(self.request, self.host)

    def host_observe(self):
        """Read-only evidence; absence is proved only from the absent owner record."""
        evidence = {"version": EVIDENCE_VERSION, "host": self.host["name"], "owner": self.request["owner"], "fsid": self.request["fsid"],
                    "image": self.request["image"], "ready": False, "removed": False, "imageID": "", "uid": 0, "gid": 0, "label": "",
                    "policySHA256": "", "cephadmSHA256": "", "planDigest": "", "route": False, "devices": []}
        if observes_fips(self.request, self.host):
            evidence["fips"] = ceph_native.observe_fips(self.request, self.host)
        if self.packages.owned():
            complete = self.packages.read("complete.json")
            if complete is not None:
                require(isinstance(complete, dict) and ceph_native.digest(complete.get("planDigest")), "evidence")
                evidence["planDigest"] = complete["planDigest"]
        durable = prepared(self.request, self.host["name"], markers=self.markers)
        if durable is None:
            return evidence
        if durable.read(PROFILE) is not None:
            profile = current_profile(self.request, self.host["name"], durable, self.command)
            evidence.update(imageID=profile["imageID"], uid=profile["uid"], gid=profile["gid"], label=profile["label"],
                            policySHA256=hashlib.sha256(profile["policy"].encode()).hexdigest(), cephadmSHA256=profile["cephadmSHA256"])
            if profile["sshAlgorithms"] is None:
                evidence["profilePending"] = True
            else:
                evidence["sshDropped"] = dropped_algorithms(profile)
            route = durable.read(ROUTE)
            if route is not None:
                require(canonical(route) == canonical(self.route_record(profile)), "route-probe")
                evidence["route"] = True
            identified = durable.read(DEVICES) is not None
            if identified:
                values = self.physical_readback(retained_devices(self.request, self.host["name"], durable, profile["imageID"]))
                evidence["devices"] = [{key: entry for key, entry in value.items() if key != "host"} for value in values]
            evidence["ready"] = bool(evidence["planDigest"] and evidence["route"] and identified)
        return evidence

    def host_release_observe(self):
        """Read-only: whether this host's preparation records for the cluster are gone; the packages and the image always stay."""
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_kept
        durable = self.markers or ceph_native.Markers(self.request, root=ROOT, owner_record=ceph_native.HOST_OWNER_RECORD)
        return {"removed": not ceph_native_kept.directory_present(durable.path)}

    def host_release(self):
        """A kept host's preparation records for the cluster removed once its scope record proves them this cluster's; the packages,
        the package records and the pulled image stay by design."""
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_kept
        durable = self.markers or ceph_native.Markers(self.request, root=ROOT, owner_record=ceph_native.HOST_OWNER_RECORD)

        def proved():
            require(durable.owned() and canonical(durable.read("scope.json")) == canonical(self.scope()), "ownership")
        changed = ceph_native_kept.discard_directory(durable.path, proved)
        return {"changed": changed, "removed": True}

    def firewall(self, argv, check_rc=False, environ_update=None, handle_exceptions=False):
        """firewalld_owned's runner port over the bounded native command; a missing firewalld is a missing executable."""
        del check_rc, environ_update, handle_exceptions
        if not os.path.exists(argv[0]):
            raise FileNotFoundError(argv[0])
        code, output = self.run(argv, timeout=LISTENER_SECONDS, limit=LISTENER_OUTPUT)
        return code, bytes(output).decode("utf-8", "replace"), bytes(getattr(output, "stderr", b"")).decode("utf-8", "replace")

    def listener_narrow(self, listeners):
        """CEPH-101, CEPH-102: widen what this host no longer narrows, then narrow each frozen source set and read it back."""
        narrow, widen = listener_request(listeners)
        mark = listener_mark(self.request)
        with listener_refusals():
            if not firewalld_owned.running(self.firewall):
                raise ceph_native.Refusal("listener-firewall")
            changed = False
            for name in widen:
                changed = firewalld_owned.widen(self.firewall, name, mark) or changed
            for listener in narrow:
                changed = firewalld_owned.narrow(self.firewall, listener, mark) or changed
        return {"changed": changed}

    def listener_widen(self, listeners):
        """CEPH-103: before the cluster's removal, take back every narrowing this host holds for the cluster."""
        narrow, widen = listener_request(listeners)
        mark = listener_mark(self.request)
        changed = False
        with listener_refusals():
            for name in [listener["name"] for listener in narrow] + widen:
                changed = firewalld_owned.widen(self.firewall, name, mark) or changed
        return {"changed": changed, "removed": True}

    def listener_observe(self, listeners):
        """Read-only (CEPH-103): whether every frozen narrowing holds and nothing this host no longer narrows remains."""
        narrow, widen = listener_request(listeners)
        mark = listener_mark(self.request)
        with listener_refusals():
            held = all(firewalld_owned.narrowed(self.firewall, listener, mark) for listener in narrow)
            held = held and not any(firewalld_owned.present(self.firewall, name, mark) for name in widen)
        return {"narrowed": held}


def listener_mark(request):
    """The owner mark of a cluster's listener narrowing: its context owner and FSID."""
    return "bootwright-ceph-listeners " + request["owner"] + " " + request["fsid"]


def listener_request(listeners):
    """The frozen narrowing of one host: up to two source sets to narrow and the owned names to widen, distinct."""
    require(isinstance(listeners, dict) and set(listeners) == {"narrow", "widen"}, "request")
    narrow, widen = listeners["narrow"], listeners["widen"]
    require(isinstance(narrow, list) and isinstance(widen, list) and len(narrow) + len(widen) <= MAX_NARROWINGS, "request")
    try:
        names = [firewalld_owned.narrowing(listener)[0] for listener in narrow] + [firewalld_owned.owned_name(name) for name in widen]
    except (ValueError, TypeError):
        raise ceph_native.Refusal("request") from None
    require(len(set(names)) == len(names) and names, "request")
    return narrow, widen


@contextlib.contextmanager
def listener_refusals():
    """firewalld's answers as the host step's closed refusals: not running or a foreign object of an owned name is listener-firewall."""
    try:
        yield
    except (firewalld_owned.Inactive, firewalld_owned.Foreign):
        raise ceph_native.Refusal("listener-firewall") from None
    except firewalld_owned.Unanswered:
        raise ceph_native.Refusal("native-output") from None


def observes_fips(request, host):
    """Only a provided host of a FIPS cluster records its observed FIPS mode as host evidence."""
    return request.get("security", {}).get("fips") is True and host.get("provided") is True


def write_payload(durable, payload):
    """Publish the public cephadm bytes once, root-only, without replacing a name."""
    path = os.path.join(durable.path, PAYLOAD)
    if os.path.lexists(path):
        require(ceph_native.read_regular(path, maximum=MAX_PAYLOAD, private=True) == payload, "ownership")
        return
    directory = os.open(durable.path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        stage = ".payload-" + uuid.uuid4().hex
        descriptor = os.open(stage, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=directory)
        try:
            with os.fdopen(descriptor, "wb") as handle:
                handle.write(payload)
                handle.flush()
                os.fsync(handle.fileno())
            os.link(stage, PAYLOAD, src_dir_fd=directory, dst_dir_fd=directory, follow_symlinks=False)
            os.fsync(directory)
        finally:
            os.unlink(stage, dir_fd=directory)
    finally:
        os.close(directory)


def current_profile(request, host, durable, command):
    """The retained runtime profile, refused when missing or contradicting the held image.

    A profile an earlier build stored has every field but sshAlgorithms; it reads with sshAlgorithms None until the next apply
    re-probes the image (CEPH-94). Any other field set refuses.
    """
    record = durable.read(PROFILE)
    require(isinstance(record, dict) and set(record) in (PROFILE_FIELDS, PROFILE_FIELDS - {"sshAlgorithms"}), "runtime-profile")
    require("sshAlgorithms" not in record or record["sshAlgorithms"] is not None, "runtime-profile")
    record = dict(record, sshAlgorithms=record.get("sshAlgorithms"))
    require(record["version"] == PROFILE_VERSION and canonical(record["scope"]) == canonical(scope(request, host)), "runtime-profile")
    require(record["image"] == request["image"] and record["host"] == host, "runtime-profile")
    require(isinstance(record["imageID"], str) and IDENTIFIER.fullmatch(record["imageID"]) is not None, "runtime-profile")
    require(type(record["uid"]) is int and type(record["gid"]) is int and 0 < record["uid"] == record["gid"] < 65536, "runtime-profile")
    require(record["label"] == SHARED_LABEL and ceph_native.digest(record["cephadmSHA256"]), "runtime-profile")
    require(isinstance(record["policy"], str) and bool(record["policy"]), "runtime-profile")
    try:
        require(ceph_tunnel.crypto_policy(record["policy"]) == record["policy"], "runtime-profile")
    except ceph_native.Refusal:
        raise
    except Exception:
        raise Refusal("runtime-profile") from None
    if record["sshAlgorithms"] is not None:
        try:
            ceph_tunnel.supported_algorithms(record["sshAlgorithms"])
        except Exception:
            raise Refusal("runtime-profile") from None
    require(isinstance(record["artifacts"], dict) and set(record["artifacts"]) == set(ARTIFACTS)
            and all(ceph_native.digest(value) for value in record["artifacts"].values()), "runtime-profile")
    require(record["artifacts"]["/usr/sbin/cephadm"] == record["cephadmSHA256"], "runtime-profile")
    require(inspect_image(request["image"], command, "runtime-profile")["id"] == record["imageID"], "runtime-profile")
    return record


def cephadm_payload(durable):
    """The retained public bytes, refused unless they are the authenticated payload."""
    data = ceph_native.read_regular(os.path.join(durable.path, PAYLOAD), maximum=MAX_PAYLOAD, private=True)
    profile = durable.read(PROFILE)
    require(isinstance(profile, dict) and profile.get("version") == PROFILE_VERSION
            and hashlib.sha256(data).hexdigest() == profile.get("cephadmSHA256"), "runtime-profile")
    return data


def route_cases(value):
    require(isinstance(value, dict) and set(value) == {"schema", "ok", "scope", "dependencyStubs", "cases"}, "route-probe")
    require(value["schema"] == probe.SCHEMA and value["ok"] is True, "route-probe")
    require(value["scope"] == "native-ssh-class-loopback" and value["dependencyStubs"] == probe.STUBS, "route-probe")
    cases = value["cases"]
    require(isinstance(cases, dict) and set(cases) == set(EXPECTED_CASES), "route-probe")
    for name, expected in EXPECTED_CASES.items():
        observed = cases[name]
        require(isinstance(observed, dict) and set(observed) == set(probe.COUNTERS), "route-probe")
        require(all(type(observed[field]) is int for field in probe.COUNTERS), "route-probe")
        require(tuple(observed[field] for field in probe.COUNTERS) == expected, "route-probe")
    return json.loads(canonical(cases))


@contextlib.contextmanager
def staged(directory, synthetic, uid, gid):
    """Retain the synthetic bytes outside the read-only mounted children."""
    request = {"version": "ceph-core-v1", "owner": "route-probe", "fsid": "11111111-1111-4111-8111-111111111111",
               "clusterSSHTransport": "verifiedTunnel", "clusterSSHUser": probe.USER,
               "hosts": [{"name": probe.HOST, "address": probe.ADDRESS, "port": probe.OUTER_PORT}]}
    known = ("[" + probe.ADDRESS + "]:" + str(probe.OUTER_PORT) + " " + synthetic["keys"]["outer"]["public"] + "\n").encode()
    files = ceph_tunnel.bundle(request, synthetic["keys"]["client"]["private"].encode(), known,
                               synthetic["cryptoPolicy"], public=synthetic["keys"]["client"]["public"])
    # The verifier is available only to the isolated, disposable probe.
    contents = {"bundle": files, "synthetic": {"synthetic.json": canonical(synthetic), "verify.py": module_source(ceph_tunnel).encode()}}
    with contextlib.ExitStack() as stack:
        retained, directories = [], []
        root = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
        stack.callback(os.close, root)
        require(os.fstat(root).st_uid == os.geteuid() and stat.S_IMODE(os.fstat(root).st_mode) == 0o700, "route-probe")
        for name, values in contents.items():
            path = os.path.join(directory, name)
            os.mkdir(path, 0o700)
            os.chown(path, uid, gid)
            for filename, data in values.items():
                target = os.path.join(path, filename)
                descriptor = os.open(target, os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
                stack.callback(os.close, descriptor)
                os.fchown(descriptor, uid, gid)
                with os.fdopen(descriptor, "w+b", closefd=False) as stream:
                    stream.write(data)
                    stream.flush()
                    os.fsync(descriptor)
                retained.append((target, descriptor, os.fstat(descriptor), data))
            descriptor = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=root)
            stack.callback(os.close, descriptor)
            directories.append((name, descriptor, os.fstat(descriptor), sorted(values)))
        root_info = os.fstat(root)
        fields = ("st_dev", "st_ino", "st_uid", "st_gid", "st_mode", "st_nlink", "st_size", "st_mtime_ns")

        def same(left, right):
            return all(getattr(left, field) == getattr(right, field) for field in fields)

        def prove():
            require(same(root_info, os.fstat(root)) and same(root_info, os.stat(directory, follow_symlinks=False)), "route-probe")
            require(custody.listed(root) == sorted(contents), "route-probe")
            for name, descriptor, original, names in directories:
                require(same(original, os.fstat(descriptor)) and same(original, os.stat(name, dir_fd=root, follow_symlinks=False)), "route-probe")
                require(stat.S_ISDIR(original.st_mode) and original.st_uid == uid and original.st_gid == gid and stat.S_IMODE(original.st_mode) == 0o700,
                        "route-probe")
                require(custody.listed(descriptor) == names, "route-probe")
            for path, descriptor, original, data in retained:
                expected = tuple(getattr(original, field) for field in fields)
                require(all(tuple(getattr(info, field) for field in fields) == expected
                            for info in (os.fstat(descriptor), os.stat(path, follow_symlinks=False))), "route-probe")
                require(stat.S_ISREG(original.st_mode) and original.st_nlink == 1 and stat.S_IMODE(original.st_mode) == 0o600, "route-probe")
                os.lseek(descriptor, 0, os.SEEK_SET)
                require(os.read(descriptor, len(data) + 1) == data, "route-probe")

        prove()
        yield ((os.path.join(directory, "bundle"), ceph_tunnel.CONTAINER_ROOT),
               (os.path.join(directory, "synthetic"), probe.SYNTHETIC_ROOT)), prove
        prove()


def physical_hardware(host, root="/sys"):
    """Read only kernel hardware identity; virtual interfaces do not identify a machine."""
    if not host.get("physical"):
        return

    try:
        physical_machine_identity.prove(host["hardware"]["uuid"], host["hardware"]["macs"], root)
    except ValueError:
        raise Refusal("device-identity") from None


def sysfs_serial(node, root="/sys"):
    """The installer's sysfs serial reading of the whole disk at node, or None when it reads none."""
    try:
        return physical_erase_worker.disk_serial(Path(root) / "class/block" / os.path.basename(node))
    except (physical_erase_worker.Refusal, OSError):
        return None


def serial_disk(serial, root="/sys"):
    """The kernel path of the one fixed, writable whole sd or nvme disk whose sysfs serial is serial, as the erase worker resolves it."""
    require(isinstance(serial, str) and SERIAL.fullmatch(serial) is not None, "device-identity")
    try:
        with os.scandir(os.path.join(root, "class/block")) as entries:
            require(sum(1 for unused in entries) <= MAX_BLOCK_ENTRIES, "device-identity")
        return physical_erase_worker.resolve_serial(serial, Path(root))
    except physical_erase_worker.Refusal as error:
        raise Refusal(SERIAL_REFUSALS.get(str(error), "device-identity")) from None
    except OSError:
        raise Refusal("device-identity") from None


def stable_alias(raw, node, serial, number):
    """The disk's /dev/disk/by-id/wwn-0x link, else the first in byte order of its other by-id links naming its serial; each must resolve to node."""
    require(isinstance(raw, bytes) and 0 < len(raw) <= 128 << 10, "device-identity")
    try:
        lines = raw.decode("ascii").splitlines()
    except UnicodeError:
        raise Refusal("device-identity") from None
    values = {}
    for line in lines:
        require("=" in line and len(line) <= 65536, "device-identity")
        name, value = line.split("=", 1)
        if name in ("MAJOR", "MINOR", "DEVLINKS", "ID_WWN_WITH_EXTENSION"):
            require(name not in values, "device-identity")
            values[name] = value
    require(values.get("MAJOR") == str(number[0]) and values.get("MINOR") == str(number[1]), "device-identity")
    links = sorted(set(values.get("DEVLINKS", "").split()), key=lambda link: link.encode())
    by_id = "/dev/disk/by-id/"
    extension = values.get("ID_WWN_WITH_EXTENSION", "")
    candidates = [by_id + "wwn-" + extension] if extension.startswith("0x") and by_id + "wwn-" + extension in links else []
    for link in links:
        name = link[len(by_id):]
        if (link.startswith(by_id) and not name.startswith(("wwn-", "lvm-pv-uuid-", "dm-", "md-")) and "-part" not in name
                and serial in name):
            candidates.append(link)
    for link in candidates:
        if ALIAS.fullmatch(link) is not None and os.path.realpath(link) == node:
            return link
    raise Refusal("device-alias")


def properties(raw, device):
    """Only the identity fields udev binds to the proved device number."""
    require(isinstance(raw, bytes) and 0 < len(raw) <= 128 << 10, "device-identity")
    values, numbers = {}, {}
    try:
        lines = raw.decode("ascii").splitlines()
    except UnicodeError:
        raise Refusal("device-identity") from None
    for line in lines:
        require("=" in line and len(line) <= 4096, "device-identity")
        name, value = line.split("=", 1)
        require(re.fullmatch(r"[A-Z0-9_]{1,128}", name) is not None, "device-identity")
        if name in ("MAJOR", "MINOR"):
            require(name not in numbers and re.fullmatch(r"[0-9]{1,10}", value) is not None, "device-identity")
            numbers[name] = int(value)
            continue
        if name not in UDEV_FIELDS:
            continue
        require(name not in values and 0 < len(value) <= 512 and all(" " <= character <= "~" for character in value), "device-identity")
        values[name] = value
    require(numbers == {"MAJOR": device["major"], "MINOR": device["minor"]}, "device-identity")
    selected = "ID_SCSI_SERIAL" if "ID_VENDOR" in values and "ID_SCSI_SERIAL" in values else "ID_SERIAL_SHORT" if "ID_SERIAL_SHORT" in values else "ID_SERIAL"
    require(values.get(selected) == device["serial"], "device-identity")
    if device.get("wwn"):
        require(values.get("ID_WWN_WITH_EXTENSION", values.get("ID_WWN")) == device["wwn"], "device-identity")
    native_form(values)
    return values


def native_form(values):
    """The provider's device ID spelling, admitted only where both provider algorithms agree."""
    require(isinstance(values, dict) and set(values) <= UDEV_FIELDS, "device-identity")
    require(not values.get("ID_MODEL", "").startswith("LVM"), "device-identity")
    if "ID_VENDOR" in values and "ID_MODEL" in values and "ID_SCSI_SERIAL" in values:
        parts = [values["ID_VENDOR"], values["ID_MODEL"], values["ID_SCSI_SERIAL"]]
    elif "ID_MODEL" in values and "ID_SERIAL_SHORT" in values:
        parts = [values["ID_MODEL"], values["ID_SERIAL_SHORT"]]
    else:
        require("ID_SERIAL" in values and not values["ID_SERIAL"].startswith("MTFD"), "device-identity")
        parts = [values["ID_SERIAL"]]
    require(all(parts), "device-identity")
    result = "_".join(parts).replace(" ", "_")
    require("__" not in result and DEVICE_ID.fullmatch(result) is not None, "device-identity")
    return result


def physical_shape(value):
    """A physical disk row's closed shape, which a result publisher holding only the request digest still proves: a serial selection
    records its alias and the WWN it observed, or none; a WWN selection records its WWN and no alias."""
    fields = {"host", "path", "serial", "deviceID", "wwn", "kernelPath", "sizeBytes", "rotational"}
    require(isinstance(value, dict) and isinstance(value.get("path"), str), "device-identity")
    if value["path"].startswith(SERIAL_PREFIX):
        require(set(value) == fields | {"alias"} and isinstance(value["alias"], str) and ALIAS.fullmatch(value["alias"]) is not None
                and isinstance(value["wwn"], str) and (value["wwn"] == "" or OBSERVED_WWN.fullmatch(value["wwn"]) is not None), "device-identity")
    else:
        require(set(value) == fields and isinstance(value["wwn"], str) and OBSERVED_WWN.fullmatch(value["wwn"]) is not None, "device-identity")
    require(isinstance(value["serial"], str) and 0 < len(value["serial"]) <= 128
            and all(33 <= ord(c) <= 126 for c in value["serial"]), "device-identity")
    require(type(value["sizeBytes"]) is int and 0 < value["sizeBytes"] < 1 << 63 and type(value["rotational"]) is bool, "device-identity")
    require(isinstance(value["kernelPath"], str)
            and re.fullmatch(r"/dev/(?:sd[a-z]+|nvme[0-9]+n[0-9]+)", value["kernelPath"]) is not None, "device-identity")
    require(isinstance(value["deviceID"], str) and DEVICE_ID.fullmatch(value["deviceID"]) is not None, "device-identity")


def row(value, request, host):
    require(isinstance(value, dict), "device-identity")
    wanted = [item for item in request["hosts"] if item["name"] == host]
    require(len(wanted) == 1, "device-identity")
    devices = [device for device in wanted[0]["devices"] if device["path"] == value.get("path")]
    require(value.get("host") == host and len(devices) == 1, "device-identity")
    if wanted[0].get("physical"):
        physical_shape(value)
        if devices[0]["path"].startswith(SERIAL_PREFIX):
            # A serial selection keeps its declared serial and size; a WWN selection keeps its declared WWN.
            require(value["serial"] == devices[0]["serial"] and value["sizeBytes"] == devices[0]["sizeBytes"], "device-identity")
        else:
            require(value["wwn"] == devices[0]["wwn"], "device-identity")
    else:
        require(set(value) == {"host", "path", "serial", "deviceID"} and value["serial"] == devices[0]["serial"], "device-identity")
    require(isinstance(value["deviceID"], str) and DEVICE_ID.fullmatch(value["deviceID"]) is not None, "device-identity")
    return json.loads(canonical(value))


def rows(request, host, values):
    """One row per declared device, in declared order, and nothing else."""
    wanted = [item for item in request["hosts"] if item["name"] == host]
    require(len(wanted) == 1 and isinstance(values, list) and len(values) == len(wanted[0]["devices"]), "device-identity")
    result = [row(value, request, host) for value in values]
    require([value["path"] for value in result] == [device["path"] for device in wanted[0]["devices"]], "device-identity")
    return result


def distinct_devices(values):
    """A shared physical disk never gains two hosts' OSD authorizations."""
    wwns, serials = {}, {}
    for value in values:
        if "sizeBytes" not in value:
            continue
        host = value["host"]
        wwn, serial = value["wwn"], (value["serial"], value["sizeBytes"])
        require(not wwn or wwn not in wwns or wwns[wwn] == host, "device-identity")
        require(serial not in serials or serials[serial] == host, "device-identity")
        if wwn:
            wwns[wwn] = host
        serials[serial] = host


def retained_devices(request, host, durable, image_id=None):
    record = durable.read(DEVICES)
    require(isinstance(record, dict) and set(record) == {"version", "scope", "imageID", "devices"}, "device-identity")
    require(record["version"] == DEVICES_VERSION and canonical(record["scope"]) == canonical(scope(request, host)), "device-identity")
    require(isinstance(record["imageID"], str) and IDENTIFIER.fullmatch(record["imageID"]) is not None, "device-identity")
    require(image_id is None or record["imageID"] == image_id, "device-identity")
    result = rows(request, host, record["devices"])
    if next(item for item in request["hosts"] if item["name"] == host).get("physical"):
        require(durable.read(BINDING) == {"version": BINDING_VERSION, "scope": scope(request, host), "devices": result}, "device-identity")
    return result


CACHE_FIELDS = frozenset(("birth", "inode", "uid", "gid", "mode", "size", "mtimeNS"))


def cache_require(condition):
    ceph_native.require(condition, "cache-unproved")


def cache_directory_identity(directory, parent, expected=None):
    try:
        return file_identity.read(directory, parent, expected)
    except (OSError, file_identity.Refused):
        raise ceph_native.Refusal("cache-unproved") from None


@contextlib.contextmanager
def directory_proof():
    """A cluster directory proof that fails is the cache's own refusal, never an unclassified exception after an effect."""
    try:
        yield
    except observe.ObservationRefusal:
        raise ceph_native.Refusal("cache-unproved") from None


def cache_metadata(info, ready=False):
    result = {"dev": info.st_dev, "inode": info.st_ino, "uid": info.st_uid, "gid": info.st_gid,
              "mode": stat.S_IMODE(info.st_mode), "size": info.st_size, "mtimeNS": info.st_mtime_ns}
    if ready:
        result["ctimeNS"] = info.st_ctime_ns
    return result


def durable_cache_metadata(descriptor, directory, ready=False, expected=None):
    value = cache_metadata(os.fstat(descriptor), ready)
    del value["dev"]
    identity = None if expected is None else {"inode": expected["inode"], "birth": expected["birth"]}
    value.update(cache_directory_identity(descriptor, directory, identity))
    return value


def cache_descriptor(value, ready=False):
    cache_require(isinstance(value, dict) and set(value) == CACHE_FIELDS | ({"ctimeNS"} if ready else set()))
    cache_require(all(type(item) is int for key, item in value.items() if key != "birth"))
    cache_require(file_identity.valid({"inode": value["inode"], "birth": value["birth"]}))
    cache_require(value["uid"] == value["gid"] == 0 and value["mode"] == 0o744 and 0 < value["size"] <= MAX_PAYLOAD)
    cache_require(0 <= value["mtimeNS"] < 1 << 63 and (not ready or 0 <= value["ctimeNS"] < 1 << 63))


def cache_exists(directory, name):
    try:
        os.stat(name, dir_fd=directory, follow_symlinks=False)
        return True
    except FileNotFoundError:
        return False


class Cache:
    """Publish the exact authenticated cephadm bytes before enrollment effects.

    Matching foreign bytes never confer custody. Publication reserves its whole
    stage inode before exposing the provider's fixed name and holds that exact
    inode before every execution-capable consumer.
    """

    def __init__(self, worker):
        self.worker = worker
        self.request = worker.request
        self.host = worker.host
        self.markers = worker.markers
        durable = worker.host_preparation()
        cache_require(durable is not None)
        self.profile = current_profile(self.request, self.host["name"], durable, lambda argv, timeout, limit: worker.command(argv, timeout=timeout,
                                                                                                                             json_result=False))
        self.payload = cephadm_payload(durable)

    def scope(self):
        cache_require(self.markers.owned())
        digest = hashlib.sha256(self.payload).hexdigest()
        cache_require(digest == self.profile["cephadmSHA256"])
        return {"version": "ceph-host-cache-v1", "owner": self.request["owner"], "fsid": self.request["fsid"], "host": self.host["name"],
                "image": self.request["image"], "name": "cephadm." + digest, "sha256": digest, "bytes": len(self.payload)}

    def directory_scope(self):
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "host": self.host["name"], "uid": self.profile["uid"]}

    def prepare_directory(self, root):
        expected = self.directory_scope()
        if self.markers.read(journal_key("cache", "directory")) is not None:
            return
        name = self.request["fsid"]
        if self.host["name"] == self.request["bootstrap"]:
            self.worker.prove_mounted_seed(self.worker.daemons())
        elif not cache_exists(root, name) or self.markers.read(journal_key("cache", "directory-intent")) is None:
            cache_require(not cache_exists(root, name))
            self.markers.write(journal_key("cache", "directory-intent"), expected)
            os.mkdir(name, 0o700, dir_fd=root)
            os.fsync(root)
        with observe.cluster_directory(root, name, (observe.ROOT_UID, self.profile["uid"])) as directory:
            identity = cache_directory_identity(directory, root)
            self.markers.write(journal_key("cache", "directory"), {"scope": expected, "identity": identity})

    @contextlib.contextmanager
    def directory(self, create=False):
        # A failed body unwinds the stack with its own exception, which closes every descriptor without a re-proof; only a
        # successful body runs the post-use proofs, under the cache's refusal.
        with contextlib.ExitStack() as stack:
            with directory_proof():
                root = stack.enter_context(observe.root_directory(self.profile["uid"]))
                cache_require(root is not None)
                if create:
                    self.prepare_directory(root)
                cache_require(observe.entries(root) == [self.request["fsid"]])
                cluster = stack.enter_context(observe.cluster_directory(root, self.request["fsid"], (observe.ROOT_UID, self.profile["uid"])))
                info = os.fstat(cluster)
                record = self.markers.read(journal_key("cache", "directory"))
                cache_require(isinstance(record, dict) and set(record) == {"scope", "identity"}
                              and canonical(record["scope"]) == canonical(self.directory_scope()) and file_identity.valid(record["identity"]))
                cache_directory_identity(cluster, root, record["identity"])
                cache_require(stat.S_IMODE(info.st_mode) == 0o700)
            yield cluster
            with directory_proof():
                stack.close()

    @contextlib.contextmanager
    def held(self, directory, name, record, *, ready=False, links=(1,), retire=False):
        cache_descriptor(record, ready=ready)
        descriptor = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
        with os.fdopen(descriptor, "rb") as source:
            info = os.fstat(source.fileno())
            cache_require(stat.S_ISREG(info.st_mode) and info.st_nlink in links
                          and durable_cache_metadata(source.fileno(), directory, ready, record) == record)
            body = source.read(MAX_PAYLOAD + 1)
            cache_require(body == self.payload and len(body) == record["size"])
            before = cache_metadata(info, ready)
            cache_require(cache_metadata(os.fstat(source.fileno()), ready) == before)
            cache_require(cache_metadata(os.stat(name, dir_fd=directory, follow_symlinks=False), ready) == before)
            yield source
            cache_require(cache_metadata(os.fstat(source.fileno()), ready) == before)
            if retire:
                cache_require(not cache_exists(directory, name))
            else:
                cache_require(cache_metadata(os.stat(name, dir_fd=directory, follow_symlinks=False), ready) == before)

    def record(self, value, expected, ready=False):
        cache_require(isinstance(value, dict) and set(value) == {"scope", "stage", "metadata"})
        cache_require(canonical(value["scope"]) == canonical(expected))
        stage = value["stage"]
        cache_require(isinstance(stage, str) and re.fullmatch(r"\.bootwright-cephadm-[0-9a-f]{32}", stage) is not None)
        cache_descriptor(value["metadata"], ready=ready)

    def reserve(self, directory, expected):
        cache_require(not cache_exists(directory, expected["name"]))
        stage = ".bootwright-cephadm-" + uuid.uuid4().hex
        descriptor = os.open(stage, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o744, dir_fd=directory)
        published, reserved = False, None
        try:
            with os.fdopen(descriptor, "wb") as source:
                os.fchmod(source.fileno(), 0o744)
                source.write(self.payload)
                source.flush()
                os.fsync(source.fileno())
                info = os.fstat(source.fileno())
                cache_require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1)
                reserved = {"scope": expected, "stage": stage, "metadata": durable_cache_metadata(source.fileno(), directory)}
                self.record(reserved, expected)
                os.fsync(directory)
                self.markers.write(journal_key("cache", "pending"), reserved)
                published = True
                return reserved
        finally:
            if not published:
                retained = self.markers.read(journal_key("cache", "pending"))
                if reserved is not None and canonical(retained) == canonical(reserved):
                    with self.held(directory, stage, reserved["metadata"]):
                        pass
                else:
                    os.unlink(stage, dir_fd=directory)
                    os.fsync(directory)

    def publish(self, directory, pending):
        name, stage = pending["scope"]["name"], pending["stage"]
        stage_exists, final_exists = cache_exists(directory, stage), cache_exists(directory, name)
        cache_require(stage_exists or final_exists)
        if not final_exists:
            with self.held(directory, stage, pending["metadata"]):
                os.link(stage, name, src_dir_fd=directory, dst_dir_fd=directory, follow_symlinks=False)
                os.fsync(directory)
        with self.held(directory, name, pending["metadata"], links=(1, 2)):
            if stage_exists:
                with self.held(directory, stage, pending["metadata"], links=(2,), retire=True):
                    os.unlink(stage, dir_fd=directory)
                    os.fsync(directory)
        descriptor = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
        try:
            info = os.fstat(descriptor)
            cache_require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1
                          and durable_cache_metadata(descriptor, directory, expected=pending["metadata"]) == pending["metadata"])
            ready = dict(pending, metadata=durable_cache_metadata(descriptor, directory, ready=True, expected=pending["metadata"]))
            self.markers.write(journal_key("cache", "ready"), ready)
            return ready
        finally:
            os.close(descriptor)

    def prepare(self):
        expected = self.scope()
        pending, ready = self.markers.read(journal_key("cache", "pending")), self.markers.read(journal_key("cache", "ready"))
        with self.directory(create=True) as directory:
            if ready is not None:
                self.record(ready, expected, ready=True)
                cache_require(pending is not None)
                self.record(pending, expected)
                cache_require(ready["stage"] == pending["stage"] and {key: ready["metadata"][key] for key in CACHE_FIELDS} == pending["metadata"])
                cache_require(not cache_exists(directory, ready["stage"]))
                with self.held(directory, expected["name"], ready["metadata"], ready=True):
                    return False
            if pending is None:
                pending = self.reserve(directory, expected)
            else:
                self.record(pending, expected)
            self.publish(directory, pending)
            return True

    @contextlib.contextmanager
    def execution_proof(self):
        expected = self.scope()
        ready = self.markers.read(journal_key("cache", "ready"))
        self.record(ready, expected, ready=True)
        # pylint: disable-next=contextmanager-generator-missing-cleanup
        with self.directory() as directory:
            cache_require(not cache_exists(directory, ready["stage"]))
            with self.held(directory, expected["name"], ready["metadata"], ready=True):
                yield


ENVELOPE_EXTRA = {"images": "pull", "profile": "names", **{phase: "listeners" for phase in LISTENER_PHASES}}


def auxiliary_names(request, names):
    """This host's auxiliary names, each a distinct frozen auxiliary image of the request, with their references in name order."""
    frozen = [(entry["name"], entry["image"]) for entry in request.get("auxiliary", [])]
    require(isinstance(names, list) and all(isinstance(name, str) for name in names) and len(set(names)) == len(names), "request")
    selected = [(name, reference) for name, reference in frozen if name in names]
    require(len(selected) == len(names) and [name for name, unused in selected] == names, "request")
    return selected


def dispatch(envelope):
    phase = envelope.get("phase") if isinstance(envelope, dict) else None
    require(phase in PHASES, "request")
    extra = ENVELOPE_EXTRA.get(phase)
    require(set(envelope) == {"request", "host", "phase", "private"} | ({extra} if extra else set()), "request")
    runtime = HostRuntime(envelope["request"], envelope["host"])
    if phase != "images":
        require(envelope["private"] == {}, "material")
    if phase in ("images", "profile", "route", "device_identity"):
        require(ceph_native.supported_transport(runtime.request), "unsupported-release")
    if phase == "images":
        return runtime.images(envelope["private"], envelope["pull"])
    if phase == "profile":
        return runtime.profile(envelope["names"])
    if phase in LISTENER_PHASES:
        return getattr(runtime, phase)(envelope["listeners"])
    return getattr(runtime, phase)()
