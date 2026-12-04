"""A service's content root is refused unless in normal form, and its destroy resets a unit left failed.

The managed network services and the artifact server each remove one content
root recursively, so their first task refuses a root that is not exactly
<hosted root>/<context>/services/<kind>/<name> with no empty, `.` or `..`
component. Their
destroy resets the failed state systemd still lists a removed unit in, so a
destroy after a failed apply leaves no managed unit listed failed. Evaluating
those guards needs Ansible's controller (DataLoader and Templar), so these
checks live here rather than under tests/unit/plugins.
"""

from __future__ import annotations

import pytest
from ansible.template import Templar, trust_as_template

from ansible_collections.bootwright.core.tests.unit.test_managed_service_role import (
    ARTIFACT,
    LOADER,
    MANAGED,
    SHARED,
    argv_of,
    holds,
    index_of,
    load_tasks,
    shared_variables,
    validate_of,
    variables,
)

PREFIX = "/var/lib/bootwright-hosted"
ARTIFACT_APPLY = dict(
    ARTIFACT,
    unit="bootwright-lab-artifact-server-media",
    image="registry.example/nginx@sha256:" + "0" * 64,
    listeners=[{"name": "http", "port": 8080, "protocol": "http"}],
)
ENTRIES = [
    ("infra_managed_service", "apply.yml", "bootwright_managed_service", MANAGED, "dns", "resolver"),
    ("infra_managed_service", "destroy.yml", "bootwright_managed_service", MANAGED, "dns", "resolver"),
    ("infra_managed_service", "artifact_server_destroy.yml", "bootwright_artifact_server", ARTIFACT, "artifact-server", "media"),
    ("infra_managed_service", "artifact_server_apply.yml", "bootwright_artifact_server", ARTIFACT_APPLY, "artifact-server", "media"),
]
PLANTED = [
    ("lab", "{p}/lab/services/{k}/.."),
    ("lab", "{p}/lab/services/{k}/."),
    ("lab", "{p}/lab/services/./{n}"),
    ("lab", "{p}/lab/services//{k}/{n}"),
    ("lab", "{p}/lab/services/{k}/{n}/"),
    ("lab", "{p}/lab/services/{k}/{n}/extra"),
    ("lab", "{p}/lab/{k}/{n}"),
    ("lab", "{p}/lab/machines/{k}/{n}"),
    ("lab", "{p}/lab/services/{n}"),
    ("..", "{p}/../services/{k}/{n}"),
    ("lab/nested", "{p}/lab/nested/services/{k}/{n}"),
    ("lab", "/var/lib/bootwright-services/lab/services/{k}/{n}"),
    ("lab", "/var/lib/other-hosted/lab/services/{k}/{n}"),
]
PLANTED_UNITS = [
    "../../../etc/passwd",
    "bootwright-lab-dns-../../resolver",
    "bootwright-lab-dns/resolver",
    "bootwright-lab-dns-resolver/..",
    "bootwright-lab-dns-resolver.",
    "bootwright-lab-dns.resolver",
    "bootwright-lab-dns-resolver\n",
    "bootwright-lab-dns-resolver ",
    "bootwright-lab-dns-resolver;x",
    "bootwright-lab-dns-Resolver",
    "bootwright-lab-dns-resolver-",
    "bootwright-",
    "bootwright",
    "bootwright-other-dns-resolver",
    "lab-dns-resolver",
    "",
    "..",
]
# Each kind's destroy, by its entry point's task file.
DESTROYS = [
    ("destroy.yml", "bootwright_managed_service", dict(MANAGED)),
    ("artifact_server_destroy.yml", "bootwright_artifact_server", dict(ARTIFACT, unit="bootwright-lab-artifact-server-media")),
]
NOT_LOADED = "Failed to reset failed state of unit x.service: Unit x.service not loaded."


@pytest.mark.parametrize("context, planted", PLANTED, ids=[root for _context, root in PLANTED])
@pytest.mark.parametrize("role, entry, prefix, request_, kind, name", ENTRIES,
                         ids=["managed apply", "managed destroy", "artifact destroy", "artifact apply"])
def test_a_content_root_not_in_normal_form_refuses_before_any_removal(role, entry, prefix, request_, kind, name, context, planted):
    tasks = load_tasks(role, entry)
    validate = validate_of(tasks)
    assert tasks.index(validate) == 0
    assert holds(validate, variables(prefix, request_))
    root = planted.format(p=PREFIX, k=kind, n=name)
    bad = dict(request_, contentRoot=root, identity={"context": context})
    assert not holds(validate, variables(prefix, bad)), root


@pytest.mark.parametrize("unit", PLANTED_UNITS, ids=[repr(unit) for unit in PLANTED_UNITS])
@pytest.mark.parametrize("role, entry, prefix, request_, kind, name", ENTRIES,
                         ids=["managed apply", "managed destroy", "artifact destroy", "artifact apply"])
def test_a_unit_outside_the_derived_grammar_refuses_before_any_effect(role, entry, prefix, request_, kind, name, unit):
    validate = validate_of(load_tasks(role, entry))
    assert not holds(validate, variables(prefix, dict(request_, unit=unit))), unit


@pytest.mark.parametrize("role, entry, prefix, request_, kind, name", ENTRIES,
                         ids=["managed apply", "managed destroy", "artifact destroy", "artifact apply"])
def test_a_request_without_a_unit_refuses_before_any_effect(role, entry, prefix, request_, kind, name):
    validate = validate_of(load_tasks(role, entry))
    request = {key: value for key, value in request_.items() if key != "unit"}
    try:
        admitted = holds(validate, variables(prefix, request))
    except Exception:
        admitted = False
    assert not admitted


def role_variables(prefix, request_):
    found = variables(prefix, request_)
    found.update(shared_variables(SHARED))
    return found


def is_reset(task):
    return argv_of(task)[:2] == ["/usr/bin/systemctl", "reset-failed"]


def evaluate(templar, conditions):
    if not isinstance(conditions, list):
        conditions = [conditions]
    return all(templar.evaluate_conditional(trust_as_template(str(condition))) for condition in conditions)


@pytest.mark.parametrize("entry, prefix, request_", DESTROYS, ids=["managed service", "artifact server"])
def test_a_destroy_resets_a_unit_it_finds_failed(entry, prefix, request_):
    tasks = load_tasks(SHARED, entry)
    reset = index_of(tasks, is_reset, "resets the failed unit")
    stop = index_of(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/systemctl", "stop"], "stops the unit")
    reload_ = index_of(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/systemctl", "daemon-reload"], "reloads")
    show = index_of(tasks, lambda task: argv_of(task)[:3] == ["/usr/bin/systemctl", "show", "--property=ActiveState"], "observes the unit")
    proof = index_of(tasks, lambda task: task.get("name") == "Prove every owned resource is gone", "proves absence")
    assert stop < reload_ < show < reset < proof
    templar = Templar(loader=LOADER, variables=role_variables(prefix, request_))
    assert templar.template(tasks[reset]["ansible.builtin.command"]["argv"][2]) == request_["unit"] + ".service"
    assert templar.template(tasks[show]["ansible.builtin.command"]["argv"][-1]) == request_["unit"] + ".service"
    assert tasks[show]["register"] == SHARED + "_listed"
    listed = Templar(loader=LOADER, variables={SHARED + "_listed": {"stdout": "failed"}})
    assert evaluate(listed, tasks[reset]["when"])


@pytest.mark.parametrize("entry", [destroy[0] for destroy in DESTROYS])
def test_a_destroy_ignores_a_unit_that_is_not_loaded(entry):
    tasks = load_tasks(SHARED, entry)
    reset = tasks[index_of(tasks, is_reset, "resets the failed unit")]
    for shown in ("inactive", "active", ""):
        listed = Templar(loader=LOADER, variables={SHARED + "_listed": {"stdout": shown}})
        assert not evaluate(listed, reset["when"]), shown
    for result, failed, changed in [
        ({"rc": 1, "stderr": NOT_LOADED}, False, False),
        ({"rc": 1, "stderr": "Access denied"}, True, False),
        ({"rc": 0, "stderr": ""}, False, True),
    ]:
        templar = Templar(loader=LOADER, variables={SHARED + "_reset": result})
        assert evaluate(templar, reset["failed_when"]) is failed, result
        assert evaluate(templar, reset["changed_when"]) is changed, result


@pytest.mark.parametrize("entry", [destroy[0] for destroy in DESTROYS])
def test_a_destroy_counts_a_reset_as_a_change(entry):
    tasks = load_tasks(SHARED, entry)
    completion = tasks[index_of(tasks, lambda task: "removal evidence" in str(task.get("name", "")), "publishes the evidence")]
    module = next(value for key, value in completion.items() if key.endswith("_protocol"))
    unchanged = {"changed": False}
    base = {
        SHARED + "_unit_removed": unchanged,
        SHARED + "_root_removed": unchanged,
        SHARED + "_parents": unchanged,
        SHARED + "_before": {"observation": {"unit": ""}},
    }
    for reset, outcome in [({"changed": True}, "changed"), ({"changed": False, "skipped": True}, "unchanged")]:
        templar = Templar(loader=LOADER, variables=dict(base, **{SHARED + "_reset": reset}))
        assert str(templar.template(module["outcome"])).strip() == outcome, reset


def protocol_of(task):
    return next((value for key, value in task.items() if key.endswith("_protocol")), None) or {}


HELD = [{"transport": "tcp", "address": "192.0.2.1", "port": 8443}, {"transport": "udp", "address": "fd00::1", "port": 53}]


# Positive absence includes every reserved socket free, so the final read of a
# removal also reads the socket tables, which the module does only once the unit
# is inactive and no container exists. A socket still held there is named to the
# runner as the service's own refusal and fails the run before any removal
# evidence is published, so the removal stays failed and its host reservation
# stays held until a repeat finds the socket free.
@pytest.mark.parametrize("entry, prefix, request_", DESTROYS, ids=["managed service", "artifact server"])
def test_a_destroy_refuses_a_held_socket(entry, prefix, request_):
    tasks = load_tasks(SHARED, entry)
    proof = index_of(tasks, lambda task: task.get("name") == "Prove every owned resource is gone", "proves absence")
    refused = index_of(tasks, lambda task: protocol_of(task).get("reason") == "socket-held", "names the refusal")
    failed = index_of(tasks, lambda task: "ansible.builtin.fail" in task and "_after.foreign" in str(task.get("when")), "refuses")
    published = [index for index, task in enumerate(tasks) if protocol_of(task).get("phase") == "completed"]
    assert tasks[proof]["bootwright.core.infra_service_inspect"]["foreign"] is True
    assert tasks[proof]["register"] == SHARED + "_after"
    assert published and proof < refused < failed == refused + 1 < min(published)
    assert all(protocol_of(tasks[index]).get("removed") is True for index in published)
    assert str(tasks[refused]["when"]) == str(tasks[failed]["when"]) == SHARED + "_after.foreign | length > 0"
    assert SHARED + "_after.foreign[0].port" in str(protocol_of(tasks[refused])["port"])
    assert tasks[refused].get("no_log") is True and "no_log" not in tasks[failed]
    for foreign, held in ((HELD, True), ([], False)):
        templar = Templar(loader=LOADER, variables={SHARED + "_after": {"foreign": foreign}})
        assert evaluate(templar, tasks[failed]["when"]) is held
        assert evaluate(templar, tasks[refused]["when"]) is held
    templar = Templar(loader=LOADER, variables={SHARED + "_after": {"foreign": HELD}})
    message = templar.template(tasks[failed]["ansible.builtin.fail"]["msg"])
    assert message.endswith("so its host reservation is kept: tcp 192.0.2.1:8443; udp [fd00::1]:53"), message
