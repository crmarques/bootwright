"""An operator's controller restart reaches only the arm that has the entry point, with exactly its arguments.

ansible-core validates a role's argument spec when the entry point is included,
so a port dictionary missing a key the arm requires, or carrying one it does not
declare, fails every restart before any request. The arm's port is the one
machine_port_access derives from the frozen machine port, as tasks/bmc_restart.yml
passes it, and is checked against the arm's own controller_restart spec. Every
other arm has no such entry point and is refused by the dispatcher.
"""

from __future__ import annotations

import pathlib

import yaml
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.plugins.filter.machine_port_access import machine_port_access
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLES = pathlib.Path(__file__).resolve().parents[2] / "roles"
RESTART = ROLES / "machine_power" / "tasks" / "bmc_restart.yml"
MATERIAL = {"bmc-user": "/run/user", "bmc-password": "/run/password", "bmc-ca": "/run/ca"}
REDFISH = {"endpoint": "https://bmc.example.test", "verify": True, "verification": "full",
           "userVariable": "bmc-user", "passwordVariable": "bmc-password", "caVariable": "bmc-ca"}


def tasks():
    return [task for task in LOADER.load_from_file(str(RESTART), trusted_as_template=True) if isinstance(task, dict)]


def test_the_baremetal_arm_receives_every_argument_its_controller_restart_requires_and_no_other():
    found = [task for task in tasks() if (task.get("ansible.builtin.include_role") or {}).get("tasks_from") == "controller_restart"]
    assert len(found) == 1
    template = found[0]["vars"]["bootwright_machine_port"]
    access = machine_port_access(REDFISH, MATERIAL)
    port = Templar(loader=LOADER, variables={"machine_power_access": access}).template(trust_as_template(template))
    spec = yaml.safe_load((ROLES / "substrate_baremetal_machine" / "meta" / "argument_specs.yml").read_text())
    declared = spec["argument_specs"]["controller_restart"]["options"]["bootwright_machine_port"]["options"]
    assert {name for name, option in declared.items() if option.get("required")} <= set(port)
    assert set(port) <= set(declared)


def test_only_the_physical_arm_is_listed_and_the_dispatcher_refuses_the_rest_by_name():
    defaults = yaml.safe_load((ROLES / "substrate_machine" / "defaults" / "main.yml").read_text())
    assert defaults["substrate_machine_controller_restart_arms"] == ["baremetal"]
    entry = yaml.safe_load((ROLES / "substrate_machine" / "tasks" / "controller_restart.yml").read_text())
    assert entry[0]["ansible.builtin.fail"]["msg"].count("controller_restart")
    assert entry[0]["when"] == "bootwright_machine_arm not in substrate_machine_controller_restart_arms"
    assert entry[1]["vars"]["substrate_machine_entry"] == "controller_restart"


def test_the_restart_is_refused_before_any_write_while_a_powered_on_host_may_read_media():
    order = [task.get("name") for task in tasks()]
    refusal = order.index("Refuse a restart while the powered-on host may be reading virtual media")
    assert refusal < order.index("Restart the management controller")
    assert all(task.get("no_log") is True for task in tasks() if "bootwright.core.machine_power_protocol" in task)


def refuses(read, before=None):
    refusal = next(task for task in tasks() if task.get("name") == "Refuse a restart while the powered-on host may be reading virtual media")
    variables = {"machine_power_media_before": read, "machine_power_before": before or {"power": "Off"},
                 "bootwright_machine_power_request": {"identity": {"object": "metal"}}}
    rendering = Templar(loader=LOADER, variables=variables)
    publish, stop = refusal["block"]
    assert publish["bootwright.core.machine_power_protocol"] == {"phase": "refused", "reason": "controller-media-held"}
    assert stop["ansible.builtin.fail"] == {}
    assert publish["no_log"] is True and stop["no_log"] is True
    return all(rendering.evaluate_conditional(item) for item in refusal["when"])


def test_the_media_refusal_decides_on_the_power_the_same_read_reported():
    assert refuses({"power": "On", "media_state": "own"})
    assert refuses({"power": "On", "media_state": "foreign"})
    assert refuses({"power": "On", "media_state": "unknown"})
    assert refuses({"power": "On"})
    assert refuses({"power": "", "media_state": "none"}) is False
    assert refuses({"power": "On", "media_state": "none"}) is False
    assert refuses({"power": "Off", "media_state": "own"}) is False
    assert refuses({"power": "Off", "media_state": "unknown"}) is False


def test_an_earlier_power_read_that_said_off_does_not_excuse_a_host_that_is_on_now():
    assert refuses({"power": "On", "media_state": "own"}, before={"power": "Off"})
    assert refuses({"power": "Off", "media_state": "own"}, before={"power": "On"}) is False
