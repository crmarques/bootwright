#!/usr/bin/python
"""Copy pinned images by digest into the managed image mirror and verify them there."""

from __future__ import annotations

DOCUMENTATION = r"""
module: infrastructureservices_mirror_image
short_description: Copy each pinned image into the image mirror by digest and read its digest back
version_added: "0.1.0"
description:
  - Asks the mirror for each image's manifest by its digest and copies nothing the mirror already holds.
  - Copies every other image from its public origin with C(skopeo copy --all --preserve-digests) to a tag
    derived from its digest, through the frozen egress route, then reads back the digest the mirror holds
    under that tag and fails unless it is the pinned one.
  - The mirror's credential and trust anchor reach skopeo only as files in a private directory on the mirror host.
    An inherited lease keeps those files while the copy runs. A later lend can remove a directory whose lease is free.
  - With C(observe), copies nothing and reports which images the mirror holds.
options:
  images:
    description: The frozen images, each with repository, digest and source.
    type: list
    elements: dict
    required: true
  mirror:
    description: The mirror registry's host and port.
    type: str
    required: true
  egress:
    description: The frozen route, with httpProxy, httpsProxy and noProxy.
    type: dict
    required: true
  username:
    description: The mirror's user name. Never returned or logged.
    type: str
    required: true
  password:
    description: The mirror's password. Never returned or logged.
    type: str
    required: true
  trust:
    description: The PEM trust anchor the mirror's certificate is verified against. Never returned or logged.
    type: str
    required: true
  observe:
    description: Whether to report what the mirror holds and copy nothing.
    type: bool
    default: false
  timeout:
    description: The seconds one mirror read may take.
    type: int
    default: 60
author:
  - Bootwright contributors (@crmarques)
"""
EXAMPLES = r"""
- name: Copy the pinned images into the image mirror
  bootwright.core.infrastructureservices_mirror_image:
    images: '{{ request.images }}'
    mirror: '{{ request.mirror.host }}'
    egress: '{{ request.egress }}'
    username: "{{ lookup('ansible.builtin.file', material.imageUsername, rstrip=false) }}"
    password: "{{ lookup('ansible.builtin.file', material.imagePassword, rstrip=false) }}"
    trust: "{{ lookup('ansible.builtin.file', material.imageTrust, rstrip=false) }}"
  no_log: true
"""
RETURN = r"""
images:
  description: Each image the mirror holds, with repository, digest and whether its digest was verified.
  returned: success
  type: list
  elements: dict
reason:
  description: The refusal a failure names, image-digest-mismatch, image-unreachable or mirror-unreadable.
  returned: failure
  type: str
"""

import contextlib
import os
import re

from urllib.error import HTTPError, URLError

from ansible.module_utils.basic import AnsibleModule
from ansible.module_utils.urls import open_url
from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_lock, lent_custody, private_files, registry_auth

SKOPEO = "/usr/bin/skopeo"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
# COPY_SECONDS bounds one skopeo copy of every platform of one image: the per-image budget Go grants the fill
# (imageBudget in internal/infrastructureservices/mirrorfill/images.go).
COPY_SECONDS = 20 * 60
COPY_OUTPUT = 4 << 20
DIGEST = re.compile(r"sha256:[0-9a-f]{64}\Z")
REPOSITORY = re.compile(r"[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+\Z")
MIRROR = re.compile(r"([a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\]):[0-9]{1,5}\Z")
MANIFESTS = ", ".join((
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
))


class Refused(Exception):
    """A failure the runner reports under its own refusal."""

    def __init__(self, reason, message):
        super().__init__(message)
        self.reason = reason


def tag(digest):
    """The deterministic tag an image is pushed under: its digest, spelled as a tag."""
    return digest.replace(":", "-", 1)


def checked(images, mirror):
    if MIRROR.match(mirror) is None:
        raise ValueError("the image mirror is not a host and port")
    if not isinstance(images, list) or not images:
        raise ValueError("the request names no image")
    for image in images:
        repository, digest = image.get("repository"), image.get("digest")
        if not isinstance(repository, str) or REPOSITORY.match(repository) is None or not isinstance(digest, str) or DIGEST.match(digest) is None:
            raise ValueError("an image is not a repository pinned by its sha256 digest")
        if image.get("source") != repository + "@" + digest:
            raise ValueError("an image's source is not its repository at its digest")
    return images


def head(read, mirror, repository, reference):
    """The digest the mirror serves for the reference, or None when it holds none."""
    try:
        status, headers = read("https://%s/v2/%s/manifests/%s" % (mirror, repository, reference))
    except Refused:
        raise
    except Exception:
        raise Refused("mirror-unreadable", "the image mirror at %s could not be read" % mirror) from None
    if status == 404:
        return None
    if status != 200:
        raise Refused("mirror-unreadable", "the image mirror at %s answered %d for %s" % (mirror, status, repository))
    return headers.get("docker-content-digest") or ""


def environment(egress, mirror):
    route = {}
    for name, key in (("http_proxy", "httpProxy"), ("https_proxy", "httpsProxy")):
        route[name] = route[name.upper()] = egress.get(key) or ""
    host = mirror.rsplit(":", 1)[0]
    bypass = list(egress.get("noProxy") or []) + [host, host.strip("[]")]
    route["no_proxy"] = route["NO_PROXY"] = ",".join(bypass)
    return route


def lend(scratch, mirror, username, password, trust):
    """Write the mirror's auth file and certificate directory beneath scratch."""
    try:
        registry_auth.write(os.path.join(scratch, "auth.json"), mirror, username, password)
    except registry_auth.Refused:
        raise ValueError("the image mirror's credential is refused: " + registry_auth.CREDENTIAL_RULE) from None
    certificates = os.path.join(scratch, "certificates")
    os.mkdir(certificates, 0o700)
    private_files.write(os.path.join(certificates, "ca.crt"), trust)


def copy_arguments(image, mirror, authfile, certificates):
    """The copy's argv: the origin is read anonymously with the system trust, the
    mirror with the lent credential and anchor alone."""
    return [
        SKOPEO, "copy", "--all", "--preserve-digests", "--retry-times", "2",
        "--src-no-creds", "--src-tls-verify=true",
        "--dest-tls-verify=true", "--dest-authfile", authfile, "--dest-cert-dir", certificates,
        "docker://" + image["source"],
        "docker://%s/%s:%s" % (mirror, image["repository"], tag(image["digest"])),
    ]


def run(argv, route, descriptor):
    """Run skopeo with the fixed environment and the frozen egress route alone."""
    source = argv[-2][len("docker://"):]
    try:
        code, output, errors = bounded_process.run(argv, timeout=COPY_SECONDS, limit=COPY_OUTPUT,
                                                   environment=dict(ENVIRONMENT, **route), pass_fds=(descriptor,))
    except bounded_process.Failure as failure:
        if failure.kind == "timeout":
            raise Refused("image-unreachable", "%s could not be copied into the image mirror: skopeo did not finish within %d seconds" % (
                source, COPY_SECONDS)) from None
        raise Refused("image-unreachable", "%s could not be copied into the image mirror: skopeo could not be run within its bounds" % source) from None
    return code, output.decode("utf-8", "surrogateescape"), errors.decode("utf-8", "surrogateescape")


def fill(run, read, images, mirror, egress, username, password, trust, observe=False, base=None):
    """Copy every image the mirror lacks, verify each, and report what it holds."""
    images = checked(images, mirror)
    if not username or not password or not trust:
        raise ValueError("the image mirror's credential or trust anchor is missing")
    held, changed = [], False
    scratch = None
    with contextlib.ExitStack() as custody:
        for image in images:
            present = head(read, mirror, image["repository"], image["digest"])
            if present is None and observe:
                continue
            if present is None:
                if scratch is None:
                    scratch, descriptor = custody.enter_context(lent_custody.lend(
                        lambda path: lend(path, mirror, username, password, trust), base))
                    authfile = os.path.join(scratch, "auth.json")
                    certificates = os.path.join(scratch, "certificates")
                code, _out, err = run(copy_arguments(image, mirror, authfile, certificates), environment(egress, mirror), descriptor)
                if code != 0:
                    detail = (err or "").strip().splitlines()
                    raise Refused("image-unreachable", "%s could not be copied into the image mirror: %s" % (
                        image["source"], detail[-1] if detail else "skopeo reported no reason"))
                changed = True
                present = head(read, mirror, image["repository"], tag(image["digest"]))
                if present is None:
                    raise Refused("mirror-unreadable", "the image mirror holds no %s under its tag after the copy" % image["repository"])
            if present != image["digest"]:
                raise Refused("image-digest-mismatch", "the image mirror holds %s at another digest than the pinned one" % image["repository"])
            held.append({"repository": image["repository"], "digest": image["digest"], "verified": True})
    return changed, held


@contextlib.contextmanager
def reader(username, password, trust, timeout, base=None):
    """A HEAD of one mirror URL with the lent credential, verified against the anchor alone."""
    def lend_anchor(path):
        private_files.write(os.path.join(path, "ca.crt"), trust)

    def read(url):
        try:
            response = open_url(url, method="HEAD", headers={"Accept": MANIFESTS}, url_username=username, url_password=password,
                                force_basic_auth=True, validate_certs=True, ca_path=anchor, use_proxy=False, follow_redirects="none",
                                timeout=timeout)
        except HTTPError as error:
            return error.code, {}
        except URLError:
            raise Refused("mirror-unreadable", "the image mirror could not be reached") from None
        return response.getcode(), {key.lower(): value for key, value in response.headers.items()}

    with lent_custody.lend(lend_anchor, base) as (scratch, _descriptor):
        anchor = os.path.join(scratch, "ca.crt")
        yield read


def main():
    secret = {"type": "str", "required": True, "no_log": True}
    module = AnsibleModule(argument_spec={
        "images": {"type": "list", "elements": "dict", "required": True},
        "mirror": {"type": "str", "required": True},
        "egress": {"type": "dict", "required": True},
        "username": secret, "password": secret,
        "trust": {"type": "str", "required": True, "no_log": True},
        "observe": {"type": "bool", "default": False},
        "timeout": {"type": "int", "default": 60},
    }, supports_check_mode=True)
    if module.check_mode and not module.params["observe"]:
        module.fail_json(msg="check mode permits only mirror image observation")
    params = module.params
    try:
        with reader(params["username"], params["password"], params["trust"], params["timeout"]) as read:
            changed, held = fill(run, read, params["images"], params["mirror"], params["egress"], params["username"],
                                 params["password"], params["trust"], params["observe"])
    except Refused as refused:
        module.fail_json(msg=str(refused), reason=refused.reason)
    except ValueError as error:
        module.fail_json(msg=str(error))
    except (host_lock.Busy, host_lock.Unsafe, OSError):
        module.fail_json(msg="the mirror's private file custody could not be opened safely", reason="image-unreachable")
    module.exit_json(changed=changed, images=held)


if __name__ == "__main__":
    main()
