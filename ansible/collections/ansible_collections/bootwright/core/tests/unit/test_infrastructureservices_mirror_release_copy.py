"""The role copies the verified digest through the leased worker and publishes its readback."""
from __future__ import annotations

import pathlib

import pytest

from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.plugins.action import infrastructureservices_mirror_release_protocol as protocol
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER, Interpreter, TaskFailed

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "infrastructureservices_mirror_release"
DIGEST = "sha256:" + "0123456789abcdef" * 4
REQUEST = {
    "budgets": {"itemSeconds": 14400, "overheadSeconds": 900},
    "client": {"checksums": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/sha256sum.txt",
               "file": "openshift-client-linux-4.21.15.tar.gz",
               "url": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/openshift-client-linux-4.21.15.tar.gz"},
    "egress": {"httpsProxy": "http://proxy.example.test:3128", "noProxy": [".example.test"]},
    "identity": {"cluster": "sno", "context": "lab", "environment": "lab", "registry": "mirror-registry",
                 "ownershipId": "ctx-" + "1" * 32},
    "mirror": {"credentialsRef": "mirror-registry-credentials", "credentialsType": "usernamePassword", "host": "203.0.113.20:5000",
               "trustBundleRef": "mirror-ca"},
    "placement": {"connection": "ssh", "machine": "mirror"},
    "pullSecretRef": "openshift-pull-secret",
    "release": {"components": "quay.io/openshift-release-dev/ocp-v4.0-art-dev", "repository": "quay.io/openshift-release-dev/ocp-release",
                "tag": "4.21.15-x86_64", "version": "4.21.15"},
    "signature": {"identity": "quay.io/openshift-release-dev/ocp-release:4.21.15-x86_64",
                  "signers": [{"keyData": "-----BEGIN PUBLIC KEY-----\n", "name": "release", "type": "sigstoreSigned"}],
                  "stores": ["https://storage.googleapis.com/openshift-release/official/signatures/openshift/release",
                             "https://mirror.openshift.com/pub/openshift-v4/signatures/openshift/release"]},
    "version": "mirror-release-v1",
}
VERIFIED = "sha256:" + "fedcba9876543210" * 4
SCRATCH = "/var/lib/bootwright-staging/runs/bootwright-scratch-1-1/mirror-release"


def tasks(name):
    return LOADER.load_from_file(str(ROLE / "tasks" / (name + ".yml")), trusted_as_template=True)


def walk(entries):
    for task in entries:
        yield task
        for section in ("block", "always"):
            yield from walk(task.get(section) or [])


def templar(request, **extra):
    variables = dict(LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(bootwright_mirror_release_request=request, bootwright_mirror_release_digest="0" * 64,
                     infrastructureservices_mirror_release_run={"path": SCRATCH},
                     infrastructureservices_mirror_release_signed={"digest": VERIFIED, "signer": "release"})
    variables.update(extra)
    return Templar(loader=LOADER, variables=variables)


def rendered(values, text):
    return values.template(trust_as_template(text))


def copy_block():
    return next(task for task in tasks("apply") if task.get("name") == "Copy the release into the image mirror")


def copy_task():
    return next(task for task in walk(tasks("apply")) if task.get("bootwright.core.infrastructureservices_mirror_release", {}).get("mode") == "copy")


def test_the_copy_passes_only_the_release_digest_whose_signature_verified():
    arguments = copy_task()["bootwright.core.infrastructureservices_mirror_release"]
    assert rendered(templar(REQUEST), arguments["release"]) == dict(REQUEST["release"], digest=VERIFIED)
    pinned = templar(dict(REQUEST, release=dict(REQUEST["release"], digest=DIGEST)), infrastructureservices_mirror_release_signed={"digest": DIGEST})
    assert rendered(pinned, arguments["release"])["digest"] == DIGEST
    assert rendered(templar(REQUEST), arguments["copy_timeout"]) == 14400
    assert rendered(templar(REQUEST), arguments["scratch"]) == SCRATCH


def test_a_copy_failure_names_one_refusal_before_any_read_back():
    task = copy_task()
    block = copy_block()["block"]
    after_copy = block.index(task) + 1
    refused, failed, read_back = block[after_copy:after_copy + 3]
    assert task["failed_when"] is False and task["no_log"] is True
    assert refused["when"] == failed["when"]
    assert read_back["bootwright.core.infrastructureservices_mirror_release"]["mode"] == "read"
    for result, should_refuse in (({"changed": True}, False), ({"changed": False}, True), ({}, True)):
        values = templar(REQUEST, infrastructureservices_mirror_release_copied=result)
        assert rendered(values, "{{ %s }}" % refused["when"]) is should_refuse


def test_the_executable_run_directory_is_removed_in_always():
    block = copy_block()
    assert block["block"][0]["bootwright.core.lifecycle_scratch"] == {"root": "{{ bootwright_run_scratch }}", "scope": "mirror-release"}
    removed, = block["always"]
    assert removed["bootwright.core.lifecycle_scratch"]["state"] == "absent"
    assert removed["when"] == "infrastructureservices_mirror_release_run is succeeded"
    assert copy_task() in block["block"]


def test_the_auth_document_reaches_only_the_task_that_writes_it_into_the_run_directory():
    lent = [task for name in ("apply", "observe") for task in walk(tasks(name)) if "block" not in task and "releaseAuth" in str(task)]
    assert len(lent) == 1 and lent[0].get("no_log") is True
    assert lent[0]["bootwright.core.infrastructureservices_mirror_release"]["mode"] == "copy"
    for name in ("apply", "observe"):
        for task in walk(tasks(name)):
            arguments = task.get("bootwright.core.infrastructureservices_mirror_release")
            if arguments is not None and arguments["mode"] != "clean":
                assert task.get("no_log") is True


def test_every_refusal_the_role_names_is_one_the_protocol_admits():
    reasons = []
    for task in walk(tasks("apply")):
        arguments = task.get("bootwright.core.infrastructureservices_mirror_release_protocol", {})
        if arguments.get("phase") == "refused":
            reasons.append(arguments["reason"])
    values = templar(REQUEST)
    named = set()
    for reason in reasons:
        for result in ({}, {"reason": "release-digest-mismatch"}, {"reason": "client-digest-mismatch"},
                       {"reason": "signature-identity"}, {"reason": "client-unreachable"}):
            values.available_variables = dict(values.available_variables, infrastructureservices_mirror_release_found=result,
                                              infrastructureservices_mirror_release_copied=result, infrastructureservices_mirror_release_verified=result,
                                              infrastructureservices_mirror_release_signed=result)
            named.add(rendered(values, reason))
    assert named <= set(protocol.REFUSALS)
    assert {"mirror-unreadable", "client-unreachable", "release-unreachable", "release-incomplete", "release-digest-mismatch",
            "skopeo-missing", "signature-invalid", "signature-identity"} <= named


def test_the_completion_proves_a_release_held_whole_at_its_pin_and_publishes_what_was_read_back():
    release = dict(REQUEST["release"], digest=DIGEST)
    held = {"digest": DIGEST, "components": [{"name": "cli", "digest": DIGEST}], "missing": 0}
    signature = {"digest": DIGEST, "signer": "release"}
    evidence, refused = protocol.completion({"release": release, "held": held, "digest": "0" * 64, "signature": signature})
    assert refused is None and evidence["postcondition"] is True and evidence["version"] == "mirror-release-evidence-v1"
    assert evidence["signature"] == signature
    for partial in (dict(held, missing=1), dict(held, components=[]), dict(held, digest="sha256:" + "f" * 64)):
        evidence, refused = protocol.completion({"release": release, "held": partial, "digest": "0" * 64, "signature": signature})
        assert evidence["postcondition"] is False and refused
    evidence, refused = protocol.completion({"release": release, "held": {}, "digest": "0" * 64, "removed": True})
    assert refused is None and evidence["absent"] is True and evidence["postcondition"] is True
    values = templar(REQUEST, infrastructureservices_mirror_release_found={"digest": DIGEST, "components": [], "missing": 0},
                     infrastructureservices_mirror_release_verified={"skipped": True})
    assert rendered(values, "{{ infrastructureservices_mirror_release_held.digest }}") == DIGEST
    values = templar(REQUEST, infrastructureservices_mirror_release_found={"digest": "", "components": [], "missing": 0},
                     infrastructureservices_mirror_release_verified=held)
    assert rendered(values, "{{ infrastructureservices_mirror_release_held.components | length }}") in (1, "1")


def test_every_entry_point_admits_a_request_of_the_frozen_shape_and_refuses_another_release():
    for name in ("apply", "observe"):
        conditions = tasks(name)[0]["ansible.builtin.assert"]["that"]
        for request in (REQUEST, dict(REQUEST, release=dict(REQUEST["release"], digest=DIGEST)),
                        dict(REQUEST, client=dict(REQUEST["client"], url="https://downloads.example.test/ocp/4.21.15/openshift-client-linux-4.21.15.tar.gz"))):
            values = templar(request)
            assert all(rendered(values, "{{ %s }}" % condition) is True for condition in conditions), name
        for changed in (dict(REQUEST, release=dict(REQUEST["release"], repository="quay.io/example/release")),
                        dict(REQUEST, release=dict(REQUEST["release"], tag="latest")),
                        dict(REQUEST, client=dict(REQUEST["client"], checksums="https://example.test/sha256sum.txt")),
                        dict(REQUEST, client=dict(REQUEST["client"], url="http://mirror.openshift.com/openshift-client-linux-4.21.15.tar.gz")),
                        dict(REQUEST, mirror=dict(REQUEST["mirror"], host="203.0.113.20"))):
            values = templar(changed)
            assert not all(rendered(values, "{{ %s }}" % condition) is True for condition in conditions), name


def test_a_damaged_release_found_first_is_copied_over_while_an_unreadable_mirror_or_another_pin_refuses():
    for found, unreadable, whole in (
        ({"failed": True, "reason": "release-incomplete"}, False, False),
        ({"failed": True, "reason": "mirror-unreadable"}, True, False),
        ({"failed": True, "reason": "release-digest-mismatch"}, True, False),
        ({"failed": True, "msg": "module failure"}, True, False),
        ({"digest": DIGEST, "components": [{"name": "cli", "digest": DIGEST}], "missing": 0}, False, True),
        ({"digest": DIGEST, "components": [{"name": "cli", "digest": DIGEST}], "missing": 2}, False, False),
        ({"digest": "", "components": [], "missing": 0}, False, False),
    ):
        values = templar(REQUEST, infrastructureservices_mirror_release_found=found)
        assert rendered(values, "{{ infrastructureservices_mirror_release_unreadable | bool }}") is unreadable, found
        assert rendered(values, "{{ infrastructureservices_mirror_release_whole | bool }}") is whole, found
    assert copy_block()["when"] == "not (infrastructureservices_mirror_release_whole | bool)"


def test_an_apply_without_a_verified_signature_proves_nothing_while_an_observation_reports_what_it_read():
    release = dict(REQUEST["release"], digest=DIGEST)
    held = {"digest": DIGEST, "components": [{"name": "cli", "digest": DIGEST}], "missing": 0}
    for signature in (None, {"digest": "sha256:" + "f" * 64, "signer": "release"}):
        arguments = {"release": release, "held": held, "digest": "0" * 64}
        if signature is not None:
            arguments["signature"] = signature
        evidence, refused = protocol.completion(arguments)
        assert evidence["postcondition"] is False and refused, signature
    evidence, refused = protocol.completion({"release": release, "held": held, "digest": "0" * 64, "observed": True})
    assert refused is None and evidence["postcondition"] is True and "signature" not in evidence


def test_every_release_is_verified_before_the_mirror_is_read_or_written():
    names = [task.get("name") for task in tasks("apply")]
    verify = names.index("Verify the release's signatures before the copy")
    assert names.index("Prove the signature verifier the fill runs") < verify < names.index("Read which part of the release the image mirror holds")
    assert verify < names.index("Copy the release into the image mirror")
    checked = next(task for task in walk(tasks("apply")) if "bootwright.core.infrastructureservices_mirror_release_signature" in task)
    arguments = checked["bootwright.core.infrastructureservices_mirror_release_signature"]
    assert "auth" not in arguments and "releaseAuth" not in str(checked) and "username" not in arguments and checked.get("no_log") is True
    for name in ("Read which part of the release the image mirror holds", "Publish bounded release copy completion evidence"):
        task = next(entry for entry in tasks("apply") if entry.get("name") == name)
        module = next(key for key in task if key.startswith("bootwright.core."))
        assert task[module]["release"] == "{{ infrastructureservices_mirror_release_verified_release }}", name


def applied(signed, found=None):
    """Run apply.yml as a host would, with each module answered here, recording each protocol record and the copy's release."""
    variables = dict(LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(bootwright_mirror_release_request=REQUEST, bootwright_mirror_release_digest="0" * 64, bootwright_run_scratch="/run/scratch",
                     bootwright_mirror_release_values={"creator": "c"}, bootwright_mirror_release_material={})
    published, copied = [], []

    def execute(task, values):
        module = next((key for key in task if key.startswith(("bootwright.core.", "ansible.builtin.command"))), None)
        arguments = task.get(module) or {}
        if module == "bootwright.core.lifecycle_scratch":
            return {"path": SCRATCH}
        if module == "bootwright.core.infrastructureservices_mirror_release_protocol":
            published.append(values.template(arguments))
            return {}
        if module == "bootwright.core.infrastructureservices_mirror_release_signature":
            return signed
        if module == "bootwright.core.infrastructureservices_mirror_release":
            if arguments["mode"] == "clean":
                return {"changed": True}
            if arguments["mode"] == "copy":
                copied.append(values.template(arguments["release"]))
                return {"changed": True}
            if copied:
                return {"digest": VERIFIED, "components": [{"name": "cli", "digest": VERIFIED}], "missing": 0}
            return found or {"digest": "", "components": [], "missing": 0}
        if module == "ansible.builtin.command":
            return {"rc": 0, "changed": False}
        return {} if module else None

    interpreter = Interpreter(ROLE, variables, execute, omit=lambda task: "ansible.builtin.assert" in task)
    try:
        interpreter.run("apply.yml")
    except TaskFailed:
        pass
    return interpreter.trace, published, copied


@pytest.mark.parametrize("reason", ["signature-invalid", "signature-identity", "signature-missing", "signature-unreachable"])
def test_a_release_whose_signature_does_not_verify_refuses_before_the_mirror_is_read_or_written(reason):
    trace, published, copied = applied({"failed": True, "reason": reason, "msg": "refused"})
    assert {"phase": "refused", "reason": reason} in published
    ran = [name for name, outcome in trace if outcome == "ran"]
    assert "Refuse a release whose signatures did not verify" in [name for name, _outcome in trace]
    assert "Remove the verification's private run directory" in ran
    assert "Read which part of the release the image mirror holds" not in ran
    assert "Copy the signed release and its components with the release's own oc" not in ran
    assert not copied, "the copy ran after a refused verification"
    assert not any(record.get("phase") == "completed" for record in published)


def test_a_verified_release_is_copied_by_the_digest_that_verified_and_publishes_that_signature():
    trace, published, copied = applied({"digest": VERIFIED, "signer": "release"})
    assert copied == [dict(REQUEST["release"], digest=VERIFIED)]
    names = [name for name, outcome in trace if outcome == "ran"]
    assert names.index("Verify the release with its declared signers") < names.index("Copy the signed release and its components with the release's own oc")
    completion = next(record for record in published if record.get("phase") == "completed")
    assert completion["signature"] == {"digest": VERIFIED, "signer": "release"} and completion["release"]["digest"] == VERIFIED
