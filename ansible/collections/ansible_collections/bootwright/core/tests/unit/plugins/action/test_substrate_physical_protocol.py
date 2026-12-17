"""A physical machine is proved, and an incomplete inventory proves nothing."""

from __future__ import annotations

from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.action import substrate_physical_protocol

DIGEST = "c" * 64
DECLARED = ["aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"]
ENDPOINT = "https://bmc.example.test/redfish/v1/Systems/1"


def arguments(**overrides):
    observation = {
        "addresses": list(DECLARED),
        "failures": [],
        "manufacturer": "Acme",
        "model": "R740",
        "power": "Off",
        "serial": "SN1",
        "uuid": "uuid-1",
    }
    observation.update(overrides.pop("observation", {}))
    values = {"digest": DIGEST, "endpoint": ENDPOINT, "observation": observation, "expected": list(DECLARED)}
    values.update(overrides)
    return values


def test_the_declared_machine_is_proved_by_its_complete_inventory():
    evidence = substrate_physical_protocol.presence(arguments(), DIGEST)
    assert evidence["postcondition"]
    assert evidence["uuid"] == "uuid-1" and evidence["power"] == "Off"


# The proof is set equality: a reported address the declaration does not name
# is another server, or one re-cabled since, so it refuses and is counted,
# never printed.
def test_hardware_beyond_the_declaration_refuses():
    values = arguments(observation={"addresses": DECLARED + ["aa:bb:cc:dd:ee:09"]})
    evidence = substrate_physical_protocol.presence(values, DIGEST)
    assert not evidence["postcondition"]
    names = substrate_physical_protocol.unproved(evidence, values)
    assert names == ["an inventory free of addresses the Machine does not declare (1 reported)"]
    assert not any("ee:09" in name for name in names)


# An inventory that could not be read in full proves nothing about which
# machine this is, so data-loss authorization must never reach past it.
@pytest.mark.parametrize("observation,reason", [
    ({"failures": ["member[1] could not be read"]}, "a complete hardware inventory (member[1] could not be read)"),
    ({"addresses": ["aa:bb:cc:dd:ee:01"]}, "declared address aa:bb:cc:dd:ee:02"),
    ({"power": ""}, "a power state"),
    ({"uuid": "", "serial": ""}, "a system identity"),
])
def test_an_unproved_machine_names_what_is_missing(observation, reason):
    values = arguments(observation=observation)
    evidence = substrate_physical_protocol.presence(values, DIGEST)
    assert not evidence["postcondition"]
    assert reason in substrate_physical_protocol.unproved(evidence, values)


# A NIC the inventory lacks is named as the desired state names it, by its
# declared name and address, never by anything the controller reported.
def test_a_missing_declared_nic_is_named_by_its_declared_name():
    values = arguments(observation={"addresses": ["aa:bb:cc:dd:ee:01"], "uuid": "uuid-reported",
                                    "serial": "SN-reported"},
                       declared=[{"name": "eno1", "macAddress": "aa:bb:cc:dd:ee:01"},
                                 {"name": "eno2", "macAddress": "aa:bb:cc:dd:ee:02"}])
    evidence = substrate_physical_protocol.presence(values, DIGEST)
    names = substrate_physical_protocol.unproved(evidence, values)
    assert names == ["declared NIC eno2 (aa:bb:cc:dd:ee:02)"]
    assert not any("reported" in name for name in names)


# A declared NIC name outside its bound refuses the publication rather than
# print it.
def test_a_declared_name_outside_its_bound_is_refused():
    values = arguments(observation={"addresses": ["aa:bb:cc:dd:ee:01"]},
                       declared=[{"name": "n" * 65, "macAddress": "aa:bb:cc:dd:ee:02"}])
    evidence = substrate_physical_protocol.presence(values, DIGEST)
    with pytest.raises(ValueError):
        substrate_physical_protocol.unproved(evidence, values)


# The inventory failures named are the client's own positional lines, at most
# eight of them, each cut to 64 printable characters, and a count of the rest.
def test_the_inventory_failures_named_are_bounded():
    failures = ["\x1b[31m" + "m" * 80] + ["member[%d] reports no hardware address" % index for index in range(9)]
    values = arguments(observation={"failures": failures})
    evidence = substrate_physical_protocol.presence(values, DIGEST)
    named = substrate_physical_protocol.unproved(evidence, values)[0]
    assert named.startswith("a complete hardware inventory (") and named.endswith(", and 2 more)")
    shown = named[len("a complete hardware inventory ("):-len(", and 2 more)")].split("; ")
    assert shown == ["[31m" + "m" * 60] + ["member[%d] reports no hardware address" % index for index in range(7)]
    assert all(len(line) <= 64 for line in shown)


# A declaration with no address to compare against is never satisfied, because
# there is nothing for the inventory to prove.
def test_a_machine_with_no_declared_address_is_never_proved():
    values = arguments(expected=[])
    assert not substrate_physical_protocol.presence(values, DIGEST)["postcondition"]


# A removal reports nothing about the machine, because it took back only a
# claim and left everything else exactly as it was.
def test_a_removal_that_retains_the_machine_reports_nothing_about_it():
    evidence = substrate_physical_protocol.absence(DIGEST)
    assert evidence["absent"] and evidence["postcondition"]
    assert evidence["addresses"] == [] and evidence["uuid"] == "" and evidence["power"] == ""


@pytest.mark.parametrize("bad", ["short", "g" * 64, None])
def test_evidence_outside_its_own_grammar_is_refused(bad):
    with pytest.raises(ValueError):
        substrate_physical_protocol.presence(arguments(), bad)


def run(values):
    module = substrate_physical_protocol.ActionModule.__new__(substrate_physical_protocol.ActionModule)
    module._task = SimpleNamespace(args=values)
    return module.run(task_vars={})


def completion(**observation):
    return arguments(phase="completed", outcome="unchanged", observation=observation)


# A refusal of the reported identity names the controller the publication is
# handed, so a proof whose controller endpoint was lost publishes nothing,
# however printable its identity, rather than one day name no controller.
@pytest.mark.parametrize("endpoint", [None, "", "  "], ids=["absent", "empty", "blank"])
def test_a_proof_without_its_controller_endpoint_is_refused(endpoint, monkeypatch):
    published = []
    monkeypatch.setattr(substrate_physical_protocol, "emit", lambda message, **kwargs: published.append(message))
    values = completion()
    if endpoint is None:
        del values["endpoint"]
    else:
        values["endpoint"] = endpoint
    assert run(values) == {"failed": True, "msg": "the physical machine result could not be published"}
    assert not published


# A release reports nothing about the machine, so it names no controller.
def test_a_release_needs_no_controller_endpoint(monkeypatch):
    published = []
    monkeypatch.setattr(substrate_physical_protocol, "emit", lambda message, **kwargs: published.append(message))
    values = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "released": True}
    assert run(values) == {"changed": False}
    assert published == [{"phase": "completed", "outcome": "changed",
                          "evidence": substrate_physical_protocol.absence(DIGEST)}]


# Each character a reported identity may not hold: a C0 control, DEL, a C1
# control, and three Unicode format characters that print as nothing.
UNPRINTABLE = {
    "a C0 control": "\x1b",
    "DEL": "\x7f",
    "a C1 control": "\x9b",
    "a bidi override": "\u202e",
    "a zero-width space": "\u200b",
    "a byte-order mark": "\ufeff",
}
NOT_PRINTABLE = "holding a character that is not printable"
TOO_LONG = "longer than 128 characters"
REFUSED = {
    "a UUID of 129 characters": ("uuid", "u" * 129, "UUID", TOO_LONG),
    "a serial of 129 characters": ("serial", "s" * 129, "SerialNumber", TOO_LONG),
    "a serial of 129 two-byte letters": ("serial", "\xe9" * 129, "SerialNumber", TOO_LONG),
    "a tab inside a serial": ("serial", "SN\t1", "SerialNumber", NOT_PRINTABLE),
}
REFUSED.update({"a UUID holding " + name: ("uuid", "uuid-" + character + "1", "UUID", NOT_PRINTABLE)
                for name, character in UNPRINTABLE.items()})
REFUSED.update({"a serial holding " + name: ("serial", "SN" + character + "1", "SerialNumber", NOT_PRINTABLE)
                for name, character in UNPRINTABLE.items()})


# A reported UUID or serial is what a pin later carries into every comparison
# and refusal, so once its surrounding space is trimmed it must be printable
# and at most 128 characters. The refusal names the field and the controller,
# never the value, and nothing is published.
@pytest.mark.parametrize("field, value, reported, why", list(REFUSED.values()), ids=list(REFUSED))
def test_a_reported_identity_the_evidence_may_not_carry_is_refused(field, value, reported, why, monkeypatch):
    published = []
    monkeypatch.setattr(substrate_physical_protocol, "emit", lambda message, **kwargs: published.append(message))
    result = run(completion(**{field: value}))
    assert result == {"failed": True, "msg": "the management controller at %s reported a %s %s" % (ENDPOINT, reported, why)}
    assert value not in result["msg"]
    assert not published


ACCEPTED = {
    "a serial with inner spaces": ({"serial": "SN 12 34"}, {"serial": "SN 12 34"}),
    "128 characters each": ({"uuid": "u" * 128, "serial": "s" * 128}, {"uuid": "u" * 128, "serial": "s" * 128}),
    "128 two-byte letters": ({"serial": "\xe9" * 128}, {"serial": "\xe9" * 128}),
    "surrounding space": ({"uuid": " \t" + "u" * 128 + "\n ", "serial": " SN1\xa0"}, {"uuid": "u" * 128, "serial": "SN1"}),
    "a manufacturer and model keep only their bound": (
        {"manufacturer": "Acme\x1b", "model": "R740\u202e"}, {"manufacturer": "Acme\x1b", "model": "R740\u202e"}),
}


@pytest.mark.parametrize("observation, recorded", list(ACCEPTED.values()), ids=list(ACCEPTED))
def test_a_printable_identity_is_published_trimmed(observation, recorded, monkeypatch):
    published = []
    monkeypatch.setattr(substrate_physical_protocol, "emit", lambda message, **kwargs: published.append(message))
    assert run(completion(**observation)) == {"changed": False}
    evidence = published[0]["evidence"]
    assert evidence["postcondition"]
    assert {field: evidence[field] for field in recorded} == recorded


COLD = {"diskIssue": "state-pending", "diskProof": "d" * 64, "drives": [],
        "driveStatus": {"state": "missing", "health": "OK", "rollup": "missing"}}


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("observation,carried", [
    (dict(COLD, fixedEvidence=["chassis-link-missing", "protocol-unproved"]), ["chassis-link-missing", "protocol-unproved"]),
    ({"diskIssue": "fixed", "fixedEvidence": ["removable-true"]}, ["removable-true"]),
    ({"diskIssue": "fixed", "fixedEvidence": ["media-unproved"]}, ["media-unproved"]),
    ({"diskIssue": "fixed", "fixedEvidence": ["protocol-nonlocal"]}, ["protocol-nonlocal"]),
    ({"diskIssue": "state", "fixedEvidence": ["identity-unproved"]}, ["identity-unproved"]),
])
def test_fixed_evidence_crosses_only_in_its_vocabulary(observation, carried):
    evidence = substrate_physical_protocol.presence(arguments(observation=observation), DIGEST)
    assert evidence["fixedEvidence"] == carried


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("observation", [
    dict(COLD, fixedEvidence=["removable-true"]),
    dict(COLD, fixedEvidence=["chassis-link-conflict"]),
    dict(COLD, fixedEvidence=["protocol-nonlocal"]),
    {"diskIssue": "fixed", "fixedEvidence": ["protocol-unrecognized"]},
    {"diskIssue": "fixed", "fixedEvidence": ["protocol-missing"]},
    dict(COLD, fixedEvidence=[]),
    dict(COLD, fixedEvidence=["protocol-unproved", "protocol-unproved"]),
    dict(COLD, fixedEvidence="protocol-unproved"),
    {"diskIssue": "fixed", "fixedEvidence": ["private text"]},
    {"diskIssue": "state", "fixedEvidence": ["protocol-unproved"]},
    {"diskIssue": "state", "fixedEvidence": ["identity-unproved", "capacity-unproved"]},
    {"diskIssue": "state", "fixedEvidence": ["identity-unproved"], "unidentified": 1},
    {"fixedEvidence": ["protocol-unproved"]},
])
def test_fixed_evidence_outside_its_vocabulary_is_refused(observation):
    with pytest.raises(ValueError):
        substrate_physical_protocol.presence(arguments(observation=observation), DIGEST)


# Proves: MACHINES-58, MACHINES-S29.
def test_an_unidentified_cold_drive_count_crosses_with_its_reason():
    observation = dict(COLD, fixedEvidence=["identity-unproved", "capacity-unproved", "protocol-unproved"], unidentified=2)
    evidence = substrate_physical_protocol.presence(arguments(observation=observation), DIGEST)
    assert evidence["unidentified"] == 2 and evidence["fixedEvidence"][0] == "identity-unproved"
    assert "unidentified" not in substrate_physical_protocol.presence(
        arguments(observation=dict(COLD, fixedEvidence=["protocol-unproved"])), DIGEST)


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("observation", [
    dict(COLD, fixedEvidence=["identity-unproved"]),
    dict(COLD, fixedEvidence=["identity-unproved"], unidentified=0),
    dict(COLD, fixedEvidence=["protocol-unproved"], unidentified=1),
    dict(COLD, unidentified=1),
    dict(COLD, fixedEvidence=["identity-unproved"], unidentified=True),
    dict(COLD, fixedEvidence=["identity-unproved"], unidentified="1"),
    dict(COLD, fixedEvidence=["identity-unproved"], unidentified=257),
    {"diskIssue": "fixed", "fixedEvidence": ["identity-unproved"], "unidentified": 1},
    {"diskIssue": "identity", "unidentified": 1},
    {"unidentified": 1},
])
def test_an_unidentified_count_without_its_reason_is_refused(observation):
    with pytest.raises(ValueError):
        substrate_physical_protocol.presence(arguments(observation=observation), DIGEST)
