"""Private custody, BMC inventory and bounded RAM-boot pull for disk discovery."""

from __future__ import annotations

import base64
import errno
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import stat
import time
import urllib.request
from itertools import islice

from ansible_collections.bootwright.core.plugins.module_utils import absolute_deadline
from ansible_collections.bootwright.core.plugins.module_utils import canonical_json
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_media as media
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_boot as boot
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_bmc as bmc
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_progress as progress
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_ssh as ssh
from ansible_collections.bootwright.core.plugins.module_utils import tls_trust
from ansible_collections.bootwright.core.plugins.module_utils import hosted_area
from ansible_collections.bootwright.core.plugins.module_utils import private_records as records
from ansible_collections.bootwright.core.plugins.module_utils import redfish_control
from ansible_collections.bootwright.core.plugins.module_utils import redfish_discovery

ROOT = Path(hosted_area.ROOT)
VERSION = "os-disk-discovery-v1"
MAX_REPORT = 48 << 10
ENV = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
POLL_SECONDS = 5
OWNERSHIP_SECONDS = 60
# The ownership checks in a row the controller may leave unanswered before the
# wait ends with its own failure; one that answers starts the count again.
OWNERSHIP_MISSES = 3
BOOT_GROUPS = ("prepare-ssh", "build-media", "publish-media", "verify-delivery", "insert-media", "select-boot", "power-on")


class Unanswered(ValueError):
    """The controller did not answer enough to prove the identity, which is not a wrong identity."""


def validate_agent(request):
    agent = request["agent"]
    if (not isinstance(agent, dict) or set(agent) != {"cluster", "proofLifetimeSeconds", "root"}
            or not isinstance(agent["proofLifetimeSeconds"], int) or isinstance(agent["proofLifetimeSeconds"], bool)
            or agent["proofLifetimeSeconds"] < 1
            or not isinstance(agent["root"], dict) or set(agent["root"]) != {"wwn", "serialNumber", "sizeBytes"}
            or request.get("inventory") != "boot"):
        raise ValueError("Agent preflight request shape")


def validate(request, digest, binding):
    keys = {"version", "identity", "bootMedia", "controller", "interfaces", "inventory", "machinePort", "network", "private", "deadlineSeconds",
            "placement", "ssh"}
    if set(request) - {"agent"} != keys or request["version"] != VERSION or re.fullmatch(r"[0-9a-f]{64}", digest) is None:
        raise ValueError("discovery request shape")
    if "agent" in request:
        validate_agent(request)
    port = request["machinePort"]
    if (not isinstance(port, dict)
            or not all(isinstance(port.get(key), str) and port[key] for key in ("userVariable", "passwordVariable"))
            or not isinstance(port.get("caVariable", ""), str)):
        raise ValueError("discovery request shape")
    if request["inventory"] not in ("automatic", "boot"):
        raise ValueError("discovery request shape")
    if (not isinstance(request["ssh"], dict) or set(request["ssh"]) != {"port"}
            or isinstance(request["ssh"]["port"], bool) or not isinstance(request["ssh"]["port"], int)
            or not 1 <= request["ssh"]["port"] <= 65535):
        raise ValueError("discovery request shape")
    if (
        request["controller"].get("tlsVerify") is not True
        or request["controller"].get("tlsVerification") == "none"
        or not request["controller"]["endpoint"].startswith("https://")
    ):
        raise ValueError("discovery controller TLS")
    if (request["controller"]["virtualMedia"]["trust"] not in ("established", "importCertificate", "disableVerification")
            or not request["private"]["url"].startswith("https://")):
        raise ValueError("discovery private media TLS")
    validate_publication(request, binding)
    if request["deadlineSeconds"] != 1800 or binding.get("requestDigest") != digest:
        raise ValueError("discovery binding")
    for key in ("context", "machine"):
        if not isinstance(binding.get(key), str) or re.fullmatch(r"[a-z0-9][a-z0-9-]{0,62}", binding[key]) is None:
            raise ValueError("discovery machine identity")
    if re.fullmatch(r"op-[0-9a-f]{32}", binding.get("operation", "")) is None or re.fullmatch(r"attempt-[0-9]{6}", binding.get("attempt", "")) is None:
        raise ValueError("discovery attempt identity")
    for key in ("nonce", "requestDigest", "mediaSHA256", "toolDigest"):
        if re.fullmatch(r"[0-9a-f]{64}", binding.get(key, "")) is None:
            raise ValueError("discovery provenance")
    if (
        request["identity"]["context"] != binding["context"]
        or request["identity"]["object"] != binding["machine"]
        or request["bootMedia"]["sha256"] != binding["mediaSHA256"]
    ):
        raise ValueError("discovery request identity")


def validate_publication(request, binding):
    owner = request["identity"].get("ownershipId", "")
    parts = Path(request["private"]["path"]).parts
    suffix = ("private", "os", "discovery", binding["machine"], owner)
    if (not isinstance(owner, str) or re.fullmatch(r"ctx-[0-9a-f]{32}", owner) is None or len(parts) != 14
            or parts[:7] != ("/", "var", "lib", "bootwright-hosted", binding["context"], "services", "artifact-server")
            or re.fullmatch(r"[a-z0-9][a-z0-9-]{0,62}", parts[7]) is None
            or parts[8:] != ("public",) + suffix
            or not request["private"]["url"].endswith("/" + "/".join(suffix))
            or request["placement"]["connection"] != "local"):
        raise ValueError("discovery publication path")


class Controller:
    def __init__(self, request, digest, material, create=False, progress=None):
        self.phase = "custody"
        self.report_progress = progress
        self.request, self.digest, self.material = request, digest, material
        encoded = material.get("bindingBase64", "")
        if not isinstance(encoded, str) or len(encoded) > 8192:
            raise ValueError("discovery invocation")
        self.binding = json.loads(base64.b64decode(encoded, validate=True))
        validate(request, digest, self.binding)
        parts = ["machines", self.binding["machine"], "discovery", self.binding["operation"]]
        self.lock = None
        if create:
            hosted_area.ensure(self.binding["context"], parts, root=str(ROOT))
        present = create or hosted_area.prove(self.binding["context"], parts, root=str(ROOT))
        self.root = Path(hosted_area.target(self.binding["context"], parts, root=str(ROOT)))
        if not present:
            return  # Observation proves the pristine boundary without mkdir.
        self.lock = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
        fcntl.flock(self.lock, fcntl.LOCK_EX)

    def close(self):
        if self.lock is not None:
            os.close(self.lock)

    def progress(self, group):
        return progress.step(getattr(self, "report_progress", None), group)

    def skip(self, *groups):
        progress.skip(getattr(self, "report_progress", None), groups)

    def load(self):
        state = json.loads(records.read(self.root / "custody.json"))
        if (
            set(state) != {"binding", "token"}
            or state["binding"] != self.binding
            or re.fullmatch(r"[0-9a-f]{64}", state["token"]) is None
        ):
            raise ValueError("foreign discovery custody")
        return state

    def report(self):
        try:
            data = records.read(self.root / "report.json", MAX_REPORT)
        except FileNotFoundError:
            return None
        self.validate_report(data)
        return data

    def validate_report(self, data):
        if not 0 < len(data) <= MAX_REPORT:
            raise ValueError("discovery report size")
        report = json.loads(data)
        if (set(report) != {"version", "source", "binding", "disks"} or report["version"] != "machine-disk-inventory-v1"
                or report["source"] not in ("linux", "bmc") or report["binding"] != self.binding):
            raise ValueError("foreign discovery report")
        if not isinstance(report["disks"], list) or not 1 <= len(report["disks"]) <= 256 or canonical_json.canonical(report) != data:
            raise ValueError("discovery report wire")
        return report

    def evidence(self):
        try:
            self.load()
        except FileNotFoundError:
            # Missing local custody alone says nothing about external effects.
            self.prove_unprepared()
            return self.unfinished()
        proof = self.completion()
        if proof is not None:
            if (self.root / "sealed.json").exists():
                seal = json.loads(records.read(self.root / "sealed.json", 4096))
                if seal != self.seal(proof):
                    raise ValueError("discovery local cleanup seal")
                return proof
            # External cleanup was durably committed. Only local sealing is
            # unfinished; never inspect an OS that may have started later.
            return self.unfinished()
        self.prove_owned_boot()
        return self.unfinished()

    def unfinished(self):
        return {"version": VERSION, "request": self.digest, "completed": False, "cleaned": False}

    def prove_owned_boot(self):
        self.phase = "controller"
        client = self.client()
        power = self.target(client)
        if power not in ("On", "Off"):
            raise ValueError("discovery target power is unknown")
        _directory, url = self.publication()
        inserted = client.inserted()
        if not redfish_discovery.image_matches(inserted, url) and (power == "On" or inserted != ""):
            raise ValueError("foreign virtual media")

    def completion(self):
        try:
            data = records.read(self.root / "completed.json", MAX_REPORT + 4096)
        except FileNotFoundError:
            if (self.root / "sealed.json").exists():
                raise ValueError("discovery completion is missing beneath its seal") from None
            return None
        proof = json.loads(data)
        if proof.get("version") != VERSION or proof.get("request") != self.digest or proof.get("cleaned") is not True:
            raise ValueError("discovery completion identity")
        if proof.get("completed"):
            report = self.report()
            if report is None or proof.get("report") != json.loads(report):
                raise ValueError("discovery completion report")
            if "agent" in self.request and proof.get("bootStartedAt") != self.boot_started_at():
                raise ValueError("Agent preflight completion time")
        return proof

    def seal(self, proof):
        digest = hashlib.sha256(canonical_json.canonical(proof)).hexdigest()
        return {"completedSHA256": digest, "request": self.digest, "version": VERSION}

    def prepare(self):
        if not (self.root / "custody.json").exists():
            self.prove_unprepared()
            records.write(
                self.root / "custody.json",
                canonical_json.canonical({"binding": self.binding, "token": secrets.token_hex(32)}),
            )
        state = self.load()
        return state

    def booted(self):
        """A boot effect may exist only after this durable marker."""
        return (self.root / "boot.json").exists()

    def mark_boot(self):
        if not self.booted():
            marker = {"request": self.digest, "version": VERSION}
            if "agent" in self.request:
                # Bind freshness to the earliest possible inventory. A retry
                # cannot give an old RAM report a new timestamp.
                marker["startedAt"] = int(time.time())
            records.write(self.root / "boot.json", canonical_json.canonical(marker))
            os.fsync(self.lock)

    def boot_started_at(self):
        marker = json.loads(records.read(self.root / "boot.json", 4096))
        started = marker.get("startedAt")
        if (marker.get("request") != self.digest or marker.get("version") != VERSION
                or isinstance(started, bool) or not isinstance(started, int) or started <= 0):
            raise ValueError("Agent preflight boot time")
        return started

    def prepare_ssh(self):
        self.phase = "ssh"
        with self.progress("prepare-ssh"):
            ssh.prepare(self.root, self.request, media.native)

    def payload(self):
        return boot.payload(
            self.binding,
            self.request["network"],
            self.request["interfaces"],
            self.request["ssh"], self.request["deadlineSeconds"],
            records.read(self.root / "ssh/host-key"),
            records.read(self.root / "ssh/client-key.pub"),
            single_disk="agent" in self.request,
        )

    def read_bmc(self):
        """A qualified BMC drive inventory, durable before use, or None."""
        self.phase = "bmc-inventory"
        client = self.client()
        self.target(client)
        disks = bmc.inventory(client)
        if disks is None or len(disks) > 256:
            return None
        data = canonical_json.canonical({"version": "machine-disk-inventory-v1", "source": "bmc", "binding": self.binding, "disks": disks})
        if len(data) > MAX_REPORT:
            return None
        self.validate_report(data)
        records.write(self.root / "report.json", data)
        os.fsync(self.lock)
        return data

    def publication(self):
        state = self.load()
        parent = Path(self.request["private"]["path"])
        if not parent.is_absolute() or ".." in parent.parts:
            raise ValueError("discovery publication path")
        return parent / state["token"], self.request["private"]["url"] + "/" + state["token"] + "/discovery.iso"

    def publish(self):
        with self.progress("build-media") as built:
            self.load()
            self.phase = "publication"
            destination, unused = self.publication()
            del unused
            self.publication_directories(destination)
            reap_publication_stages(destination)
            media.reap_intermediates(self.root)
            (self.root / "discovery.iso").unlink(missing_ok=True)
            self.phase = "media"
            with media.verified_source(self.request) as held:
                source = media.ssh_sources.inspect(held, self.request["bootMedia"]["size"], media.native)
                peak = source["rootSize"] + media.ssh_sources.MAX_BUNDLE + media.MAX_BOOT_GROWTH
                with media.construction(ROOT, self.root, destination, self.request["bootMedia"]["size"], peak):
                    try:
                        image = media.remaster(held, self.root, self.payload(), source)
                        built()
                        with self.progress("publish-media"):
                            self.phase = "publication"
                            publish_image(image, destination / "discovery.iso", media.publication_bound(self.request["bootMedia"]["size"]))
                            media.native(["/usr/bin/chcon", "--reference", str(destination.parents[5]), "--recursive", str(destination)])
                            os.fsync(self.lock)
                    finally:
                        (self.root / "discovery.iso").unlink(missing_ok=True)

    def publication_directories(self, destination):
        private = Path(self.request["private"]["path"])
        suffix = ("private", "os", "discovery", self.binding["machine"], self.request["identity"]["ownershipId"])
        if (
            not private.is_absolute() or ".." in private.parts or private.parts[-len(suffix):] != suffix
            or destination.parent != private or re.fullmatch(r"[0-9a-f]{64}", destination.name) is None
        ):
            raise ValueError("discovery publication path")
        serving = private.parents[len(suffix) - 1]
        # Never create or chmod the serving root or its unrelated ancestors.
        records.directory(serving, False, None)
        flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
        parent = os.open(serving, flags)
        try:
            for name in (*suffix, destination.name):
                try:
                    os.mkdir(name, 0o700, dir_fd=parent)
                except FileExistsError:
                    pass
                child = os.open(name, flags, dir_fd=parent)
                try:
                    info = os.fstat(child)
                    if not stat.S_ISDIR(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
                        raise records.Refused("custody-directory")
                    # Resume a crash after restrictive creation, only inside
                    # the frozen private subtree. Preserve other safe modes.
                    if stat.S_IMODE(info.st_mode) == 0o700:
                        os.fchmod(child, 0o711)
                    os.fsync(child)
                    os.fsync(parent)
                except BaseException:
                    os.close(child)
                    raise
                os.close(parent)
                parent = child
        finally:
            os.close(parent)

    def client(self):
        config, port = self.request["controller"], self.request["machinePort"]
        user = records.read(Path(self.material[port["userVariable"]])).decode()
        password = records.read(Path(self.material[port["passwordVariable"]])).decode()
        ca_variable = port.get("caVariable", "")
        ca = records.read(Path(self.material[ca_variable])).decode() if ca_variable and self.material.get(ca_variable) else ""
        return redfish_control.Client(config["endpoint"], user, password, verify=True, ca_data=ca, verification=config.get("tlsVerification", ""))

    def target(self, client):
        identity = client.identity()
        if identity["UUID"].strip().lower() != self.binding["uuid"]:
            raise ValueError("discovery controller identity")
        macs, failures = client.hardware_addresses()
        if failures and client.unanswered is True:
            raise Unanswered("discovery controller identity")
        if failures or macs != self.binding["macs"]:
            raise ValueError("discovery controller identity")
        return client.power_state()

    def pull(self):
        """Read only the forced inventory command through this boot's SSH key."""
        data, cause = ssh.pull(self.root, self.request)
        if cause:
            now = time.monotonic()
            if cause != getattr(self, "ssh_cause", "") or now - getattr(self, "ssh_notice", 0) >= 30:
                progress.retry(getattr(self, "report_progress", None), cause)
                self.ssh_cause, self.ssh_notice = cause, now
        return data

    def owned_running(self, url):
        client = self.client()
        power = self.target(client)
        if power == "Off":
            raise ValueError("discovery target stopped before its inventory")
        if not redfish_discovery.image_matches(client.inserted(), url):
            raise ValueError("discovery lost ownership of the running boot")

    def ownership(self, url, missed):
        """One ownership check: the checks in a row the controller left unanswered, counting this one.

        Only the controller not answering is tolerated, up to OWNERSHIP_MISSES in
        a row; an answer that is wrong, or a failure that is not a missing
        answer, ends the wait at once."""
        try:
            self.owned_running(url)
        except (Unanswered, redfish_control.ControllerError) as error:
            if not getattr(error, "transient", True) or missed >= OWNERSHIP_MISSES:
                raise
            return missed + 1
        return 0

    def receive(self):
        existing = self.report()
        if existing is not None:
            self.skip("await-answer", "receive-inventory")
            return existing
        unused, url = self.publication()
        del unused
        deadline = time.monotonic() + self.request["deadlineSeconds"]
        checked, missed = time.monotonic(), 0
        self.phase = "inventory"
        with self.progress("await-answer"):
            while True:
                answer = self.pull()
                if answer is not None:
                    break
                if time.monotonic() >= deadline:
                    raise ValueError("discovery report deadline")
                if time.monotonic() - checked >= OWNERSHIP_SECONDS:
                    missed = self.ownership(url, missed)
                    checked = time.monotonic()
                time.sleep(POLL_SECONDS)
        with self.progress("receive-inventory"):
            if self.validate_report(answer)["source"] != "linux":
                raise ValueError("foreign discovery report")
            records.write(self.root / "report.json", answer)
            os.fsync(self.lock)
        return answer

    def start(self):
        self.phase = "controller"
        client = self.client()
        power = self.target(client)
        destination, url = self.publication()
        del destination
        if power == "On":
            if not self.booted() or not redfish_discovery.image_matches(client.inserted(), url):
                raise ValueError("discovery target is already running")
            ssh.validate(self.root / "ssh", self.request, ssh.policy(), media.native)
            self.skip(*BOOT_GROUPS)
            return  # The original RAM worker is still booting or serving.
        if power != "Off":
            raise ValueError("discovery target power is unknown")
        self.mark_boot()
        self.prepare_ssh()
        self.publish()
        self.phase = "controller"
        client = self.client()
        if self.target(client) != "Off":
            raise ValueError("discovery target started before insertion")
        inserted = client.inserted()
        if inserted != "" and not redfish_discovery.image_matches(inserted, url):
            raise ValueError("foreign virtual media")
        certificate = records.read(Path(self.material["artifactCertificate"])).decode()
        self.phase = "media-delivery"
        with self.progress("verify-delivery"):
            listener_probe(url, certificate)
        self.phase = "media-insertion"
        virtual = self.request["controller"]["virtualMedia"]
        with self.progress("insert-media"):
            client.insert(url, virtual["trust"], certificate, private=True, enable_verification=virtual["enableVerification"])
        self.phase = "boot-selection"
        with self.progress("select-boot"):
            client.boot_once("Cd")
        self.phase = "power-on"
        with self.progress("power-on"):
            client.power("On", "On")

    def cleanup(self):
        """Stop only our RAM-only boot through the BMC, then eject its media."""
        self.phase = "cleanup"
        deadline = time.monotonic() + 600
        client = self.client()
        unused, url = self.publication()
        del unused
        with self.progress("power-off"):
            while self.target(client) != "Off":
                if not redfish_discovery.image_matches(client.inserted(), url):
                    raise ValueError("discovery lost ownership of the running boot")
                client.power("ForceOff", "Off")
                if time.monotonic() >= deadline:
                    raise ValueError("discovery poweroff deadline")
                time.sleep(3)
                client = self.client()
        with self.progress("eject-media"):
            inserted = client.inserted()
            if inserted != "" and not redfish_discovery.image_matches(inserted, url):
                raise ValueError("foreign virtual media during cleanup")
            virtual = self.request["controller"]["virtualMedia"]
            certificate = records.read(Path(self.material["artifactCertificate"])).decode()
            client.eject(virtual["restoreVerification"], virtual["removeCertificate"], certificate)
        directory, unused = self.publication()
        del unused
        (directory / "discovery.iso").unlink(missing_ok=True)
        if directory.exists():
            records.directory(directory, False, None)
            reap_publication_stages(directory)
            directory.rmdir()
        if directory.parent.exists():
            records.directory(directory.parent, False, None)
            parent = os.open(directory.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
            try:
                os.fsync(parent)
            finally:
                os.close(parent)

    def finish(self, complete):
        proof = {"version": VERSION, "request": self.digest, "completed": complete, "cleaned": True}
        if complete:
            proof["report"] = json.loads(self.report())
            if "agent" in self.request:
                proof["bootStartedAt"] = self.boot_started_at()
        # Cleanup never deletes the immutable raw receipt or its provenance.
        # Commit external cleanup before deleting transport material. A retry
        # can then finish local deletion without recreating a partial key pair.
        records.write(self.root / "completed.json", canonical_json.canonical(proof))
        return self.finish_local()

    def finish_local(self):
        self.load()
        proof = self.completion()
        if proof is None:
            raise ValueError("discovery external cleanup is unproved")
        self.reap()
        if not (self.root / "sealed.json").exists():
            records.write(self.root / "sealed.json", canonical_json.canonical(self.seal(proof)))
        return self.evidence()

    def reap(self):
        media.reap_intermediates(self.root)
        ssh.reap_stages(self.root)
        if (self.root / "ssh").exists():
            ssh.remove(self.root / "ssh")
        for name in ("discovery.iso", "patched.iso", "initrd-0", "initrd-1"):
            (self.root / name).unlink(missing_ok=True)

    def apply(self):
        if (self.root / "completed.json").exists():
            self.skip(*progress.GROUPS[:-1])
            with self.progress("seal-cleanup"):
                before = self.finish_local()
            if not before["completed"]:
                raise ValueError("discovery was removed")
            return before
        with self.progress("inspect-target"):
            self.prepare()
            before = self.evidence()
        if before["cleaned"]:
            if not before["completed"]:
                raise ValueError("discovery was removed")
            return before
        report = self.report()
        if report is None and not self.booted() and self.request["inventory"] == "automatic":
            with self.progress("read-bmc-inventory"):
                report = self.read_bmc()
        else:
            self.skip("read-bmc-inventory")
        if report is not None and not self.booted():
            # No boot effect exists: nothing to stop, eject or unpublish.
            self.skip(*BOOT_GROUPS, "await-answer", "receive-inventory", "power-off", "eject-media")
            with self.progress("seal-cleanup"):
                return self.finish(True)
        if report is None:
            self.start()
        else:
            self.skip(*BOOT_GROUPS)
        self.receive()
        self.cleanup()
        with self.progress("seal-cleanup"):
            return self.finish(True)

    def destroy(self):
        # Completed discovery never inspects or stops an OS installed later.
        if (self.root / "completed.json").exists():
            self.skip("inspect-target", "power-off", "eject-media")
            with self.progress("seal-cleanup"):
                return self.finish_local()
        with self.progress("inspect-target"):
            if not (self.root / "custody.json").exists():
                self.remove_unprepared()
            before = self.evidence()
        if before["cleaned"]:
            self.reap()
            self.skip("power-off", "eject-media", "seal-cleanup")
            return before
        if self.booted():
            self.cleanup()
        else:
            self.skip("power-off", "eject-media")  # No boot effect was ever started.
        with self.progress("seal-cleanup"):
            return self.finish(False)

    def remove_unprepared(self):
        # A kill before custody was committed cannot have published or booted
        # our image. Still prove absence at the external boundaries: missing
        # local custody alone is never permission to stop a running machine.
        self.prove_unprepared()
        records.write(
            self.root / "custody.json",
            canonical_json.canonical({"binding": self.binding, "token": secrets.token_hex(32)}),
        )
        return self.finish(False)

    def prove_unprepared(self):
        self.phase = "controller"
        client = self.client()
        if self.target(client) != "Off" or client.inserted() != "":
            raise ValueError("missing discovery custody has unresolved external ownership")
        parent = Path(self.request["private"]["path"])
        if parent.exists():
            records.directory(parent, False, None)
            if next(parent.iterdir(), None) is not None:
                raise ValueError("missing discovery custody has unresolved publication")


def publish_image(source, destination, maximum):
    stage = destination.parent / (".stage-" + secrets.token_hex(16))
    source_fd = os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    target_fd = None
    try:
        info = os.fstat(source_fd)
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError("discovery publication file")
        if not 0 < info.st_size <= maximum:
            raise ValueError("discovery publication size")
        try:
            os.rename(source, stage)
        except OSError as error:
            if error.errno != errno.EXDEV:
                raise
            target_fd = copy_image(source_fd, stage, info.st_size)
        completed = source_fd if target_fd is None else target_fd
        os.fchmod(completed, 0o640)
        os.fsync(completed)
        os.replace(stage, destination)
        directory = os.open(destination.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
        source.unlink(missing_ok=True)
        directory = os.open(source.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        os.close(source_fd)
        if target_fd is not None:
            os.close(target_fd)
        stage.unlink(missing_ok=True)


def copy_image(source_fd, stage, size):
    capacity = os.statvfs(stage.parent)
    if capacity.f_bavail * (capacity.f_frsize or capacity.f_bsize) < size:
        raise OSError(errno.ENOSPC, "discovery publication capacity")
    fd = os.open(stage, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o640)
    try:
        os.fchmod(fd, 0o640)
        remaining = size
        while remaining:
            chunk = os.read(source_fd, min(remaining, 1 << 20))
            if not chunk:
                raise ValueError("discovery publication size")
            remaining -= len(chunk)
            pending = memoryview(chunk)
            while pending:
                written = os.write(fd, pending)
                if written <= 0:
                    raise ValueError("discovery publication copy")
                pending = pending[written:]
        if os.read(source_fd, 1):
            raise ValueError("discovery publication size")
        return fd
    except BaseException:
        os.close(fd)
        raise


def reap_publication_stages(directory):
    with os.scandir(directory) as entries:
        names = [entry.name for entry in islice(entries, 4097)]
    if len(names) > 4096:
        raise ValueError("discovery publication entry bound")
    for name in names:
        if re.fullmatch(r"\.stage-[0-9a-f]{32}", name) is None:
            continue
        path = directory / name
        info = path.lstat()
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1:
            raise ValueError("discovery publication stage")
        path.unlink()


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def listener_probe(url, certificate):
    context, unused = tls_trust.context(certificate)
    del unused
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=context), NoRedirect())
    request = urllib.request.Request(url, headers={"Range": "bytes=0-0"})
    with absolute_deadline.limited(30):
        with opener.open(request, timeout=30) as response:
            if response.status not in (200, 206) or len(response.read(1)) != 1:
                raise ValueError("private discovery listener unavailable")
