#!/usr/bin/python
"""Verify an OpenShift release's signatures with the declared signers through the host's skopeo before it is copied."""

from __future__ import annotations

DOCUMENTATION = r"""
module: infrastructureservices_mirror_release_signature
short_description: Verify a release's signatures with its declared signers before the mirror copies it
version_added: "0.1.0"
description:
  - Resolves the release to the manifest digest C(quay.io) serves for its pinned digest or else its version's tag, with
    C(skopeo inspect --raw), and returns that digest, which the copy then reads the release by.
  - Each declared signer is checked by C(skopeo copy) of the release by that digest into the run's private scratch under
    a rendered C(policy.json) that rejects everything but one requirement, spelled as the signer is declared,
    C(sigstoreSigned) or C(signedBy) with the signer's key and the release's version tag as its exact signed identity.
    skopeo judges the policy before it reads any layer, so a refusal reads only the manifest and the signatures.
  - A C(sigstoreSigned) signer's check reads the sigstore signatures attached to the release on C(quay.io), through a
    rendered registries.d. Before the first C(signedBy) signer's check, the simple signatures of the digest are read
    from the publisher's signature stores through the frozen egress route over verified HTTPS and staged in the run's
    scratch in the lookaside layout, which a second rendered registries.d names, because the stores' layout is not it.
  - The first signer whose signature verifies is returned. Every skopeo run has a private home, XDG directories,
    temporary directory, empty certificate directory, empty registry configuration and the rendered policy and
    registries.d, and reads no credential. skopeo 1.22 still reads the host's C(/etc/containers/registries.conf.d)
    drop-ins beside that configuration, with no option to skip them, so before any run a drop-in that names C(quay.io),
    or a wildcard covering it, as a registry prefix, location or V1 registry list refuses C(registry-configuration).
  - Everything it writes lies in one private directory beneath the run directory, removed whatever the result.
options:
  release:
    description: The frozen release, with repository, components, tag, version and an optional digest.
    type: dict
    required: true
  signature:
    description: The frozen signature request, with identity, signers and stores.
    type: dict
    required: true
  egress:
    description: The frozen route, with httpProxy, httpsProxy and noProxy.
    type: dict
    required: true
    suboptions:
      httpProxy:
        description: The proxy for HTTP requests; empty or omitted when none.
        type: str
        default: ''
      httpsProxy:
        description: The proxy for HTTPS requests; empty or omitted for direct access.
        type: str
        default: ''
      noProxy:
        description: The destinations reached directly despite the proxy.
        type: list
        elements: str
        required: true
  scratch:
    description: The private run directory the role created.
    type: path
    required: true
  timeout:
    description: The seconds one read of a signature store may take.
    type: int
    default: 60
author:
  - Bootwright contributors (@crmarques)
"""
EXAMPLES = r"""
- name: Verify the release's signatures before the copy
  bootwright.core.infrastructureservices_mirror_release_signature:
    release: '{{ request.release }}'
    signature: '{{ request.signature }}'
    egress: '{{ request.egress }}'
    scratch: '{{ scratch }}'
"""
RETURN = r"""
digest:
  description: The manifest digest whose signature verified, which the copy reads the release by.
  returned: success
  type: str
signer:
  description: The name of the declared signer whose signature verified.
  returned: success
  type: str
reason:
  description: The refusal a failure names.
  returned: failure
  type: str
"""

import base64
import contextlib
import hashlib
import json
import os
import re
import shutil
import stat

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, controller_files, private_files

SKOPEO = "/usr/bin/skopeo"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
RELEASE = "quay.io/openshift-release-dev/ocp-release"
QUAY = "quay.io"
DROP_INS = "/etc/containers/registries.conf.d"
MAX_DROP_IN = 1 << 20
STORES = ("https://storage.googleapis.com/openshift-release/official/signatures/openshift/release",
          "https://mirror.openshift.com/pub/openshift-v4/signatures/openshift/release")
SIGSTORE = "sigstoreSigned"
SIMPLE = "signedBy"
DIGEST = re.compile(r"sha256:[0-9a-f]{64}\Z")
VERSION = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]*)?\Z")
NAME = re.compile(r"[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\Z")
MAX_SIGNERS = 8
MAX_SIGNATURES = 8
MAX_SIGNATURE = 64 << 10
MAX_MANIFEST = 4 << 20
MAX_KEY = 64 << 10
OUTPUT = 4 << 20
# A refusal reads the manifest and the signatures alone; an accepted check also reads the release image's layers.
READ_SECONDS = 5 * 60
COPY_SECONDS = 30 * 60
# The refusal a failed check names, the strongest first: a signature of a declared key for another release, one no key
# verifies, no signature at a source that answered, and no source that answered.
RANKED = ("signature-identity", "signature-invalid", "signature-missing", "signature-unreachable")
UNREACHABLE = ("dial tcp", "no such host", "connection refused", "i/o timeout", "TLS handshake", "pinging container registry",
               "connection reset", "timeout awaiting", "network is unreachable", "requested access to the resource is denied",
               "manifest unknown", "Too Many Requests", "502 Bad Gateway", "503 Service Unavailable", "did not finish within its bounds")
# The registries.d each kind of signer reads its signatures through: quay.io's sigstore attachments, or the
# simple signatures this run staged from the publisher's stores in the lookaside layout skopeo reads.
ATTACHMENTS = "registries.d-sigstore"
LOOKASIDE = "registries.d-lookaside"


class Refused(Exception):
    """A failure the runner reports under its own refusal."""

    def __init__(self, reason, message):
        super().__init__(message)
        self.reason = reason


class Unreachable(Exception):
    """A signature store that did not answer."""


def signer_checked(signer):
    if not isinstance(signer, dict) or not isinstance(signer.get("name"), str) or NAME.match(signer["name"]) is None:
        raise ValueError("a signer is not named")
    if set(signer) != {"name", "type", "keyData"}:
        raise ValueError("signer %s holds another field than its name, type and key" % signer["name"])
    key, kind = signer.get("keyData"), signer.get("type")
    marker = {SIGSTORE: "-----BEGIN PUBLIC KEY-----", SIMPLE: "-----BEGIN PGP PUBLIC KEY BLOCK-----"}.get(kind)
    if marker is None or not isinstance(key, str) or not key.startswith(marker) or len(key) > MAX_KEY:
        raise ValueError("signer %s holds no public key of its type" % signer["name"])
    return {"name": signer["name"], "type": kind, "keyData": key}


def checked(release, signature):
    """The release reference, its expected identity and its signers, each as the frozen request names them."""
    version, digest = release.get("version"), release.get("digest") or ""
    if (release.get("repository") != RELEASE or not isinstance(version, str) or VERSION.match(version) is None
            or release.get("tag") != version + "-x86_64" or digest and DIGEST.match(digest) is None):
        raise ValueError("the request names another release than quay.io's by its version's tag")
    identity = RELEASE + ":" + release["tag"]
    signers = signature.get("signers")
    if signature.get("identity") != identity or tuple(signature.get("stores") or ()) != STORES:
        raise ValueError("the signature request names another identity or store than the release's")
    if not isinstance(signers, list) or not 0 < len(signers) <= MAX_SIGNERS:
        raise ValueError("the signature request names no bounded list of signers")
    checked_signers = [signer_checked(signer) for signer in signers]
    if len({signer["name"] for signer in checked_signers}) != len(checked_signers):
        raise ValueError("the signature request names a signer twice")
    return (RELEASE + "@" + digest) if digest else (RELEASE + ":" + release["tag"]), identity, checked_signers


def workspace(scratch):
    """A private directory beneath the role's run directory, with everything skopeo reads instead of the host's own."""
    status = os.lstat(scratch)
    if not stat.S_ISDIR(status.st_mode) or status.st_uid != os.geteuid() or status.st_mode & 0o077:
        raise ValueError("the run directory is not this user's private directory")
    root = os.path.join(scratch, "signature")
    os.mkdir(root, 0o700)
    paths = {"root": root}
    for name in ("home", "config", "cache", "data", "runtime", "tmp", "certs.d", ATTACHMENTS, LOOKASIDE, "lookaside"):
        paths[name] = os.path.join(root, name)
        os.mkdir(paths[name], 0o700)
    for name in ("registries.conf", "containers.conf"):
        paths[name] = os.path.join(root, name)
        private_files.write(paths[name], b"")
    paths["reject"] = os.path.join(root, "reject.json")
    private_files.write(paths["reject"], json.dumps({"default": [{"type": "reject"}]}))
    private_files.write(os.path.join(paths[ATTACHMENTS], "release.yaml"),
                        json.dumps({"docker": {RELEASE: {"use-sigstore-attachments": True}}}, sort_keys=True))
    private_files.write(os.path.join(paths[LOOKASIDE], "release.yaml"),
                        json.dumps({"docker": {RELEASE: {"lookaside": "file://" + paths["lookaside"]}}}, sort_keys=True))
    return paths


def environment(paths, egress):
    """The fixed environment of every skopeo run: the run's own home and configuration, and the frozen route."""
    values = dict(ENVIRONMENT, HOME=paths["home"], XDG_CONFIG_HOME=paths["config"], XDG_CACHE_HOME=paths["cache"],
                  XDG_DATA_HOME=paths["data"], XDG_RUNTIME_DIR=paths["runtime"], TMPDIR=paths["tmp"],
                  CONTAINERS_CONF=paths["containers.conf"], CONTAINERS_REGISTRIES_CONF=paths["registries.conf"])
    for name, key in (("http_proxy", "httpProxy"), ("https_proxy", "httpsProxy")):
        values[name] = values[name.upper()] = egress.get(key) or ""
    values["no_proxy"] = values["NO_PROXY"] = ",".join(egress.get("noProxy") or [])
    return values


def global_arguments(paths, policy, registries):
    return [SKOPEO, "--policy", policy, "--registries.d", paths[registries], "--registries-conf", paths["registries.conf"],
            "--tmpdir", paths["tmp"]]


def classified(errors):
    """The refusal skopeo's failure names; whatever it does not name is a signature that did not verify."""
    if re.search(r"Signature for identity \S+ is not accepted", errors):
        return "signature-identity"
    if "no signature exists" in errors:
        return "signature-missing"
    if any(marker in errors for marker in UNREACHABLE):
        return "signature-unreachable"
    return "signature-invalid"


def resolved(run, paths, reference, pinned):
    """The digest of the manifest quay.io serves for the reference, which every check and the copy then read by."""
    argv = global_arguments(paths, paths["reject"], ATTACHMENTS) + ["inspect", "--raw", "--no-creds", "--retry-times", "2",
                                                                    "--cert-dir", paths["certs.d"], "docker://" + reference]
    code, output, _errors = run(argv, READ_SECONDS)
    manifest = output.encode("utf-8", "surrogateescape")
    if code != 0 or not manifest or len(manifest) > MAX_MANIFEST:
        raise Refused("signature-unreachable", "the release %s could not be read from %s" % (reference, RELEASE))
    digest = "sha256:" + hashlib.sha256(manifest).hexdigest()
    if pinned and digest != pinned:
        raise Refused("release-digest-mismatch", "quay.io served another manifest than the pinned %s" % pinned)
    return digest


def requirement(signer, identity):
    """The policy.json requirement naming this signer's key alone and the release's version tag as the signed identity."""
    requirement = {"type": signer["type"], "keyData": base64.b64encode(signer["keyData"].encode("ascii")).decode("ascii"),
                   "signedIdentity": {"type": "exactReference", "dockerReference": identity}}
    if signer["type"] == SIMPLE:
        requirement["keyType"] = "GPGKeys"
    return requirement


def policy_verified(run, paths, signer, digest, identity):
    """Whether skopeo accepts the release by digest under a policy naming this signer's key alone, else its refusal.

    skopeo judges the policy after reading the manifest and the signatures and before any layer, so a refusal reads
    nothing more; an accepted release is copied into the run's scratch and removed.
    """
    policy = os.path.join(paths["root"], "policy-%s.json" % signer["name"])
    private_files.write(policy, json.dumps({"default": [{"type": "reject"}], "transports": {"docker": {RELEASE: [requirement(signer, identity)]}}},
                                           sort_keys=True))
    target = os.path.join(paths["root"], "verified")
    registries = ATTACHMENTS if signer["type"] == SIGSTORE else LOOKASIDE
    argv = global_arguments(paths, policy, registries) + ["copy", "--quiet", "--src-no-creds", "--src-cert-dir", paths["certs.d"],
                                                          "--retry-times", "2", "--remove-signatures",
                                                          "docker://%s@%s" % (RELEASE, digest), "dir:" + target]
    try:
        code, _output, errors = run(argv, COPY_SECONDS)
    finally:
        shutil.rmtree(target, ignore_errors=True)
    return None if code == 0 else classified(errors)


def staged(fetch, paths, digest):
    """Stage each store's simple signatures of the digest where skopeo's lookaside reads them; return what was found.

    The publisher's stores keep signature-N beneath sha256=<hex>; skopeo's lookaside keeps it beneath the
    repository's path and @sha256=<hex>, numbered from one without a gap, so each distinct signature is staged once.
    """
    directory = os.path.join(paths["lookaside"], RELEASE.split("/", 1)[1] + "@sha256=" + digest[len("sha256:"):])
    os.makedirs(directory, 0o700)
    signatures, outcomes = [], []
    for store in STORES:
        try:
            found = stored(fetch, store, digest)
        except Unreachable:
            outcomes.append("signature-unreachable")
            continue
        outcomes.append("signature-missing")
        signatures.extend(body for body in found if body not in signatures)
    for number, body in enumerate(signatures[:MAX_SIGNATURES], start=1):
        private_files.write(os.path.join(directory, "signature-%d" % number), body)
    return bool(signatures), ranked(outcomes)


def stored(fetch, store, digest):
    """The simple signatures one store holds for the digest, signature-1 onwards until the first it lacks."""
    signatures = []
    for number in range(1, MAX_SIGNATURES + 1):
        body = fetch("%s/sha256=%s/signature-%d" % (store, digest[len("sha256:"):], number))
        if body is None:
            break
        signatures.append(body)
    return signatures


def ranked(outcomes):
    return next((reason for reason in RANKED if reason in outcomes), "signature-missing")


def skopeo_runner(argv, seconds, bound):
    """Run skopeo with the fixed environment alone, never merged into the module's own, within its bounds."""
    try:
        return bounded_process.runner(seconds, OUTPUT)(argv, environ_update=bound)
    except OSError:
        return 1, "", "skopeo did not finish within its bounds"


def drop_in_reaches(text):
    """Whether a registries.conf drop-in names quay.io, or a wildcard covering it, as a registry prefix or location.

    Short-name aliases only expand unqualified names, which no verification uses, so their quoted keys are not read.
    """
    body = "\n".join(line.split("#", 1)[0] for line in text.splitlines())
    values = re.findall(r"""\b(?:prefix|location)\s*=\s*["']([^"']*)["']""", body)
    for listed in re.findall(r"\bregistries\s*=\s*\[([^\]]*)\]", body):
        values.extend(re.findall(r"""["']([^"']*)["']""", listed))
    for value in (value.strip().lower() for value in values):
        if value.startswith(QUAY) or value.startswith("*.") and QUAY.endswith(value[1:]):
            return True
    return False


def host_drop_ins(directory):
    """Refuse when a host drop-in configures the registry skopeo reads the release from.

    skopeo 1.22 (go.podman.io/image v5.39) reads every *.conf beneath registries.conf.d beside --registries-conf, and no
    flag or variable replaces that directory, so the run's own empty registries.conf does not exclude it.
    """
    try:
        names = sorted(name for name in os.listdir(directory) if name.endswith(".conf"))
    except FileNotFoundError:
        return
    for name in names:
        path = os.path.join(directory, name)
        try:
            with open(path, "rb") as stream:
                text = stream.read(MAX_DROP_IN + 1).decode("utf-8", "replace")
        except OSError:
            text = QUAY
        if len(text) > MAX_DROP_IN or drop_in_reaches(text):
            raise Refused("registry-configuration", "%s configures %s, which the release verification reads, and skopeo reads it beside the run's own "
                                                    "configuration" % (path, QUAY))


def verify(run, fetch, release, signature, scratch, egress, drop_ins=DROP_INS):
    """The digest and signer of the first declared signer whose signature of the release verifies; else a refusal."""
    reference, identity, signers = checked(release, signature)
    host_drop_ins(drop_ins)
    paths = workspace(scratch)
    try:
        bound = environment(paths, egress)

        def skopeo(argv, seconds):
            return run(argv, seconds, bound)

        digest = resolved(skopeo, paths, reference, release.get("digest") or "")
        return checked_signers(skopeo, fetch, paths, signers, digest, identity)
    finally:
        shutil.rmtree(paths["root"], ignore_errors=True)


def checked_signers(run, fetch, paths, signers, digest, identity):
    outcomes, simple = [], None
    for signer in signers:
        if signer["type"] == SIMPLE and simple is None:
            simple = staged(fetch, paths, digest)
            if not simple[0]:
                outcomes.append(simple[1])
        if signer["type"] == SIMPLE and not simple[0]:
            continue
        refused = policy_verified(run, paths, signer, digest, identity)
        if refused is None:
            return {"digest": digest, "signer": signer["name"]}
        outcomes.append(refused)
    reason = ranked(outcomes)
    raise Refused(reason, "no signature of %s at %s verified with a declared signer (%s)" % (identity, RELEASE, reason))


def store_fetch(egress, routes, timeout):
    """Read one signature through its explicitly selected route: its bytes, None when the store lacks it, else Unreachable."""
    def fetch(url):
        try:
            target = controller_files.endpoint(url)
            manager = routes.manager(controller_files.proxy_for(egress, target), target.hostname)
            response = manager.request("GET", url, preload_content=False, redirect=False, timeout=timeout, headers={"Accept-Encoding": "identity"})
        except Exception:
            raise Unreachable(url) from None
        with contextlib.closing(response):
            if response.status in (403, 404):
                return None
            if response.status != 200 or response.headers.get("Content-Encoding"):
                raise Unreachable(url)
            try:
                body = response.read(MAX_SIGNATURE + 1)
            except Exception:
                raise Unreachable(url) from None
        if len(body) > MAX_SIGNATURE:
            raise Refused("signature-invalid", "a stored signature is larger than its bound")
        return body

    return fetch


EGRESS_OPTIONS = {
    "httpProxy": {"type": "str", "default": ""},
    "httpsProxy": {"type": "str", "default": ""},
    "noProxy": {"type": "list", "elements": "str", "required": True},
}


def main():
    module = AnsibleModule(argument_spec={
        "release": {"type": "dict", "required": True}, "signature": {"type": "dict", "required": True},
        "egress": {"type": "dict", "required": True, "options": EGRESS_OPTIONS}, "scratch": {"type": "path", "required": True},
        "timeout": {"type": "int", "default": 60},
    }, supports_check_mode=False)
    params = module.params
    try:
        with controller_files.Routes() as routes:
            verified = verify(skopeo_runner, store_fetch(params["egress"], routes, params["timeout"]), params["release"], params["signature"],
                              params["scratch"], params["egress"])
    except Refused as refused:
        module.fail_json(msg=str(refused), reason=refused.reason)
    except (ValueError, OSError) as error:
        module.fail_json(msg="the release signatures could not be checked: %s" % error)
    module.exit_json(changed=False, **verified)


if __name__ == "__main__":
    main()
