"""A replay of a libvirt provider host or machine over what it realized changes nothing.

The provider host defines only a managed network the host does not already
carry as frozen, so a replay defines none and publishes no change, while a
network whose definition drifted is defined again and makes the apply changed.
One that runs another definition is also restarted, but only while nothing
runs on it: otherwise the apply refuses and names what does.

A machine's controller authenticates against a bcrypt hash of its bound
password. bcrypt salts every hash afresh, so hashing the password on every
apply rewrote the authentication file and restarted the controller on every
replay. The apply keeps the published hash while checkpw still verifies the
password with it. That restart had also completed any earlier apply stopped
between publishing a file and restarting, so the controller now restarts
whenever the content its container started from, which the unit carries as a
label, is not the content the host now holds. No start time is compared, so a
host clock stepped back restarts nothing.

Rendering the role's task files needs Ansible's controller (DataLoader and
Templar), which ansible-test does not offer to unit tests under
tests/unit/plugins, so these checks live here.
"""

from __future__ import annotations

import base64
import hashlib
import pathlib
import subprocess
import sys

import pytest
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.plugins.module_utils import service_claims, substrate_libvirt, unit_content
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLES = pathlib.Path(__file__).resolve().parents[2] / "roles"
DIGEST = "d" * 64

# pyca/bcrypt as the role's program calls it: gensalt draws a fresh random
# salt, hashpw reads the version, cost and first 22 salt characters of what it
# is given, which may be a whole hash, and refuses anything else as an invalid
# salt, and checkpw is hashpw over the hash compared in constant time
# (https://github.com/pyca/bcrypt, src/_bcrypt/src/lib.rs and README.rst).
# The digest below is not bcrypt's, which no unit test needs.
STAND_IN_BCRYPT = r'''
import hashlib
import hmac
import os
import re

ALPHABET = b"./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
SETTING = re.compile(rb"^\$(2[abxy])\$([0-9]{2})\$([./A-Za-z0-9]{22})")


def encode(raw, length):
    return bytes(ALPHABET[byte % 64] for byte in raw[:length])


def gensalt(rounds=12, prefix=b"2b"):
    return b"$" + prefix + b"$" + b"%02d" % rounds + b"$" + encode(os.urandom(22), 22)


def hashpw(password, salt):
    if len(password) > 72:
        raise ValueError("password cannot be longer than 72 bytes")
    setting = SETTING.match(salt)
    if setting is None:
        raise ValueError("Invalid salt")
    return setting.group(0) + encode(hashlib.sha256(setting.group(0) + password).digest(), 31)


def checkpw(password, hashed_password):
    return hmac.compare_digest(hashpw(password, hashed_password), hashed_password)
'''


def flatten(listed):
    for task in listed:
        if not isinstance(task, dict):
            continue
        if "block" in task:
            for section in ("block", "always"):
                yield from flatten(task.get(section, []))
        else:
            yield task


def load(role, name):
    loaded = LOADER.load_from_file(str(ROLES / role / "tasks" / name), trusted_as_template=True)
    return list(flatten(loaded))


def defaults(role):
    return dict(LOADER.load_from_file(str(ROLES / role / "defaults" / "main.yml"), trusted_as_template=True))


def only(tasks, predicate, what):
    found = [task for task in tasks if predicate(task)]
    assert len(found) == 1, "expected one task that %s, found %d" % (what, len(found))
    return found[0]


def argv_of(task):
    return [str(value) for value in (task.get("ansible.builtin.command") or {}).get("argv") or []]


# The provider host.

MANAGED = {"name": "bootwright-lab-guests", "bridge": "virbr-lab", "address": "198.51.100.1/24", "forward": "nat", "managed": True}
EXTERNAL = {"name": "bootwright-lab-uplink", "bridge": "br0", "managed": False}


def network(**observed):
    """What libvirt_host_inspect reports for the managed network once its driver runs."""
    entry = {"answered": True, "autostart": True, "bridge": True, "definition": True, "managed": True, "name": MANAGED["name"],
             "owned": True, "state": "active", "uuid": "4c0a4300-aa43-458c-86d7-ac2256d1fc00"}
    entry.update(observed)
    return entry


UPLINK = {"answered": False, "autostart": False, "bridge": True, "definition": False, "managed": False, "name": EXTERNAL["name"],
          "owned": False, "state": "", "uuid": ""}


def drifted(*guests, answered=True):
    """What libvirt_host_inspect reports for the managed network when it runs another definition than the frozen one."""
    return {"name": MANAGED["name"], "guests": list(guests), "guestsAnswered": answered}


def host_scope(observed, restarts=(), pool_autostart=True):
    """The role's defaults, the frozen request and the tasks a replay leaves unchanged."""
    variables = defaults("substrate_libvirt_host")
    variables.update(
        bootwright_substrate_host_request={"identity": {"context": "lab"}, "networks": [MANAGED, EXTERNAL],
                                           "poolName": "bootwright-lab-host-vmedia",
                                           "poolPath": "/var/lib/libvirt/images/bootwright/lab/providers/host/vmedia",
                                           "uri": "qemu:///system"},
        bootwright_substrate_host_digest=DIGEST,
        substrate_libvirt_host_running={"observation": {"drifted": list(restarts), "networks": [observed, UPLINK],
                                                        "pool": "active", "poolAutostart": pool_autostart,
                                                        "poolOwned": True}},
        substrate_libvirt_host_firewall_ready={"changed": False},
        substrate_libvirt_host_vlan_refusal={"changed": False},
        substrate_libvirt_host_routing={"changed": False},
        substrate_libvirt_host_connections={"changed": False},
        substrate_libvirt_host_pruned={"changed": False},
        substrate_libvirt_host_packages={"changed": False, "skipped": True},
        substrate_libvirt_host_daemon={"changed": False, "skipped": True},
        substrate_libvirt_host_pool_directory={"changed": False},
    )
    return variables


def refusal(task, variables):
    templar = Templar(loader=LOADER, variables=variables)
    if not templar.evaluate_conditional(task["when"]):
        return None
    prefix = "substrate_libvirt_host_refusal"
    rendered = templar.template(task["vars"])
    return (rendered[prefix], rendered[prefix + "_resource"], rendered[prefix + "_guests"])


def refusals(tasks, variables):
    """The reasons and native observations a network restart can report."""
    refused = []
    for task in tasks:
        if task.get("ansible.builtin.include_tasks") != "refuse.yml" or "substrate_libvirt_host_restarted" not in str(task.get("loop")):
            continue
        for item in Templar(loader=LOADER, variables=variables).template(task["loop"]):
            if result := refusal(task, dict(variables, item=item)):
                refused.append(result)
    return refused


def autostart(tasks, variables):
    """The networks the network autostart task sets and whether the pool's runs,
    registered as each task reports them: every item it runs is a change."""
    networks = only(tasks, lambda task: "net-autostart" in argv_of(task), "autostarts a network")
    pool = only(tasks, lambda task: "pool-autostart" in argv_of(task), "autostarts the pool")
    templar = Templar(loader=LOADER, variables=variables)
    names = [entry["name"] for entry in templar.template(networks["loop"])]
    runs = all(templar.evaluate_conditional(condition) for condition in conditions(pool))
    changed = templar.evaluate_conditional(trust_as_template(str(networks["changed_when"])))
    variables["substrate_libvirt_host_autostart"] = {"changed": bool(names) and changed, "results": names}
    variables["substrate_libvirt_host_pool_autostart"] = (
        {"changed": templar.evaluate_conditional(trust_as_template(str(pool["changed_when"])))} if runs else {"changed": False, "skipped": True})
    return names, runs


def host_attempt(observed, restarts=(), pool_autostart=True):
    """What an apply does over this observation: the refusals it makes, else the
    networks it defines, stops and starts, and the outcome it publishes."""
    tasks = load("substrate_libvirt_host", "apply.yml")
    define = only(tasks, lambda task: "net-define" in argv_of(task), "defines a network")
    stop = only(tasks, lambda task: "net-destroy" in argv_of(task), "stops a network")
    start = only(tasks, lambda task: "net-start" in argv_of(task), "starts a network")
    completion = only(
        tasks,
        lambda task: (task.get("bootwright.core.substrate_host_protocol") or {}).get("phase") == "completed",
        "publishes the completion",
    )
    variables = host_scope(observed, restarts, pool_autostart)
    refused = refusals(tasks, variables)
    if refused:
        return refused
    autostart(tasks, variables)
    templar = Templar(loader=LOADER, variables=variables)
    defined, stopped, started = ([entry["name"] for entry in templar.template(task["loop"])] for task in (define, stop, start))
    assert started == [MANAGED["name"]]
    return defined, stopped, templar.template(completion["bootwright.core.substrate_host_protocol"]["outcome"])


def test_a_replay_over_networks_the_host_carries_defines_nothing_and_publishes_no_change():
    assert host_attempt(network()) == ([], [], "unchanged")


@pytest.mark.parametrize("observed", [
    network(definition=False),
    network(definition=False, state="inactive"),
    network(answered=True, definition=False, owned=False, state="", uuid=""),
], ids=["keeping another definition while active", "drifted while stopped", "not defined"])
def test_a_network_the_host_does_not_carry_as_frozen_is_defined_and_the_apply_is_changed(observed):
    assert host_attempt(observed) == ([MANAGED["name"]], [], "changed")


# A network that runs another definition than the frozen one runs it until it
# stops. With no domain running on it, the apply defines it again and restarts
# it, and the start runs the definition just given.
def test_a_drifted_network_whose_machines_are_stopped_is_redefined_and_restarted():
    assert host_attempt(network(definition=False), [drifted()]) == ([MANAGED["name"]], [MANAGED["name"]], "changed")


# Restarting it would cut off what still runs on it, so the apply refuses
# before any effect, naming the network, what runs on it and the command that
# stops a Machine.
def test_a_drifted_network_a_machine_still_runs_on_refuses_naming_them():
    refused = host_attempt(network(definition=False), [drifted("Machine rhel-01", "domain workstation")])
    assert refused == [("network-guests-running", MANAGED["name"], ["Machine rhel-01", "domain workstation"])]


@pytest.mark.parametrize(("entry", "name"), [
    ("apply.yml", "Refuse to restart a network nothing proves idle"),
    ("apply.yml", "Refuse to reactivate a trunk nothing proves idle"),
    ("destroy.yml", "Refuse to remove a network nothing proves idle"),
    ("destroy.yml", "Refuse to remove a trunk nothing proves idle"),
])
def test_the_guest_refusal_preserves_each_attachments_proved_owner(entry, name):
    task = only(load("substrate_libvirt_host", entry), lambda task: task.get("name") == name, name)
    variables = host_scope(network())
    variables["item"] = {
        "bridge": "virbr-lab", "name": MANAGED["name"],
        "guests": ["Machine rhel-01", "Machine rhel-02", "domain stray"], "guestsAnswered": True,
    }
    reason, resource, guests = refusal(task, variables)
    assert reason in ("network-guests-running", "trunk-guests-running")
    assert resource == (MANAGED["name"] if reason == "network-guests-running" else "virbr-lab")
    assert guests == ["Machine rhel-01", "Machine rhel-02", "domain stray"]


def test_a_drifted_network_its_hypervisor_did_not_answer_for_refuses():
    refused = host_attempt(network(definition=False), [drifted(answered=False)])
    assert refused == [("guests-unanswered", MANAGED["name"], [])]


# A network or pool whose autostart was switched off is gone after the host
# restarts, so a replay that finds it off sets it again and reports the change,
# and one that finds it on sets nothing and reports none.
@pytest.mark.parametrize("network_on, pool_on, networks, pool, outcome", [
    (True, True, [], False, "unchanged"),
    (False, True, [MANAGED["name"]], False, "changed"),
    (True, False, [], True, "changed"),
], ids=["both on", "network off", "pool off"])
def test_a_replay_re_enables_an_autostart_and_reports_the_change(network_on, pool_on, networks, pool, outcome):
    tasks = load("substrate_libvirt_host", "apply.yml")
    variables = host_scope(network(autostart=network_on), pool_autostart=pool_on)
    assert autostart(tasks, variables) == (networks, pool)
    assert host_attempt(network(autostart=network_on), pool_autostart=pool_on) == ([], [], outcome)


# The machine's controller credential.

MACHINE = "substrate_libvirt_machine"
IMAGE = "quay.io/metal3-io/sushy-tools@sha256:" + "0" * 64


@pytest.fixture(name="material")
def material_fixture(tmp_path):
    """The bound credential as the runner lends it: one file per value."""
    (tmp_path / "user").write_text("admin")
    (tmp_path / "password").write_text("correct horse")
    (tmp_path / "bcrypt.py").write_text(STAND_IN_BCRYPT)
    return tmp_path


CREATOR = "op-" + "d" * 32
OWNERSHIP_ID = "ctx-" + "c" * 32
UNIT = "bootwright-lab-bmc-rhel-01"


def machine_scope(material, password="password"):
    variables = defaults(MACHINE)
    variables.update(
        bootwright_substrate_machine_request={
            "controller": {"image": IMAGE, "unit": UNIT, "port": 8000, "address": "192.0.2.1"},
            "identity": {"context": "lab", "object": "rhel-01", "ownershipId": OWNERSHIP_ID},
            "version": "machine-libvirt-v1",
        },
        bootwright_substrate_machine_material={
            "controllerPassword": str(material / password),
            "controllerUser": str(material / "user"),
        },
    )
    return variables


def conditions(task):
    when = task.get("when", [])
    return when if isinstance(when, list) else [when]


def runs(variables, task):
    """Whether a play runs the task in this scope: its conditions in order, the first false one ending it."""
    templar = Templar(loader=LOADER, variables=variables)
    return all(templar.evaluate_conditional(condition) for condition in conditions(task))


def reading(task, other):
    """Whether the task's conditions read what the other task registers."""
    return bool(other.get("register")) and other["register"] in " ".join(str(condition) for condition in conditions(task))


def in_order(tasks, *steps):
    places = [next(index for index, task in enumerate(tasks) if task is step) for step in steps]
    return places == sorted(places)


def publisher(tasks, file):
    """The one task that publishes this file the controller runs from."""
    if file in ("tls.crt", "tls.key"):
        return only(tasks, lambda task: task.get("register") == "substrate_libvirt_machine_tls", "publishes the TLS files")
    if file == "htpasswd":
        return only(tasks, lambda task: str((task.get("bootwright.core.private_file") or {}).get("path", "")).endswith("/htpasswd"),
                    "publishes the authentication file")
    source = {"conf.py": "emulator.conf.j2", "unit": "unit.container.j2"}[file]
    return only(tasks, lambda task: (task.get("ansible.builtin.template") or {}).get("src") == source, "publishes " + source)


def credential_steps(tasks):
    """The tasks that observe, read, derive and publish the authentication file."""
    derive = only(tasks, lambda task: "bcrypt" in " ".join(argv_of(task)), "derives the password hash")
    publish = publisher(tasks, "htpasswd")
    read = only(tasks, lambda task: "ansible.builtin.slurp" in task, "reads the published file")
    observe = only(tasks, lambda task: "ansible.builtin.stat" in task and reading(read, task), "observes the file it reads")
    assert in_order(tasks, observe, read, derive, publish)
    return observe, read, derive, publish


SKIPPED = {"changed": False, "skipped": True}


def publish_credentials(material, found, password="password"):
    """The authentication file one apply publishes over what it found at its path.

    `found` is the content of the file there, None when there is none, or what
    the read returned as given. The observation and the read are the role's
    own, over the path the file is published at, and each registers where the
    role's next step reads it. The program runs as the role hands it to the
    image's python3, with the stand-in bcrypt as the only module it imports
    that is not the standard library's. The command module ends its standard
    input with a newline.
    """
    observe, read, derive, publish = credential_steps(load(MACHINE, "apply.yml"))
    variables = machine_scope(material, password)
    templar = Templar(loader=LOADER, variables=variables)
    destination = templar.template(publish["bootwright.core.private_file"]["path"])
    assert templar.template(observe["ansible.builtin.stat"]["path"]) == destination
    assert templar.template(read["ansible.builtin.slurp"]["src"]) == destination
    variables[observe["register"]] = {"changed": False, "stat": {"exists": False} if found is None else REGULAR}
    assert runs(variables, read) is (found is not None)
    variables[read["register"]] = SKIPPED if found is None else slurped(found) if isinstance(found, str) else found
    command = Templar(loader=LOADER, variables=variables).template(derive["ansible.builtin.command"])
    argv = [str(value) for value in command["argv"]]
    assert argv[:2] == ["/usr/bin/podman", "run"] and IMAGE in argv
    program = argv[argv.index("-c") + 1]
    derived = subprocess.run(
        [sys.executable, "-c", program],
        input=(str(command["stdin"]) + "\n").encode(),
        capture_output=True,
        check=True,
        env={"PYTHONPATH": str(material)},
    )
    variables[derive["register"]] = {"stdout": derived.stdout.decode()}
    return str(Templar(loader=LOADER, variables=variables).template(publish["bootwright.core.private_file"]["content"]))


def slurped(content):
    """What ansible.builtin.slurp returns for a file holding this content."""
    return {"changed": False, "content": base64.b64encode(content.encode()).decode(), "encoding": "base64"}


def verifies(material, content, password):
    """Whether the controller, reading this file, accepts the user and password."""
    user, _separator, hashed = content.partition(":")
    program = "import bcrypt, sys; sys.exit(0 if bcrypt.checkpw(sys.argv[1].encode(), sys.argv[2].encode()) else 1)"
    checked = subprocess.run([sys.executable, "-c", program, password, hashed], env={"PYTHONPATH": str(material)}, check=False)
    return user == "admin" and checked.returncode == 0


# What ansible.builtin.stat reports for a regular file.
REGULAR = {"exists": True, "isreg": True, "isdir": False}


def test_a_replay_publishes_the_authentication_file_it_found(material):
    first = publish_credentials(material, None)
    assert verifies(material, first, "correct horse")
    # Salting is why keeping the hash matters: a second fresh hash differs.
    assert publish_credentials(material, None) != first
    assert publish_credentials(material, first) == first


def test_a_password_the_published_hash_no_longer_verifies_is_hashed_again(material):
    first = publish_credentials(material, None)
    (material / "rotated").write_text("battery staple")
    rotated = publish_credentials(material, first, password="rotated")
    assert rotated != first
    assert verifies(material, rotated, "battery staple")
    assert not verifies(material, rotated, "correct horse")


@pytest.mark.parametrize("password", [" leading space", "trailing space ", " both "], ids=["leading", "trailing", "both"])
def test_a_password_keeps_its_surrounding_spaces_in_the_hash(material, password):
    (material / "spaced").write_text(password)
    published = publish_credentials(material, None, password="spaced")
    assert verifies(material, published, password)
    assert not verifies(material, published, password.strip())
    assert publish_credentials(material, published, password="spaced") == published


@pytest.mark.parametrize("found", [
    "admin:not-a-bcrypt-hash",
    "admin",
    "",
    {"changed": False, "content": "not base64 at all!", "encoding": "base64"},
], ids=["another digest", "no hash", "empty", "not base64"])
def test_a_published_file_that_verifies_nothing_is_replaced_by_a_fresh_hash(material, found):
    replaced = publish_credentials(material, found)
    assert verifies(material, replaced, "correct horse")


# The machine's running controller.

# podman inspect executes its --format template over the container's inspect
# data, whose Config.Labels is a map of strings (InspectContainerConfig in
# libpod/define/container_inspect.go, https://github.com/containers/podman), so
# the index template prints the label's value, and nothing for a container
# without it. ansible.builtin.stat reports mtime as the float seconds of
# os.stat's st_mtime and, with checksum_algorithm sha256, the file's SHA-256 as
# checksum. This synthetic start tests a file time later than it, as a host
# clock stepped back leaves it, without host provenance.
STARTED = 1700000000123456789
LATER = STARTED / 1e9 + 3600
LABEL_FORMAT = '{{index .Config.Labels "run-content-sha256"}}'
NO_CONTAINER = {"changed": False, "rc": 125, "stdout": ""}
NO_LABEL = {"changed": False, "rc": 0, "stdout": ""}


def destination(task):
    if "bootwright.core.private_file" in task:
        return task["bootwright.core.private_file"]["path"]
    return (task.get("ansible.builtin.copy") or task.get("ansible.builtin.template"))["dest"]


def controller_steps(tasks):
    """The tasks that measure the controller's files, name its content, read the content it started from, and restart it."""
    restart = only(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/systemctl", "restart"], "restarts the controller")
    files = only(tasks, lambda task: (task.get("ansible.builtin.stat") or {}).get("get_checksum") is True, "measures its files")
    content = only(tasks, lambda task: "substrate_libvirt_machine_content" in (task.get("ansible.builtin.set_fact") or {}),
                   "names its content")
    started = only(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/podman", "inspect"] and reading(restart, task),
                   "reads the content it started from")
    publishers = {file: publisher(tasks, file) for file in ("conf.py", "htpasswd", "tls.crt", "tls.key", "unit")}
    assert all(in_order(tasks, publishing, files, content, publishers["unit"], restart)
               for file, publishing in publishers.items() if file != "unit")
    assert in_order(tasks, files, content, publishers["unit"], started, restart)
    return restart, files, content, started, publishers


def measured(paths, newer):
    """What the stat loop answers over the files: each one's digest, a newer content's for `newer`, and a time later than any start."""
    return [{"item": path, "stat": dict(REGULAR, mtime=LATER, checksum=hashlib.sha256(
        (path + ("new" if paths[path] in newer else "")).encode()).hexdigest())} for path in paths]


def controller_attempt(material, newer=(), changed=(), start=None, unit="active", definitions=({}, {})):
    """Whether an apply over the controller restarts it, and the outcome it publishes.

    Every step reports no change unless `changed` names its file; `newer`
    names the files whose content was published since the controller started,
    and podman answers `start` for its label, by default the content it
    started from. Every file time is later than the start, as a host clock
    stepped back leaves it.
    """
    tasks = load(MACHINE, "apply.yml")
    restart, files, content, started, publishers = controller_steps(tasks)
    variables = machine_scope(material)
    variables["ansible_search_path"] = [str(ROLES / MACHINE)]
    variables.update({task["register"]: {"changed": False} for task in tasks if task.get("register")})
    claim = service_claims.for_request(variables["bootwright_substrate_machine_request"], CREATOR)
    variables["substrate_libvirt_machine_controller_claim"]["mark"] = service_claims.ownership_label(claim)
    variables["substrate_libvirt_machine_before"] = {
        "observation": {"controller": IMAGE, "disks": [], "domain": "bootwright-lab-rhel-01", "unit": unit},
        "definition": definitions[0],
    }
    comparison = only(tasks, lambda task: task.get("register") == "substrate_libvirt_machine_defined",
                      "compares the persistent definition")
    after_definition = {"definition": definitions[1]}
    variables[comparison["register"]] = after_definition
    after_definition["changed"] = Templar(loader=LOADER, variables=variables).evaluate_conditional(comparison["changed_when"])
    templar = Templar(loader=LOADER, variables=variables)
    paths = {Templar(loader=LOADER, variables=dict(variables, item={"name": file})).template(destination(task)): file
             for file, task in publishers.items()}
    others = {path: file for path, file in paths.items() if file != "unit"}
    assert sorted(templar.template(files["loop"])) == sorted(others)
    unit_file = templar.template(trust_as_template((ROLES / MACHINE / "templates" / "unit.container.j2").read_text()))
    assert templar.template(started["ansible.builtin.command"]["argv"]) == [
        "/usr/bin/podman", "inspect", "--type", "container", "--format", LABEL_FORMAT, UNIT,
    ]
    assert "ContainerName=%s" % UNIT in unit_file.splitlines()
    assert "Label=run-content-sha256=" in unit_file.splitlines()
    for file in changed:
        variables[publishers[file]["register"]] = {"changed": True}
    variables[files["register"]] = {"changed": False, "results": measured(others, newer)}
    variables.update(Templar(loader=LOADER, variables=variables).template(content["ansible.builtin.set_fact"]))
    earlier = unit_file + ("Network=earlier\n" if "unit" in newer else "")
    running = unit_content.content_digest(earlier, {item["item"]: item["stat"]["checksum"] for item in measured(others, ())})
    if runs(variables, started):
        variables[started["register"]] = {"changed": False, "rc": 0, "stdout": running} if start is None else start
    else:
        variables[started["register"]] = SKIPPED
    restarted = runs(variables, restart)
    variables[restart["register"]] = {"changed": True} if restarted else SKIPPED
    completion = only(
        tasks,
        lambda task: (task.get("bootwright.core.substrate_libvirt_machine_protocol") or {}).get("phase") == "completed",
        "publishes the completion",
    )
    outcome = Templar(loader=LOADER, variables=variables).template(completion["bootwright.core.substrate_libvirt_machine_protocol"]["outcome"])
    return restarted, outcome


DOMAIN_DEFINITION = """<domain>
  <memory unit="MiB">2048</memory>
  <vcpu>2</vcpu>
  <os><boot dev="hd"/><boot dev="cdrom"/></os>
  <devices>
    <interface type="network"><mac address="52:54:00:00:00:01"/><source network="before"/></interface>
    <interface type="bridge"><mac address="52:54:00:00:00:02"/><source bridge="virbr-before"/><boot order="2"/></interface>
    <disk device="cdrom"><target dev="sda"/><boot order="1"/></disk>
    <tpm model="tpm-crb"/>
  </devices>
</domain>"""


def fields_from(xml):
    def runner(argv, **_options):
        assert argv[-3:] == ["dumpxml", "--inactive", "guest"]
        return 0, xml, ""

    return substrate_libvirt.definition_fields(runner, "qemu:///system", "guest")[0]


@pytest.mark.parametrize(("before", "after"), [
    ("<vcpu>2", "<vcpu>4"),
    (">2048</memory>", ">4096</memory>"),
    ("00:00:01", "00:00:03"),
    ('network="before"', 'network="after"'),
    ('bridge="virbr-before"', 'bridge="virbr-after"'),
    ('<tpm model="tpm-crb"/>', ""),
    ('<boot dev="hd"/><boot dev="cdrom"/>', '<boot dev="cdrom"/><boot dev="hd"/>'),
    ('<boot order="2"/>', '<boot order="3"/>'),
], ids=["vcpu", "memory", "mac", "network", "bridge", "tpm", "firmware-boot", "device-boot"])
def test_a_redefine_that_changes_the_definition_reports_changed(material, before, after):
    definitions = fields_from(DOMAIN_DEFINITION), fields_from(DOMAIN_DEFINITION.replace(before, after))
    assert controller_attempt(material, definitions=definitions) == (False, "changed")


def test_a_redefine_over_an_identical_definition_reports_unchanged(material):
    before = fields_from(DOMAIN_DEFINITION)
    assert controller_attempt(material, definitions=(before, before)) == (False, "unchanged")


@pytest.mark.parametrize("definitions", [(None, {}), ({}, None), (None, None)])
def test_an_unanswered_definition_read_reports_changed(material, definitions):
    assert controller_attempt(material, definitions=definitions) == (False, "changed")


def test_the_published_observation_reads_the_final_definition():
    tasks = load(MACHINE, "apply.yml")
    before = only(tasks, lambda task: task.get("register") == "substrate_libvirt_machine_before", "reads the original domain")
    proof = only(tasks, lambda task: task.get("name") == "Prove the persistent owner before redefining an existing domain", "proves the persistent owner")
    define = only(tasks, lambda task: "define" in argv_of(task), "defines the domain")
    compared = only(tasks, lambda task: task.get("register") == "substrate_libvirt_machine_defined", "reads the new definition")
    after = only(tasks, lambda task: task.get("register") == "substrate_libvirt_machine_after", "reads completion evidence")
    publish = only(tasks, lambda task: (task.get("bootwright.core.substrate_libvirt_machine_protocol") or {}).get("phase") == "completed",
                   "publishes completion")
    assert in_order(tasks, before, proof, define, compared, after, publish)
    assert before["bootwright.core.libvirt_domain_inspect"]["definition"] is True
    conditions = proof["ansible.builtin.assert"]["that"]
    for presence, expected in ((True, True), (False, False)):
        observation = {"domain": "", "domainAnswered": presence}
        variables = {"substrate_libvirt_machine_before": {"observation": observation, "definitionOwned": None}}
        templar = Templar(loader=LOADER, variables=variables)
        assert all(templar.evaluate_conditional(condition) for condition in conditions) is expected
    assert compared["bootwright.core.libvirt_domain_inspect"]["definition_only"] is True
    assert after["bootwright.core.libvirt_domain_inspect"]["definition"] is True
    assert publish["bootwright.core.substrate_libvirt_machine_protocol"]["observation"] == "{{ substrate_libvirt_machine_after.observation }}"


# Every file time is later than the start, so a replay that compared them
# would restart the controller on every apply: the content decides.
def test_a_replay_over_a_controller_started_from_its_files_restarts_nothing(material):
    assert controller_attempt(material) == (False, "unchanged")


# An attempt stopped between publishing a file and restarting leaves the
# controller on the file it mounted, while the next attempt finds the published
# one unchanged: a rotated password whose hash the file already holds, a moved
# port, or another image.
@pytest.mark.parametrize("file", ["conf.py", "htpasswd", "tls.crt", "tls.key", "unit"])
def test_a_file_published_after_the_controller_started_restarts_it(material, file):
    assert controller_attempt(material, newer=(file,)) == (True, "changed")


def test_an_interrupted_rotation_restarts_the_controller_on_the_hash_it_kept(material):
    (material / "rotated").write_text("battery staple")
    published = publish_credentials(material, None, password="rotated")
    assert publish_credentials(material, published, password="rotated") == published
    assert controller_attempt(material, newer=("htpasswd",)) == (True, "changed")


@pytest.mark.parametrize("attempt", [
    {"changed": ("conf.py",)},
    {"start": NO_CONTAINER},
    {"start": NO_LABEL},
    {"start": {"changed": False, "rc": 0, "stdout": "<no value>"}},
], ids=["a file this attempt changed", "no container", "no label", "podman's missing value"])
def test_a_controller_not_proved_to_run_its_files_is_restarted(material, attempt):
    assert controller_attempt(material, **attempt) == (True, "changed")


# The restart starts the container from the unit the attempt published, so the
# container then carries the label the next attempt reads.
def test_an_owned_controller_without_a_content_label_restarts_once(material):
    assert controller_attempt(material, start=NO_LABEL) == (True, "changed")
    assert controller_attempt(material) == (False, "unchanged")


def test_a_controller_that_is_not_running_is_started_rather_than_restarted(material):
    assert controller_attempt(material, newer=("htpasswd",), unit="inactive") == (False, "changed")


def package_task():
    return only(load("substrate_libvirt_host", "apply.yml"), lambda task: task.get("register") == "substrate_libvirt_host_packages",
                "installs the hypervisor closure")


def test_the_hypervisor_closure_is_one_dnf_transaction_over_every_requested_package():
    task = package_task()
    packages = ["libvirt-daemon-driver-qemu", "qemu-kvm", "libvirt-client"]
    variables = {"bootwright_substrate_host_request": {"packages": packages, "provisioned": True}}
    rendered = Templar(loader=LOADER, variables=variables).template(task["ansible.builtin.command"]["argv"])
    assert "loop" not in task
    assert rendered == ["/usr/bin/dnf", "--assumeyes", "--setopt=install_weak_deps=False", "install", "--"] + packages


@pytest.mark.parametrize("stdout, changed", [("Nothing to do.\nComplete!\n", False), ("Installing:\n qemu-kvm\nComplete!\n", True), ("", True)])
def test_the_closure_reports_a_change_only_when_dnf_changed_something(stdout, changed):
    task = package_task()
    variables = {"substrate_libvirt_host_packages": {"stdout": stdout, "rc": 0}}
    assert Templar(loader=LOADER, variables=variables).evaluate_conditional(trust_as_template(str(task["changed_when"]))) is changed
    assert task["environment"] == {"LC_ALL": "C"}
