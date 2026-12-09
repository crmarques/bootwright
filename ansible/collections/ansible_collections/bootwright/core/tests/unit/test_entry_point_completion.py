"""An entry point ends in exactly one completion, and a refusal is followed by a failure.

The loaded record is held by test_role_boundaries.py. The record at the other end
is held here: on every path that does not fail, an entry point hands the runner
one `completed` record, never two and never none, and a `refused` record is
followed by the task that fails the run, since the runner reads the refusal
only as the reason the failure carries. The rule reads each entry point's tasks
in the order a play reaches them, following every include of a literal name, and
accepts a conditional completion only when the file closes the other paths: a
completion under the opposite condition, a `meta: end_host` straight after it,
or a `fail` under the opposite condition. A completion that a later play of the
playbook publishes cannot be read from the entry point, so those entry points
are named exactly and the list only shrinks.
"""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.tests.unit.test_role_boundaries import (
    ENTRY_POINTS,
    ROLE_IMPORTS,
    ROLES,
    action,
    entry_points,
    label,
    load,
    phase,
    task_files,
)

END_HOST = "ansible.builtin.meta"
FAIL = "ansible.builtin.fail"
FAILS = (FAIL, "ansible.builtin.assert")

# The entry points whose completion runs in a later play of its playbook, which
# the static reading of the entry point's own tasks does not reach, by the
# playbook that imports each. The list is exact.
COMPUTED = frozenset({
    "containercluster/install_apply.yml",
    "containercluster/install_destroy.yml",
    "containercluster/install_observe.yml",
})


def conditions(task):
    own = task.get("when", [])
    return [str(item).strip() for item in (own if isinstance(own, list) else [own])]


def normal(condition):
    return re.sub(r"\s+", " ", str(condition).strip())


def unwrapped(condition):
    condition = normal(condition)
    while condition.startswith("(") and condition.endswith(")") and condition.count("(") == condition.count(")"):
        inner = condition[1:-1]
        if inner.count("(") != inner.count(")"):
            break
        condition = inner
    return condition


def negation(first, second):
    """Whether two conditions are written as each other's opposite."""
    first, second = unwrapped(first), unwrapped(second)
    for left, right in ((first, second), (second, first)):
        if right == "not " + left or right == "not (" + left + ")":
            return True
        for positive, negative in ((" == ", " != "), (" is defined", " is not defined"), (" is true", " is not true")):
            if left.endswith(positive) and right == left[:-len(positive)] + negative:
                return True
            if positive == " == " and positive in left and right == left.replace(positive, negative, 1):
                return True
    return False


def opposite(first, second):
    return any(negation(a, b) for a in first for b in second)


def literal(value):
    return isinstance(value, str) and "{{" not in value


def opened(task, role):
    """The tasks and role of a literal include of this task, or None."""
    for name in ("ansible.builtin.include_tasks", "ansible.builtin.import_tasks"):
        if name in task:
            target = task[name]
            target = target.get("file") if isinstance(target, dict) else target
            if literal(target) and (ROLES / role / "tasks" / target).is_file():
                return load(ROLES / role / "tasks" / target), role
    for name in ROLE_IMPORTS:
        target = task.get(name)
        if isinstance(target, dict) and literal(target.get("name")):
            other = str(target["name"]).rsplit(".", 1)[-1]
            entry = str(target.get("tasks_from", "main"))
            entry = entry if entry.endswith(".yml") else entry + ".yml"
            if (ROLES / other / "tasks" / entry).is_file():
                return load(ROLES / other / "tasks" / entry), other
    return None


def walk(tasks, role, inherited=()):
    """Each task a play reaches, in order, with its conditions: those of every block and include around it, then its own."""
    for task in tasks:
        held = inherited + tuple(conditions(task))
        yield task, held
        found = opened(task, role)
        if found:
            yield from walk(found[0], found[1], held)
        for section in ("block", "rescue", "always"):
            if isinstance(task.get(section), list):
                yield from walk(task[section], role, held)


def completion_problems(where, tasks, role, computed=False):
    """Why an entry point may end with no completion or with two."""
    reached = list(walk(tasks, role))
    completions = [index for index, (task, _held) in enumerate(reached) if phase(task) == "completed"]
    if not completions:
        return [] if computed else ["%s hands the runner no completed record" % where]
    problems = []
    for index in completions:
        task, held = reached[index]
        if "loop" in task:
            problems.append("%s: %r publishes its completion once for each item of a loop" % (where, task.get("name")))
        later = [other for other in completions if other > index]
        if not held:
            if later:
                problems.append("%s: %r completes unconditionally, so the completion after it is a second" % (where, task.get("name")))
            continue
        paired = any(opposite(held, reached[other][1]) for other in completions if other != index)
        ended = index + 1 < len(reached) and action(reached[index + 1][0]) == END_HOST and reached[index + 1][0].get(END_HOST) == "end_host"
        failed = any(action(task_after) == FAIL and opposite(held, held_after) for task_after, held_after in reached[index + 1:])
        if not (paired or ended or failed):
            problems.append("%s: %r completes only under a condition and nothing closes the other paths" % (where, task.get("name")))
    return problems


def sibling_lists(tasks):
    yield tasks
    for task in tasks:
        for section in ("block", "rescue", "always"):
            if isinstance(task.get(section), list):
                yield from sibling_lists(task[section])


def refusal_problems(where, tasks):
    """Why a refused record may be followed by no failure."""
    problems = []
    for siblings in sibling_lists(tasks):
        for index, task in enumerate(siblings):
            if phase(task) != "refused":
                continue
            following = [other for other in siblings[index + 1:] if phase(other) != "refused"]
            if not following or action(following[0]) not in FAILS:
                problems.append("%s: %r is not followed by the task that fails the run" % (where, task.get("name")))
            elif not {normal(item) for item in conditions(following[0])} <= {normal(item) for item in conditions(task)}:
                problems.append("%s: %r is followed by a failure that does not fire whenever it is named" % (where, task.get("name")))
    return problems


FIREWALL_REQUEST = "bootwright_os_firewall_request."
FIREWALL_DIRECT = FIREWALL_REQUEST + "direct"
FIREWALL_PREPARATION = FIREWALL_REQUEST + "preparation"
FIREWALL_LEDGER = "bootwright_os_firewall_values.ledgerRelease | default('')"
FIREWALL_DISPATCH = {
    "managedos/firewall_destroy.yml": {
        "installed_destroy.yml": ["not " + FIREWALL_DIRECT],
        "provided_destroy.yml": [FIREWALL_DIRECT + " and not " + FIREWALL_PREPARATION],
        "provided_release.yml": [FIREWALL_PREPARATION],
    },
    "managedos/firewall_observe.yml": {
        "installed_observe.yml": ["not " + FIREWALL_DIRECT],
        "provided_observe.yml": [FIREWALL_DIRECT, "not " + FIREWALL_PREPARATION + " or " + FIREWALL_LEDGER + " != 'inspect'"],
        "provided_record.yml": [FIREWALL_PREPARATION, FIREWALL_LEDGER + " == 'inspect'"],
    },
}


def firewall_completion_problems(playbook, tasks, role):
    """Prove the request partitions into the three disjoint completion paths."""
    guards = tasks[0]["ansible.builtin.assert"]["that"]
    assert FIREWALL_DIRECT + " is boolean" in guards
    assert FIREWALL_PREPARATION + " is boolean" in guards
    assert "not " + FIREWALL_PREPARATION + " or " + FIREWALL_DIRECT in guards
    routed = {task["ansible.builtin.import_tasks"]: conditions(task) for task in tasks[2:]}
    assert routed == FIREWALL_DISPATCH[playbook] and len(tasks) == len(routed) + 2
    assert phase(tasks[1]) == "loaded"
    return [problem for task in tasks[2:] for problem in completion_problems(playbook, *opened(task, role))]


def test_every_entry_point_ends_in_one_completion():
    entries = entry_points()
    assert len(entries) >= ENTRY_POINTS, "the walk no longer sees every playbook's entry point"
    problems, unread = [], set()
    for playbook, path in sorted(entries.items()):
        tasks = load(path)
        if playbook in FIREWALL_DISPATCH:
            problems.extend(firewall_completion_problems(playbook, tasks, path.parent.parent.name))
            continue
        found = completion_problems(playbook, tasks, path.parent.parent.name, computed=playbook in COMPUTED)
        if playbook in COMPUTED and not any(phase(task) == "completed" for task, _held in walk(tasks, path.parent.parent.name)):
            unread.add(playbook)
        problems.extend(found)
    assert not problems, "\n".join(problems)
    assert unread == COMPUTED, "the entry points that hide their completion behind a computed include changed: %s" % sorted(unread ^ COMPUTED)


UNCOVERED = "is followed by a failure that does not fire whenever it is named"

# The refusals whose failure states its condition in other words than the
# refusal does, each held by the variables the two share. The list is exact.
EXPLAINED = {
    "containercluster_install_agent/tasks/phase_failures.yml: 'Publish a typed node refusal only after every sibling finished'":
        "a node that names a refusal has failed its phase, which is what the failure tests",
    "machine_power/tasks/power.yml: 'Name the refusal of a machine that answers as another system to the runner'":
        "the failure asserts the answer is the pinned one under the same condition, so it fires exactly when the refusal does",
    "storage_ceph_admin_credentials/tasks/prepare.yml: 'Publish the fixed administrator login refusal'":
        "the module returns a reason or a proof, never both",
    "storage_ceph_admin_credentials/tasks/update.yml: 'Publish the fixed administrator login refusal'":
        "the module returns a reason or a proof, never both",
}


TRANSPORT_REFUSAL = "machine_power/tasks/transport_refusal.yml"
TRANSPORT_SOURCE = re.compile(r"\{\{\s*([a-z_][a-z0-9_]*)\s*\|\s*default\(\{\}\)\s*\}\}")


def require_transport_handoffs(where, tasks):
    """The fragment reports the closed fault and its caller prints the bounded failure."""
    found = 0
    for siblings in sibling_lists(tasks):
        for index, task in enumerate(siblings):
            if task.get("ansible.builtin.import_tasks") != "transport_refusal.yml":
                continue
            found += 1
            binding = (task.get("vars") or {}).get("machine_power_transport_result", "")
            match = TRANSPORT_SOURCE.fullmatch(str(binding))
            assert match and index + 1 < len(siblings), (where, task.get("name"))
            after = siblings[index + 1]
            rule = (after.get("ansible.builtin.assert") or {}).get("that", [])
            assert not conditions(after) and "%s.msg is not defined" % match[1] in rule, (where, task.get("name"))
    return found


def test_every_refused_record_is_followed_by_the_failure_that_reports_it():
    problems, unexplained, relays = [], set(), 0
    for path in task_files():
        where, tasks = label(path), load(path)
        if where == TRANSPORT_REFUSAL:
            assert len(tasks) == 1 and phase(tasks[0]) == "refused"
            assert "machine_power_transport_result.msg is defined" in conditions(tasks[0])
            continue
        if where.startswith("machine_power/tasks/"):
            relays += require_transport_handoffs(where, tasks)
        for problem in refusal_problems(where, tasks):
            if UNCOVERED in problem and problem.split(" " + UNCOVERED)[0] in EXPLAINED:
                unexplained.add(problem.split(" " + UNCOVERED)[0])
            else:
                problems.append(problem)
    assert not problems, "\n".join(problems)
    assert relays, "the walk misses the machine power transport imports"
    assert unexplained == set(EXPLAINED), "an explained refusal now agrees with its failure or is gone: %s" % sorted(set(EXPLAINED) ^ unexplained)


def task(name, module, **fields):
    return dict({"name": name, module: fields.pop("arguments", {})}, **fields)


def completed(**fields):
    return task("Publish", "bootwright.core.example_protocol", arguments={"phase": "completed", "outcome": "changed"}, **fields)


def refused(**fields):
    return task("Name", "bootwright.core.example_protocol", arguments={"phase": "refused", "reason": "x"}, **fields)


FAILS_TASK = task("Fail", FAIL, arguments={"msg": "no"})
END = {"name": "End", END_HOST: "end_host"}


def test_the_completion_rule_accepts_the_shapes_the_roles_use():
    assert not completion_problems("sound", [completed()], "example")
    assert not completion_problems("sound", [completed(when="done is defined"), dict(FAILS_TASK, when="done is not defined")], "example")
    assert not completion_problems("sound", [completed(when="root is defined"), END, completed()], "example")
    assert not completion_problems("sound", [completed(when="not direct"), completed(when="direct")], "example")
    assert not completion_problems("sound", [completed(when="mode == 'a'"), completed(when="mode != 'a'")], "example")


def test_the_completion_rule_rejects_what_would_publish_twice_or_never():
    cases = {
        "none": ([task("Act", "ansible.builtin.file", arguments={"path": "/x"})], "no completed record"),
        "two unconditional": ([completed(), completed()], "second"),
        "conditional with no other path": ([completed(when="done is defined")], "nothing closes"),
        "conditional then another": ([completed(when="done is defined"), completed(when="other")], "nothing closes"),
        "a loop": ([completed(loop=[1, 2])], "each item of a loop"),
    }
    for name, (tasks, reason) in cases.items():
        assert any(reason in problem for problem in completion_problems(name, tasks, "example")), name


def test_the_refusal_rule_requires_the_failure_after_it():
    assert not refusal_problems("sound", [refused(), FAILS_TASK])
    assert not refusal_problems("sound", [refused(), refused(), task("Check", "ansible.builtin.assert", arguments={"that": ["x"]})])
    assert not refusal_problems("sound", [{"name": "Block", "block": [refused(), FAILS_TASK]}])
    assert refusal_problems("loose", [refused()])
    assert refusal_problems("loose", [refused(), task("Act", "ansible.builtin.file", arguments={"path": "/x"}), FAILS_TASK])
    assert refusal_problems("loose", [{"name": "Block", "block": [refused()]}, FAILS_TASK])
    assert not refusal_problems("sound", [refused(when=["a", "b"]), dict(FAILS_TASK, when="a")])
    assert refusal_problems("loose", [refused(when="a"), dict(FAILS_TASK, when="b")])
    assert refusal_problems("loose", [refused(when="a"), dict(FAILS_TASK, when=["a", "b"])])
    assert refusal_problems("loose", [refused(), dict(FAILS_TASK, when="a")])
