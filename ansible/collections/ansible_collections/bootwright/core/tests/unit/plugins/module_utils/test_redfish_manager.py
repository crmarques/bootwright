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
import ssl
import urllib.error

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_manager
from ansible_collections.bootwright.core.plugins.modules import redfish_boot

HOST = "https://bmc.test"
SYSTEM = HOST + "/redfish/v1/Systems/1"
MANAGER = HOST + "/redfish/v1/Managers/1"
RESET = MANAGER + "/Actions/Manager.Reset"
INFO = MANAGER + "/ResetActionInfo"
ROOT = HOST + "/redfish/v1/"
SYSTEMS = HOST + "/redfish/v1/Systems"
MEDIA = SYSTEM + "/VirtualMedia"
DEVICE = MEDIA + "/CD"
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
TIMEOUT = lost(TimeoutError("timed out"))
UNVERIFIED = lost(urllib.error.URLError(ssl.SSLCertVerificationError(1, "certificate verify failed")))


def system(power="On", uuid=UUID, managers=({"@odata.id": "/redfish/v1/Managers/1"},), serial="SN1", media=False):
    body = {"UUID": uuid, "SerialNumber": serial, "Links": {"ManagedBy": list(managers)}}
    if power is not None:
        body["PowerState"] = power
    if media:
        body["VirtualMedia"] = {"@odata.id": "/redfish/v1/Systems/1/VirtualMedia"}
    if uuid is None:
        del body["UUID"]
    return body


def manager(allowed=("GracefulRestart", "ForceRestart"), servers=({"@odata.id": "/redfish/v1/Systems/1"},), action=True, info=False,
            target="/redfish/v1/Managers/1/Actions/Manager.Reset", reset_time=None):
    reset = {"target": target}
    if info:
        reset["@Redfish.ActionInfo"] = "/redfish/v1/Managers/1/ResetActionInfo"
    elif allowed is not None:
        reset["ResetType@Redfish.AllowableValues"] = list(allowed)
    body = {"Links": {}, "Actions": {"#Manager.Reset": reset} if action else {}}
    if servers is not None:
        body["Links"]["ManagerForServers"] = list(servers)
    if reset_time is not None:
        body["LastResetTime"] = reset_time
    return body


def encoded(value):
    return base64.b64encode(value.encode()).decode()


def sustained(count=6):
    """A controller that stays unreachable for enough probes to span the sustained-loss rule."""
    return [DOWN] * count


class Bmc:
    """Answers GETs by URL and the one POST as told.

    A script's first entry answers every read before the POST, or the entries of
    `before` do, in order; the POST drops that first entry, and the rest answer
    in order after it, the last one repeating. A URL without a script is not found.
    """

    def __init__(self, post=None, system_script=None, manager_script=None, before=None, systems=1, root=True, extra=None, **parts):
        self.requests, self.now, self.posted = [], 0, False
        self.post = answer(200) if post is None else post
        self.before = {url: list(entries) for url, entries in (before or {}).items()}
        self.scripts = {
            SYSTEM: list(system_script or [answer(200, system())]),
            MANAGER: list(manager_script or [answer(200, manager(**parts))] + sustained() + [answer(200, manager(**parts))]),
            INFO: [answer(200, {"Parameters": [{"Name": "ResetType", "AllowableValues": ["ForceRestart"]}]})],
            ROOT: [answer(200, {"Systems": {"@odata.id": "/redfish/v1/Systems"}}) if root else answer(404)],
            SYSTEMS: [answer(200, {"Members": [{"@odata.id": "/redfish/v1/Systems/%d" % number} for number in range(1, systems + 1)]})],
        }
        self.scripts.update(extra or {})

    def opener(self, verify=True, ca_data=""):
        return self

    def open(self, request, timeout=None):
        self.now += 1
        url, method = request.full_url, request.get_method()
        self.requests.append((method, url, timeout))
        if method == "POST":
            reply = self.post
            self.posted = True
            for script in self.scripts.values():
                if len(script) > 1:
                    script.pop(0)
        else:
            script = self.scripts.get(url, [answer(404)])
            if not self.posted and self.before.get(url):
                reply = self.before[url].pop(0)
            elif not self.posted:
                reply = script[0]
            else:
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


BEFORE_THE_RESET = 2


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
    assert len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == BEFORE_THE_RESET


@pytest.mark.parametrize("status", [401, 403])
def test_a_privilege_answer_ends_the_restart_at_once(monkeypatch, status):
    bmc = Bmc(post=answer(status))
    with pytest.raises(redfish_control.ControllerError, match="HTTP %d" % status) as refused:
        restart(monkeypatch, bmc)
    assert refused.value.cause == "privilege" and len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == BEFORE_THE_RESET


@pytest.mark.parametrize("status", [400, 404, 409, 500, 503])
def test_any_other_status_is_a_refusal_that_is_never_sent_again(monkeypatch, status):
    bmc = Bmc(post=answer(status, {"error": {"@Message.ExtendedInfo": [{"MessageId": "Base.1.0.GeneralError"}]}}))
    with pytest.raises(redfish_control.ControllerError, match="HTTP %d .*Base.1.0.GeneralError" % status):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1 and len(bmc.asked(MANAGER)) == BEFORE_THE_RESET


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
    with pytest.raises(redfish_control.ControllerError, match="accepted the request but was not seen to stop answering for 10 s within 120 s"
                                                              ".*outcome is unknown and the request is not sent again"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1
    assert bmc.now <= redfish_control.RESTART_DOWN_WINDOW + redfish_control.RESTART_DOWN_SPAN + 8 * redfish_control.REQUEST_TIMEOUT


def test_a_controller_that_never_answers_the_request_and_never_stops_fails_without_a_second_request(monkeypatch):
    bmc = Bmc(post=DOWN, manager_script=[answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="gave no answer to it but was not seen"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_request_the_controller_dropped_is_proved_by_the_restart_it_was_seen_to_make(monkeypatch):
    bmc = Bmc(post=lost(http.client.RemoteDisconnected("closed")))
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


@pytest.mark.parametrize("lapse", [[answer(503)], [TIMEOUT], [DOWN], [answer(503), DOWN], [DOWN, DOWN, answer(200, manager()), DOWN, DOWN]])
def test_one_lapse_of_the_controller_is_not_a_restart(monkeypatch, lapse):
    bmc = Bmc(manager_script=[answer(200, manager())] + lapse + [answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="was not seen to stop answering for 10 s within 120 s.*outcome is unknown"
                                                              ".*not sent again"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


@pytest.mark.parametrize("lapse", [
    sustained(), [answer(503)] * 6, [DOWN, answer(503), TIMEOUT, DOWN, answer(502), DOWN], [UNVERIFIED] * 6, [DOWN, UNVERIFIED] * 3,
])
def test_a_controller_that_stays_unreachable_and_returns_has_restarted(monkeypatch, lapse):
    bmc = Bmc(manager_script=[answer(200, manager())] + lapse + [answer(200, manager())])
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


def test_three_probes_that_do_not_span_the_sustained_loss_are_not_enough(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())] + sustained(3) + [answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="was not seen to stop answering for 10 s"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_loss_that_began_inside_the_window_may_be_confirmed_beyond_it(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())] + [answer(200, manager())] * 38 + sustained() + [answer(200, manager())])
    assert restart(monkeypatch, bmc) is True


def test_the_down_phase_ends_within_its_window_and_the_span_a_loss_needs(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError):
        restart(monkeypatch, bmc)
    assert bmc.now <= (redfish_control.RESTART_DOWN_WINDOW + redfish_control.RESTART_DOWN_SPAN + redfish_control.RESTART_PROBE_TIMEOUT
                       + 2 * redfish_control.RESTART_PROBE_DELAY + 8 * redfish_control.REQUEST_TIMEOUT)


def test_a_manager_that_reports_the_same_last_reset_time_after_its_return_is_refused(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager(reset_time="2026-12-01T00:00:00Z"))] + sustained()
              + [answer(200, manager(reset_time="2026-12-01T00:00:00Z"))])
    with pytest.raises(redfish_control.ControllerError, match="did not report a LastResetTime different from the one it reported before"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_manager_that_stops_reporting_its_last_reset_time_is_refused(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager(reset_time="2026-12-01T00:00:00Z"))] + sustained() + [answer(200, manager())])
    with pytest.raises(redfish_control.ControllerError, match="LastResetTime"):
        restart(monkeypatch, bmc)


def test_a_manager_that_reports_a_new_last_reset_time_has_restarted(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager(reset_time="2026-12-01T00:00:00Z"))] + sustained()
              + [answer(200, manager(reset_time="2026-12-05T08:00:00Z"))])
    assert restart(monkeypatch, bmc) is True


def test_a_manager_that_reports_a_last_reset_time_it_never_reported_before_has_restarted(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())] + sustained() + [answer(200, manager(reset_time="2026-12-05T08:00:00Z"))])
    assert restart(monkeypatch, bmc) is True


def test_a_manager_that_is_stale_and_then_reports_a_new_time_within_the_window_has_restarted(monkeypatch):
    old, new = "2026-12-01T00:00:00Z", "2026-12-05T08:00:00Z"
    returns = [answer(200, manager(reset_time=old)), answer(200, manager(reset_time=new))]
    bmc = Bmc(manager_script=[answer(200, manager(reset_time=old))] + sustained() + returns)
    assert restart(monkeypatch, bmc) is True


def test_a_certificate_the_trust_refuses_is_not_the_controller_answering_in_the_return_window(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager())] + sustained() + [UNVERIFIED] * 10)
    with pytest.raises(redfish_control.ControllerError, match="did not answer again, nor the system, within 600 s"):
        restart(monkeypatch, bmc)


def test_a_certificate_the_trust_refuses_after_the_return_ends_the_restart_with_the_certificate_error(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, system()), UNVERIFIED])
    with pytest.raises(redfish_control.UnverifiedCertificate, match="certificate did not verify"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1


def test_a_controller_that_never_returns_fails_naming_the_window(monkeypatch):
    bmc = Bmc(manager_script=[answer(200, manager()), DOWN])
    with pytest.raises(redfish_control.ControllerError, match="did not answer again, nor the system, within 600 s"):
        restart(monkeypatch, bmc)
    assert len(bmc.posts()) == 1
    assert bmc.now <= (redfish_control.RESTART_DOWN_WINDOW + redfish_control.RESTART_DOWN_SPAN + redfish_control.RESTART_UP_WINDOW
                       + 8 * redfish_control.REQUEST_TIMEOUT)


def test_a_manager_that_returns_before_its_system_is_waited_for(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(503), answer(200, system())])
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


@pytest.mark.parametrize("partial", [system(power=None), system(power="Unknown"), system(uuid=None), system(uuid="")])
def test_a_system_that_answers_without_its_power_or_uuid_is_not_yet_back(monkeypatch, partial):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, partial), answer(200, system())])
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


def test_a_system_that_never_answers_in_full_fails_naming_the_window(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, system(power=None))])
    with pytest.raises(redfish_control.ControllerError, match="did not answer again, nor the system, within 600 s"):
        restart(monkeypatch, bmc)


def with_media(inserted=True, power="On"):
    reply = {"Members": [{"@odata.id": "/redfish/v1/Systems/1/VirtualMedia/CD"}]}
    member = {"@odata.id": "/redfish/v1/Systems/1/VirtualMedia/CD", "MediaTypes": ["CD"], "Inserted": inserted,
              "Image": "http://example.test/a.iso" if inserted else None}
    return {"system_script": [answer(200, system(power, media=True))], "extra": {MEDIA: [answer(200, reply)], DEVICE: [answer(200, member)]}}


def test_a_powered_on_host_whose_media_device_presents_media_is_refused_before_anything_is_sent(monkeypatch):
    bmc = Bmc(**with_media())
    with pytest.raises(redfish_control.ControllerError, match="powered on and its virtual-media device presents media, so no restart was sent"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_powered_on_host_whose_media_device_presents_nothing_is_restarted(monkeypatch):
    bmc = Bmc(**with_media(inserted=False))
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1


def test_a_powered_off_host_is_restarted_whatever_its_media_device_presents(monkeypatch):
    bmc = Bmc(**with_media(power="Off"))
    assert restart(monkeypatch, bmc) is True
    assert len(bmc.posts()) == 1
    assert bmc.asked(DEVICE) == []


def test_a_media_device_that_cannot_be_read_refuses_a_powered_on_host_before_anything_is_sent(monkeypatch):
    options = with_media()
    options["extra"][DEVICE] = [answer(500)]
    bmc = Bmc(**options)
    with pytest.raises(redfish_control.ControllerError):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_host_that_was_powered_on_while_the_restart_was_prepared_is_checked_for_media_just_before_the_send(monkeypatch):
    options = with_media()
    bmc = Bmc(before={SYSTEM: [answer(200, system("Off", media=True))]}, **options)
    with pytest.raises(redfish_control.ControllerError, match="presents media, so no restart was sent"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_host_whose_power_reads_unknown_just_before_the_send_is_checked_for_media(monkeypatch):
    options = with_media()
    bmc = Bmc(before={SYSTEM: [answer(200, system("Off", media=True)), answer(200, system(None, media=True))]}, **options)
    with pytest.raises(redfish_control.ControllerError, match="presents media, so no restart was sent"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_system_that_answers_as_another_uuid_just_before_the_send_gets_no_restart(monkeypatch):
    bmc = Bmc(before={SYSTEM: [answer(200, system()), answer(200, system(uuid="99999999-2222-3333-4444-555555555555"))]})
    with pytest.raises(redfish_control.ControllerError, match="another UUID just before the restart, so no restart was sent"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_that_lists_no_servers_is_refused_when_the_services_one_system_is_another(monkeypatch):
    bmc = Bmc(servers=None, extra={SYSTEMS: [answer(200, {"Members": [{"@odata.id": "/redfish/v1/Systems/2"}]})]})
    with pytest.raises(redfish_control.ControllerError, match="one system is not this one"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


def test_a_manager_that_lists_no_servers_is_refused_when_the_service_has_several_systems(monkeypatch):
    bmc = Bmc(servers=None, systems=2)
    with pytest.raises(redfish_control.ControllerError, match="does not list the systems it manages and the service has 2 systems"):
        restart(monkeypatch, bmc)
    assert bmc.posts() == []


@pytest.mark.parametrize("options", [
    {"root": False},
    {"extra": {SYSTEMS: [answer(200, {"Members": [{"@odata.id": "/redfish/v1/Systems/1"}], "Members@odata.nextLink": "/redfish/v1/Systems?$skip=1"})]}},
    {"extra": {SYSTEMS: [answer(200, {"Members": []})]}},
    {"extra": {SYSTEMS: [answer(500)]}},
    {"extra": {ROOT: [answer(200, {"Systems": {"@odata.id": "https://other.test/redfish/v1/Systems"}})]}},
    {"extra": {ROOT: [answer(200, {})]}},
])
def test_a_manager_that_lists_no_servers_is_refused_when_the_service_cannot_show_one_system(monkeypatch, options):
    bmc = Bmc(servers=None, **options)
    with pytest.raises(redfish_control.ControllerError):
        restart(monkeypatch, bmc)
    assert bmc.posts() == [] and [row for row in bmc.requests if "other.test" in row[1]] == []


def test_a_manager_that_lists_its_one_system_needs_no_look_at_the_service(monkeypatch):
    bmc = Bmc(systems=3)
    assert restart(monkeypatch, bmc) is True
    assert bmc.asked(ROOT) == [] and bmc.asked(SYSTEMS) == []


@pytest.mark.parametrize("target", [
    "/redfish/v1/Systems/1/Actions/ComputerSystem.Reset",
    "/redfish/v1/Managers/10/Actions/Manager.Reset",
    "/redfish/v1/Managers/1/../Systems/1/Actions/ComputerSystem.Reset",
    "/redfish/v1/Managers/1%2f..%2fSystems/1/Actions/ComputerSystem.Reset",
    "/redfish/v1/Managers",
    "https://other.test/redfish/v1/Managers/1/Actions/Manager.Reset",
])
def test_a_reset_target_outside_the_manager_is_refused_with_nothing_sent(monkeypatch, target):
    bmc = Bmc(target=target)
    with pytest.raises(redfish_control.ControllerError):
        restart(monkeypatch, bmc)
    assert bmc.posts() == [] and [row for row in bmc.requests if "other.test" in row[1]] == []


@pytest.mark.parametrize("target", ["/redfish/v1/Managers/1/Actions/Manager.Reset", "/redfish/v1/Managers/1/Actions/Oem/Reset",
                                    "/redfish/v1/managers/1/Actions/Manager.Reset", HOST + "/redfish/v1/Managers/1/Actions/Manager.Reset"])
def test_a_reset_target_under_the_manager_is_followed(monkeypatch, target):
    assert restart(monkeypatch, Bmc(target=target)) is True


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


@pytest.mark.parametrize("pins", [{"uuid_pin": encoded("someone-else")}, {"serial_pin": encoded("SN2")},
                                  {"uuid_pin": encoded(UUID), "serial_pin": encoded("SN2")}])
def test_a_system_that_is_not_the_recorded_identity_is_refused_before_anything_is_sent(monkeypatch, pins):
    bmc = Bmc()
    with pytest.raises(redfish_control.ControllerError, match="another identity than the one recorded, so no restart was sent"):
        restart(monkeypatch, bmc, **pins)
    assert bmc.posts() == [] and bmc.asked(MANAGER) == []


def test_a_system_that_returns_as_another_identity_than_the_recorded_one_is_refused(monkeypatch):
    bmc = Bmc(system_script=[answer(200, system()), answer(200, system(serial="SN2"))])
    with pytest.raises(redfish_control.ControllerError, match="another identity than the one recorded once the controller returned"):
        restart(monkeypatch, bmc, serial_pin=encoded("SN1"))
    assert len(bmc.posts()) == 1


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
