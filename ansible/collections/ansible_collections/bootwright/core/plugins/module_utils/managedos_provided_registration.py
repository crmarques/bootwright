"""Converge one provided RHEL host's existing registration onto its declared Satellite."""

from __future__ import annotations

import base64
import binascii
import configparser
import hashlib
import os
import re
import stat

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_lock, provided_ledger
from ansible_collections.bootwright.core.plugins.module_utils import managedos_rhsm_worker as rhsm

RHSM_CONF = "/etc/rhsm/rhsm.conf"
REDHAT_REPO = "/etc/yum.repos.d/redhat.repo"
RESTORE_KEYS = frozenset(("settings", "ca"))
IDENTITY_CEILING = 60
REFRESH_CEILING = 90
MAX_FILE = 1 << 22
MAX_OUTPUT = 1 << 20
OPERATIONS = ("apply", "observe", "release", "inspect")
STATES = ("converged", "unchanged", "diverged", "absent", "unknown", "released", "held")
REFUSALS = ("registration-absent", "registration-foreign", "registration-trust", "registration-trust-path", "registration-unavailable",
            "registration-content-root", "registration-record-foreign", "registration-record-busy", "registration-record-unknown")
SETTINGS = ("server.hostname", "server.port", "server.prefix", "server.insecure", "rhsm.baseurl", "rhsm.repo_ca_cert")
TRUST_TOKENS = tuple(token.lower() for token in rhsm.TRUST_TEXT + tuple(rhsm.TRUST_ERRORS)) + ("unable to verify server's identity",)
FOREIGN = re.compile(r"\b(?:401|404|410)\b|could not be found|has been deleted|unauthorized|invalid credentials", re.IGNORECASE)
IDENTITY_LINE = "system identity"
URLS = re.compile(r"[\s,]+")


def merged(argv, timeout):
    """The exit code and the command's output, errors included, within MAX_OUTPUT bytes, or None on timeout."""
    try:
        result = bounded_process.run(argv, timeout=timeout, limit=MAX_OUTPUT, environment=dict(rhsm.ENVIRONMENT), cwd="/")
    except bounded_process.Failure as failure:
        if failure.kind == "timeout":
            return None
        raise rhsm.Refused("registration-unavailable", "tooling" if failure.kind == "command" else "service") from None
    return result.code, (result.stdout + b"\n" + result.stderr).decode("utf-8", "replace")


def read_text(path):
    """A regular file's text within MAX_FILE bytes, or None when absent."""
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_CLOEXEC | os.O_NONBLOCK)
    except FileNotFoundError:
        return None
    except OSError:
        raise rhsm.Refused("registration-unavailable", "tooling") from None
    try:
        if not stat.S_ISREG(os.fstat(descriptor).st_mode):
            raise rhsm.Refused("registration-unavailable", "tooling")
        data = rhsm.read_bounded(descriptor, MAX_FILE)
    finally:
        os.close(descriptor)
    if len(data) > MAX_FILE:
        raise rhsm.Refused("registration-unavailable", "tooling")
    return data.decode("utf-8", "replace")


def parsed(text):
    parser = configparser.RawConfigParser(interpolation=None, strict=False, allow_no_value=True)
    try:
        parser.read_string(text or "")
    except configparser.Error:
        raise rhsm.Refused("registration-unavailable", "tooling") from None
    return parser


def read_settings(path):
    """The six settings a registration changes as rhsm.conf holds them; None for one it does not set."""
    parser = parsed(read_text(path))
    settings = {}
    for name in SETTINGS:
        section, key = name.split(".")
        settings[name] = parser.get(section, key, fallback=None)
    return settings


def declared(satellite, ca):
    return {"server.hostname": satellite["hostname"], "server.port": "443", "server.prefix": "/rhsm", "server.insecure": "0",
            "rhsm.baseurl": satellite["contentBaseURL"], "rhsm.repo_ca_cert": ca}


def restore_settings(guest, recorded):
    """The one subscription-manager config call that returns rhsm.conf to the recorded settings."""
    options = ["--" + name + "=" + recorded[name] for name in SETTINGS if recorded[name] is not None]
    removals = ["--remove=" + name for name in SETTINGS if recorded[name] is None]
    code = guest.run([rhsm.SUBSCRIPTION_MANAGER, "config"] + options + removals, rhsm.CONFIG_CEILING)
    return code == 0


def prior_ca(guest, bundle):
    """The CA path's raw bytes or None when absent, and whether it already holds the bundle as trust publishes it.

    A link, a file that is not regular or one larger than a bundle refuses before any change."""
    parent = guest.ca_parent()
    try:
        try:
            descriptor = os.open(os.path.basename(guest.ca), os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=parent)
        except FileNotFoundError:
            return None, False
        except OSError:
            raise rhsm.unopened("file", os.path.basename(guest.ca), parent) from None
        try:
            status = os.fstat(descriptor)
            if not stat.S_ISREG(status.st_mode):
                raise rhsm.unsafe("file", "not-regular")
            data = rhsm.read_bounded(descriptor, rhsm.MAX_BUNDLE)
        except OSError:
            raise rhsm.Refused("registration-unavailable", "tooling") from None
        finally:
            os.close(descriptor)
    finally:
        os.close(parent)
    if len(data) > rhsm.MAX_BUNDLE:
        raise rhsm.unsafe("file", "too-large")
    published = status.st_uid == guest.owner and status.st_gid == guest.group and stat.S_IMODE(status.st_mode) == 0o644
    return data, published and data == bundle


def restore_ca(guest, previous):
    """Return the CA path to the recorded bytes, unlinking a file that was not there before; True when it holds them."""
    parent = guest.ca_parent()
    try:
        if previous is None:
            try:
                os.unlink(os.path.basename(guest.ca), dir_fd=parent)
            except FileNotFoundError:
                pass
            os.fsync(parent)
        elif guest.present_ca(parent) != previous:
            guest.publish_ca(parent, previous)
        return True
    except (rhsm.Refused, OSError):
        return False
    finally:
        os.close(parent)


def current_ca(guest):
    """The bytes at the CA path, None when absent or not safely readable."""
    try:
        parent = guest.ca_parent()
    except rhsm.Refused:
        return None
    try:
        return guest.present_ca(parent)
    except (rhsm.Refused, OSError):
        return None
    finally:
        os.close(parent)


def classify(answer):
    """The refusal for a failed identity proof, read from the command's own words and never returned."""
    if answer is None:
        return rhsm.Refused("registration-unavailable", "timeout")
    text = answer[1].lower()
    if any(token in text for token in TRUST_TOKENS):
        return rhsm.Refused("registration-trust")
    if FOREIGN.search(text):
        return rhsm.Refused("registration-foreign")
    return rhsm.Refused("registration-unavailable", "service")


def identity_of(output):
    for line in output.splitlines():
        key, separator, value = line.partition(":")
        if separator and key.strip() == IDENTITY_LINE:
            return value.strip()
    return None


def prove_consumer(capture, consumer):
    answer = capture([rhsm.SUBSCRIPTION_MANAGER, "identity"], IDENTITY_CEILING)
    if answer is None or answer[0] != 0 or identity_of(answer[1]) != consumer:
        raise classify(answer)


def content_root_holds(repo, root):
    """Whether redhat.repo holds a repository and every base URL of every one begins with the content root and '/'."""
    parser = parsed(read_text(repo))
    prefix = root.rstrip("/") + "/"
    sections = parser.sections()
    for section in sections:
        urls = [url for url in URLS.split(parser.get(section, "baseurl", fallback=None) or "") if url]
        if not urls or not all(url.startswith(prefix) for url in urls):
            return False
    return bool(sections)


def regenerate(capture, repo, root):
    for argv, ceiling in (([rhsm.SUBSCRIPTION_MANAGER, "refresh"], REFRESH_CEILING),
                          ([rhsm.SUBSCRIPTION_MANAGER, "repos", "--list-enabled"], rhsm.REPOSITORIES_CEILING)):
        answer = capture(argv, ceiling)
        if answer is None:
            raise rhsm.Refused("registration-unavailable", "timeout")
        if answer[0] != 0:
            raise rhsm.Refused("registration-unavailable", "service")
    if not content_root_holds(repo, root):
        raise rhsm.Refused("registration-content-root")


class Host:
    """One provided host's registration files and commands; every dependency is injectable."""

    def __init__(self, guest=None, capture=merged, conf=RHSM_CONF, repo=REDHAT_REPO, directory=provided_ledger.DIRECTORY, lock_root=host_lock.ROOT):
        self.guest = guest if guest is not None else rhsm.Guest()
        self.capture = capture
        self.conf = conf
        self.repo = repo
        self.directory = directory
        self.lock_root = lock_root

    def converged(self, satellite):
        return (read_settings(self.conf) == declared(satellite, self.guest.ca) and current_ca(self.guest) == satellite["caBundle"]
                and content_root_holds(self.repo, satellite["contentBaseURL"]))

    def observe(self, satellite, stamp, block):
        """What the host holds of the registration block; a read the host did not answer is `unknown`, never a partial effect."""
        present, consumer = self.guest.certificate()
        unknown = {"changed": False, "consumer": "", "state": "unknown", "postcondition": False, "recorded": True}
        try:
            own = provided_ledger.read_own("registration", stamp, block, self.directory, self.guest.owner)
        except provided_ledger.Refused:
            return unknown
        if own is not None and own["state"] == "pending":
            return {"changed": False, "consumer": consumer or "", "state": "diverged", "postcondition": False, "recorded": True}
        if not present:
            return {"changed": False, "consumer": "", "state": "absent", "postcondition": False, "recorded": own is not None}
        try:
            converged = consumer is not None and self.converged(satellite)
        except rhsm.Refused:
            return unknown
        return {"changed": False, "consumer": consumer or "", "state": "converged" if converged else "diverged", "postcondition": converged,
                "recorded": own is not None}

    def apply(self, satellite, digest, stamp, block, rollback=False):
        present, consumer = self.guest.certificate()
        if not present:
            raise rhsm.Refused("registration-absent")
        if consumer is None:
            raise rhsm.Refused("registration-foreign")
        with provided_ledger.Ledger("registration", stamp, block, digest, rollback, self.directory, self.lock_root, self.guest.owner) as ledger:
            return self.converge(ledger, satellite, consumer)

    def converge(self, ledger, satellite, consumer):
        settings = read_settings(self.conf)
        previous, published = prior_ca(self.guest, satellite["caBundle"])
        configured = not published or settings != declared(satellite, self.guest.ca)
        own = ledger.own
        outstanding = own is not None and own["state"] == "pending"
        if (configured or ledger.foreign) and own is None:
            ledger.begin(settings_of(settings, previous), {"settings": settings, "ca": encoded(previous)})
        elif configured and own["state"] == "applied":
            ledger.amend({"settings": settings, "ca": encoded(previous)}, pending=True)
        try:
            if configured:
                self.guest.trust(satellite["caBundle"])
                self.guest.configure(satellite)
            prove_consumer(self.capture, consumer)
        except rhsm.Refused as refused:
            if ledger.own is not None and (configured or outstanding):
                self.rollback(ledger.own["restore"], refused)
            raise
        regenerate(self.capture, self.repo, satellite["contentBaseURL"])
        if ledger.own is not None and ledger.own["state"] == "pending":
            ledger.settle(settings_of(read_settings(self.conf), current_ca(self.guest), current=True))
        changed = configured or outstanding
        return {"changed": changed, "consumer": consumer, "state": "converged" if changed else "unchanged", "postcondition": True,
                "recorded": ledger.own is not None}

    def rollback(self, restore, refused):
        """Return the host to the recorded settings and CA; the record stays pending, so the next apply of this block resumes it."""
        recorded, ca = decoded_restore(restore)
        restored = restore_settings(self.guest, recorded)
        restored = restore_ca(self.guest, ca) and restored
        if not restored and not refused.detail:
            refused.detail = "settings-not-restored"


def bounded(value):
    """A setting value as the record reports it: the value within the ledger's bound, else its digest."""
    if value is None or len(value) <= provided_ledger.MAX_VALUE:
        return value
    return "sha256:" + hashlib.sha256(value.encode("utf-8")).hexdigest()


def settings_of(settings, ca, current=False):
    """The declared settings of the registration step; a settle passes bare values, a beginning their classes."""
    values = {name: bounded(settings[name]) for name in SETTINGS}
    values["repo-ca-file"] = None if ca is None else hashlib.sha256(ca).hexdigest()
    if current:
        return values
    return {name: ("file" if name == "repo-ca-file" else "setting", value) for name, value in values.items()}


def encoded(ca):
    return None if ca is None else base64.b64encode(ca).decode("ascii")


def decoded_restore(restore):
    """The settings and CA bytes a record's restore holds; a restore this step did not write refuses unknown."""
    unreadable = rhsm.Refused("registration-record-unknown", detail="restore")
    if not isinstance(restore, dict) or set(restore) != RESTORE_KEYS:
        raise unreadable
    settings, ca = restore["settings"], restore["ca"]
    if not isinstance(settings, dict) or set(settings) != set(SETTINGS):
        raise unreadable
    if any(item is not None and (not isinstance(item, str) or "\0" in item) for item in settings.values()):
        raise unreadable
    if ca is not None:
        try:
            ca = base64.b64decode(ca, validate=True) if isinstance(ca, str) else None
        except (binascii.Error, ValueError):
            ca = None
        if ca is None or len(ca) > rhsm.MAX_BUNDLE:
            raise unreadable
    return settings, ca


def satellite_of(hostname, content_base_url, ca_bundle):
    try:
        rhsm.ca_bundle(ca_bundle)
    except rhsm.Refused:
        raise rhsm.Refused("registration-trust", detail="bundle") from None
    try:
        return rhsm.satellite_of({"hostname": hostname, "contentBaseURL": content_base_url, "caBundle": ca_bundle})
    except rhsm.Refused:
        raise rhsm.Refused("registration-unavailable", detail="input") from None


def stamp_of(stamp):
    try:
        return provided_ledger.stamp_of(stamp.get("context"), stamp.get("ownership"), stamp.get("operation")) if isinstance(stamp, dict) else None
    except ValueError:
        return None


def execute(operation, digest, hostname, content_base_url, ca_bundle, stamp, block, rollback=False, destroy="", host=None):
    stamp = stamp_of(stamp)
    if operation not in OPERATIONS or not isinstance(digest, str) or not rhsm.DIGEST.fullmatch(digest) or os.geteuid() != 0 or stamp is None:
        raise rhsm.Refused("registration-unavailable", "authority")
    if not isinstance(block, str) or not provided_ledger.BLOCK.fullmatch(block) or not isinstance(rollback, bool):
        raise rhsm.Refused("registration-unavailable", detail="input")
    host = host if host is not None else Host()
    try:
        if operation in ("release", "inspect"):
            if (operation == "release") != bool(destroy):
                raise rhsm.Refused("registration-unavailable", detail="input")
            answer = provided_ledger.release("registration", stamp, block, destroy, host.directory, host.lock_root, host.guest.owner)
            state = "released" if answer["released"] else "held" if answer["held"] else "absent"
            return {"changed": False, "consumer": "", "state": state, "postcondition": True,
                    "settings": answer["settings"]}
        satellite = satellite_of(hostname, content_base_url, ca_bundle)
        return host.observe(satellite, stamp, block) if operation == "observe" else host.apply(satellite, digest, stamp, block, rollback)
    except provided_ledger.Refused as refused:
        raise rhsm.Refused(refused.reason, detail=refused.detail) from None
    except ValueError:
        raise rhsm.Refused("registration-unavailable", detail="input") from None
