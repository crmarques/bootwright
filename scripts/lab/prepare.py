"""What the controller needs before the first `plan`: the input, the values of its secrets, and the boot image.

The input is examples/ceph-three-hosts with the real checksum of the image. For fewer hosts it has no Ceph.
"""

import hashlib
import pathlib
import subprocess

import authority
from place import ACTIVATION_KEY, BMC_LOGIN, BOOT, HOME, ORGANIZATION

EXAMPLE = pathlib.Path(__file__).resolve().parent.parent.parent / "examples/ceph-three-hosts/input-files"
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
    git = ["git", "-C", str(folder), "-c", "user.name=operator", "-c", "user.email=operator@example.test"]
    subprocess.run([*git, "init", "--quiet", "--initial-branch=main"], check=True)
    subprocess.run([*git, "add", "."], check=True)
    subprocess.run([*git, "commit", "--quiet", "-m", "First input"], check=True)


def write(file, text):
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text)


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
