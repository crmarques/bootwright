"""An encrypting installation publishes its recovery passphrase only inside the
boot and proves its root disk encrypted after its network converged.

The installer's %pre and %post fetch the recovery passphrase from the private
URL its Kickstart names, so recovery is published beneath the unguessable
directory of the attempt, beside the installer image, only by the boot an
apply performs: after the substrate proved the target, before the media is
inserted, with its first byte fetched through the listener, and never by a
replay. The private subtree is withdrawn before the completion is inspected.

The proof reads, over the pinned fleet connection guest.yml owns, that the root
filesystem's device chain (lsblk --inverse, util-linux lsblk(8)) holds a crypt
device whose crypto_LUKS backing device carries a clevis tpm2 slot, which
`clevis luks list -d DEV` prints as `<slot>: tpm2 '<config>'`
(https://github.com/latchset/clevis/blob/master/src/luks/clevis-luks-list.1.adoc).

Rendering the role's files needs Ansible's controller (DataLoader and Templar),
which ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import pathlib
import subprocess

import pytest

from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.tests.unit import listener_proof, role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER


ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda"
COPY = "ansible.builtin.copy"
FILE = "ansible.builtin.file"
FAIL = "ansible.builtin.fail"
INCLUDE = "ansible.builtin.include_tasks"
INSPECT = "bootwright.core.managedos_install_inspect"
PROTOCOL = "bootwright.core.managedos_install_protocol"
TOKEN = "0123456789abcdef" * 4
SERVED = "/var/lib/bootwright-hosted/lab/services/artifact-server/lab-artifacts/public"
PRIVATE = {"path": SERVED + "/private/os/rhel-01", "url": "https://192.0.2.1:8443/private/os/rhel-01"}
PUBLIC = {"path": SERVED + "/os/rhel-01/install.iso", "url": "https://192.0.2.1:8443/os/rhel-01/install.iso"}
REQUESTED = "managedos_install_anaconda_root_encryption_requested | bool"
UNPROVED = "not (managedos_install_anaconda_root_encryption | bool)"
REACHABLE = "managedos_install_anaconda_reachable.rc | default(1) == 0"
NOT_INSTALLED = "not (managedos_install_anaconda_was_installed | bool)"
READ = (
    "set -u\n"
    "root=$(findmnt -nvo SOURCE / 2>/dev/null | head -n 1)\n"
    "chain=$(lsblk -rpnso NAME,TYPE,FSTYPE -- \"$root\" 2>/dev/null)\n"
    "luks=$(printf '%s\\n' \"$chain\" | awk '$3 == \"crypto_LUKS\" && !found {print $1; found=1}')\n"
    "if printf '%s\\n' \"$chain\" | awk '$2 == \"crypt\" {found=1} END {exit !found}'; then echo crypt=yes; else echo crypt=no; fi\n"
    "if [ -n \"$luks\" ] && clevis luks list -d \"$luks\" 2>/dev/null | awk -F': ' '$2 ~ /^tpm2 / {found=1} END {exit !found}'\n"
    "then echo tpm2=yes; else echo tpm2=no; fi"
)
COMMAND = ["/usr/bin/sudo", "-n", "/usr/bin/sh", "-c", READ, "bootwright-root-encryption"]
NONE = {"fips": False, "registration": False, "rootEncryption": False, "rootWWN": False, "selinux": False, "update": False}
SHAPES = {
    "encrypting": {"private": dict(PRIVATE), "diskEncryption": {"recoveryPassphraseRef": "rhel-luks-recovery"},
                   "requires": dict(NONE, rootEncryption=True), "target": {"channel": "guest-agent", "physical": False}},
    "delivered-key": {"private": dict(PRIVATE), "requires": dict(NONE), "target": {"channel": "delivered-key", "physical": True}},
    "public": {"image": dict(PUBLIC), "requires": dict(NONE), "target": {"channel": "guest-agent", "physical": False}},
}
ADDRESS = PRIVATE["url"] + "/" + TOKEN + "/recovery"
OUTCOMES = [
    ({"status": 403, "msg": "Status code was 403 and not [200, 206]: HTTP Error 403: Forbidden"},
     "the listener answered 403, so the worker it serves as cannot read it"),
    ({"status": 404, "msg": "Status code was 404 and not [200, 206]: HTTP Error 404: Not Found"},
     "the listener answered 404, so the worker it serves as finds nothing at the path this attempt published"),
    ({"status": -1, "msg": "Request failed: <urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed> " + ADDRESS},
     "its certificate did not verify against the serving certificate Secret lab-artifacts-tls holds: Request failed: "
     "<urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed> " + ADDRESS.replace(TOKEN, "<token>")),
    ({"status": -1, "msg": "Request failed: <urlopen error [Errno 111] Connection refused> " + ADDRESS},
     "the request failed before any status line: Request failed: <urlopen error [Errno 111] Connection refused> "
     + ADDRESS.replace(TOKEN, "<token>")),
    ({"status": 500, "msg": "Status code was 500 and not [200, 206]: HTTP Error 500"},
     "the listener answered 500 where 200 or 206 was expected"),
]


def flattened(name):
    """A task file's tasks in play order, each block opened and its conditions carried onto every task inside it."""
    return [dict(visit.task, when=list(visit.conditions))
            for visit in role_tasks.visits(role_tasks.role_tasks(ROLE, name)) if "block" not in visit.task]


def only(tasks, predicate, description):
    found = [index for index, task in enumerate(tasks) if predicate(task)]
    assert len(found) == 1, "%d tasks %s" % (len(found), description)
    return found[0]


def named(name):
    return lambda task: task.get("name") == name


def included(name):
    return lambda task: task.get(INCLUDE) == name


def scope(shape="encrypting", **extra):
    """The variables an apply sees: the role defaults, the frozen request of
    one shape, the material files the runner wrote and the minted token."""
    values = dict(LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"), trusted_as_template=True))
    request = {"identity": {"context": "lab", "object": "rhel-01"}, "tlsCertificateRef": "lab-artifacts-tls"}
    request.update({key: (dict(value) if isinstance(value, dict) else value) for key, value in SHAPES[shape].items()})
    values.update({
        "bootwright_run_scratch": "/var/tmp/bootwright-scratch-1-1",
        "bootwright_os_install_request": request,
        "bootwright_os_install_material": {"artifactCertificate": "/run/material/artifact-ca",
                                           "recoveryPassphrase": "/run/material/recovery"},
        "managedos_install_anaconda_token": {"stdout": TOKEN + "\n"},
    })
    values.update(extra)
    return values


def render(value, shape="encrypting", **variables):
    return Templar(loader=LOADER, variables=scope(shape, **variables)).template(value)


def holds(conditions, shape="encrypting", **variables):
    templar = Templar(loader=LOADER, variables=scope(shape, **variables))
    listed = conditions if isinstance(conditions, list) else [conditions]
    return all(templar.evaluate_conditional(trust_as_template(condition)) for condition in listed)


def task_files():
    return sorted(path.name for path in (ROLE / "tasks").glob("*.yml"))


def test_private_subtree_publishes_recovery_only_for_encrypting_installations():
    boot = flattened("boot.yml")
    recovery = boot[only(boot, included("private_recovery.yml"), "publish the recovery passphrase")]
    assert holds(recovery["when"]) and not holds(recovery["when"], "delivered-key") and not holds(recovery["when"], "public")
    private = flattened("private.yml")
    pair = private[only(private, named("Publish the host key pair this installation delivers"), "publish the key pair")]
    assert holds(pair["when"], "delivered-key") and not holds(pair["when"])
    files = Templar(loader=LOADER, variables=scope()).template(trust_as_template("{{ managedos_install_anaconda_private_files }}"))
    assert files == ["install.iso"]
    files = Templar(loader=LOADER, variables=scope("delivered-key")).template(trust_as_template("{{ managedos_install_anaconda_private_files }}"))
    assert files == ["install.iso", "identity", "identity.pub"]


def test_replay_does_not_republish_recovery():
    for name in ("apply.yml", "private.yml", "observe.yml"):
        for task in flattened(name):
            text = repr(dict(task, name=""))
            assert "recoveryPassphrase" not in text and "/recovery" not in text, (name, task.get("name"))
    includes = [(name, task) for name in task_files() for task in flattened(name) if task.get(INCLUDE) == "private_recovery.yml"]
    assert [name for name, _task in includes] == ["boot.yml"]
    boots = [(name, task) for name in task_files() for task in flattened(name) if task.get(INCLUDE) == "boot.yml"]
    assert [name for name, _task in boots] == ["apply.yml"]
    applied = flattened("apply.yml")
    frozen = only(applied, lambda task: "managedos_install_anaconda_was_installed" in (task.get("ansible.builtin.set_fact") or {}),
                  "freeze the first identity read")
    booted = only(applied, included("boot.yml"), "boot the installer")
    assert frozen < booted and NOT_INSTALLED in applied[booted]["when"]
    assert holds(applied[booted]["when"], managedos_install_anaconda_was_installed=False)
    assert not holds(applied[booted]["when"], managedos_install_anaconda_was_installed=True)


def test_recovery_is_published_inside_the_boot_block_before_insert():
    boot = flattened("boot.yml")
    proved = only(boot, lambda task: (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "pre_boot", "pre-boot proof")
    published = only(boot, included("private_recovery.yml"), "publish the recovery passphrase")
    inserted = only(boot, lambda task: (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "media_insert", "insert")
    assert proved < published < inserted
    assert published == proved + 1


def published_leaves(shape):
    """The files an apply of one shape publishes beneath the private directory."""
    leaves = ["install.iso"]
    for task in flattened("private.yml"):
        if COPY in task and holds(task["when"], shape):
            leaves += [item["name"] for item in task["loop"]]
    boot = flattened("boot.yml")
    if holds(boot[only(boot, included("private_recovery.yml"), "publish recovery")]["when"], shape):
        for task in flattened("private_recovery.yml"):
            if COPY in task:
                leaves.append(render(task[COPY]["dest"], shape).rsplit("/", 1)[1])
    return leaves


PRIVATE_FETCH = "Fetch the first byte of each private file through its listener"
RECOVERY_FETCH = "Fetch the first byte of the recovery passphrase through its listener"


def fetched(shape, task, **variables):
    """The URL the shared proof one include starts fetches."""
    return listener_proof.run(task, scope(shape, **variables), {"status": 206}).fetched["url"]


def fetched_leaves(shape):
    """The files an apply of one shape fetches through the listener before the insert."""
    applied = flattened("apply.yml")
    task = applied[only(applied, named(PRIVATE_FETCH), "fetch the private files")]
    loop_var = task["loop_control"]["loop_var"]
    leaves = ([fetched(shape, task, **{loop_var: leaf}).rsplit("/", 1)[1] for leaf in render(task["loop"], shape)]
              if holds(task["when"], shape) else [])
    boot = flattened("boot.yml")
    if holds(boot[only(boot, included("private_recovery.yml"), "publish recovery")]["when"], shape):
        for task in flattened("private_recovery.yml"):
            if listener_proof.includes(task):
                leaves.append(fetched(shape, task).rsplit("/", 1)[1])
    return leaves


@pytest.mark.parametrize("shape", ["encrypting", "delivered-key"])
def test_first_byte_fetch_covers_every_private_file(shape):
    assert sorted(fetched_leaves(shape)) == sorted(published_leaves(shape))
    if shape == "encrypting":
        assert "recovery" in fetched_leaves(shape)
    recovery = flattened("private_recovery.yml")
    fetch = recovery[only(recovery, named(RECOVERY_FETCH), "fetch the recovery passphrase")]
    assert listener_proof.includes(fetch)
    proved = listener_proof.run(fetch, scope(), {"status": 206})
    assert proved.fetched["url"] == ADDRESS and proved.fetched["ca_path"] == "/run/material/artifact-ca"
    assert proved.refusal is None
    assert listener_proof.run(fetch, scope(), {"status": 200}).refusal is None
    for result, diagnosis in OUTCOMES:
        message = listener_proof.run(fetch, scope(), result).refusal
        assert TOKEN not in message, message
        assert message.startswith("the private recovery could not be") and message.endswith(": " + diagnosis), message


def test_private_subtree_is_withdrawn_before_completion_inspection():
    applied = flattened("apply.yml")
    work = only(applied, named("Remove the work directory and the rendered kickstart with it"), "remove the work area")
    withdrawn = only(applied, lambda task: task.get("bootwright.core.hosted_publication_owner", {}).get("kind") == "installer-private"
                     and task.get("name", "").startswith("Withdraw"), "withdraw the private material")
    inspected = only(applied, lambda task: INSPECT in task and task.get("register") == "managedos_install_anaconda_after",
                     "inspect the completion")
    completed = only(applied, lambda task: (task.get(PROTOCOL) or {}).get("phase") == "completed", "publish the completion")
    assert work < withdrawn < inspected < completed
    ownership = applied[withdrawn]["bootwright.core.hosted_publication_owner"]
    assert ownership["state"] == "absent"
    assert holds(applied[withdrawn]["when"]) and not holds(applied[withdrawn]["when"], "public")
    assert render(ownership["request"])["private"]["path"] == PRIVATE["path"]


def test_recovery_material_tasks_are_no_log():
    guarded = 0
    for task in flattened("private_recovery.yml"):
        text = repr(task)
        if listener_proof.includes(task) or not any(name in text for name in ("recoveryPassphrase", "private_dir", "private_url")):
            continue
        guarded += 1
        assert task.get("no_log") is True, task.get("name")
    assert guarded == 3
    # The shared proof hides its fetch and judges outside no_log (test_artifact_listener_proof.py).
    proof = flattened("private_recovery.yml")[-1]
    assert listener_proof.includes(proof) and "no_log" not in proof


def test_root_encryption_read_runs_through_guest_yml_after_network():
    applied = flattened("apply.yml")
    network = only(applied, included("network.yml"), "converge the network")
    converged = only(applied, lambda task: (task.get(PROTOCOL) or {}).get("group") == "converge-network"
                     and task[PROTOCOL].get("status") == "ok", "report network convergence")
    read = only(applied, included("root_encryption.yml"), "read the root-disk encryption")
    security = only(applied, included("host_security.yml"), "read the FIPS state")
    assert network < converged < read < security
    named_refusal, refused = applied[read + 1], applied[read + 2]
    assert named_refusal[PROTOCOL] == {"phase": "refused", "reason": "root-encryption-unproved"}
    assert named_refusal["no_log"] is True
    assert FAIL in refused and "no_log" not in refused
    assert named_refusal["when"][-2:] == refused["when"][-2:] == [REQUESTED, UNPROVED]
    assert read + 3 == security
    message = render(refused[FAIL]["msg"])
    assert message == "Machine rhel-01 does not report its root filesystem on a TPM2-bound LUKS device after its installation"

    observed = flattened("observe.yml")
    fips = only(observed, included("host_security.yml"), "read the FIPS state")
    read = only(observed, included("root_encryption.yml"), "read the root-disk encryption")
    selinux = only(observed, included("selinux_read.yml"), "read managed SELinux")
    assert selinux == fips + 1 and read == selinux + 1
    assert observed[read]["when"] == observed[fips]["when"] and observed[read]["when"][-1] == REACHABLE

    encryption = flattened("root_encryption.yml")
    guest = only(encryption, included("guest_read.yml"), "read through the pinned connection")
    assert encryption[guest]["vars"] == {"managedos_install_anaconda_guest_command": COMMAND}
    assert encryption[guest]["when"] == [REQUESTED]
    assert not any("ansible.builtin.command" in task or task.get("become") for task in encryption)


def proves(**variables):
    """Whether the last set_fact of root_encryption.yml names the encryption proved."""
    proved = flattened("root_encryption.yml")[-1]["ansible.builtin.set_fact"]["managedos_install_anaconda_root_encryption"]
    values = {"managedos_install_anaconda_root_encryption_requested": True}
    values.update(variables)
    return Templar(loader=LOADER, variables=values).template(proved)


@pytest.mark.parametrize("guest, requested, expected", [
    ({"rc": 0, "stdout": "crypt=yes\ntpm2=yes\n"}, True, True),
    ({"rc": 0, "stdout": "crypt=no\ntpm2=yes\n"}, True, False),
    ({"rc": 0, "stdout": "crypt=yes\ntpm2=no\n"}, True, False),
    ({"rc": 0, "stdout": "crypt=no\ntpm2=no\n"}, True, False),
    ({"rc": 0, "stdout": ""}, True, False),
    ({"rc": 1, "stdout": "crypt=yes\ntpm2=yes\n"}, True, False),
    (None, True, False),
    ({"rc": 0, "stdout": "crypt=yes\ntpm2=yes\n"}, False, False),
], ids=["encrypted", "crypt-no", "tpm2-no", "neither", "empty", "rc-1", "unread", "not-requested"])
def test_root_encryption_reader_accepts_only_crypt_and_tpm2(guest, requested, expected):
    variables = {"managedos_install_anaconda_root_encryption_requested": requested}
    if guest is not None:
        variables["managedos_install_anaconda_guest"] = guest
    assert proves(**variables) is expected


def test_the_root_encryption_intent_is_the_frozen_request():
    requested = flattened("root_encryption.yml")[0]["ansible.builtin.set_fact"]["managedos_install_anaconda_root_encryption_requested"]
    for shape, expected in (("encrypting", True), ("delivered-key", False), ("public", False)):
        assert render(requested, shape) is expected
    unrequired = dict(scope()["bootwright_os_install_request"], requires=dict(NONE))
    assert render(requested, bootwright_os_install_request=unrequired) is False


# An observation runs this read too, so it writes nothing and changes no key
# slot; root only lets it read the LUKS header and the device chain.
def test_the_root_encryption_read_only_reads():
    encryption = flattened("root_encryption.yml")
    script = encryption[only(encryption, included("guest_read.yml"), "read")]["vars"]["managedos_install_anaconda_guest_command"][4]
    assert subprocess.run(["/bin/sh", "-n", "-c", script], check=False).returncode == 0
    assert script.replace("2>/dev/null", "").count(">") == 0
    for word in ("bind", "unbind", "regen", "luksAddKey", "luksKillSlot", "dracut", "tee", "rm ", "mv ", "cp "):
        assert word not in script, word


@pytest.mark.parametrize("name", ["apply.yml", "observe.yml"])
def test_completion_evidence_carries_the_proved_root_encryption(name):
    tasks = flattened(name)
    arguments = tasks[only(tasks, lambda task: (task.get(PROTOCOL) or {}).get("phase") == "completed", "publish completion")][PROTOCOL]
    assert arguments["rootEncryption"] == "{{ managedos_install_anaconda_root_encryption | default(false) }}"
    assert not [key for key in arguments if key.endswith("Required")]
    assert arguments["requires"] == "{{ bootwright_os_install_request.requires }}"
    assert render(arguments["requires"])["rootEncryption"] is True
    assert render(arguments["requires"], "delivered-key")["rootEncryption"] is False
    assert render(arguments["requires"], "public")["rootEncryption"] is False
    templar = Templar(loader=LOADER, variables={})
    assert templar.template(arguments["rootEncryption"]) is False
    for proved in (True, False):
        assert render(arguments["rootEncryption"], managedos_install_anaconda_root_encryption=proved) is proved


def test_private_insert_sensitivity_is_independent_of_substrate():
    boot = flattened("boot.yml")
    insert = boot[only(boot, named("Insert the published installer image as virtual media"), "insert")]
    assert insert["ansible.builtin.include_role"]["tasks_from"] == "media_insert"
    for shape, expected in (("delivered-key", True), ("encrypting", True), ("public", False)):
        arguments = render(insert["vars"]["bootwright_machine_port"], shape,
                           managedos_install_anaconda_port_access={},
                           managedos_install_anaconda_media_trust={"trust": "importCertificate", "enableVerification": True},
                           bootwright_run_scratch="/var/tmp/bootwright-scratch-1-1")
        assert arguments["private"] is expected


def test_private_material_is_protected_before_publication():
    staged = flattened("private.yml")
    stage = next(task[FILE] for task in staged if task.get(FILE, {}).get("path", "").endswith("/.stage"))
    assert stage["mode"] == "0700" and stage["owner"] == stage["group"] == "root"
    for name in ("private.yml", "private_recovery.yml", "private_registration.yml"):
        tasks = LOADER.load_from_file(str(ROLE / "tasks" / name))
        copies = [task[COPY] for task in tasks if COPY in task]
        assert copies
        for task in copies:
            assert "/.stage/" in task["dest"]
            assert task["mode"] == "0640" and task["owner"] == task["group"] == "root"
        commands = [(i, task["ansible.builtin.command"]["argv"]) for i, task in enumerate(tasks) if "ansible.builtin.command" in task]
        labels = [i for i, argv in commands if argv[0] == "/usr/bin/chcon" and argv[-1].startswith(".stage/")]
        publications = [i for i, argv in commands if argv[0] == "/usr/bin/mv" and "--no-target-directory" in argv]
        assert labels and publications and max(labels) < min(publications)
