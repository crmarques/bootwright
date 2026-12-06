"""A provider host apply decides from what its drivers answer once they run.

The apply enables the libvirt driver daemons itself. An observation taken
before that, on a host where the network and storage drivers were stopped,
reads every network and the pool as undefined: the foreign-network guard
passes, a definition drops the identity libvirt holds, and a pool the host
carries is defined again. It also misses the bridge of every network set to
autostart, which appears only once its driver runs, so an external attachment
to that bridge refuses. Which observation each decision reads is invisible to
lint and to a syntax check, so the order is checked here.
"""

from __future__ import annotations

import pathlib
import re

import pytest
import yaml
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.tests.unit import role_tasks

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "substrate_libvirt_host"

OBSERVATION = re.compile(r"\b(substrate_libvirt_host_\w+)\.observation\b")


def flattened(tasks):
    return [task for task in role_tasks.flatten(tasks) if "block" not in task]


def apply_tasks():
    parsed = yaml.safe_load((ROLE / "tasks" / "apply.yml").read_text()) or []
    return list(flattened(parsed))


def argv_of(task):
    command = task.get("ansible.builtin.command")
    if not isinstance(command, dict):
        return []
    return [str(value) for value in command.get("argv") or []]


def conditions_of(task):
    return [str(condition).strip() for condition in (task.get("ansible.builtin.assert") or {}).get("that") or []]


def index_of(tasks, predicate, what):
    found = [index for index, task in enumerate(tasks) if predicate(task)]
    assert len(found) == 1, "expected one task that %s, found %d" % (what, len(found))
    return found[0]


def observations(text):
    return set(OBSERVATION.findall(str(text)))


def observed_at(tasks, read, decision):
    """The index of the one inspection the decision reads."""
    assert len(read) == 1, "%s reads %s" % (decision, sorted(read))
    name = next(iter(read))
    return index_of(
        tasks,
        lambda task: task.get("register") == name and "bootwright.core.libvirt_host_inspect" in task,
        "registers the observation " + name,
    )


def drivers_run(tasks):
    """The index after which every driver daemon runs and the uri answers."""
    enable = index_of(tasks, lambda task: argv_of(task)[:3] == ["/usr/bin/systemctl", "enable", "--now"], "enables the drivers")
    connection = index_of(tasks, lambda task: argv_of(task)[-1:] == ["version"], "proves the connection answers")
    assert enable < connection
    return connection


def test_every_network_and_pool_decision_reads_an_observation_taken_once_the_drivers_run():
    tasks = apply_tasks()
    running = drivers_run(tasks)
    guard = index_of(tasks, lambda task: "item.state | length == 0 or item.owned" in conditions_of(task), "refuses a foreign network")
    bridge = index_of(tasks, lambda task: conditions_of(task) == ["item.bridge"], "proves an external bridge")
    publish = index_of(tasks, lambda task: (task.get("ansible.builtin.template") or {}).get("src") == "network.xml.j2", "renders a network")
    pool = index_of(tasks, lambda task: "pool-define-as" in argv_of(task), "defines the pool")
    define = index_of(tasks, lambda task: "net-define" in argv_of(task), "defines a network")
    stop = index_of(tasks, lambda task: "net-destroy" in argv_of(task), "stops a network")
    defaults = yaml.safe_load((ROLE / "defaults" / "main.yml").read_text())

    decisions = {
        "the foreign-network guard": (guard, observations(tasks[guard].get("loop"))),
        "the external bridge proof": (bridge, observations(tasks[bridge].get("loop"))),
        "each managed network's identity": (publish, observations(defaults["substrate_libvirt_host_network_uuids"])),
        "which managed networks to define": (define, observations(defaults["substrate_libvirt_host_carried"])),
        "which managed networks to restart": (stop, observations(defaults["substrate_libvirt_host_restarted"])),
        "whether to define the pool": (pool, observations(tasks[pool].get("when"))),
    }
    for decision, (index, read) in decisions.items():
        observed = observed_at(tasks, read, decision)
        assert running < observed < index, "%s reads an observation taken before the drivers ran" % decision


# A driver that still does not answer once it runs proves neither presence nor
# absence, so each refusal reads the same observation and comes before the
# first task that defines, starts or autostarts anything through the uri.
def test_the_apply_refuses_what_a_running_driver_did_not_answer_for_before_defining_anything():
    tasks = apply_tasks()
    running = drivers_run(tasks)
    network = index_of(tasks, lambda task: conditions_of(task) == ["item.answered"], "refuses an unanswered network")
    pool = index_of(
        tasks,
        lambda task: any(condition.endswith(".observation.poolAnswered") for condition in conditions_of(task)),
        "refuses an unanswered pool",
    )
    effect = next(
        index for index, task in enumerate(tasks)
        if argv_of(task)[:1] == ["/usr/bin/virsh"] and argv_of(task)[-1:] != ["version"]
    )
    assert tasks[network].get("when") == "item.managed"
    network_observed = observed_at(tasks, observations(tasks[network].get("loop")), "the network refusal")
    pool_observed = observed_at(tasks, observations(conditions_of(tasks[pool])), "the pool refusal")
    assert running < network_observed == pool_observed < min(network, pool)
    assert max(network, pool) < effect


# A network that runs another definition than the frozen one is stopped and
# started again to run the one defined for it, which cuts off every domain on
# it. Both refusals over it read the observation taken once the drivers run and
# come before the first task that defines, stops, starts or writes anything;
# the stop follows the definition it makes the network run and precedes the
# start, and the proof is observed after that start.
def test_a_drifted_network_is_refused_before_any_effect_or_restarted_between_its_definition_and_its_proof():
    tasks = apply_tasks()
    running = drivers_run(tasks)
    refusals = [
        index for index, task in enumerate(tasks)
        if task.get("ansible.builtin.include_tasks") == "refuse.yml" and "substrate_libvirt_host_restarted" in str(task.get("loop"))
    ]
    assert len(refusals) == 1
    observed = index_of(
        tasks, lambda task: task.get("register") == "substrate_libvirt_host_running", "observes once the drivers run",
    )
    effect = next(
        index for index, task in enumerate(tasks)
        if index > observed and (
            "ansible.builtin.file" in task or "ansible.builtin.template" in task
            or (argv_of(task)[:1] == ["/usr/bin/virsh"] and argv_of(task)[-1:] != ["version"]))
    )
    assert running < observed < min(refusals) and max(refusals) < effect
    define = index_of(tasks, lambda task: "net-define" in argv_of(task), "defines a network")
    stop = index_of(tasks, lambda task: "net-destroy" in argv_of(task), "stops a network")
    start = index_of(tasks, lambda task: "net-start" in argv_of(task), "starts a network")
    proof = index_of(
        tasks, lambda task: task.get("register") == "substrate_libvirt_host_after", "observes what the apply proves",
    )
    assert define < stop < start < proof


# libvirt checks a collision only partly and only once a network starts, so
# both collision refusals read the observation taken once the drivers run and
# come before the first task that defines, starts or writes anything.
def test_a_managed_network_that_collides_with_the_host_is_refused_before_any_definition():
    tasks = apply_tasks()
    running = drivers_run(tasks)
    answered = index_of(
        tasks, lambda task: conditions_of(task) == ["substrate_libvirt_host_running.observation.collisionsAnswered"],
        "refuses collisions the host did not answer for",
    )
    collided = index_of(
        tasks, lambda task: conditions_of(task) == ["substrate_libvirt_host_running.observation.collisions | length == 0"],
        "refuses a collision",
    )
    observed = index_of(
        tasks, lambda task: task.get("register") == "substrate_libvirt_host_running", "observes once the drivers run",
    )
    effect = next(
        index for index, task in enumerate(tasks)
        if index > observed and (
            "ansible.builtin.file" in task or "ansible.builtin.template" in task
            or (argv_of(task)[:1] == ["/usr/bin/virsh"] and argv_of(task)[-1:] != ["version"]))
    )
    warned = index_of(
        tasks, lambda task: "ansible.builtin.debug" in task and "shadows" in str(task.get("loop")),
        "writes a broader route a managed network takes over to the attempt output",
    )
    assert "when" not in tasks[warned] or "shadows" not in str(tasks[warned]["when"])
    assert running < observed < answered < collided < warned < effect


# A broader route a managed network takes over is admitted and reported as a
# warning of the run: the completion hands the shadows the host carried before
# any network was defined.
def test_shadowed_routes_reach_the_completion_as_warnings():
    tasks = apply_tasks()
    completed = index_of(
        tasks,
        lambda task: (task.get("bootwright.core.substrate_host_protocol") or {}).get("phase") == "completed",
        "publishes its completion",
    )
    arguments = tasks[completed]["bootwright.core.substrate_host_protocol"]
    assert arguments["shadows"] == "{{ substrate_libvirt_host_running.observation.shadows }}"


VLAN_REFUSAL = "bootwright.core.libvirt_vlan_refusal"
ROUTING = "bootwright.core.libvirt_routing"
CONNECTIONS = "bootwright.core.libvirt_nm_connections"


def destroy_tasks():
    parsed = yaml.safe_load((ROLE / "tasks" / "destroy.yml").read_text()) or []
    return list(flattened(parsed))


def module_at(tasks, module):
    return index_of(tasks, lambda task: module in task, "runs " + module)


def connections_at(tasks, state):
    """The one task that runs the connections module in that state; present is the module's default."""
    return index_of(tasks, lambda task: CONNECTIONS in task and (task[CONNECTIONS].get("state") or "present") == state,
                    "runs %s in state %s" % (CONNECTIONS, state))


def asserting(tasks, text, loop=""):
    return index_of(tasks, lambda task: any(text in condition for condition in conditions_of(task)) and loop in str(task.get("loop", "")),
                    "asserts " + text)


def outcome_of(tasks):
    completed = index_of(
        tasks, lambda task: (task.get("bootwright.core.substrate_host_protocol") or {}).get("phase") == "completed", "publishes its completion")
    return tasks[completed]["bootwright.core.substrate_host_protocol"]["outcome"]


# Every refusal over a trunk or leg reads the observation taken once the
# drivers run and comes before the VLAN refusal unit, the first host effect;
# the trunks and legs come up after it and before any libvirt network.
def test_every_trunk_and_leg_refusal_comes_before_the_first_host_effect():
    tasks = apply_tasks()
    observed = index_of(tasks, lambda task: task.get("register") == "substrate_libvirt_host_running", "observes once the drivers run")
    refusals = [
        asserting(tasks, "substrate_libvirt_host_running.observation.connectionRefusals | length == 0"),
        index_of(tasks, lambda task: task.get("ansible.builtin.include_tasks") == "refuse.yml"
                         and "observation.trunks" in str(task.get("loop")), "refuses an in-use trunk"),
    ]
    for index in refusals[1:]:
        assert "drifted" in str(tasks[index].get("loop"))
    vlan, connections = module_at(tasks, VLAN_REFUSAL), connections_at(tasks, "present")
    pruned = connections_at(tasks, "pruned")
    network = index_of(tasks, lambda task: (task.get("ansible.builtin.template") or {}).get("src") == "network.xml.j2", "renders a network")
    assert observed < min(refusals) and max(refusals) < pruned < vlan < connections < network
    assert tasks[connections][CONNECTIONS] == {"request": "{{ bootwright_substrate_host_request }}"} and "when" not in tasks[connections]
    assert "substrate_libvirt_host_connections is changed" in outcome_of(tasks)


# A removal refuses an unanswered or foreign connection and a trunk a domain
# still runs on before its first effect, then takes the trunks and legs before
# any libvirt network; legs before trunks is the module's own order.
def test_trunks_and_legs_are_removed_before_the_libvirt_networks():
    tasks = destroy_tasks()
    refusals = [asserting(tasks, "observation.connections | rejectattr('answered')"),
                index_of(tasks, lambda task: task.get("ansible.builtin.include_tasks") == "refuse.yml"
                         and "observation.trunks" in str(task.get("loop")), "refuses an in-use trunk")]
    assert "selectattr(\"present\")" in str(tasks[refusals[1]].get("loop"))
    connections = module_at(tasks, CONNECTIONS)
    first_effect = min(index for index, task in enumerate(tasks)
                       if CONNECTIONS in task or (argv_of(task)[:1] == ["/usr/bin/virsh"] and argv_of(task)[-1:] != ["version"]))
    network = index_of(tasks, lambda task: "net-destroy" in argv_of(task), "destroys a network")
    assert max(refusals) < first_effect == connections < network
    assert tasks[connections][CONNECTIONS]["state"] == "absent"
    assert "substrate_libvirt_host_connections is changed" in outcome_of(tasks)


# Clause 11 of D255: the VLAN refusal unit, the routing table, the trunks, the
# legs, then the libvirt networks, so no leg ever comes up without the table
# that isolates it. Every refusal over a trunk, a leg or the table reads the
# observation taken once the drivers run and comes before the first of them.
def test_the_routing_table_loads_before_any_leg_comes_up():
    tasks = apply_tasks()
    observed = index_of(tasks, lambda task: task.get("register") == "substrate_libvirt_host_running", "observes once the drivers run")
    refusals = [
        asserting(tasks, "substrate_libvirt_host_running.observation.connectionRefusals | length == 0"),
        asserting(tasks, "substrate_libvirt_host_running.observation.routingRefusals | length == 0"),
        index_of(tasks, lambda task: task.get("ansible.builtin.include_tasks") == "refuse.yml"
                         and "observation.trunks" in str(task.get("loop")), "refuses an in-use trunk"),
    ]
    for index in refusals[2:]:
        assert "drifted" in str(tasks[index].get("loop"))
    vlan, routing = (module_at(tasks, module) for module in (VLAN_REFUSAL, ROUTING))
    connections = connections_at(tasks, "present")
    network = index_of(tasks, lambda task: (task.get("ansible.builtin.template") or {}).get("src") == "network.xml.j2", "renders a network")
    assert observed < min(refusals) and max(refusals) < vlan < routing < connections < network
    for index, module in ((routing, ROUTING), (connections, CONNECTIONS)):
        assert tasks[index][module] == {"request": "{{ bootwright_substrate_host_request }}"} and "when" not in tasks[index]
    outcome = outcome_of(tasks)
    assert "substrate_libvirt_host_routing is changed" in outcome and "substrate_libvirt_host_connections is changed" in outcome


# An owned trunk or leg the request no longer freezes, such as a dropped
# Network's leg, is removed before the routing table is rewritten, first of
# the host network effects, so it never outlives the table that isolated it.
def test_owned_connections_no_longer_frozen_go_before_the_routing_table_is_rewritten():
    tasks = apply_tasks()
    pruned = connections_at(tasks, "pruned")
    first_effect = min(index for index, task in enumerate(tasks)
                       if any(module in task for module in (CONNECTIONS, ROUTING, VLAN_REFUSAL, "bootwright.core.libvirt_firewall_ready")))
    assert pruned == first_effect < module_at(tasks, ROUTING) < connections_at(tasks, "present")
    assert tasks[pruned][CONNECTIONS] == {"request": "{{ bootwright_substrate_host_request }}", "state": "pruned"} and "when" not in tasks[pruned]
    assert "substrate_libvirt_host_pruned is changed" in outcome_of(tasks)
    destroy = destroy_tasks()
    assert asserting(destroy, "substrate_libvirt_host_before.observation.connectionsAnswered") < connections_at(destroy, "absent")


# The removal refuses an unanswered or foreign connection, a foreign table and
# a trunk a domain still runs on before its first effect; the legs and trunks
# go before the libvirt networks, and the routing table only after them and
# the firewall barrier, just before the VLAN refusal unit, so isolation is
# never absent while a leg exists. Legs before trunks is the module's own
# order.
def test_legs_are_removed_before_the_trunk_and_the_table_last():
    tasks = destroy_tasks()
    refusals = [
        asserting(tasks, "observation.connections | rejectattr('answered')"),
        asserting(tasks, "observation.routingRefusals | length == 0"),
        index_of(tasks, lambda task: task.get("ansible.builtin.include_tasks") == "refuse.yml"
                         and "observation.trunks" in str(task.get("loop")), "refuses an in-use trunk"),
    ]
    assert "selectattr(\"present\")" in str(tasks[refusals[2]].get("loop"))
    connections, routing, vlan = (module_at(tasks, module) for module in (CONNECTIONS, ROUTING, VLAN_REFUSAL))
    first_effect = min(index for index, task in enumerate(tasks)
                       if CONNECTIONS in task or (argv_of(task)[:1] == ["/usr/bin/virsh"] and argv_of(task)[-1:] != ["version"]))
    network = index_of(tasks, lambda task: "net-destroy" in argv_of(task), "destroys a network")
    pool = index_of(tasks, lambda task: "pool-destroy" in argv_of(task), "destroys the pool")
    barrier = module_at(tasks, "bootwright.core.libvirt_firewall_ready")
    proof = index_of(tasks, lambda task: task.get("register") == "substrate_libvirt_host_after", "proves absence")
    assert max(refusals) < first_effect == connections < network < pool < barrier < routing < vlan < proof
    for index, module in ((connections, CONNECTIONS), (routing, ROUTING)):
        assert tasks[index][module]["state"] == "absent"
    outcome = outcome_of(tasks)
    assert "substrate_libvirt_host_routing is changed" in outcome and "substrate_libvirt_host_connections is changed" in outcome


def test_carrier_policy_is_guarded_before_any_provider_effect():
    for tasks in (apply_tasks(), destroy_tasks()):
        guard = asserting(tasks, "observation.carrierPolicy.answered")
        first = min(index for index, task in enumerate(tasks)
                    if "ansible.builtin.command" in task or CONNECTIONS in task or ROUTING in task)
        assert guard < first


def test_bridge_netfilter_refusal_is_apply_only_and_precedes_the_first_effect():
    apply, destroy = apply_tasks(), destroy_tasks()
    check = asserting(apply, "substrate_libvirt_host_before.observation.routingApplyRefusals | length == 0")
    observed = index_of(apply, lambda task: task.get("register") == "substrate_libvirt_host_before", "observes before effects")
    installed = index_of(apply, lambda task: task.get("register") == "substrate_libvirt_host_packages", "installs the closure")
    assert observed < check < installed
    assert apply[observed]["bootwright.core.libvirt_host_inspect"]["check_routing_apply"] is True
    assert not any(task.get("bootwright.core.libvirt_host_inspect", {}).get("check_routing_apply") for task in destroy)
    assert "routingApplyRefusals" not in str(destroy)

@pytest.mark.parametrize(("material", "presence"), [
    ({}, True), ({"quiescence": "true"}, False), ({"removalObservation": "true"}, False),
])
def test_only_presence_observation_renders_the_routing_reference(material, presence):
    tasks = flattened(yaml.safe_load((ROLE / "tasks" / "observe.yml").read_text()))
    module = "bootwright.core.libvirt_host_inspect"
    index = index_of(tasks, lambda task: module in task, "observes the host")
    templar = Templar(loader=role_tasks.LOADER, variables={"bootwright_substrate_host_material": material})
    assert templar.template(trust_as_template(tasks[index][module]["routing_presence"])) is presence
    assert all(task[module]["routing_presence"] is False for task in destroy_tasks() if module in task)
