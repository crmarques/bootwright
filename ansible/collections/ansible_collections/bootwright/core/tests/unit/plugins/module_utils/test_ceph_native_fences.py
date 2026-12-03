"""The fence-settlement table names each Ceph fence's records and the one way a repeat settles an attempt without its completion."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_core, ceph_native
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_bootstrap_finalization as finalization
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_core as core_fixtures
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_owned_transitions as transitions
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_tunnel_native as fixtures

cluster_request = fixtures.cluster_request
native = fixtures.native
private = fixtures.private
core_request = core_fixtures.core_request
call_home = finalization.call_home
world = transitions.world

SETTINGS = ("ssh_identity_key", "ssh_identity_pub", "ssh_config", "ssh_user")


def test_every_row_names_one_settle_class_a_closed_reason_and_records_of_its_own():
    names = []
    for row, (attempt, complete, settle, reason) in ceph_native.FENCES.items():
        assert settle in ceph_native.SETTLES and reason in ceph_core.CLUSTER_REASONS
        assert (attempt == "") == (row == "license") and (complete == "") == (row in ("bootstrap", "license"))
        assert all(name.count("{}") == (row in ("enrollment", "service")) for name in (attempt, complete) if name)
        names += [name for name in (attempt, complete) if name]
    assert len(set(names)) == len(names)
    assert {row for row, value in ceph_native.FENCES.items() if value[2] == "reissue-idempotent"} == {"call_home_initialize"}
    assert ceph_native.fence("enrollment", "node-1") == ("enrollment-node-1-attempt.json", "enrollment-node-1-complete.json")
    assert ceph_native.fence("service", "rgw.objects") == ("service-rgw.objects-attempt.json", "service-rgw.objects-complete.json")


def table_names():
    return {name for row, value in ceph_native.FENCES.items() if "{}" not in value[0] for name in ceph_native.fence(row) if name}


def test_a_configuration_run_writes_only_the_tables_setting_records(native, private):  # pylint: disable=redefined-outer-name
    fixtures.configuration_fixture(native, private)
    native.tunnel_configure(fixtures.ssh_material(private))
    written = {name for name in native.markers.writes if name.startswith("tunnel-config-") and name != "tunnel-config-intent.json"}
    assert written and written <= table_names()
    assert {ceph_native.fence(name)[1] for name in SETTINGS} <= written


def test_a_bootstrap_writes_the_tables_attempt_record_before_its_command(native, private):  # pylint: disable=redefined-outer-name
    fixtures.prepared_bootstrap(native, private)
    native.markers.records["transport-ready.json"] = {"fixture": True}
    native.daemons = lambda: []
    native.prove_bootstrap_absence = lambda: None
    seen = []
    native.command = lambda argv, **unused: seen.append(native.markers.read(ceph_native.fence("bootstrap")[0]))
    native.tunnel_bootstrap(fixtures.ssh_material(private))
    assert seen and seen[0] is not None


SETTING_COMMANDS = {"ssh_identity_key": "set-priv-key", "ssh_identity_pub": "set-pub-key", "ssh_config": "set-ssh-config", "ssh_user": "set-user"}


@pytest.mark.parametrize("name", SETTINGS)
def test_an_observe_complete_setting_attempted_without_its_value_refuses_its_reason_and_is_never_repeated(native, private, name):
    unused, calls = fixtures.configuration_fixture(native, private)
    intent = native.configuration_intent()
    native.markers.records["tunnel-config-intent.json"] = intent
    native.markers.records[ceph_native.fence(name)[0]] = dict(intent, step=name)
    with pytest.raises(ceph_native.Refusal, match="^" + ceph_native.FENCES[name][3] + "$"):
        native.tunnel_configure(fixtures.ssh_material(private))
    assert not any(args[:2] == ("cephadm", SETTING_COMMANDS[name]) for args, unused in calls)
    assert native.markers.read(ceph_native.fence(name)[1]) is None


def test_the_reissue_idempotent_row_repeats_its_enable_while_its_result_is_missing(native, call_home):  # pylint: disable=redefined-outer-name
    state, effects = call_home
    intent = dict(native.configuration_intent(), step="call_home_initialize")
    native.markers.records[ceph_native.fence("call_home_initialize")[0]] = intent
    assert native.initialize_call_home(True) == (True, True)
    assert len(effects) == 1 and state["flag"] is True
    assert native.markers.writes == [ceph_native.fence("call_home_initialize")[1]]


@pytest.mark.parametrize("phase,row", [("enroll", "enrollment"), ("services", "service")])
def test_a_retry_after_proved_absent_row_repeats_its_document_once_a_read_proves_it_absent(world, phase, row):  # pylint: disable=redefined-outer-name
    native, hosts, services, effects = world
    getattr(native, phase)()
    keys = [host["name"] for host in native.request["hosts"]] if row == "enrollment" else list(services)
    attempts = {ceph_native.fence(row, key)[0]: native.markers.read(ceph_native.fence(row, key)[0]) for key in keys}
    assert all(attempts.values()) and len(effects) == 1
    assert all(native.markers.read(ceph_native.fence(row, key)[1]) is not None for key in keys)
    for key in keys:
        native.markers.records.pop(ceph_native.fence(row, key)[1])
    (hosts if row == "enrollment" else services).clear()
    assert getattr(native, phase)() == {"changed": True}
    assert len(effects) == 2 and effects[1] == effects[0]
    assert {name: native.markers.read(name) for name in attempts} == attempts
