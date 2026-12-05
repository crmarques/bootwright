"""A controller restart is sent once, chosen from what the Manager advertises and proved by observation.

The scripted controller below answers every request from a fixed table and
advances a fake clock by one second a request, so the windows the client waits
within are exercised without waiting.
"""

from __future__ import annotations

import base64
import http.client
import io
import json
import urllib.error

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_manager
from ansible_collections.bootwright.core.plugins.modules import redfish_boot

HOST = "https://bmc.test"
SYSTEM = HOST + "/redfish/v1/Systems/1"
MANAGER = HOST + "/redfish/v1/Managers/1"
RESET = MANAGER + "/Actions/Manager.Reset"
INFO = MANAGER + "/ResetActionInfo"
UUID = "11111111-2222-3333-4444-555555555555"
SUCCESS = {"error": {"code": "Base.1.0.GeneralError", "@Message.ExtendedInfo": [{"MessageId": "Base.1.0.Success"}]}}
FAILED = {"error": {"@Message.ExtendedInfo": [{"MessageId": "Base.1.0.Success"}, {"MessageId": "Base.1.0.InsufficientPrivilege"}]}}


class Reply:
    def __init__(self, body=None, status=200):
        self.status, self.stream, self.headers = status, io.BytesIO(json.dumps(body or {}).encode()), http.client.HTTPMessage()

    def read(self, amount=-1):
        return self.stream.read(amount)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def answer(status, body=None):
    """A reply built afresh at every request, so a scripted answer may repeat."""
    def build():
        if 200 <= status < 300:
            return Reply(body, status)
        return urllib.error.HTTPError(HOST, status, "no", http.client.HTTPMessage(), io.BytesIO(json.dumps(body or {}).encode()))
    return build


def lost(failure):
    def build():
        return failure
    return build


DOWN = lost(urllib.error.URLError(ConnectionRefusedError(111, "Connection refused")))


def system(power="On", uuid=UUID, managers=({"@odata.id": "/redfish/v1/Managers/1"},)):
    return {"PowerState": power, "UUID": uuid, "SerialNumber": "SN1", "Links": {"ManagedBy": list(managers)}}


def manager(allowed=("GracefulRestart", "ForceRestart"), servers=({"@odata.id": "/redfish/v1/Systems/1"},), action=True, info=False):
    reset = {"target": "/redfish/v1/Managers/1/Actions/Manager.Reset"}
    if info:
        reset["@Redfish.ActionInfo"] = "/redfish/v1/Managers/1/ResetActionInfo"
    elif allowed is not None:
        reset["ResetType@Redfish.AllowableValues"] = list(allowed)
    body = {"Links": {}, "Actions": {"#Manager.Reset": reset} if action else {}}
    if servers is not None:
        body["Links"]["ManagerForServers"] = list(servers)
    return body


class Bmc:
    """Answers GETs by URL from a script that repeats its last entry, and the one POST as told."""

    def __init__(self, post=None, system_script=None, manager_script=None, **parts):
        self.requests, self.now = [], 0
        self.post = answer(200) if post is None else post
        self.scripts = {
            SYSTEM: list(system_script or [answer(200, system())]),
            MANAGER: list(manager_script or [answer(200, manager(**parts)), DOWN, DOWN, answer(200, manager(**parts))]),
            INFO: [answer(200, {"Parameters": [{"Name": "ResetType", "AllowableValues": ["ForceRestart"]}]})],
        }
        self.manager_reads = 0

    def opener(self, verify=True, ca_data=""):
        return self

    def open(self, request, timeout=None):
        self.now += 1
        url, method = request.full_url, request.get_method()
        self.requests.append((method, url, timeout))
        if method == "POST":
            reply = self.post
        else:
            script = self.scripts[url]
            reply = script.pop(0) if len(script) > 1 else script[0]
        reply = reply()
        if isinstance(reply, BaseException):
            raise reply
        return reply

    def posts(self):
        return [row for row in self.requests if row[0] == "POST"]

    def asked(self, url):
        return [row for row in self.requests if row[1] == url]


def client(monkeypatch, bmc):
    monkeypatch.setattr(redfish_control, "_opener", bmc.opener)
    value = redfish_control.Client(SYSTEM, "operator", "p4ssw0rd")
    value.clock = lambda: bmc.now
    value.sleep = lambda seconds: setattr(bmc, "now", bmc.now + seconds)
    return value


def restart(monkeypatch, bmc, **pins):
    return redfish_manager.restart(client(monkeypatch, bmc), **pins)


def test_a_restart_is_sent_once_and_proved_by_the_controller_stopping_and_returning(monkeypatch):
    bmc = Bmc()
    driven = client(monkeypatch, bmc)
    assert redfish_manager.restart(driven) is True
    assert bmc.posts() == [("POST", RESET, redfish_control.REQUEST_TIMEOUT)]
    assert driven.last_power == "On"


def test_the_graceful_restart_is_preferred_and_the_forced_one_is_the_only_fallback(monkeypatch):
    sent = []
    for allowed in (("ForceRestart", "GracefulRestart"), ("ForceRestart", "On")):
        bmc = Bmc(allowed=allowed)
        original = bmc.open

        def record(request, timeout=None, original=original):
            if request.get_method() == "POST":
                sent.append(json.loads(request.data))
            return original(request, timeout)
        bmc.open = record
        restart(monkeypatch, bmc)
    assert sent == [{"ResetType": "GracefulRestart"}, {"ResetType": "ForceRestart"}]


@pytest.mark.parametrize("allowed,named", [(["On", "ForceOff"], "On, ForceOff"), ([], "no reset types"), (None, "no reset types")])
def test_a_manager_advertising_neither_restart_is_refused_naming_what_it_advertises(monkeypatch, allowed, named):
    bmc = Bmc(allowed=allowed)
    with pytest.raises(redfish_control.ControllerError, match=named):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_without_the_reset_action_is_refused(monkeypatch):
    bmc = Bmc(action=False)
    with pytest.raises(redfish_control.ControllerError, match="advertises no #Manager.Reset"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_the_reset_types_come_from_the_action_info_when_the_action_lists_none(monkeypatch):
    bmc = Bmc(info=True)
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.asked(INFO)) == 1 and len(bmc.posts()) == 1


def test_an_action_info_without_a_restart_type_is_refused(monkeypatch):
    bmc = Bmc(info=True)
    bmc.scripts[INFO] = [answer(200, {"Parameters": [{"Name": "ResetType", "AllowableValues": ["On"]}]})]
    with pytest.raises(redfish_control.ControllerError, match="advertises On, not GracefulRestart or ForceRestart"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_an_error_shaped_answer_whose_messages_all_report_success_is_accepted(monkeypatch):
    assert restart(monkeypatch, Bmc(post=answer(200, SUCCESS))) is True


@pytest.mark.parametrize("status", [202, 204])
def test_a_task_or_empty_answer_is_accepted(monkeypatch, status):
    assert restart(monkeypatch, Bmc(post=answer(status))) is True


@pytest.mark.parametrize("body,named", [
    (FAILED, "InsufficientPrivilege"), ({"error": {}}, "HTTP 200"), ({"error": "no"}, "HTTP 200"),
    ({"error": {"@Message.ExtendedInfo": [{"MessageId": "Base.1.0.Success.Extra"}]}}, "Success.Extra"),
])
def test_an_error_answer_with_a_message_that_is_not_success_is_a_refusal(monkeypatch, body, named):
    bmc = Bmc(post=answer(200, body))
    with pytest.raises(redfish_control.ControllerError, match=named):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == 1


@pytest.mark.parametrize("status", [401, 403])
def test_a_privilege_answer_ends_the_restart_at_once(monkeypatch, status):
    bmc = Bmc(post=answer(status))
    with pytest.raises(redfish_control.ControllerError, match="HTTP %d" % status) as refused:
        restart(monkeypatch, bmc)
    assert refused.value.cause == "privilege" and len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == 1


@pytest.mark.parametrize("status", [400, 404, 409, 500, 503])
def test_any_other_status_is_a_refusal_that_is_never_sent_again(monkeypatch, status):
    bmc = Bmc(post=answer(status, {"error": {"@Message.ExtendedInfo": [{"MessageId": "Base.1.0.GeneralError"}]}}))
    with pytest.raises(redfish_control.ControllerError, match="HTTP %d .*Base.1.0.GeneralError" % status):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == 1


def test_a_refusal_carries_neither_the_credential_nor_the_body(monkeypatch):
    bmc = Bmc(post=answer(500, {"error": {"message": "p4ssw0rd leaked"}}))
    with pytest.raises(redfish_control.ControllerError) as refused:
        restart(monkeypatch, bmc)
    assert "p4ssw0rd" not in str(refused.value)


def test_a_manager_shared_by_several_systems_is_refused(monkeypatch):
    servers = [{"@odata.id": "/redfish/v1/Systems/1"}, {"@odata.id": "/redfish/v1/Systems/2"}]
    bmc = Bmc(servers=servers)
    with pytest.raises(redfish_control.ControllerError, match="also manages 1 other systems"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_that_lists_another_system_alone_is_refused(monkeypatch):
    bmc = Bmc(servers=[{"@odata.id": "/redfish/v1/Systems/2"}])
    with pytest.raises(redfish_control.ControllerError, match="does not list this system"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_that_lists_no_servers_is_not_shared_by_what_it_lists(monkeypatch):
    assert restart(monkeypatch, Bmc(servers=None)) is True


@pytest.mark.parametrize("managers,named", [
    ((), "names 0 managers"),
    (({"@odata.id": "/redfish/v1/Managers/1"}, {"@odata.id": "/redfish/v1/Managers/2"}), "names 2 managers"),
])
def test_a_system_that_does_not_name_exactly_one_manager_is_refused(monkeypatch, managers, named):
    bmc = Bmc(system_script=[answer(200, system(managers=managers))])
    with pytest.raises(redfish_control.ControllerError, match=named):
        restart(monkeypatch, bmc)
    assert bmc.posts() == [] and bmc.asked(MANAGER) == []


def test_a_system_without_a_managed_by_link_is_refused(monkeypatch):
    body = system()
    del body["Links"]["ManagedBy"]
    bmc = Bmc(system_script=[answer(200, body)])
    with pytest.raises(redfish_control.ControllerError, match="names 0 managers"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_on_another_host_is_never_requested(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system(managers=[{"@odata.id": "https://other.test/redfish/v1/Managers/1"}]))])
    with pytest.raises(redfish_control.ControllerError, match="refused https://other.test:443"):
        restart(monkeypatch, bmc)
    assert [row for row in bmc.requests if "other.test" in row[1]] == [] and bmc.posts() == []


def test_a_same_authority_absolute_manager_reference_is_followed(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system(managers=[{"@odata.id": MANAGER}]))])
    assert restart(monkeypatch, bmc) is True


def test_a_controller_that_never_stops_answering_fails_without_a_second_request(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="accepted the request but was not seen to stop answering within 120 s"
                                                              ".*outcome is unknown and the request is not sent again"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1
    assert bmc.now <= redfish_control.RESTART_DOWN_WINDOW + 8 * redfish_control.REQUEST_TIMEOUT


def test_a_controller_that_never_answers_the_request_and_never_stops_fails_without_a_second_request(monkeypatch):
    bmc = Bmc(post=DOWN, manager_script=[answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="gave no answer to it but was not seen"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_request_the_controller_dropped_is_proved_by_the_restart_it_was_seen_to_make(monkeypatch):
    bmc = Bmc(post=lost(http.client.RemoteDisconnected("closed")))
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


def test_a_controller_answering_with_a_server_error_has_stopped_answering(monkeypatch):
    script = [answer(200, manager()), answer(503), answer(200, manager())]
    assert restart(monkeypatch, Bmc(manager_script=script)) is True


def test_a_controller_that_never_returns_fails_naming_the_window(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager()), DOWN])
    with pytest.raises(redfish_control.ControllerError, match="did not answer again, nor the system, within 600 s"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1
    assert bmc.now <= redfish_control.RESTART_DOWN_WINDOW + redfish_control.RESTART_UP_WINDOW + 8 * redfish_control.REQUEST_TIMEOUT


def test_a_manager_that_returns_before_its_system_is_waited_for(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(503), answer(200, system())])
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


def test_every_probe_is_cut_to_the_short_timeout_and_what_its_window_has_left(monkeypatch):
    bmc = Bmc()
    restart(monkeypatch, bmc)
    probes = [row[2] for row in bmc.asked(MANAGER)[2:]]
    assert probes and all(0 < timeout <= redfish_control.RESTART_PROBE_TIMEOUT for timeout in probes)


def test_a_system_that_returns_with_another_uuid_is_refused(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, system(uuid="other"))])
    with pytest.raises(redfish_control.ControllerError, match="another UUID"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_host_whose_power_changed_is_a_failure(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, system("Off"))])
    with pytest.raises(redfish_control.ControllerError, match="power changed from On to Off"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_system_that_reports_no_power_is_refused_before_any_request_is_sent(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system(power="Unknown"))])
    with pytest.raises(redfish_control.ControllerError, match="no power state"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def encoded(value):
    return base64.b64encode(value.encode()).decode()


def test_a_system_that_returns_as_another_identity_than_the_recorded_one_is_refused(monkeypatch):
    with pytest.raises(redfish_control.ControllerError, match="another identity than the one recorded"):
        restart(monkeypatch, Bmc(), uuid_pin=encoded("someone-else"))


def test_a_system_that_returns_as_the_recorded_identity_is_accepted(monkeypatch):
    assert restart(monkeypatch, Bmc(), uuid_pin=encoded(UUID), serial_pin=encoded("SN1")) is True


def test_the_physical_target_proof_is_made_before_the_reset_and_again_after_the_return(monkeypatch):
    bmc = Bmc()
    driven = client(monkeypatch, bmc)
    seen = []
    driven.write_proof = (["02:00:00:00:00:01"], "", "", False)
    driven.prove_write = lambda *arguments, **keywords: seen.append(len(bmc.posts()))
    assert redfish_manager.restart(driven) is True
    assert seen == [0, 1]


def test_the_module_operation_reports_a_change_the_power_held_and_no_media(monkeypatch):
    driven = client(monkeypatch, Bmc())
    assert redfish_boot.drive(driven, "restart-controller", 60) == (True, "On", "")


def test_the_module_operation_is_one_it_drives():
    assert "restart-controller" in redfish_boot.DRIVES
