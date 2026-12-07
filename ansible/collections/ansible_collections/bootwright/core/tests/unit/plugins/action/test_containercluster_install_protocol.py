"""An installation is complete only when the cluster itself says so.

The role reads ClusterVersion through the build's kubeconfig and resolves
`completed` from three fields of it: the status of the `Available` condition,
then `status.history[0].state` and `status.history[0].version`. Their values are upstream's
(https://raw.githubusercontent.com/openshift/api/master/config/v1/): the
condition status is `ConditionTrue` = "True" (types_cluster_operator.go), the
condition type `OperatorAvailable` = "Available" (types_cluster_operator.go),
and an update history entry's state is `CompletedUpdate` = "Completed" or
`PartialUpdate` = "Partial" (types_cluster_version.go). The cluster version
operator opens the first history entry Partial at the desired release and marks
it Completed once the release is applied, and it defaults `Available` to False
until then (pkg/cvo/status.go, mergeOperatorHistory and
updateClusterVersionStatus, in openshift/cluster-version-operator
release-4.21).
"""

from __future__ import annotations

import json
import pathlib
import tempfile
from unittest import mock

from ansible_collections.bootwright.core.plugins.module_utils import containercluster_cluster_read as reading
from ansible_collections.bootwright.core.plugins.module_utils import containercluster_publication
from ansible_collections.bootwright.core.plugins.modules import containercluster_media_token
from types import SimpleNamespace

import pytest
from ansible.template import Templar

from ansible_collections.bootwright.core.plugins.action import containercluster_install_protocol as protocol
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLE = pathlib.Path(__file__).resolve().parents[4] / "roles" / "containercluster_install_agent"
DIGEST = "1" * 64
IDENTITY = "17edaacca4b95042edb9ca00270c5c837fd3db4b8c1f76174c9973e40e3ce7b7"
RELEASE = "4.21.15"


def state(**overrides):
    """What the role's state read resolves for the lab-sno cluster, installed."""
    values = {
        "cluster": IDENTITY,
        "completed": True,
        "media": [],
        "missing": [],
        "ownMedia": [],
        "powered": ["sno-01"],
        "release": RELEASE,
    }
    values.update(overrides)
    return values


def arguments(**overrides):
    values = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "identity": IDENTITY, "state": state()}
    values.update(overrides)
    return values


def test_a_cluster_reporting_its_installation_completed_proves_the_postcondition():
    found = protocol.evidence(arguments(), DIGEST, False)
    assert found["completed"] is True
    assert found["postcondition"] is True
    assert protocol.unproved(found) == []


# A cluster answering with this build's identity, at the declared release and
# whole, is what an apply interrupted during the installation wait leaves. It
# is still installing, so it proves nothing, and the refusal says why.
def test_a_cluster_still_installing_proves_no_postcondition():
    found = protocol.evidence(arguments(state=state(completed=False, media=["sno-01"])), DIGEST, False)
    assert found["completed"] is False
    assert found["postcondition"] is False
    assert "the cluster does not report its installation completed at the declared release" in protocol.unproved(found)


# Only a real boolean true counts: a string, or a state read that resolved no
# completion at all, is an installation not yet done.
@pytest.mark.parametrize("completed", [False, "True", "true", 1, None], ids=repr)
def test_only_a_boolean_completion_counts(completed):
    found = protocol.evidence(arguments(state=state(completed=completed)), DIGEST, False)
    assert found["completed"] is False
    assert found["postcondition"] is False


def test_a_state_without_a_completion_proves_no_postcondition():
    without = state()
    del without["completed"]
    assert protocol.evidence(arguments(state=without), DIGEST, False)["postcondition"] is False


# A removal proves only that the media is gone. The cluster it retains is still
# read, so the evidence records whether that cluster reports itself complete.
def test_a_removal_records_the_completion_without_requiring_it():
    for completed in (True, False):
        found = protocol.evidence(arguments(state=state(completed=completed)), DIGEST, True)
        assert found["postcondition"] is True
        assert found["completed"] is completed


# A restore of the installer's kubeconfig is recorded only from a real boolean
# true, and never in a removal's evidence, because a removal waits for nothing.
# It proves nothing about the cluster, so the postcondition ignores it.
@pytest.mark.parametrize("restored, expected", [
    (True, True), (False, False), ("True", False), (1, False), (None, False),
], ids=repr)
def test_only_a_boolean_restore_is_recorded_and_only_by_an_apply(restored, expected):
    found = protocol.evidence(arguments(restored=restored), DIGEST, False)
    assert found["restored"] is expected and found["postcondition"] is True
    assert protocol.evidence(arguments(restored=restored), DIGEST, True)["restored"] is False
    assert protocol.evidence(arguments(), DIGEST, False)["restored"] is False


def action(args):
    module = protocol.ActionModule.__new__(protocol.ActionModule)
    module._task = SimpleNamespace(args=args)
    return module


# A node's boot names a refusal of its pre-boot proof under the node's
# position, which is the reason Go gave that node's Machine a diagnostic for
# (internal/containercluster/agentinstall, preBootRefusals).
@pytest.mark.parametrize("node", [0, 2, "2", 999], ids=repr)
def test_a_nodes_pre_boot_refusal_is_named_under_its_position(node, monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    result = action({"phase": "refused", "reason": "machine-running", "node": node}).run(task_vars={})
    assert result == {"changed": False}
    assert published == [{"phase": "refused", "reason": "machine-running-node-%s" % node}]


@pytest.mark.parametrize("slot", ["api", "api-int", "ingress"])
def test_a_preboot_vip_refusal_is_named_under_its_slot(slot, monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    result = action({"phase": "refused", "reason": "vip-answered", "slot": slot}).run(task_vars={})
    assert result == {"changed": False}
    assert published == [{"phase": "refused", "reason": "vip-answered-" + slot}]


# A reason or node Go gave no diagnostic for would break the runner's protocol,
# so the task fails before it publishes anything.
@pytest.mark.parametrize("args", [
    {"reason": "machine-running"},
    {"reason": "release-stamp", "node": 0},
    {"reason": "machine-running ", "node": 0},
    {"node": 0},
    {"reason": "identity-mismatch", "node": -1},
    {"reason": "identity-mismatch", "node": 1000},
    {"reason": "identity-mismatch", "node": True},
    {"reason": "identity-mismatch", "node": "01"},
    {"reason": "identity-mismatch", "node": "1 "},
    {"reason": "identity-mismatch", "node": 1.0},
    {"reason": "vip-answered", "slot": "outside"},
    {"reason": "vip-answered"},
    {"reason": "vip-answered", "node": 1, "slot": "api"},
    {"reason": "machine-running", "node": 1, "slot": "api"},
], ids=repr)
def test_a_refusal_no_node_diagnostic_names_is_never_published(args, monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    result = action(dict(args, phase="refused")).run(task_vars={})
    assert result == {"failed": True, "msg": "the installation capability result could not be published"}
    assert not published


def test_an_apply_whose_cluster_is_still_installing_publishes_nothing(monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda *args, **kwargs: published.append(args))
    result = action(arguments(state=state(completed=False))).run(task_vars={})
    assert result["failed"] is True
    assert "installation completed at the declared release" in result["msg"]
    assert published == []


def test_an_apply_whose_cluster_completed_publishes_its_evidence(monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    assert action(arguments()).run(task_vars={}) == {"changed": False}
    assert published[0]["evidence"]["completed"] is True
    assert published[0]["evidence"]["postcondition"] is True


# An observation publishes an installation still under way as it found it, so
# the engine resolves it as partial rather than completed.
def test_an_observation_publishes_a_cluster_still_installing(monkeypatch):
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    observed = arguments(outcome="unchanged", observed=True, state=state(completed=False, media=["sno-01"]))
    assert action(observed).run(task_vars={}) == {"changed": False}
    assert published[0]["evidence"]["completed"] is False
    assert published[0]["evidence"]["postcondition"] is False


def tasks(name):
    return [task for task in LOADER.load_from_file(str(ROLE / "tasks" / name), trusted_as_template=True)
            if isinstance(task, dict)]


def one(name, predicate):
    found = [task for task in tasks(name) if predicate(task)]
    assert len(found) == 1
    return found[0]


def completion_read():
    return one("cluster_state.yml", lambda task: task.get("register") == "containercluster_install_agent_cluster_read")


def resolve():
    return one("cluster_state.yml", lambda task: "containercluster_install_agent_state" in (
        task.get("ansible.builtin.set_fact") or {}))


def test_the_completion_is_read_from_clusterversion_through_the_builds_kubeconfig():
    # The inspection's read of ClusterVersion goes through the kept copy it
    # names the identity from, as JSON (test_containercluster_cluster_read.py).
    read = completion_read()
    assert read["bootwright.core.containercluster_install_inspect"]["cluster"] is True
    assert read["changed_when"] is False
    assert "failed_when" not in read


def resolved_completion(rc, status):
    """The `completed` the state read resolves from a ClusterVersion read whose JSON holds this status."""
    output = json.dumps({"apiVersion": "config.openshift.io/v1", "kind": "ClusterVersion", "status": status})
    return reading.version_state(rc, output, "", IDENTITY, RELEASE)[0]["completed"]


def available(value):
    return [{"type": "Progressing", "status": "False"}, {"type": "Available", "status": value}]


def newest(state, version=RELEASE):
    return [{"state": state, "version": version}, {"state": "Completed", "version": "4.21.14"}]


def test_available_and_a_completed_history_at_the_declared_release_is_completed():
    assert resolved_completion(0, {"conditions": available("True"), "history": newest("Completed")}) is True


@pytest.mark.parametrize("rc, status", [
    # Installing: the first history entry is Partial and Available defaults to
    # False until the release is applied.
    (0, {"conditions": available("False"), "history": newest("Partial")}),
    (0, {"conditions": available("True"), "history": newest("Partial")}),
    (0, {"conditions": available("False"), "history": newest("Completed")}),
    # Completed at another release than the one this operation declared.
    (0, {"conditions": available("True"), "history": newest("Completed", "4.21.14")}),
    # A history entry whose version the payload did not define.
    (0, {"conditions": available("True"), "history": [{"state": "Completed"}]}),
    # No Available condition yet.
    (0, {"conditions": [], "history": newest("Completed")}),
    (0, {"conditions": available("Unknown"), "history": newest("Completed")}),
    # No history yet, or an empty one.
    (0, {"conditions": available("False")}),
    (0, {"conditions": available("True"), "history": []}),
    # A cluster that does not answer, whatever a failed read printed, proved nothing.
    (1, {"conditions": available("True"), "history": newest("Completed")}),
], ids=["installing", "partial", "unavailable", "another release", "no version", "no condition",
        "unknown", "no history", "empty history", "failed read"])
def test_anything_short_of_that_is_not_completed(rc, status):
    assert resolved_completion(rc, status) is False


def settled(completed):
    decide = one("prepare_boot.yml", lambda task: "containercluster_install_agent_settled" in (
        task.get("ansible.builtin.set_fact") or {}))
    return Templar(loader=LOADER, variables={
        "bootwright_cluster_install_request": {"release": {"version": RELEASE}},
        "containercluster_install_agent_before": {"observation": {"identity": IDENTITY}},
        "containercluster_install_agent_state": state(completed=completed),
    }).template(decide["ansible.builtin.set_fact"]["containercluster_install_agent_settled"])


# The settled decision skips both waits and releases the media, so it needs the
# same proof the completion evidence needs: a cluster with this build's
# identity, at the declared release and whole, that is still installing is not
# settled, and a retry waits for it.
def test_the_settled_decision_requires_the_cluster_to_report_its_installation_completed():
    assert settled(True) is True
    assert settled(False) is False
    assert settled("True") is False


def test_the_settled_decision_and_the_completion_evidence_agree():
    for completed in (True, False):
        found = protocol.evidence(arguments(state=state(completed=completed)), DIGEST, False)
        assert settled(completed) is found["postcondition"] is completed


# The state read separates the nodes presenting the image this cluster's media
# block published from those presenting any other. The published address is
# the frozen base, the 64 hexadecimal digits `openssl rand -hex 32` minted for
# the attempt, and the image name (containercluster_media_agent/tasks/build.yml;
# containercluster_install_inspect.published). Each controller result is what
# a media read of redfish_system_read returns, `media` the image the controller
# presents or the empty string and `power` its power state
# (plugins/modules/redfish_system_read.py, RETURN), beside the loop item it read.
TOKEN = "3f" * 32
BASE = "https://192.0.2.1:8443/private/clusters/sno/"
PUBLISHED = BASE + TOKEN + "/agent.iso"


def controller(machine, media, power="On"):
    return {"changed": False, "item": {"machine": machine}, "media": media, "power": power}


def resolved_media(results, published=PUBLISHED):
    """Resolve real module inode observations through the role's final state fact."""
    task = one("resolve_state.yml", lambda t: "containercluster_install_agent_state" in t.get("ansible.builtin.set_fact", {}))
    scope = dict(task.get("vars") or {})
    scope["containercluster_install_agent_controllers"] = {"results": results}
    scope["containercluster_install_agent_before"] = {"observation": {"identity": IDENTITY, "url": published}}
    scope["containercluster_install_agent_state"] = {}
    scope["bootwright_cluster_install_request"] = {"deliveryKind": "fetch"}
    identities = []
    with tempfile.TemporaryDirectory() as directory, mock.patch.object(containercluster_publication, "trusted", lambda fd, path: None):
        if published:
            root = pathlib.Path(directory, "server", "public", "private", "clusters", "sno")
            source = root / TOKEN
            source.mkdir(parents=True)
            (source / "agent.iso").write_bytes(b"image")
            base = published.rsplit("/", 2)[0]
            request = {"publicationRoot": {"path": str(root), "url": base}}
            identities = [{"item": result, **containercluster_media_token.operate(
                request, published, result.get("media", ""), "inspect")} for result in results]
    scope["containercluster_install_agent_media_identity"] = {"results": identities}
    templar = Templar(loader=LOADER, variables=scope)
    fields = task["ansible.builtin.set_fact"]["containercluster_install_agent_state"]
    return list(templar.template(fields["media"])), list(templar.template(fields["ownMedia"]))


def test_a_node_presenting_the_published_image_presents_its_own():
    assert resolved_media([controller("sno-01", PUBLISHED)]) == (["sno-01"], ["sno-01"])


# Some controllers echo an inserted image back without its default port
# (.agents/knowledge/redfish-physical-bmc.md), and the insert's own read-back
# compares scheme and host without case (redfish_discovery.image_matches).
@pytest.mark.parametrize("published, presented", [
    ("https://192.0.2.1:443/private/clusters/sno/" + TOKEN + "/agent.iso",
     "https://192.0.2.1/private/clusters/sno/" + TOKEN + "/agent.iso"),
    ("https://artifacts.example:8443/private/clusters/sno/" + TOKEN + "/agent.iso",
     "HTTPS://Artifacts.Example:8443/private/clusters/sno/" + TOKEN + "/agent.iso"),
], ids=["default port dropped", "scheme and host in another case"])
def test_scheme_host_and_path_are_what_is_compared(published, presented):
    assert resolved_media([controller("sno-01", presented)], published) == (["sno-01"], ["sno-01"])


@pytest.mark.parametrize("presented", [
    BASE + "e0" * 32 + "/agent.iso",
    PUBLISHED + ".old",
    BASE + TOKEN + "/",
    BASE + TOKEN,
    "https://192.0.2.2:8443/private/clusters/sno/" + TOKEN + "/agent.iso",
    "http://192.0.2.1:8443/private/clusters/sno/" + TOKEN + "/agent.iso",
    "https://192.0.2.1:8443/private/clusters/SNO/" + TOKEN + "/agent.iso",
    # urllib.parse.urlsplit refuses both of these, which a read must survive.
    "https://[192.0.2.1:8443/private/clusters/sno/" + TOKEN + "/agent.iso",
    "https://192.0.2.9:port/private/clusters/sno/" + TOKEN + "/agent.iso",
], ids=["another attempt's token", "a path the published one prefixes", "its directory",
        "its directory without a separator", "another server", "another scheme", "a path in another case",
        "an unclosed address literal", "a port that is no number"])
def test_any_other_image_is_foreign(presented):
    assert resolved_media([controller("sno-01", presented)]) == (["sno-01"], [])


def test_one_foreign_image_is_told_apart_from_its_own():
    results = [controller("sno-01", PUBLISHED), controller("sno-02", BASE + "e0" * 32 + "/agent.iso", "Off")]
    assert resolved_media(results) == (["sno-01", "sno-02"], ["sno-01"])


# An image with no scheme, host or path splits exactly as the empty address
# does, so only the guard keeps it from comparing equal.
@pytest.mark.parametrize("presented", [PUBLISHED, "?", "#"], ids=["the image", "a bare query", "a bare fragment"])
def test_nothing_is_own_while_nothing_is_published(presented):
    assert resolved_media([controller("sno-01", presented)], "") == (["sno-01"], [])


def test_a_node_presenting_nothing_or_not_answering_presents_nothing():
    results = [controller("sno-01", ""), {"changed": False, "failed": True, "item": {"machine": "sno-02"}}]
    assert resolved_media(results) == ([], [])


# A node presenting nothing, or whose read failed, ahead of the nodes that do
# present must not shift an image onto another node's name: a retry would then
# skip the idle node and boot the live one again.
def test_each_image_is_named_by_the_node_presenting_it():
    results = [
        controller("sno-01", ""),
        {"changed": False, "failed": True, "item": {"machine": "sno-02"}},
        controller("sno-03", PUBLISHED),
        controller("sno-04", BASE + "e0" * 32 + "/agent.iso"),
    ]
    assert resolved_media(results) == (["sno-03", "sno-04"], ["sno-03"])


def test_the_evidence_publishes_own_media_as_bounded_names():
    found = protocol.evidence(arguments(state=state(
        completed=False, media=["sno-02", "sno-01"], ownMedia=["sno-02", "sno-01"])), DIGEST, False)
    assert found["ownMedia"] == ["sno-01", "sno-02"]
    assert found["postcondition"] is False
    without = state()
    del without["ownMedia"]
    assert protocol.evidence(arguments(state=without), DIGEST, False)["ownMedia"] == []
    with pytest.raises(ValueError):
        protocol.evidence(arguments(state=state(ownMedia=["sno"] * (protocol.MAX_NAMES + 1))), DIGEST, False)


# A retry never boots a node already running from this cluster's image: it
# neither inserts media into it nor sets a boot override on it.
def boot_skip():
    return one("boot.yml", lambda task: "block" in task)


def beneath(block):
    """Every task a block holds, its nested blocks' included, in order."""
    for task in block:
        if "block" in task:
            yield from beneath(task["block"])
        else:
            yield task


def test_every_boot_effect_sits_under_the_skip():
    boot = tasks("boot.yml")
    skip = boot_skip()
    assert boot[-1] == skip
    # Before the skip only reads and decisions run: the pushed image's stat,
    # whether an image is ready, its typed refusal and the gate on it.
    assert len(boot[:-1]) == 4
    assert set(boot[0]) >= {"ansible.builtin.stat"} and "containercluster_install_agent_image_ready" in boot[1]["ansible.builtin.set_fact"]
    assert boot[2]["ansible.builtin.set_fact"] == {"containercluster_install_agent_lifecycle_refusal": "media-missing"}
    assert "ansible.builtin.assert" in boot[3]
    inside = list(beneath(skip["block"]))
    roles = [task['ansible.builtin.include_role']['tasks_from'] for task in inside if 'ansible.builtin.include_role' in task]
    assert roles == ['pre_boot', 'proof', 'boot_media']
    inserts = [task for task in inside if task.get('vars', {}).get('containercluster_install_agent_port_operation') == 'media_insert']
    assert len(inserts) == 1 and inserts[0]['ansible.builtin.include_tasks'] == 'port.yml'


def boots(powered, own, media=None):
    """Whether the boot file inserts and boots node sno-01 given the state read."""
    return Templar(loader=LOADER, variables={
        "containercluster_install_agent_node": {"machine": "sno-01", "name": "master-0"},
        "containercluster_install_agent_state": state(
            completed=False, powered=powered, ownMedia=own, media=own if media is None else media),
    }).evaluate_conditional(boot_skip()["when"])


def test_a_node_running_from_its_own_image_is_not_booted_again():
    assert boots(["sno-01"], ["sno-01"]) is False


@pytest.mark.parametrize("powered, own, media", [
    ([], ["sno-01"], None),
    (["sno-01"], [], ["sno-01"]),
    (["sno-01"], [], []),
    ([], [], []),
    (["sno-02"], ["sno-02"], None),
], ids=["its own image, not running", "running a foreign image", "running without media", "neither",
        "another node running from its own image"])
def test_every_other_node_is_booted(powered, own, media):
    assert boots(powered, own, media) is True


# A removal's resolution reads only the media each node presents, so the
# capability scopes that observation with the material value `observes:
# removal`, and the state read then reads none of the cluster the removal
# leaves running. Each node's controller is still read: a node that cannot be
# read fails the read, which leaves the removal's resolution unknown.
CLUSTER_READS = ("containercluster_install_agent_cluster_read",)


def defaults():
    return LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"), trusted_as_template=True)


def scoped(observes):
    material = {} if observes is None else {"observes": observes}
    return {
        "bootwright_cluster_install_values": material,
        "containercluster_install_agent_observes_removal": defaults()["containercluster_install_agent_observes_removal"],
    }


def reads(observes):
    """Which of the state read's reads run under one observation scope."""
    templar = Templar(loader=LOADER, variables=scoped(observes))
    result = {task["register"]: templar.evaluate_conditional(task["when"]) if "when" in task else True
              for task in tasks("cluster_state.yml") + one("node_state.yml", lambda task: "block" in task)["block"] if "register" in task and
              task.get("register") != "containercluster_install_agent_node_identity"}
    plays = LOADER.load_from_file(str(ROLE.parents[1] / "playbooks/containercluster/install_observe.yml"), trusted_as_template=True)
    node_plays = [play for play in plays if play["hosts"] == "bootwright_nodes"]
    assert [play["tasks"][0]["ansible.builtin.import_role"]["tasks_from"] for play in node_plays] == ["node_state"]
    assert all("when" not in play["tasks"][0] for play in node_plays)
    block = one("node_state.yml", lambda task: "block" in task)
    read = [task for task in block["block"] if task.get("ansible.builtin.include_tasks") == "port.yml"]
    assert len(read) == 1 and "when" not in read[0] and "when" not in block
    result["containercluster_install_agent_controllers"] = True
    return result


@pytest.mark.parametrize("observes", [None, ""], ids=["unscoped", "empty"])
def test_every_other_observation_reads_the_cluster_and_every_node(observes):
    ran = reads(observes)
    assert all(ran[name] for name in CLUSTER_READS)
    assert ran["containercluster_install_agent_controllers"] is True


def test_a_removal_observation_reads_every_node_and_none_of_the_cluster():
    ran = reads("removal")
    assert not any(ran[name] for name in CLUSTER_READS)
    assert ran["containercluster_install_agent_controllers"] is True


# The state a removal's observation resolves when its node presents an image
# this cluster did not publish, with every cluster read skipped: nothing reads
# as answering and every declared node as missing, since none of the cluster
# was read. The evidence it publishes is install-evidence-release-partial-foreign
# in internal/containercluster/agentinstall/testdata, which Go reads as a
# removal part way through, because repeating the removal ejects any image
# (D27).
def test_a_removal_observation_of_a_foreign_image_publishes_the_media_alone():
    task = resolve()
    variables = dict(task.get("vars") or {})
    variables.update(scoped("removal"))
    skipped = {"changed": False, "skipped": True}
    variables.update({name: skipped for name in CLUSTER_READS})
    variables["bootwright_cluster_install_request"] = {
        "deliveryKind": "fetch", "release": {"version": RELEASE}, "nodes": [{"machine": "sno-01", "name": "master-0"}]}
    variables["containercluster_install_agent_controllers"] = {
        "results": [controller("sno-01", BASE + "e0" * 32 + "/agent.iso")]}
    variables["containercluster_install_agent_before"] = {"observation": {"identity": IDENTITY, "url": PUBLISHED}}
    resolved = Templar(loader=LOADER, variables=variables).template(
        task["ansible.builtin.set_fact"]["containercluster_install_agent_state"])
    media_task = one("resolve_state.yml", lambda t: "containercluster_install_agent_state" in t.get("ansible.builtin.set_fact", {}))
    variables.update(media_task.get("vars") or {})
    variables["containercluster_install_agent_state"] = resolved
    variables["containercluster_install_agent_media_identity"] = {"results": []}
    resolved = Templar(loader=LOADER, variables=variables).template(
        media_task["ansible.builtin.set_fact"]["containercluster_install_agent_state"])
    found = protocol.evidence(arguments(outcome="unchanged", observed=True, state=resolved), DIGEST, False)
    assert found == {
        "absent": False, "booted": True, "cluster": "", "completed": False, "identity": IDENTITY, "inserted": True,
        "media": ["sno-01"],
        "missing": ["master-0"], "ownMedia": [], "postcondition": False, "powered": ["sno-01"],
        "release": "", "request": DIGEST, "restored": False,
    }


def test_unprobeable_vips_are_recorded_without_private_media_urls():
    found = protocol.evidence({"vips_not_probed": ["2001:db8::10", "192.0.2.10"]}, DIGEST, False)
    assert found["vipsNotProbed"] == ["192.0.2.10", "2001:db8::10"]
    assert "vipsNotProbed" not in protocol.evidence({}, DIGEST, False)


# What the placement read returns for internal/containercluster/agentinstall's
# placement catalog, in the module's own order: Go reads the evidence this
# publishes as install-evidence-completed-placed, byte for byte.
PLACED = {
    "answered": True,
    "unplaced": [],
    "placement": [
        {"name": "master-5", "labels": {"node-role.kubernetes.io/infra": ""}, "taints": []},
        {"name": "master-3", "labels": {"example.test/rack": "rack-a", "example.test/row": ""}, "taints": []},
        {"name": "master-4", "labels": {"node-role.kubernetes.io/infra": ""}, "taints": [
            {"key": "example.test/reserved", "value": "", "effect": "NoExecute"},
            {"key": "example.test/reserved", "value": "storage", "effect": "NoSchedule"}]},
    ],
}


def test_the_placement_read_is_published_as_the_go_golden_reads_it():
    powered = ["master-%d" % index for index in range(6)]
    found = protocol.evidence(arguments(state=state(powered=powered), placement=PLACED), DIGEST, False)
    assert found == {
        "absent": False, "booted": True, "cluster": IDENTITY, "completed": True, "identity": IDENTITY, "inserted": True,
        "media": [],
        "missing": [],
        "ownMedia": [], "postcondition": True, "powered": powered, "release": RELEASE, "request": DIGEST,
        "restored": False, "placement": [
            {"labels": {"example.test/rack": "rack-a", "example.test/row": ""}, "name": "master-3", "taints": []},
            {"labels": {"node-role.kubernetes.io/infra": ""}, "name": "master-4", "taints": [
                {"effect": "NoExecute", "key": "example.test/reserved"},
                {"effect": "NoSchedule", "key": "example.test/reserved", "value": "storage"}]},
            {"labels": {"node-role.kubernetes.io/infra": ""}, "name": "master-5", "taints": []},
        ],
    }


def test_a_node_short_of_its_placement_keeps_the_completion_unproved():
    found, refusal = protocol.completion(arguments(placement=dict(PLACED, unplaced=["master-3"])))
    assert found["postcondition"] is False
    assert refusal.endswith("nodes short of their declared labels and taints: master-3")


def test_a_removal_publishes_no_placement():
    found = protocol.evidence(arguments(placement=PLACED), DIGEST, True)
    assert "placement" not in found and found["postcondition"] is True


PLACEMENT_MODULE = "bootwright.core.containercluster_install_placement"


def placement_variables(**overrides):
    variables = dict(scoped(None))
    variables.update({
        "containercluster_install_agent_placed_nodes": defaults()["containercluster_install_agent_placed_nodes"],
        "bootwright_cluster_install_request": {"release": {"version": RELEASE}, "nodes": [
            {"name": "master-0"}, {"name": "worker-0", "labels": {"example.test/rack": "a"}},
            {"name": "infra-0", "taints": [{"key": "example.test/reserved", "effect": "NoSchedule"}]}]},
        "containercluster_install_agent_before": {"observation": {"identity": IDENTITY}},
        "containercluster_install_agent_state": state(),
    })
    variables.update(overrides)
    return variables


def test_only_the_nodes_whose_request_declares_a_placement_are_placed():
    templar = Templar(loader=LOADER, variables=placement_variables())
    assert sorted(templar.template(defaults()["containercluster_install_agent_placed_nodes"])) == ["infra-0", "worker-0"]


def test_a_placement_read_that_did_not_run_proves_no_node_placed():
    variables = placement_variables(containercluster_install_agent_placement={"changed": False, "skipped": True})
    variables["containercluster_install_agent_placement_read"] = defaults()["containercluster_install_agent_placement_read"]
    templar = Templar(loader=LOADER, variables=variables)
    read = templar.template(variables["containercluster_install_agent_placement_read"])
    assert read["placement"] == [] and sorted(read["unplaced"]) == ["infra-0", "worker-0"]
    assert protocol.evidence(arguments(placement=read), DIGEST, False)["postcondition"] is False


def test_the_observation_reads_the_placement_and_never_places():
    task = one("observed.yml", lambda task: PLACEMENT_MODULE in task)
    assert task[PLACEMENT_MODULE]["operation"] == "observe"
    templar = Templar(loader=LOADER, variables=placement_variables())
    assert all(templar.evaluate_conditional(condition) for condition in task["when"])
    removal = Templar(loader=LOADER, variables=dict(placement_variables(), **scoped("removal")))
    assert not all(removal.evaluate_conditional(condition) for condition in task["when"])
    foreign = Templar(loader=LOADER, variables=placement_variables(containercluster_install_agent_state=state(cluster="foreign")))
    assert not all(foreign.evaluate_conditional(condition) for condition in task["when"])


def test_placement_runs_only_on_a_proved_completion_and_before_the_access_is_offered():
    finish = tasks("finish.yml")
    index = [position for position, task in enumerate(finish) if PLACEMENT_MODULE in task]
    custody = [position for position, task in enumerate(finish) if "ansible.builtin.copy" in task]
    assert len(index) == 1 and finish[index[0]][PLACEMENT_MODULE]["operation"] == "place" and index[0] < custody[0]
    conditions = finish[index[0]]["when"]
    assert all(Templar(loader=LOADER, variables=placement_variables()).evaluate_conditional(c) for c in conditions)
    for unproved in (state(completed=False), state(missing=["infra-0"]), state(cluster="")):
        templar = Templar(loader=LOADER, variables=placement_variables(containercluster_install_agent_state=unproved))
        assert not all(templar.evaluate_conditional(condition) for condition in conditions)
    refusal = finish[index[0] + 1]
    assert "ansible.builtin.fail" in refusal and refusal["when"] == "containercluster_install_agent_placement.refused is defined"


# Only a real boolean false records an unbooted work area, because evidence
# read as unbooted is what lets an observation prove nothing was installed.
@pytest.mark.parametrize("booted, expected", [
    (False, False), (True, True), ("False", True), (0, True), (None, True),
], ids=repr)
def test_only_a_boolean_false_records_an_unbooted_work_area(booted, expected):
    assert protocol.evidence(arguments(booted=booted), DIGEST, False)["booted"] is expected
    assert protocol.evidence(dict(arguments(), booted=booted), DIGEST, True)["booted"] is expected


@pytest.mark.parametrize("identity", ["", "C" * 64, "c" * 63, "c" * 65, "g" * 64, None], ids=repr)
def test_a_boot_is_recorded_only_with_this_builds_identity(identity):
    with pytest.raises(ValueError):
        protocol.preparation({"identity": identity})


def test_a_boot_is_recorded_with_the_identity_alone():
    assert protocol.preparation({"identity": IDENTITY, "state": state()}) == {"identity": IDENTITY}
    assert "prepared" in protocol.PHASES


# The boot is recorded in the apply's records before the work area is marked,
# and both before any node is booted, on every path, never excused.
def test_the_boot_is_recorded_before_the_mark_on_every_path():
    prepare = tasks("prepare_boot.yml")
    recorded = [index for index, task in enumerate(prepare)
                if (task.get("bootwright.core.containercluster_install_protocol") or {}).get("phase") == "prepared"]
    marked = [index for index, task in enumerate(prepare)
              if str((task.get("ansible.builtin.copy") or {}).get("dest", "")).endswith("/.bootwright-booted")]
    assert len(recorded) == 1 and len(marked) == 1 and recorded[0] < marked[0]
    task = prepare[recorded[0]]
    assert not {"when", "failed_when", "ignore_errors"} & set(task)
    assert task["bootwright.core.containercluster_install_protocol"]["identity"] == (
        "{{ containercluster_install_agent_before.observation.identity }}")


# An observation and a removal publish the mark as the inspection read it; an
# apply's completion runs after prepare_boot.yml marked the area.
def test_each_publication_names_the_boot_mark():
    def published(name):
        return one(name, lambda task: (task.get("bootwright.core.containercluster_install_protocol") or {}).get(
            "phase") == "completed")["bootwright.core.containercluster_install_protocol"]
    read = "{{ containercluster_install_agent_before.observation.booted }}"
    assert published("observed.yml")["booted"] == read
    assert published("destroy_finish.yml")["booted"] == read
    assert published("finish.yml")["booted"] is True
    inserted = "{{ containercluster_install_agent_before.observation.inserted }}"
    assert published("observed.yml")["inserted"] == inserted
    assert published("destroy_finish.yml")["inserted"] == inserted
    assert published("finish.yml")["inserted"] is True


# Only a real boolean false records that no node was handed the image, because
# that is what lets a marked work area prove nothing was installed.
@pytest.mark.parametrize("inserted, expected", [
    (False, False), (True, True), ("False", True), (0, True), (None, True),
], ids=repr)
def test_only_a_boolean_false_records_no_node_handed_the_image(inserted, expected):
    assert protocol.evidence(arguments(inserted=inserted), DIGEST, False)["inserted"] is expected
    assert protocol.evidence(dict(arguments(), inserted=inserted), DIGEST, True)["inserted"] is expected
