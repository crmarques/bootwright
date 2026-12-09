"""A managed-OS installation names its target's refused pre-boot proof to its runner.

The apply's rescue names the refusal the substrate's proof left (roles/
managedos_install_anaconda/tasks/apply.yml), and the runner reports the
diagnostic Go gave that reason for the Machine (internal/substrate, preboot.go)
instead of the adapter's failure. A reason Go gave none would break the
runner's protocol, so the action publishes only the ones the proof names.
"""

from __future__ import annotations

import json
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.action import managedos_install_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import managedos_update_worker as worker
from ansible_collections.bootwright.core.plugins.modules import managedos_update as update_module


def run(args, monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    module = protocol.ActionModule.__new__(protocol.ActionModule)
    module._task = SimpleNamespace(args=args)
    return module.run(task_vars={}), published


@pytest.mark.parametrize("reason", ["hardware-mismatch", "identity-mismatch", "machine-running"])
def test_each_pre_boot_refusal_is_named_to_the_runner(reason, monkeypatch):
    result, published = run({"phase": "refused", "reason": reason}, monkeypatch)
    assert result == {"changed": False}
    assert published == [{"phase": "refused", "reason": reason}]


@pytest.mark.parametrize("reason", [None, "", "release-stamp", "machine-running-node-0", "machine-running ", "media-changed-tree"],
                         ids=repr)
def test_a_refusal_the_installation_does_not_name_is_never_published(reason, monkeypatch):
    args = {"phase": "refused"}
    if reason is not None:
        args["reason"] = reason
    result, published = run(args, monkeypatch)
    assert result == {"failed": True, "msg": "the installation capability result could not be published"}
    assert not published


def test_prepared_publishes_only_the_marker(monkeypatch):
    acknowledged = []
    monkeypatch.setattr(protocol, "emit", lambda message, acknowledge=False: acknowledged.append((message, acknowledge)))
    module = protocol.ActionModule.__new__(protocol.ActionModule)
    module._task = SimpleNamespace(args={"phase": "prepared", "marker": " the-marker\n", "registration": {"state": "owned"},
                                         "digest": "1" * 64})
    assert module.run(task_vars={}) == {"changed": False}
    assert acknowledged == [({"phase": "prepared", "preparation": {"marker": "the-marker"}}, True)]
    for marker in (None, "", "x" * (protocol.MAX_MARKER + 1)):
        result, published = run({"phase": "prepared", "marker": marker}, monkeypatch)
        assert result == {"failed": True, "msg": "the installation capability result could not be published"}
        assert not published


# A boot image the attempt finds changed since the plan froze it is named with
# the diagnostic Go gave it (selection.go). The tree image is the shared
# package-tree publication's to name, so the installation never names it.
def test_a_changed_boot_image_is_named_to_the_runner(monkeypatch):
    result, published = run({"phase": "refused", "reason": "media-changed-boot"}, monkeypatch)
    assert result == {"changed": False}
    assert published == [{"phase": "refused", "reason": "media-changed-boot"}]


@pytest.mark.parametrize("reason", ["ssh-policy-unavailable", "ssh-policy-host-excluded", "ssh-policy-fleet-excluded",
                                    "ssh-policy-generated-excluded", "fips-not-enabled", "selinux-unproved", "root-encryption-unproved",
                                    "registration-input", "registration-foreign", "registration-refused",
                                    "registration-identity-collision", "registration-unavailable", "registration-repositories",
                                    "registration-unreachable", "registration-trust-path", "installer-unfinished"])
def test_early_key_policy_refusals_use_the_go_owned_public_diagnostic(reason, monkeypatch):
    result, published = run({"phase": "refused", "reason": reason}, monkeypatch)
    assert result == {"changed": False}
    assert published == [{"phase": "refused", "reason": reason}]


DIGEST = "1" * 64
IDENTITY = "fedcba9876543210" * 4


def test_presence_carries_the_tree_identity_the_inspection_read():
    for observed, carried in ((IDENTITY, IDENTITY), ("", ""), (None, "")):
        evidence = protocol.presence({"power": "On", "observation": {"tree": True, "treeIdentity": observed}, "requires": need()}, DIGEST)
        assert evidence["treeIdentity"] == carried


@pytest.mark.parametrize("identity", ["abc", IDENTITY.upper(), IDENTITY + "0", 7], ids=repr)
def test_a_malformed_tree_identity_is_never_published(identity):
    with pytest.raises(ValueError, match="tree identity"):
        protocol.presence({"power": "On", "observation": {"treeIdentity": identity}, "requires": need()}, DIGEST)


def test_a_removal_reports_no_tree_identity():
    evidence = protocol.absence({"observation": {"treeIdentity": IDENTITY}, "requires": need()}, DIGEST)
    assert evidence["treeIdentity"] == ""


def need(**required):
    """The frozen requires block of a request requiring exactly these proofs."""
    return dict(dict.fromkeys(sorted(protocol.REQUIRES), False), **required)


def proved(**extra):
    """A completion's arguments that prove every other postcondition."""
    arguments = {"digest": DIGEST, "power": "On", "marker": "{}", "hostKey": "ssh-ed25519 AAAA", "address": "192.0.2.10",
                 "reachable": True, "network": True, "networkReboot": True, "observation": {"image": True}, "requires": need()}
    arguments.update(extra)
    return arguments


# A Machine whose SELinux is managed completes only when the installed system
# proved enforcing the targeted policy; any other is unaffected by what it reports.
def test_a_managed_selinux_installation_completes_only_with_the_selinux_proof():
    evidence, refused = protocol.completion(proved(requires=need(selinux=True), selinux=False))
    assert evidence["selinux"] is False and evidence["postcondition"] is False
    assert refused is not None and refused.endswith("not proved: selinux")
    evidence, refused = protocol.completion(proved(requires=need(selinux=True), selinux="True"))
    assert evidence["selinux"] is True and evidence["postcondition"] is True and refused is None
    for arguments in (proved(), proved(requires=need(selinux=False), selinux=False)):
        evidence, refused = protocol.completion(arguments)
        assert evidence["postcondition"] is True and refused is None
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["selinux"] is False


# A FIPS installation completes only when the installed system proved FIPS
# mode; any other installation is unaffected by what it reports.
def test_a_fips_installation_completes_only_with_the_fips_proof():
    evidence, refused = protocol.completion(proved(requires=need(fips=True), fips=False))
    assert evidence["fips"] is False and evidence["postcondition"] is False
    assert refused is not None and refused.endswith("not proved: fips")
    evidence, refused = protocol.completion(proved(requires=need(fips=True), fips="True"))
    assert evidence["fips"] is True and evidence["postcondition"] is True and refused is None
    for arguments in (proved(), proved(fips=False), proved(requires=need(fips=False))):
        evidence, refused = protocol.completion(arguments)
        assert evidence["fips"] is False and evidence["postcondition"] is True and refused is None
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["fips"] is False


# An encrypting installation completes only when the installed system proved
# its root filesystem on a TPM2-bound LUKS device; any other installation is
# unaffected by what it reports.
def test_an_encrypting_installation_completes_only_with_the_root_encryption_proof():
    evidence, refused = protocol.completion(proved(requires=need(rootEncryption=True), rootEncryption=False))
    assert evidence["rootEncryption"] is False and evidence["postcondition"] is False
    assert refused is not None and refused.endswith("not proved: rootEncryption")
    evidence, refused = protocol.completion(proved(requires=need(rootEncryption=True), rootEncryption="True"))
    assert evidence["rootEncryption"] is True and evidence["postcondition"] is True and refused is None
    for arguments in (proved(), proved(rootEncryption=False), proved(requires=need(rootEncryption=False))):
        evidence, refused = protocol.completion(arguments)
        assert evidence["rootEncryption"] is False and evidence["postcondition"] is True and refused is None
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["rootEncryption"] is False


# A root disk declared by serial number records the WWN it reported to the
# installer's proof, or none when it reported none; its installation completes
# only once that record was read and is well formed. Any other installation
# records none, whatever it is given.
def test_a_serial_declared_root_records_the_wwn_it_reported_to_the_installer():
    for value, recorded in (("naa.5000c500a1b2c3d4\n", "naa.5000c500a1b2c3d4"), ("eui.0025388b91c0a2f1", "eui.0025388b91c0a2f1"), ("\n", ""), ("", "")):
        evidence, refused = protocol.completion(proved(requires=need(rootWWN=True), rootWWNRead=True, rootWWN=value))
        assert evidence["rootWWN"] == recorded and evidence["postcondition"] is True and refused is None
    for arguments in (proved(requires=need(rootWWN=True), rootWWNRead=False, rootWWN="naa.5000c500a1b2c3d4"),
                      proved(requires=need(rootWWN=True), rootWWN="naa.5000c500a1b2c3d4"),
                      proved(requires=need(rootWWN=True), rootWWNRead=True, rootWWN=" naa.5000c500a1b2c3d4"),
                      proved(requires=need(rootWWN=True), rootWWNRead=True, rootWWN="naa.\u00e9"),
                      proved(requires=need(rootWWN=True), rootWWNRead=True, rootWWN="x" * 257)):
        evidence, refused = protocol.completion(arguments)
        assert evidence["rootWWN"] == "" and evidence["postcondition"] is False
        assert refused is not None and refused.endswith("not proved: rootWWN")
    for arguments in (proved(), proved(rootWWNRead=True, rootWWN="naa.5000c500a1b2c3d4"), proved(requires=need(rootWWN=False), rootWWN="naa.1")):
        evidence, refused = protocol.completion(arguments)
        assert evidence["rootWWN"] == "" and evidence["postcondition"] is True and refused is None
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["rootWWN"] == ""


CONSUMER = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"


# A registering installation completes only when the worker read a registration
# this installation owns; any other installation is unaffected by what it reads.
def test_a_registering_installation_completes_only_with_an_owned_registration():
    for read in ({"consumer": "", "state": "absent"}, {"consumer": CONSUMER, "state": "pending"},
                 {"consumer": "", "state": "foreign"}, {}, None):
        evidence, refused = protocol.completion(proved(requires=need(registration=True), registration=read))
        assert evidence["postcondition"] is False
        assert refused is not None and refused.endswith("not proved: registration")
    evidence, refused = protocol.completion(proved(requires=need(registration=True), registration={"consumer": CONSUMER, "state": "owned"}))
    assert evidence["registration"] == {"consumer": CONSUMER, "state": "owned"}
    assert evidence["postcondition"] is True and refused is None
    for arguments in (proved(), proved(registration={"consumer": "", "state": "absent"}), proved(requires=need(registration=False))):
        evidence, refused = protocol.completion(arguments)
        assert evidence["postcondition"] is True and refused is None
    assert protocol.completion(proved())[0]["registration"] == {"consumer": "", "state": ""}
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["registration"] == {"consumer": "", "state": ""}


@pytest.mark.parametrize("read", [
    {"consumer": CONSUMER, "state": "registered"},
    {"consumer": "", "state": "owned"},
    {"consumer": "", "state": "pending"},
    {"consumer": CONSUMER.upper(), "state": "owned"},
    {"consumer": CONSUMER + "0", "state": "owned"},
    {"consumer": CONSUMER, "state": "absent"},
    {"consumer": CONSUMER, "state": "foreign"},
    {"consumer": CONSUMER, "state": "owned", "changed": True},
    {"state": "absent"},
    {"consumer": 7, "state": "owned"},
    "owned",
], ids=repr)
def test_a_malformed_registration_is_never_published(read, monkeypatch):
    with pytest.raises(ValueError, match="registration"):
        protocol.presence(proved(registration=read), DIGEST)
    result, published = run(dict(proved(registration=read), phase="completed", outcome="changed"), monkeypatch)
    assert result.get("failed") is True and not published


# A registering removal publishes its absence only when the machine holds no
# registration its installation created; any other removal is unaffected.
def test_a_registering_removal_publishes_only_a_released_registration(monkeypatch):
    for read in ({"consumer": CONSUMER, "state": "unregistered"}, {"consumer": "", "state": "absent"},
                 {"consumer": "", "state": "retained"}):
        evidence, refused = protocol.completion({"digest": DIGEST, "removed": True, "observation": {},
                                                 "requires": need(registration=True), "unregisters": True, "registration": read})
        assert evidence["registration"] == read and evidence["postcondition"] is True and refused is None
        result, published = run({"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True,
                                 "observation": {}, "requires": need(registration=True), "unregisters": True, "registration": read}, monkeypatch)
        assert result == {"changed": False} and published[0]["evidence"]["registration"] == read
    for read in ({"consumer": CONSUMER, "state": "owned"}, {"consumer": CONSUMER, "state": "pending"}, {}, None):
        evidence, refused = protocol.completion({"digest": DIGEST, "removed": True, "observation": {},
                                                 "requires": need(registration=True), "unregisters": True, "registration": read})
        assert evidence["postcondition"] is False
        assert refused is not None and refused.endswith("still present: registration")
    evidence, refused = protocol.completion({"digest": DIGEST, "removed": True, "observation": {"image": True},
                                             "requires": need(registration=True), "unregisters": True, "registration": {}})
    assert refused is not None and refused.endswith("still present: image, registration")
    for arguments in ({"requires": need()}, {"requires": need(registration=True), "registration": {"consumer": CONSUMER, "state": "owned"}},
                      {"requires": need(), "unregisters": True, "registration": {"consumer": CONSUMER, "state": "owned"}}):
        evidence, refused = protocol.completion(dict(arguments, digest=DIGEST, removed=True, observation={}))
        assert evidence["postcondition"] is True and refused is None
    for read in ({"consumer": "", "state": "unregistered"}, {"consumer": CONSUMER, "state": "retained"}):
        with pytest.raises(ValueError, match="registration"):
            protocol.registration(read)


KERNEL = "5.14.0-611.5.1.el9_7.x86_64"
COMPLETE = {"kernel": KERNEL, "packages": 212, "pin": "release", "rebooted": True, "release": "9.8", "state": "complete", "transaction": 3}
NONE = {"kernel": "", "packages": 0, "pin": "", "rebooted": False, "release": "", "state": "none", "transaction": 0}


# An installation updating within its release completes only with a complete
# update; one that updates nothing records state none without reading the guest.
def test_an_updating_installation_completes_only_with_a_complete_update():
    for read in (dict(COMPLETE, state="upgraded", rebooted=False), dict(COMPLETE, state="pending", rebooted=False, transaction=0),
                 dict(NONE, state="absent"), dict(NONE, state="foreign"), {}, None):
        evidence, refused = protocol.completion(proved(requires=need(update=True), update=read))
        assert evidence["postcondition"] is False
        assert refused is not None and refused.endswith("not proved: update")
    evidence, refused = protocol.completion(proved(requires=need(update=True), update=COMPLETE))
    assert evidence["update"] == COMPLETE and evidence["postcondition"] is True and refused is None
    unchanged = dict(COMPLETE, packages=0, rebooted=False, transaction=0)
    assert protocol.completion(proved(requires=need(update=True), update=unchanged))[0]["postcondition"] is True
    for pin in protocol.UPDATE_PINS:
        assert protocol.completion(proved(requires=need(update=True), update=dict(COMPLETE, pin=pin)))[0]["update"]["pin"] == pin
    for arguments in (proved(), proved(requires=need(update=False)), proved(update=NONE)):
        evidence, refused = protocol.completion(arguments)
        assert evidence["update"] == NONE and evidence["postcondition"] is True and refused is None
    evidence, refused = protocol.completion(proved(update=COMPLETE))
    assert evidence["postcondition"] is False and refused.endswith("not proved: update")
    assert protocol.absence({"observation": {}, "requires": need()}, DIGEST)["update"] == dict(NONE, state="")


def test_an_update_to_the_latest_publishes_its_realized_minor_under_the_major_pin():
    latest = dict(COMPLETE, pin="major", release="9.10")
    evidence, refused = protocol.completion(proved(requires=need(update=True), update=latest))
    assert evidence["update"] == latest and evidence["postcondition"] is True and refused is None
    assert protocol.update(dict(latest, state="upgraded", rebooted=False)) == dict(latest, state="upgraded", rebooted=False)


def test_an_observation_publishes_an_unfinished_update(monkeypatch):
    for read in (dict(COMPLETE, state="upgraded", rebooted=False), dict(NONE, state="foreign"), {}):
        result, published = run(dict(proved(requires=need(update=True), update=read), phase="completed", outcome="unchanged", observed=True),
                                monkeypatch)
        assert result == {"changed": False}
        assert published[0]["evidence"]["update"] == (read or dict(NONE, state="")) and published[0]["evidence"]["postcondition"] is False


@pytest.mark.parametrize("state", ["absent", "foreign"])
def test_an_inspection_without_an_owned_update_publishes_neutral_evidence(monkeypatch, state):
    def owned(_request, _latest):
        if state == "foreign":
            raise worker.Refused("update-foreign")
        return None

    guest = SimpleNamespace(owned=owned, kernel=lambda: KERNEL)
    native = worker.inspect_operation(guest, {"request": DIGEST, "policy": "withinRelease", "release": "9.8"})
    neutral = dict(NONE, state=state)
    assert native == dict(neutral, changed=False, kernel=KERNEL)
    wire = SimpleNamespace(timed_out=False, cause=None, code=0,
                           stdout=(json.dumps({"ok": True, "result": native}) + "\n").encode())
    outcome = update_module.interpret("inspect", "9.8", wire)
    result, published = run(dict(proved(requires=need(update=True), update=outcome["evidence"]),
                                 phase="completed", outcome="unchanged", observed=True), monkeypatch)
    assert outcome == {"changed": False, "evidence": neutral, "ok": True, "updated": False}
    assert result == {"changed": False} and len(published) == 1
    assert published[0]["evidence"]["update"] == neutral
    assert published[0]["evidence"]["postcondition"] is False
    assert native == dict(neutral, changed=False, kernel=KERNEL)


@pytest.mark.parametrize("read", [
    dict(COMPLETE, state="installed"),
    dict(COMPLETE, rebooted=False),
    dict(COMPLETE, state="upgraded"),
    dict(COMPLETE, release="9"),
    dict(COMPLETE, release="9.08"),
    dict(COMPLETE, kernel=""),
    dict(COMPLETE, kernel="5.14 0"),
    dict(COMPLETE, transaction=-1),
    dict(COMPLETE, packages=True),
    dict(COMPLETE, transaction="3"),
    dict(COMPLETE, changed=True),
    dict(NONE, release="9.8"),
    dict(NONE, state="absent", packages=1),
    dict(COMPLETE, pin=""),
    dict(COMPLETE, pin="minor"),
    dict(NONE, pin="release"),
    {key: value for key, value in COMPLETE.items() if key != "pin"},
    {"state": "complete"},
    "complete",
], ids=repr)
def test_a_malformed_update_is_never_published(read, monkeypatch):
    with pytest.raises(ValueError, match="update"):
        protocol.presence(proved(update=read, requires=need(update=True)), DIGEST)
    result, published = run(dict(proved(update=read, requires=need(update=True)), phase="completed", outcome="changed"), monkeypatch)
    assert result.get("failed") is True and not published


@pytest.mark.parametrize("reason, detail", [
    ("update-release-unavailable", None), ("update-release-mismatch", "9.6"), ("update-release-drift", "9.9@rhel-9-baseos"),
    ("update-no-repository", None), ("update-foreign", None), ("update-unavailable", "metadata"), ("update-failed", "transaction"),
])
def test_each_update_refusal_is_named_with_its_detail(reason, detail, monkeypatch):
    args = {"phase": "refused", "reason": reason}
    if detail is not None:
        args["detail"] = detail
    result, published = run(args, monkeypatch)
    assert result == {"changed": False}
    assert published == [dict({"phase": "refused", "reason": reason}, **({"detail": detail} if detail else {}))]


@pytest.mark.parametrize("detail", ["https://mirror.example.test/rhel", "9.9 from repo", "x" * 161, "cause\n"], ids=repr)
def test_a_detail_outside_the_closed_set_is_never_published(detail, monkeypatch):
    result, published = run({"phase": "refused", "reason": "update-failed", "detail": detail}, monkeypatch)
    assert result == {"changed": False} and published == [{"phase": "refused", "reason": "update-failed"}]


RELEASE = {"id": "rhel", "kernel": "5.14.0-570.12.1.el9_6.x86_64", "versionId": "9.6"}


# An observation that reached the installed system publishes the release it
# read; an unread one, and every removal, publish it empty, and neither moves
# the postcondition.
def test_presence_carries_the_release_the_observation_read():
    evidence, refused = protocol.completion(proved(os=RELEASE))
    assert evidence["os"] == RELEASE and evidence["postcondition"] is True and refused is None
    for unread in (None, "", {}):
        evidence, refused = protocol.completion(proved(os=unread))
        assert evidence["os"] == {"id": "", "kernel": "", "versionId": ""} and refused is None
    assert protocol.absence({"observation": {}, "os": RELEASE, "requires": need()}, DIGEST)["os"] == {"id": "", "kernel": "", "versionId": ""}


@pytest.mark.parametrize("read", [
    dict(RELEASE, id="r" * 65),
    dict(RELEASE, versionId="9 6"),
    dict(RELEASE, versionId='"9.6"'),
    dict(RELEASE, kernel="5.14/0"),
    dict(RELEASE, kernel="k" * 129),
    dict(RELEASE, id="rhel\n"),
    dict(RELEASE, versionId=9.6),
    dict(RELEASE, extra=""),
    {key: value for key, value in RELEASE.items() if key != "kernel"},
    "rhel",
], ids=repr)
def test_a_malformed_release_is_never_published(read, monkeypatch):
    with pytest.raises(ValueError, match="os"):
        protocol.presence(proved(os=read), DIGEST)
    result, published = run(dict(proved(os=read), phase="completed", outcome="unchanged", observed=True), monkeypatch)
    assert result.get("failed") is True and not published


# Which proofs a completion requires is Go's to derive: the plugin reads the
# frozen requires block as passed through, exactly five booleans, and refuses
# to publish anything for a request lacking it or carrying any other shape.
@pytest.mark.parametrize("required", [
    None, {}, "True", need(fips="True"), dict(need(), extra=False),
    {key: False for key in sorted(protocol.REQUIRES) if key != "rootWWN"}, need(update=1),
], ids=repr)
def test_a_completion_without_the_frozen_requires_block_is_never_published(required, monkeypatch):
    arguments = proved()
    if required is None:
        del arguments["requires"]
    else:
        arguments["requires"] = required
    for removed in (False, True):
        with pytest.raises(ValueError, match="requires"):
            protocol.completion(dict(arguments, removed=removed))
        result, published = run(dict(arguments, removed=removed, phase="completed", outcome="changed"), monkeypatch)
        assert result.get("failed") is True and not published
