"""A read the controller answers as busy, or that was lost in transport, is made again a bounded number of times.

A GET is made at most twice more, after 2 s and then 4 s, when nothing answered
because the connection was lost, or the controller answered 429, 500, 502, 503
or 504; a numeric Retry-After on a 429 sets the pause, cut to 10 s. A refusal of
the account, a missing resource, a certificate the declared trust refuses and
every write are answers that no repeat changes, so none is repeated. A read
that stays unanswered is not remembered as the system, so the next read asks
again. The poll loops already repeat their own reads and are not repeated here.
A read with its repeats ends within one request timeout of its first request,
the one request the Go bounds count per read: a repeat is made only when its
pause fits what is left of that window, with what then remains as its timeout,
so a read that failed by spending the whole timeout is never made again.
"""

from __future__ import annotations

import errno
import http.client
import io
import json
import ssl
import urllib.error

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control

ENDPOINT = "https://bmc.test/redfish/v1/Systems/1"
SYSTEM = {"PowerState": "Off", "UUID": "5c8f2a3e-1d2b-4c5d-9e6f-7a8b9c0d1e2f"}
LOST = urllib.error.URLError(ConnectionRefusedError(errno.ECONNREFUSED, "Connection refused"))


class Reply:
    def __init__(self, body=None):
        self.status, self.stream, self.headers = 200, io.BytesIO(json.dumps(body if body is not None else SYSTEM).encode()), http.client.HTTPMessage()

    def read(self, amount=-1):
        return self.stream.read(amount)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def status(code, **headers):
    message = http.client.HTTPMessage()
    for name, value in headers.items():
        message[name.replace("_", "-")] = value
    return urllib.error.HTTPError(ENDPOINT, code, "answered", message, io.BytesIO(b"{}"))


class Controller:
    def __init__(self, *answers):
        self.answers, self.requests = list(answers), []

    def opener(self, verify=True, ca_data=""):
        return self

    def open(self, request, timeout=None):
        self.requests.append((request.get_method(), request.full_url, timeout))
        answer = self.answers.pop(0)
        if isinstance(answer, BaseException):
            raise answer
        return answer


def client(monkeypatch, controller):
    monkeypatch.setattr(redfish_control, "_opener", controller.opener)
    value = redfish_control.Client(ENDPOINT, "operator", "p4ssw0rd")
    value.pauses = []
    value.sleep = value.pauses.append
    return value


def test_the_bounds_are_two_more_reads_after_two_then_four_seconds():
    assert redfish_control.READ_RETRY_DELAYS == (2, 4)
    assert redfish_control.RETRY_AFTER_LIMIT == 10


@pytest.mark.parametrize("first", [LOST, status(500), status(502), status(503), status(504), status(429)],
                         ids=["lost", "500", "502", "503", "504", "429"])
def test_a_busy_or_lost_read_is_made_again_and_the_system_is_kept(monkeypatch, first):
    controller = Controller(first, status(503), Reply())
    driven = client(monkeypatch, controller)
    assert driven.system() == SYSTEM
    assert driven.power_state() == "Off"
    assert len(controller.requests) == 3 and driven.pauses == [2, 4]


def test_a_read_that_stays_unanswered_is_made_three_times_and_fails(monkeypatch):
    controller = Controller(status(503), LOST, status(502))
    driven = client(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError, match="HTTP 502"):
        driven.system()
    assert len(controller.requests) == 3 and driven.pauses == [2, 4]


@pytest.mark.parametrize("answer", [status(401), status(403), status(404), status(400), status(409)],
                         ids=["401", "403", "404", "400", "409"])
def test_an_answer_no_repeat_changes_is_never_read_again(monkeypatch, answer):
    controller = Controller(answer)
    driven = client(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError, match="HTTP %d" % answer.code):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []


def test_an_exhausted_read_fails_after_three_requests_and_is_asked_again_next_time(monkeypatch):
    controller = Controller(status(503), status(503), status(503), Reply())
    driven = client(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError, match="HTTP 503"):
        driven.system()
    assert len(controller.requests) == 3 and driven.pauses == [2, 4]
    assert driven.system() == SYSTEM and len(controller.requests) == 4


def test_a_refusal_of_the_account_is_remembered_as_before(monkeypatch):
    controller = Controller(status(403))
    driven = client(monkeypatch, controller)
    for _read in range(2):
        with pytest.raises(redfish_control.ControllerError, match="HTTP 403"):
            driven.system()
    assert len(controller.requests) == 1


@pytest.mark.parametrize("header, pause", [("3", 3), ("0", 0), ("10", 10), ("99", 10), ("999", 10), ("soon", 2),
                                           ("Wed, 21 Oct 2026 07:28:00 GMT", 2), ("-5", 2), ("", 2), ("4.5", 2)])
def test_a_numeric_retry_after_sets_the_pause_up_to_ten_seconds(monkeypatch, header, pause):
    controller = Controller(status(429, Retry_After=header), Reply())
    driven = client(monkeypatch, controller)
    assert driven.system() == SYSTEM
    assert driven.pauses == [pause]


def test_a_retry_after_is_honoured_only_on_a_429(monkeypatch):
    controller = Controller(status(503, Retry_After="7"), Reply())
    driven = client(monkeypatch, controller)
    assert driven.system() == SYSTEM
    assert driven.pauses == [2]


def test_a_certificate_the_declared_trust_refuses_is_never_read_again(monkeypatch):
    controller = Controller(urllib.error.URLError(ssl.SSLCertVerificationError(1, "certificate verify failed")))
    driven = client(monkeypatch, controller)
    with pytest.raises(redfish_control.UnverifiedCertificate):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []


@pytest.mark.parametrize("loss", [urllib.error.URLError(ssl.SSLError(1, "wrong version number")),
                                  urllib.error.URLError(OSError(errno.EACCES, "Permission denied"))],
                         ids=["tls-protocol", "permission"])
def test_a_failure_that_is_not_a_lost_connection_is_never_read_again(monkeypatch, loss):
    controller = Controller(loss)
    driven = client(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []


def test_a_write_is_never_made_again_by_the_read_retry(monkeypatch):
    controller = Controller(status(503))
    driven = client(monkeypatch, controller)
    assert driven.fetch(ENDPOINT + "/Actions/ComputerSystem.Reset", "POST", {"ResetType": "On"})[0] == 503
    assert len(controller.requests) == 1 and driven.pauses == []


def test_a_read_never_outlasts_the_proof_deadline_it_runs_under(monkeypatch):
    controller = Controller(status(503), Reply())
    driven = client(monkeypatch, controller)
    now = [100.0]
    driven.clock = lambda: now[0]
    driven._proof_deadline = 101.0
    with pytest.raises(redfish_control.ControllerError, match="HTTP 503"):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []


def test_a_pause_that_fits_the_proof_deadline_is_taken(monkeypatch):
    controller = Controller(status(503), Reply())
    driven = client(monkeypatch, controller)
    driven.clock = lambda: 100.0
    driven._proof_deadline = 110.0
    assert driven.system() == SYSTEM
    assert driven.pauses == [2]


def test_the_hardware_inventory_reads_are_made_again(monkeypatch):
    collection = {"Members": [{"@odata.id": "/redfish/v1/Systems/1/EthernetInterfaces/1"}]}
    member = {"MACAddress": "aa:bb:cc:dd:ee:01"}
    controller = Controller(Reply(SYSTEM), status(503), Reply(collection), LOST, Reply(member))
    driven = client(monkeypatch, controller)
    assert driven.hardware_addresses() == (["aa:bb:cc:dd:ee:01"], [])
    assert driven.pauses == [2, 2]


def test_a_poll_reads_once_per_round(monkeypatch):
    controller = Controller(Reply(SYSTEM), status(503), Reply({"PowerState": "On"}))
    driven = client(monkeypatch, controller)
    assert driven.power_state() == "Off"
    driven.sleep = driven.pauses.append
    assert driven._await(3, 2, lambda seen: seen.get("PowerState") == "On") is None
    assert driven.pauses == [2] and len(controller.requests) == 3


# An inventory the controller never answered is told apart from one it answered
# with another machine's addresses, so a caller may wait for the first and must
# refuse the second.
def test_an_inventory_the_controller_did_not_answer_says_so(monkeypatch):
    controller = Controller(Reply(SYSTEM), status(503), status(503), status(503))
    driven = client(monkeypatch, controller)
    assert driven.hardware_addresses() == ([], ["the interface collection could not be read"])
    assert driven.unanswered is True


def test_an_inventory_member_the_controller_did_not_answer_says_so(monkeypatch):
    collection = {"Members": [{"@odata.id": "/redfish/v1/Systems/1/EthernetInterfaces/1"}]}
    controller = Controller(Reply(SYSTEM), Reply(collection), LOST, LOST, LOST)
    driven = client(monkeypatch, controller)
    observed, failures = driven.hardware_addresses()
    assert observed == [] and failures and driven.unanswered is True


def test_an_inventory_the_controller_answered_is_never_unanswered(monkeypatch):
    collection = {"Members": [{"@odata.id": "/redfish/v1/Systems/1/EthernetInterfaces/1"}]}
    for answers in ((Reply(SYSTEM), status(404)), (Reply(SYSTEM), Reply(collection), status(404)),
                    (Reply(SYSTEM), Reply(collection), Reply({"MACAddress": "aa:bb:cc:dd:ee:01"}))):
        driven = client(monkeypatch, Controller(*answers))
        driven.unanswered = True
        driven.hardware_addresses()
        assert driven.unanswered is False


class Timed(Controller):
    """A controller whose answers each take the given seconds on a manual clock."""

    def __init__(self, *answers):
        super().__init__(*(answer for answer, _took in answers))
        self.took, self.now = [took for _answer, took in answers], 100.0

    def open(self, request, timeout=None):
        self.now += min(self.took.pop(0), timeout)
        return super().open(request, timeout)


def timed(monkeypatch, controller):
    driven = client(monkeypatch, controller)
    driven.clock = lambda: controller.now

    def pause(seconds):
        driven.pauses.append(seconds)
        controller.now += seconds
    driven.sleep = pause
    return driven


def test_a_read_that_spent_its_whole_timeout_is_not_made_again(monkeypatch):
    timeout = urllib.error.URLError(TimeoutError("timed out"))
    controller = Timed((timeout, 30), (Reply(), 0))
    driven = timed(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []


def test_quick_failures_are_made_again_within_one_request_timeout(monkeypatch):
    controller = Timed((LOST, 0.5), (status(503), 0.5), (Reply(), 1))
    driven = timed(monkeypatch, controller)
    assert driven.system() == SYSTEM
    assert driven.pauses == [2, 4]
    assert [request[2] for request in controller.requests] == [30, 27.5, 23]
    assert controller.now - 100.0 <= redfish_control.REQUEST_TIMEOUT


def test_a_repeat_gets_only_what_the_read_window_has_left(monkeypatch):
    timeout = urllib.error.URLError(TimeoutError("timed out"))
    controller = Timed((status(503), 20), (timeout, 30))
    driven = timed(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError):
        driven.system()
    assert driven.pauses == [2] and [request[2] for request in controller.requests] == [30, 8]
    assert controller.now - 100.0 == redfish_control.REQUEST_TIMEOUT


def test_a_pause_that_does_not_fit_the_read_window_ends_the_read(monkeypatch):
    controller = Timed((status(429, Retry_After="10"), 25), (Reply(), 0))
    driven = timed(monkeypatch, controller)
    with pytest.raises(redfish_control.ControllerError, match="HTTP 429"):
        driven.system()
    assert len(controller.requests) == 1 and driven.pauses == []
