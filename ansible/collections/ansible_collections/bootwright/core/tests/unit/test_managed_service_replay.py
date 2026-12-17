"""A running managed service restarts whenever it started from other content than the host holds.

A managed NTP, DNS or proxy service's daemon reads its configuration, and the
artifact server its serving material as well, once when its container starts,
and its unit takes effect only at a start. Each configuration is mounted on its
own, so publishing one replaces the host's file while the daemon keeps the one
it read. The roles restarted a running service only when this attempt reported
one of those files changed, so an attempt stopped between publishing a file and
restarting left the service on the earlier one, and the next attempt, finding
the published file unchanged, never restarted it. The unit's container carries
the digest of the content it started from as a label, and a running service
whose label is not the digest of the files now on the host restarts; no start
time is compared, so a host clock stepped back restarts nothing.

Rendering the role's task files needs Ansible's controller (DataLoader and
Templar), which ansible-test does not offer to unit tests under
tests/unit/plugins, so these checks live here.
"""

from __future__ import annotations

import hashlib
import pathlib

import pytest
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.plugins.module_utils import service_claims, unit_content
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER
from ansible_collections.bootwright.core.tests.unit.test_managed_service_role import entry_variables, load_tasks, shared_variables
from ansible_collections.bootwright.core.tests.unit.test_role_templates import CREATOR, OWNERSHIP_ID

ROLES = pathlib.Path(__file__).resolve().parents[2] / "roles"
DIGEST = "d" * 64
IMAGE = "registry.example/service@sha256:" + "0" * 64
SERVER = "artifact_server"

MANAGED = "infra_managed_service"
IMPLEMENTATIONS = {"DNSServer": "dns-server-dnsmasq-v1", "NTPServer": "ntp-server-chrony-v1", "Proxy": "proxy-squid-v1",
                   "Registry": "registry-distribution-v1"}

# The one managed-service role selects its templates by the frozen
# implementation, the artifact server's by the row its entry point selects.
TEMPLATES = {
    "configuration": "{{ infra_managed_service_implementation.configuration_template }}",
    "unitSource": "{{ infra_managed_service_implementation.unit_template }}",
}
MANAGED_SOURCES = dict(TEMPLATES, entry="apply.yml",
                       request="bootwright_managed_service_request", digest="bootwright_managed_service_digest")

# Each service, by managed-service kind or as the artifact server, with
# the role and entry point that realize it, the variables it takes, the sources it templates
# and the files it runs from. The content root and unit are the ones the
# planners name: managedservice.ContentRoot and UnitName with each catalog's
# slug, and artifactserver.ContentRoot with the artifact server's unit prefix.
SERVICES = {
    "NTPServer": dict(MANAGED_SOURCES, role=MANAGED, kind="NTPServer", service="time",
                      contentRoot="/var/lib/bootwright-hosted/lab/services/ntp/time", unit="bootwright-lab-ntp-time"),
    "DNSServer": dict(MANAGED_SOURCES, role=MANAGED, kind="DNSServer", service="resolver",
                      contentRoot="/var/lib/bootwright-hosted/lab/services/dns/resolver", unit="bootwright-lab-dns-resolver"),
    "Proxy": dict(MANAGED_SOURCES, role=MANAGED, kind="Proxy", service="egress",
                  contentRoot="/var/lib/bootwright-hosted/lab/services/proxy/egress", unit="bootwright-lab-proxy-egress"),
    "Registry": dict(MANAGED_SOURCES, role=MANAGED, kind="Registry", service="mirror",
                     contentRoot="/var/lib/bootwright-hosted/lab/services/registry/mirror", unit="bootwright-lab-registry-mirror"),
    SERVER: {
        **TEMPLATES, "role": MANAGED, "entry": "artifact_server_apply.yml",
        "request": "bootwright_artifact_server_request", "digest": "bootwright_artifact_server_digest", "service": "lab-artifacts",
        "contentRoot": "/var/lib/bootwright-hosted/lab/services/artifact-server/lab-artifacts",
        "unit": "bootwright-lab-artifacts-lab-artifacts",
    },
}

RUNS_FROM = {role: ("configuration", "unit") for role in SERVICES}
RUNS_FROM[SERVER] += ("certificate", "key")
RUNS_FROM["Registry"] += ("certificate", "key", "password")

# The serving material and client credential as the runner lends them: one file per value.
MATERIAL = {"certificate": "/run/bootwright/material/certificate", "privateKey": "/run/bootwright/material/privateKey"}
CLIENT = {"clientUsername": "/run/bootwright/material/clientUsername", "clientPassword": "/run/bootwright/material/clientPassword",
          "passwordFile": "/run/bootwright/material/passwordFile"}

# podman inspect executes its --format template over the container's inspect
# data, whose Config.Labels is a map of strings (InspectContainerConfig in
# libpod/define/container_inspect.go, https://github.com/containers/podman), so
# the index template prints the label's value, and nothing for a container
# without it. podman exits 125 when the error is podman's own, such as no
# container of that name (docs/source/markdown/podman.1.md, "Exit Codes").
# ansible.builtin.stat reports mtime as the float seconds of os.stat's st_mtime
# and, with checksum_algorithm sha256, the file's SHA-256 as checksum. STARTED
# is a start podman 5.8.4 printed as .State.StartedAt.UnixNano.
STARTED = 1790779100675992231
LATER = STARTED / 1e9 + 3600
LABEL_FORMAT = '{{index .Config.Labels "run-content-sha256"}}'
NO_CONTAINER = {"changed": False, "rc": 125, "stdout": ""}
NO_LABEL = {"changed": False, "rc": 0, "stdout": ""}
SKIPPED = {"changed": False, "skipped": True}


def load(role):
    return role_tasks.flatten(load_tasks(SERVICES[role]["role"], SERVICES[role]["entry"]))


def only(tasks, predicate, what):
    found = [task for task in tasks if predicate(task)]
    assert len(found) == 1, "expected one task that %s, found %d" % (what, len(found))
    return found[0]


def argv_of(task):
    return [str(value) for value in (task.get("ansible.builtin.command") or {}).get("argv") or []]


def action(task, suffix):
    """The arguments of the task's module whose name ends in the suffix, or None."""
    return next((arguments for module, arguments in task.items() if module.endswith(suffix)), None)


def conditions(task):
    when = task.get("when", [])
    return when if isinstance(when, list) else [when]


def runs(variables, task):
    """Whether a play runs the task in this scope: its conditions in order, the first false one ending it."""
    templar = Templar(loader=LOADER, variables=variables)
    return all(templar.evaluate_conditional(condition) for condition in conditions(task))


def reading(task, other, through=None):
    """Whether the task's conditions, or the shared lifecycle variables `through` they read, read what the other task registers."""
    read = " ".join(str(condition) for condition in conditions(task)) + str(through or "")
    return bool(other.get("register")) and other["register"] in read


def in_order(tasks, *steps):
    places = [next(index for index, task in enumerate(tasks) if task is step) for step in steps]
    return places == sorted(places)


def scope(role, tls):
    """The role's defaults and fixed vars and the frozen request, with serving material when `tls`."""
    service = SERVICES[role]
    directory = ROLES / service["role"]
    variables = dict(LOADER.load_from_file(str(directory / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(shared_variables(service["role"]))
    if (directory / "vars" / "main.yml").is_file():
        variables.update(LOADER.load_from_file(str(directory / "vars" / "main.yml"), trusted_as_template=True))
    request = {"bindAddress": "192.0.2.10", "contentRoot": service["contentRoot"], "image": IMAGE, "unit": service["unit"],
               "identity": {"context": "lab", "ownershipId": OWNERSHIP_ID, "service": service["service"]}}
    if "kind" in service:
        request["kind"] = service["kind"]
        request["implementation"] = IMPLEMENTATIONS[service["kind"]]
    if role == SERVER:
        request["version"] = "artifact-server-nginx-v1"
        request["listeners"] = [{"port": 8080}]
        if tls:
            request["tls"] = {"minVersion": "TLSv1.2"}
        variables["bootwright_artifact_server_material"] = MATERIAL if tls else {}
        variables.update(entry_variables(service["entry"]))
    else:
        request["port"] = {"NTPServer": 123, "DNSServer": 53, "Proxy": 3128, "Registry": 5000}[role]
    if role == "Registry":
        request.update({"tls": {"minVersion": "TLSv1.2", "secret": "mirror-serving"}, "credentialsRef": "mirror-push", "labelLevel": "s0:c537,c638"})
        variables["bootwright_managed_service_material"] = dict(MATERIAL, **CLIENT)
    variables.update({service["request"]: request, service["digest"]: DIGEST})
    return variables


def publishers(tasks, role):
    """The task that publishes each file the service runs from."""
    templar = Templar(loader=LOADER, variables=scope(role, tls=True))

    def templating(source):
        return lambda task: (task.get("ansible.builtin.template") or {}).get("src") == source

    def copying(leaf, module="bootwright.core.private_file"):
        return lambda task: (str(templar.template((task.get(module) or {}).get("path", ""))).endswith(leaf)
                             and task.get("check_mode") is not True)

    served = ("/server.crt", "/server.key") if role == SERVER else ("/tls.crt", "/tls.key")
    predicates = {"configuration": templating(SERVICES[role]["configuration"]), "unit": templating(SERVICES[role]["unitSource"]),
                  "certificate": copying(served[0]), "key": copying(served[1]),
                  "password": copying("/htpasswd")}
    return {file: only(tasks, predicates[file], "publishes the " + file) for file in RUNS_FROM[role]}


def destination(task):
    if "bootwright.core.private_file" in task:
        return task["bootwright.core.private_file"]["path"]
    return (task.get("ansible.builtin.copy") or task.get("ansible.builtin.template"))["dest"]


def service_steps(tasks, role):
    """The tasks that measure the service's files, name its content, read the content it started from, start it, restart it and publish the completion."""
    restart = only(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/systemctl", "restart"], "restarts the service")
    start = only(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/systemctl", "start"], "starts the service")
    files = only(tasks, lambda task: (task.get("ansible.builtin.stat") or {}).get("get_checksum") is True, "measures its files")
    content = only(tasks, lambda task: "infra_managed_service_content" in (task.get("ansible.builtin.set_fact") or {}),
                   "names its content")
    started = only(tasks, lambda task: argv_of(task)[:2] == ["/usr/bin/podman", "inspect"] and reading(restart, task),
                   "reads the content it started from")
    shared = shared_variables(SERVICES[role]["role"])
    before = only(tasks, lambda task: action(task, "_inspect") is not None and reading(start, task, shared), "observes the unit")
    completion = only(tasks, lambda task: (action(task, "_protocol") or {}).get("phase") == "completed",
                      "publishes the completion")
    published = publishers(tasks, role)
    assert all(in_order(tasks, publishing, files, content, published["unit"], before, restart)
               for file, publishing in published.items() if file != "unit")
    assert in_order(tasks, files, content, published["unit"], before, started, start, restart)
    return restart, start, files, content, started, before, completion, published


def measured(paths, newer):
    """What the stat loop answers over the files: each one's digest, a newer content's for `newer`, and a time later than any start."""
    return [{"item": path, "stat": {"exists": True, "isreg": True, "mtime": LATER,
                                    "checksum": hashlib.sha256((path + ("new" if paths[path] in newer else "")).encode()).hexdigest()}}
            for path in paths]


def attempt(role, newer=(), changed=(), start=None, unit="active", tls=True):
    """Whether an apply over the service restarts it, and the outcome it publishes.

    Every step reports no change unless `changed` names its file; `newer`
    names the files whose content was published since the service started,
    and podman answers `start` for its label, by default the content it
    started from. Every file time is later than the start, as a host clock
    stepped back leaves it.
    """
    tasks = load(role)
    restart, starting, files, content, started, before, completion, published = service_steps(tasks, role)
    variables = scope(role, tls)
    variables["ansible_search_path"] = [str(ROLES / SERVICES[role]["role"])]
    variables.update({task["register"]: {"changed": False} for task in tasks if task.get("register")})
    claim = service_claims.for_request(variables[SERVICES[role]["request"]], CREATOR)
    variables["infra_managed_service_claim"]["mark"] = service_claims.ownership_label(claim)
    variables[before["register"]] = {"observation": {"unit": unit}}
    templar = Templar(loader=LOADER, variables=variables)
    paths = {templar.template(destination(task)): file for file, task in published.items() if runs(variables, task)}
    unit_template = templar.template(published["unit"]["ansible.builtin.template"]["src"])
    unit_file = templar.template(trust_as_template((ROLES / SERVICES[role]["role"] / "templates" / unit_template).read_text()))
    assert "ContainerName=%s" % SERVICES[role]["unit"] in unit_file.splitlines()
    assert "Label=run-content-sha256=" in unit_file.splitlines()
    assert templar.template(started["ansible.builtin.command"]["argv"]) == [
        "/usr/bin/podman", "inspect", "--type", "container", "--format", LABEL_FORMAT, SERVICES[role]["unit"],
    ]
    for file in changed:
        variables[published[file]["register"]] = {"changed": True}
    others = {path: file for path, file in paths.items() if file != "unit"}
    assert sorted(templar.template(files["loop"])) == sorted(others)
    variables[files["register"]] = {"changed": False, "results": measured(others, newer)}
    variables.update(Templar(loader=LOADER, variables=variables).template(content["ansible.builtin.set_fact"]))
    earlier = unit_file + ("Network=earlier\n" if "unit" in newer else "")
    running = unit_content.content_digest(earlier, {item["item"]: item["stat"]["checksum"] for item in measured(others, ())})
    if runs(variables, started):
        variables[started["register"]] = {"changed": False, "rc": 0, "stdout": running} if start is None else start
    else:
        variables[started["register"]] = SKIPPED
    assert runs(variables, starting) is (unit != "active")
    restarted = runs(variables, restart)
    variables[restart["register"]] = {"changed": True} if restarted else SKIPPED
    outcome = Templar(loader=LOADER, variables=variables).template(action(completion, "_protocol")["outcome"])
    return restarted, outcome


# Every file time is later than the start, so a replay that compared them
# would restart: the content decides.
@pytest.mark.parametrize("role", SERVICES)
def test_a_replay_over_a_service_started_from_its_files_restarts_nothing(role):
    assert attempt(role) == (False, "unchanged")


# An attempt stopped between publishing a file and restarting leaves the
# service on the file it read, while the next attempt finds the published one
# unchanged.
@pytest.mark.parametrize(("role", "file"), [(role, file) for role in SERVICES for file in RUNS_FROM[role]])
def test_a_file_published_but_not_applied_restarts_the_service(role, file):
    assert attempt(role, newer=(file,)) == (True, "changed")


@pytest.mark.parametrize("role", SERVICES)
@pytest.mark.parametrize("attempted", [
    {"changed": ("configuration",)},
    {"start": NO_CONTAINER},
    {"start": NO_LABEL},
    {"start": {"changed": False, "rc": 0, "stdout": "<no value>"}},
], ids=["a file this attempt changed", "no container", "no label", "podman's missing value"])
def test_a_service_not_proved_to_run_its_files_is_restarted(role, attempted):
    assert attempt(role, **attempted) == (True, "changed")


# The restart starts the container from the unit the attempt published, so the
# container then carries the label the next attempt reads.
@pytest.mark.parametrize("role", SERVICES)
def test_an_owned_service_missing_its_content_label_restarts_once(role):
    assert attempt(role, start=NO_LABEL) == (True, "changed")
    assert attempt(role) == (False, "unchanged")


@pytest.mark.parametrize("role", SERVICES)
def test_a_service_that_is_not_running_is_started_rather_than_restarted(role):
    assert attempt(role, newer=("configuration",), unit="inactive") == (False, "changed")


def test_a_server_without_serving_material_runs_from_its_configuration_and_unit():
    assert attempt(SERVER, tls=False) == (False, "unchanged")
    assert attempt(SERVER, newer=("unit",), tls=False) == (True, "changed")


def published_inspections(role):
    """The inspection whose observation each completion publishes, in the apply and in the observation."""
    found = []
    for tasks in ("apply.yml", "observe.yml"):
        loaded = [task for task in LOADER.load_from_file(str(ROLES / SERVICES[role]["role"] / "tasks" / tasks),
                                                         trusted_as_template=True)
                  if isinstance(task, dict)]
        completion = only(loaded, lambda task: (action(task, "_protocol") or {}).get("phase") == "completed",
                          "publishes the completion")
        published = str(action(completion, "_protocol")["observation"]) + str(completion.get("vars", ""))
        inspections = [task for task in loaded if action(task, "_inspect") is not None and task.get("register")
                       and ("%s.observation" % task["register"].removesuffix("_open").removesuffix("_hidden") in published
                            or task["register"] in published)]
        assert inspections, "no inspection is the published one"
        found.extend(inspections)
    return found


# A managed network service's completion and its observation publish the
# content compared over every file the apply names the content by, the unit
# definition the inspection always compares included, so an unknown outcome is
# not resolved complete while the service runs an earlier file.
@pytest.mark.parametrize("role", [role for role in SERVICES if role != SERVER])
def test_every_published_observation_compares_the_content_the_apply_names(role):
    files = service_steps(load(role), role)[2]
    templar = Templar(loader=LOADER, variables=scope(role, tls=True))
    named = sorted(templar.template(files["loop"]))
    for inspection in published_inspections(role):
        compared = templar.template(action(inspection, "_inspect").get("runs_from", []))
        assert sorted(compared) == named


def test_a_failed_content_measurement_publishes_the_refusal_before_the_unit():
    tasks = load_tasks(MANAGED, "apply.yml")
    proof = only(tasks, lambda task: task.get("name") == "Prove the content the service runs from", "proves content")
    publish = only(tasks, lambda task: task.get("name") == "Publish the container unit definition", "publishes the unit")
    assert in_order(tasks, proof, publish)
    records = []

    def execute(task, templar):
        if "ansible.builtin.stat" in task:
            return {"failed": True, "msg": "a private host path"}
        if "bootwright.core.infra_service_protocol" in task:
            assert task["no_log"] is True
            records.append(templar.template(task["bootwright.core.infra_service_protocol"]))
            return {"changed": False}
        return None

    variables = scope("NTPServer", False)
    test = role_tasks.Interpreter(ROLES / MANAGED, variables, execute)
    with pytest.raises(role_tasks.TaskFailed) as stopped:
        test.run_tasks([proof, publish])
    assert stopped.value.task["name"] == "Stop before publishing the unit"
    assert records == [{"phase": "refused", "reason": "content-unpublished", "kind": "managed-service"}]
