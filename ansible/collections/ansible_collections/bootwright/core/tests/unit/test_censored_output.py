"""Nothing a task under no_log raised reaches the adapter's output.

ansible-core censors a hidden task's result but keeps the error, warnings and
deprecations the task raised, and ansible.builtin.default prints them whole.
The shipped ansible.cfg names bootwright.core.censored as the adapter's stdout
callback instead (ansible/configuration_test.go holds it to that). These cases
run one play through ansible-playbook under each callback, with what the
runners set for the adapter's streams (ansible/ansible.cfg,
internal/reconciliation/ansiblerunner/process_linux_amd64.go): no verbosity,
no task arguments displayed, no color, and standard output and error in one
stream. The values arrive as extra variables, as a run's request does, so no
value is in the playbook text an error's origin quotes. Each shape runs once
under no_log and once in the open, and each task reads a value of its own,
because ansible-core prints a message it already printed only once per run.

Under the default every hidden shape prints the value, which proves each shape
is one that leaks; under the censored callback none does, each hidden failure
still reports that it failed with ansible-core's censored result, and a task in
the open prints exactly what the default prints.

Running a playbook needs Ansible's controller, which ansible-test does not
offer to unit tests under tests/unit/plugins, so these checks live here.
"""

from __future__ import annotations

import json
import os
import pathlib
import subprocess
import sys

import pytest

COLLECTIONS = pathlib.Path(__file__).resolve().parents[5]
CALLBACKS = ("ansible.builtin.default", "bootwright.core.censored")
VALUE = "bound-material-4f1c9a"

# Each shape by what it raises, with whether it fails. The warning comes from a
# module of the play's own, because no module this collection runs is known to
# warn with a value.
SHAPES = {
    "an assertion whose message templates a value": (
        {"ansible.builtin.assert": {"that": ["false"], "fail_msg": "refused {{ material }}"}}, True),
    "a module error naming an argument": (
        {"ansible.builtin.file": {"path": "{{ material }}", "state": "file"}}, True),
    "a lookup error naming a value": (
        {"ansible.builtin.debug": {"msg": "{{ lookup('ansible.builtin.file', material) }}"}}, True),
    "a template error naming a value": (
        {"ansible.builtin.set_fact": {"read": "{{ {}[material] }}"}}, True),
    "a loop item's module error naming an argument": (
        {"ansible.builtin.file": {"path": "{{ item }}", "state": "file"}, "loop": ["{{ material }}"]}, True),
    "a module warning naming an argument": ({"warned": {"text": "{{ material }}"}}, False),
}
WARNED = """#!/usr/bin/python
from __future__ import annotations
from ansible.module_utils.basic import AnsibleModule
module = AnsibleModule(argument_spec={"text": {"type": "str", "required": True}})
module.warn("warned about " + module.params["text"])
module.exit_json(changed=False)
"""
FAILED = ("fatal: [localhost]: FAILED! => ", "failed: [localhost] (item=(censored due to no_log)) => ")


def hidden(shape):
    return "hidden: " + shape


def shown(shape):
    return "shown: " + shape


@pytest.fixture(scope="module")
def printed(tmp_path_factory, once_per_run):
    return once_per_run("censored-output", lambda: played(tmp_path_factory))


def played(tmp_path_factory):
    """What each task printed under each callback, by callback and task name."""
    work = tmp_path_factory.mktemp("censored")
    (work / "library").mkdir()
    (work / "library" / "warned.py").write_text(WARNED)
    tasks = []
    for shape, (task, _fails) in SHAPES.items():
        tasks.append(dict(task, name=hidden(shape), no_log=True, ignore_errors=True))
        tasks.append(dict(task, name=shown(shape), ignore_errors=True))
    for index, task in enumerate(tasks):
        task["vars"] = {"material": "{{ materials[%d] }}" % index}
    values = ["%s-%02d" % (VALUE, index) for index in range(len(tasks))]
    (work / "request.json").write_text(json.dumps({"materials": values}))
    (work / "play.yml").write_text(json.dumps([{
        "hosts": "localhost", "gather_facts": False, "connection": "local",
        "vars": {"ansible_python_interpreter": sys.executable}, "tasks": tasks,
    }], indent=1))
    (work / "ansible.cfg").write_text("")
    found = {}
    for callback in CALLBACKS:
        environment = dict(
            os.environ,
            ANSIBLE_CONFIG=str(work / "ansible.cfg"),
            ANSIBLE_HOME=str(work / "home"),
            ANSIBLE_LOCAL_TEMP=str(work / "local"),
            ANSIBLE_COLLECTIONS_PATH=str(COLLECTIONS),
            ANSIBLE_STDOUT_CALLBACK=callback,
            ANSIBLE_DISPLAY_ARGS_TO_STDOUT="False",
            ANSIBLE_LOAD_CALLBACK_PLUGINS="0",
            ANSIBLE_NOCOLOR="1",
            ANSIBLE_FORCE_COLOR="0",
            LC_ALL="C.UTF-8",
        )
        ran = subprocess.run(
            [sys.executable, "-m", "ansible.cli.playbook", "-i", "localhost,",
             "--extra-vars", "@" + str(work / "request.json"), str(work / "play.yml")],
            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=environment,
            cwd=str(work), check=False)
        output = ran.stdout.decode()
        sections = {}
        for section in output.split("TASK [")[1:]:
            name, _banner, body = section.partition("]")
            sections[name] = body.split("PLAY RECAP", 1)[0]
        assert ran.returncode == 0 and set(sections) == {task["name"] for task in tasks}, output
        found[callback] = sections
    return found


@pytest.mark.parametrize("shape", list(SHAPES))
def test_the_default_callback_prints_the_value_a_hidden_task_raised(printed, shape):
    assert VALUE in printed["ansible.builtin.default"][hidden(shape)]


@pytest.mark.parametrize("shape", list(SHAPES))
def test_the_censored_callback_prints_nothing_a_hidden_task_raised(printed, shape):
    output = printed["bootwright.core.censored"][hidden(shape)]
    assert VALUE not in output and "[ERROR]" not in output and "[WARNING]" not in output, output
    reported = [json.loads(line.partition(" => ")[2]) for line in output.splitlines() if line.startswith(FAILED)]
    if SHAPES[shape][1]:
        assert reported and all("censored" in result for result in reported), output
    else:
        assert not reported and "ok: [localhost]" in output, output


@pytest.mark.parametrize("shape", list(SHAPES))
def test_the_censored_callback_prints_a_task_in_the_open_as_the_default_does(printed, shape):
    output = printed["bootwright.core.censored"][shown(shape)]
    assert VALUE in output
    assert output == printed["ansible.builtin.default"][shown(shape)]


def stopped_run(tmp_path, tasks, lifecycle=True):
    """What a play wrote on descriptor 3 under the censored callback."""
    (tmp_path / "play.yml").write_text(json.dumps([{
        "hosts": "localhost", "gather_facts": False, "connection": "local",
        "vars": {"ansible_python_interpreter": sys.executable}, "tasks": tasks,
    }]))
    (tmp_path / "ansible.cfg").write_text("")
    environment = dict(
        os.environ, ANSIBLE_CONFIG=str(tmp_path / "ansible.cfg"), ANSIBLE_HOME=str(tmp_path / "home"),
        ANSIBLE_LOCAL_TEMP=str(tmp_path / "local"), ANSIBLE_COLLECTIONS_PATH=str(COLLECTIONS),
        ANSIBLE_STDOUT_CALLBACK="bootwright.core.censored", ANSIBLE_LOAD_CALLBACK_PLUGINS="0",
        ANSIBLE_NOCOLOR="1", LC_ALL="C.UTF-8", ANSIBLE_ROLES_PATH=str(tmp_path / "roles"))
    if lifecycle:
        environment["BOOTWRIGHT_STOP_RECORD"] = "1"
    reader, writer = os.pipe()

    def channel():
        os.dup2(writer, 3)

    subprocess.run(
        [sys.executable, "-m", "ansible.cli.playbook", "-i", "localhost,", str(tmp_path / "play.yml")],
        stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=environment,
        cwd=str(tmp_path), check=False, preexec_fn=channel, close_fds=False)
    os.close(writer)
    with os.fdopen(reader, "rb") as written:
        return [json.loads(line) for line in written.read().splitlines()]


FAILING = {"ansible.builtin.fail": {"msg": "refused {{ '%s' }}" % VALUE}}


def test_a_lifecycle_run_names_the_first_unrecovered_failure_and_nothing_it_said(tmp_path):
    written = stopped_run(tmp_path, [
        dict(FAILING, name="ignored", ignore_errors=True),
        {"name": "rescued", "block": [dict(FAILING, name="inside")], "rescue": [{"ansible.builtin.debug": {"msg": "ok"}}]},
        dict(FAILING, name="wait for {{ secret }} to answer", vars={"secret": VALUE}),
    ])
    assert written == [{"host": "localhost", "kind": "failed", "phase": "stopped", "task": "wait for ... to answer"}]


def test_a_failure_inside_a_rescue_or_a_role_is_named(tmp_path):
    role = tmp_path / "roles" / "probe" / "tasks"
    role.mkdir(parents=True)
    (role / "main.yml").write_text(json.dumps([dict(FAILING, name="role step")]))
    written = stopped_run(tmp_path, [
        {"name": "outer", "block": [dict(FAILING, name="inside")], "rescue": [dict(FAILING, name="in the rescue")]},
    ])
    assert written == [{"host": "localhost", "kind": "failed", "phase": "stopped", "task": "in the rescue"}]
    written = stopped_run(tmp_path, [{"ansible.builtin.include_role": {"name": "probe"}, "name": "run the role"}])
    assert written == [{"host": "localhost", "kind": "failed", "phase": "stopped", "role": "probe", "task": "role step"}]


STOPPED = {"discovery_failure": "media-http-403", "discovery_phase": "media-delivery", "secret": VALUE}


# Proves: OUTPUT-33, MACHINES-58.
def test_a_diagnostic_filter_message_reaches_the_stopped_record(tmp_path):
    asserted = {"that": ["false"], "fail_msg": "{{ managedos_disk_discovery_result | bootwright.core.disk_discovery_refusal }}. Resolve it.", "quiet": True}
    written = stopped_run(tmp_path, [{"name": "Stop at discovery", "vars": {"managedos_disk_discovery_result": STOPPED}, "ansible.builtin.assert": asserted}])
    assert written == [{
        "host": "localhost", "kind": "failed", "phase": "stopped", "task": "Stop at discovery",
        "message": ("disk discovery stopped during private HTTPS media delivery (phase media-delivery): the artifact "
                    "listener returned HTTP 403; check serving permissions and SELinux labels. Resolve it."),
    }]


@pytest.mark.parametrize("task", [
    {"ansible.builtin.assert": {"that": ["false"], "fail_msg": "refused {{ material }}"}},
    {"ansible.builtin.fail": {"msg": "{{ material | bootwright.core.printable }}"}},
    {"ansible.builtin.fail": {"msg": "{{ found | bootwright.core.disk_discovery_refusal ~ material }}"}},
    {"ansible.builtin.fail": {"msg": "{{ found | bootwright.core.disk_discovery_refusal(x) ~ lookup(material) }}"}},
    {"ansible.builtin.fail": {"msg": "{% if true %}{{ material }}{% endif %}"}},
    {"ansible.builtin.fail": {"msg": "refused {{ found | bootwright.core.disk_discovery_refusal }}"}, "no_log": True},
    {"ansible.builtin.command": {"argv": ["false", "{{ material }}"]}},
    {"ansible.builtin.fail": {"msg": "{{ found | bootwright.core.disk_discovery_refusal }}"}},
    {"ansible.builtin.fail": {"msg": (
        "{{ infrastructureservices_artifact_listener_fetch | bootwright.core.listener_refusal("
        "infrastructureservices_artifact_listener_token | string, infrastructureservices_artifact_listener_secret | string, "
        "material, 'nothing') }}")}},
    {"ansible.builtin.fail": {"msg": (
        "{{ infrastructureservices_artifact_listener_fetch | bootwright.core.listener_refusal("
        "'', '', infrastructureservices_artifact_listener_subject ~ material) }}")}},
])
def test_a_message_that_templates_another_value_stays_out(tmp_path, task):
    listener = {"status": 403, "msg": "forbidden"}
    written = stopped_run(tmp_path, [dict(task, name="refuse", vars={
        "material": VALUE, "found": STOPPED, "managedos_disk_discovery_result": STOPPED, "x": 1,
        "infrastructureservices_artifact_listener_fetch": listener, "infrastructureservices_artifact_listener_token": "t",
        "infrastructureservices_artifact_listener_secret": "s", "infrastructureservices_artifact_listener_subject": "The image"})])
    assert len(written) == 1 and "message" not in written[0] and VALUE not in json.dumps(written), written


@pytest.mark.parametrize("task", [
    {"ansible.builtin.assert": {"that": ["missing_value.member == 1"], "fail_msg": "The request carries no MAC."}},
    {"ansible.builtin.fail": {"msg": "{{ managedos_disk_discovery_result | bootwright.core.disk_discovery_refusal }}"}},
])
def test_a_task_that_fails_while_templating_keeps_its_error_out(tmp_path, task):
    written = stopped_run(tmp_path, [dict(task, name="refuse")])
    assert len(written) == 1 and "message" not in written[0], written


def test_the_listener_refusal_of_its_role_reaches_the_stopped_record(tmp_path):
    message = ("{{ infrastructureservices_artifact_listener_fetch | bootwright.core.listener_refusal("
               "infrastructureservices_artifact_listener_token | string, infrastructureservices_artifact_listener_secret | string, "
               "infrastructureservices_artifact_listener_subject, infrastructureservices_artifact_listener_consequence | string) }}")
    written = stopped_run(tmp_path, [{"name": "refuse", "ansible.builtin.fail": {"msg": message}, "vars": {
        "infrastructureservices_artifact_listener_fetch": {"status": 403, "msg": "forbidden"},
        "infrastructureservices_artifact_listener_token": "t0k3n", "infrastructureservices_artifact_listener_secret": "tls",
        "infrastructureservices_artifact_listener_subject": "The inventory image",
        "infrastructureservices_artifact_listener_consequence": ""}}])
    assert written[0]["message"].startswith("The inventory image could not be fetched through its artifact server listener: "), written
    assert "t0k3n" not in json.dumps(written), written


# Proves: OUTPUT-33, OS-72.
def test_the_ssh_policy_refusal_of_an_install_reaches_the_stopped_record(tmp_path):
    excluded = ("Machine/metal-01/ssh-host-keys key type ecdsa-sha2-nistp256 is excluded by the placement host SSH host key "
                "policy; nothing was booted")
    message = "{{ managedos_install_anaconda_ssh_policy | bootwright.core.ssh_policy_refusal }}"
    written = stopped_run(tmp_path, [{"name": "refuse", "ansible.builtin.fail": {"msg": message}, "vars": {
        "managedos_install_anaconda_ssh_policy": {"failed": True, "msg": excluded, "reason": "ssh-policy-host-excluded"}}}])
    assert written[0]["message"] == (
        "the placement host SSH policy did not admit this installation's bound keys, so nothing was published or booted: "
        + excluded), written
    written = stopped_run(tmp_path, [{"name": "refuse", "ansible.builtin.fail": {"msg": message}, "vars": {
        "managedos_install_anaconda_ssh_policy": {"failed": True, "msg": "Secret/" + VALUE}}}])
    assert VALUE not in json.dumps(written) and written[0]["message"].endswith("nothing was published or booted"), written


def test_a_literal_message_reaches_the_stopped_record(tmp_path):
    written = stopped_run(tmp_path, [{"name": "refuse", "ansible.builtin.fail": {"msg": "The request carries no MAC."}}])
    assert written[0]["message"] == "The request carries no MAC.", written


def test_a_run_outside_the_lifecycle_runner_writes_no_stopped_record(tmp_path):
    assert stopped_run(tmp_path, [dict(FAILING, name="fails")], lifecycle=False) == []
