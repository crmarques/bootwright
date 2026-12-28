"""What the controller needs before the first `plan`: the input, the values of its secrets, and the boot image.

The input is examples/ceph-three-hosts with the real checksum of the image, without Ceph for fewer hosts. Or it is
examples/single-node-openshift, whose images come from the cache of the lab.
"""

import hashlib
import json
import pathlib
import subprocess

import authority
from place import ACTIVATION_KEY, BMC_LOGIN, BOOT, GIT_READER, GIT_WRITER, HOME, ORGANIZATION, PULL_SECRET

EXAMPLES = pathlib.Path(__file__).resolve().parent.parent.parent / "examples"
EXAMPLE = EXAMPLES / "ceph-three-hosts/input-files"
OF_CEPH = ("app-access-key", "s3-tls", "cephadm-key", "dashboard-admin")
# As an operator types it, in the home directory of the controller.
COMMANDS = """set -ex
sudo install -D -m 0644 %(image)s /srv/images/%(image)s
rm %(image)s
bootwright controller install --yes
bootwright context init --name lab --repository ~/%(folder)s/repository --yes
bootwright context use --name lab --yes
cd ~/%(folder)s/secrets
bootwright secret set --name bmc-credentials --part username --from-file username --part password --from-file password --yes
bootwright secret set --name bmc-ca-bundle --from-file bmc-ca.crt --yes
bootwright secret set --name satellite-ca-bundle --from-file satellite-ca.crt --yes
bootwright secret set --name satellite-organization --from-file organization --yes
bootwright secret set --name satellite-activation-key --from-file activation-key --yes
bootwright plan
"""
# What the example of OpenShift gets, so that its images come from the cache.
CACHE = {"infra/services/registry-quay.yaml": """apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: quay

spec:
  url: https://quay.io
""", "infra/services/registry-redhat.yaml": """apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: redhat

spec:
  url: https://registry.redhat.io
""", "infra/services/registry-cache.yaml": """apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: cache

spec:
  url: https://registry.example.test
  trustBundleRef: registry-ca-bundle
""", "secrets/cache.yaml": """apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: registry-ca-bundle

spec:
  type: caBundle
"""}
FROM_CACHE = """
  registries:
    - registryRef: quay
      repositoryPrefix: openshift-release-dev

      mirrors:
        - registryRef: cache
          repositoryPrefix: quay.io/openshift-release-dev

    # The images of operators. Their catalog comes from the source, because it has no digest.
    - registryRef: redhat

      mirrors:
        - registryRef: cache
          repositoryPrefix: registry.redhat.io

  config:
"""
FOR_OPENSHIFT = """set -ex
trap 'rm -f ~/%(folder)s/secrets/pull-secret.json' EXIT
bootwright controller install --yes
sudo install -D -m 0644 /etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release /etc/bootwright/keys/openshift.asc
bootwright context init --name west --repository ~/%(folder)s/repository --yes
bootwright context use --name west --yes
cd ~/%(folder)s/secrets
bootwright secret set --name openshift-pull-secret --from-file pull-secret.json --yes
bootwright secret set --name bmc-credentials --part username --from-file username --part password --from-file password --yes
bootwright secret set --name bmc-ca-bundle --from-file bmc-ca.crt --yes
bootwright secret set --name git-read --part username --from-file git-reader --part password --from-file git-reader-password --yes
bootwright secret set --name git-write --part username --from-file git-writer --part password --from-file git-writer-password --yes
bootwright secret set --name git-ca-bundle --from-file git-ca.crt --yes
bootwright secret set --name registry-ca-bundle --from-file registry-ca.crt --yes
bootwright plan
"""


def wanted(path, hosts):
    """Whether a file belongs to so few hosts without Ceph."""
    name = path.stem
    if path.parts[0] == "clusters" or name == "registry-quay":
        return False
    return not name.startswith(("ceph-0", "machine-0")) or int(name[-1]) <= hosts


def repository(folder, hosts):
    with open(BOOT, "rb") as image:
        checksum = hashlib.file_digest(image, "sha256").hexdigest()
    for file in sorted(EXAMPLE.rglob("*.yaml")):
        path, text = file.relative_to(EXAMPLE), file.read_text()
        if hosts < 3 and not wanted(path, hosts):
            continue
        if hosts < 3 and path.name == "platform.yaml":
            text = "---\n".join(part for part in text.split("---\n")
                                if not any("name: %s\n" % name in part for name in OF_CEPH))
        write(folder / "input-files" / path, text.replace("0" * 64, checksum))
    commit(folder)


def commit(folder):
    git = ["git", "-C", str(folder), "-c", "user.name=operator", "-c", "user.email=operator@example.test"]
    subprocess.run([*git, "init", "--quiet", "--initial-branch=main"], check=True)
    subprocess.run([*git, "add", "."], check=True)
    subprocess.run([*git, "commit", "--quiet", "-m", "First input"], check=True)


def write(file, text):
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text)


def openshift():
    """The same for the cluster of one node."""
    folder, source = HOME / "input/openshift", EXAMPLES / "single-node-openshift/input-files"
    if not folder.exists():
        for file in sorted(source.rglob("*.yaml")):
            text = file.read_text()
            if file.name == "cluster.yaml":
                text = text.replace("\n  config:\n", FROM_CACHE)
            write(folder / "repository/input-files" / file.relative_to(source), text)
        for name, text in CACHE.items():
            write(folder / "repository/input-files" / name, text)
        commit(folder / "repository")
    login = json.loads(PULL_SECRET.read_text())
    # Without this one, the cluster reports nothing to Red Hat and does not appear in the account of the owner.
    login["auths"].pop("cloud.openshift.com", None)
    for name, text in {"username": BMC_LOGIN[0], "password": BMC_LOGIN[1], "git-reader": GIT_READER[0],
                       "git-reader-password": GIT_READER[1], "git-writer": GIT_WRITER[0],
                       "git-writer-password": GIT_WRITER[1],
                       **{name + "-ca.crt": authority.authority(name)[1].read_text()
                          for name in ("bmc", "git", "registry")}}.items():
        write(folder / "secrets" / name, text)
    secret = folder / "secrets/pull-secret.json"
    secret.touch(0o600)
    secret.write_text(json.dumps(login))
    return folder, FOR_OPENSHIFT % {"folder": folder.name}


def everything(hosts):
    """Makes the folder for so many hosts. Gives it, and the commands for the controller."""
    folder = HOME / "input" / ("%d-hosts" % hosts)
    if not folder.exists():
        repository(folder / "repository", hosts)
    values = {"username": BMC_LOGIN[0], "password": BMC_LOGIN[1], "organization": ORGANIZATION,
              "activation-key": ACTIVATION_KEY,
              **{name + "-ca.crt": authority.authority(name)[1].read_text() for name in ("bmc", "satellite")}}
    for name, text in values.items():
        write(folder / "secrets" / name, text)
    return folder, COMMANDS % {"image": BOOT.name, "folder": folder.name}
