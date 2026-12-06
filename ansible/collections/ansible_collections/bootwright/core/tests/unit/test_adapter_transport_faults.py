"""Classify adapter failures without importing any event or native detail."""

import errno
import io
import socket
import ssl
import urllib.error
from pathlib import Path
from types import SimpleNamespace

import pytest
import urllib3
from ansible_collections.bootwright.core.plugins.action import (
    ceph_image_protocol,
    infrastructureservices_mirror_files_protocol,
    machine_power_protocol,
    substrate_kubevirt_api,
    substrate_kubevirt_protocol,
    substrate_physical_protocol,
    substrate_vsphere_api,
    substrate_vsphere_protocol,
)
from ansible_collections.bootwright.core.plugins.module_utils import (
    adapter_fault,
    ceph_registry_discovery,
    ceph_registry_proxy,
    controller_files,
    kubevirt_api,
    redfish_control,
    vsphere_session,
)
from ansible_collections.bootwright.core.plugins.modules import redfish_boot, redfish_system_read
from ansible_collections.bootwright.core.tests.unit import role_tasks


def refused(error):
    def raise_error(*_args, **_kwargs):
        raise error

    return raise_error


def http_failure(status):
    return urllib.error.HTTPError("https://adapter.example.test", status, "synthetic private material", {},
                                  io.BytesIO(b"synthetic private material"))


def publish(plugin, monkeypatch, reason, detail):
    records = []
    monkeypatch.setattr(plugin, "emit", lambda record: records.append(record))
    action = plugin.ActionModule.__new__(plugin.ActionModule)
    action._task = SimpleNamespace(args={"phase": "refused", "reason": reason, "detail": detail})
    assert action.run() == {"changed": False}
    assert records == [{"phase": "refused", "reason": reason, "detail": detail}]


@pytest.mark.parametrize("failure,expected", [
    (urllib.error.URLError(socket.gaierror(socket.EAI_NONAME, "synthetic private material")), "dns"),
    (TimeoutError("synthetic private material"), "timeout"),
    (OSError(errno.EHOSTUNREACH, "synthetic private material"), "unreachable"),
    (ssl.SSLCertVerificationError("synthetic private material"), "certificate"),
    (http_failure(401), "credential"),
    (http_failure(403), "credential"),
    (http_failure(407), "proxy"),
    (urllib3.exceptions.ProxyError("synthetic private material", TimeoutError()), "proxy"),
    (ValueError("401 ProxyError DNS timeout"), None),
    (ssl.SSLError("handshake terminated"), None),
    (http_failure(404), None),
    (urllib.error.URLError("ProxyError: synthetic private material"), None),
])
def test_classifier_uses_exception_types_and_http_status(failure, expected):
    assert adapter_fault.classify(failure) == expected


@pytest.mark.parametrize("failure,expected", [
    (urllib.error.URLError(ConnectionRefusedError()), "unreachable"),
    (urllib.error.URLError(socket.gaierror(socket.EAI_NONAME)), "dns"),
    (urllib.error.URLError(TimeoutError()), "timeout"),
    (urllib.error.URLError(ssl.SSLCertVerificationError()), "certificate"),
    (http_failure(403), "credential"),
])
def test_redfish_keeps_only_the_terminal_network_failure(monkeypatch, failure, expected):
    monkeypatch.setattr(redfish_control, "_opener", lambda *_: SimpleNamespace(open=refused(failure)))
    client = redfish_control.Client("https://adapter.example.test/redfish/v1/Systems/1", "user", "secret")
    client.sleep = lambda _: None
    with pytest.raises(redfish_control.ControllerError) as outcome:
        client.system()
    assert outcome.value.fault == expected
    assert client.lost == (expected in ("timeout", "unreachable"))
    reason = "adapter-transport" if expected == "certificate" else "target-unanswered"
    publish(substrate_physical_protocol, monkeypatch, reason, adapter_fault.detail(outcome.value.fault))


@pytest.mark.parametrize("failure,expected", [
    (socket.gaierror(socket.EAI_NONAME), "fault:dns"),
    (ConnectionRefusedError(), "fault:unreachable"),
    (TimeoutError(), "fault:timeout"),
    (ssl.SSLCertVerificationError(), "fault:certificate"),
    (vsphere_session.Refused("vCenter refused the provisioning credential", fault="credential"), "fault:credential"),
    (vsphere_session.Refused("the virtual machine changed", code="identity-mismatch"), None),
])
def test_vsphere_classifies_transport_without_changing_unknown_observations(monkeypatch, failure, expected):
    monkeypatch.setattr(substrate_vsphere_api, "execute", refused(failure))
    plugin = substrate_vsphere_api.ActionModule.__new__(substrate_vsphere_api.ActionModule)
    plugin._task = SimpleNamespace(args={"operation": "apply"}, check_mode=False)
    result = plugin.run()
    assert result["failed"] and result.get("transport_detail") == expected
    if expected:
        publish(substrate_vsphere_protocol, monkeypatch, "adapter-transport", expected)
    plugin._task.args = {"operation": "observe"}
    observed = plugin.run()
    assert observed["observation"]["answered"] is False and "transport_detail" not in observed


@pytest.mark.parametrize("failure,expected", [
    (socket.gaierror(socket.EAI_NONAME), "fault:dns"),
    (ConnectionRefusedError(), "fault:unreachable"),
    (TimeoutError(), "fault:timeout"),
    (ssl.SSLCertVerificationError(), "fault:certificate"),
    (OSError(errno.ENOSPC, "local storage"), None),
])
def test_kubevirt_only_classifies_faults_from_its_api_exchange(monkeypatch, tmp_path, failure, expected):
    client = kubevirt_api.Client({"server": "https://adapter.example.test"}, scratch=str(tmp_path), sleep=lambda _: None)
    monkeypatch.setattr(client, "_context", lambda _: object())
    monkeypatch.setattr(kubevirt_api.http.client, "HTTPSConnection",
                        lambda *_, **_kwargs: SimpleNamespace(request=refused(failure), close=lambda: None))
    with pytest.raises((kubevirt_api.Refused, kubevirt_api.Unanswered)) as outcome:
        client.get("/api/v1")
    result = substrate_kubevirt_api.failed(outcome.value)
    assert result["failed"] and result.get("transport_detail") == expected
    if expected:
        publish(substrate_kubevirt_protocol, monkeypatch, "adapter-transport", expected)


@pytest.mark.parametrize("status,expected", [(401, "fault:credential"), (403, "fault:credential"), (404, None)])
def test_kubevirt_reports_only_the_terminal_http_status(status, expected):
    client = kubevirt_api.Client({"server": "https://adapter.example.test"}, transport=lambda *_: (status, b""))
    if status == 404:
        assert client.get("/api/v1") is None
    else:
        with pytest.raises(kubevirt_api.Answered) as outcome:
            client.get("/api/v1")
        assert substrate_kubevirt_api.failed(outcome.value).get("transport_detail") == expected


@pytest.mark.parametrize("failure,expected", [
    (socket.gaierror(socket.EAI_NONAME), "dns"),
    (ConnectionRefusedError(), "unreachable"),
    (TimeoutError(), "timeout"),
    (ssl.SSLCertVerificationError(), "certificate"),
    (ceph_registry_proxy.ProxyFailure("proxy-tls"), "certificate"),
    (ceph_registry_proxy.ProxyFailure("request"), None),
])
def test_ceph_registry_distinguishes_its_network_refusals(monkeypatch, failure, expected):
    client = ceph_registry_discovery.Registry.__new__(ceph_registry_discovery.Registry)
    client.request = {"image": "registry.example.test/release:1"}
    connection = SimpleNamespace(request=refused(failure), close=lambda: None)
    with pytest.raises(ceph_registry_discovery.DiscoveryRefusal) as outcome:
        client.exchange(connection, "/v2/", {}, 1024)
    assert outcome.value.fault == expected
    if expected:
        publish(ceph_image_protocol, monkeypatch, "discovery", adapter_fault.detail(outcome.value.fault))


def test_registry_only_calls_the_rejected_authenticated_request_a_credential_fault(monkeypatch):
    request = {"registry": "registry.example.test", "base": "registry.example.test/release",
               "image": "registry.example.test/release:1", "tag": "1"}
    responses = iter([(401, {"www-authenticate": "fixture"}, b""), (200, {}, b'{"token":"synthetic"}'), (403, {}, b"")])
    authorizations = []

    def get(_path, authorization=None, _size=None):
        authorizations.append(authorization)
        return next(responses)

    monkeypatch.setattr(ceph_registry_discovery, "challenge", lambda *_: "/token")
    with pytest.raises(ceph_registry_discovery.DiscoveryRefusal) as outcome:
        ceph_registry_discovery.resolve("Basic c3ludGhldGlj", SimpleNamespace(get=get), request)
    assert outcome.value.fault == "credential"
    assert authorizations == [None, "Basic c3ludGhldGlj", "Bearer synthetic"]


@pytest.mark.serial
@pytest.mark.parametrize("failure,status,expected", [
    (socket.gaierror(socket.EAI_NONAME), 0, "dns"),
    (ConnectionRefusedError(), 0, "unreachable"),
    (TimeoutError(), 0, "timeout"),
    (ssl.SSLCertVerificationError(), 0, "certificate"),
    (None, 403, "credential"),
    (None, 407, "proxy"),
    (None, 404, None),
])
def test_mirror_classifies_the_download_without_leaking_native_detail(monkeypatch, failure, status, expected):
    response = SimpleNamespace(status=status, headers={}, close=lambda: None)
    manager = SimpleNamespace(request=refused(failure) if failure else lambda *_args, **_kwargs: response)
    routes = SimpleNamespace(manager=lambda *_: manager)
    source = {"id": "fixture", "url": "https://publisher.example.test/file", "sha256": "a" * 64, "bytes": 8}
    with pytest.raises(controller_files.AcquisitionRefused) as outcome:
        controller_files.download(source, {"httpProxy": "", "httpsProxy": "", "noProxy": []}, -1, 10, routes)
    assert outcome.value.fault == expected, outcome.value.detail
    if expected:
        publish(infrastructureservices_mirror_files_protocol, monkeypatch, "file-unreachable", adapter_fault.detail(outcome.value.fault))


@pytest.mark.parametrize("result,reason,detail", [
    ({"unanswered": True, "transport_fault": "dns"}, "target-unanswered", "fault:dns"),
    ({"unanswered": True}, "target-unanswered", None),
    ({"unanswered": False, "transport_fault": "certificate"}, "adapter-transport", "fault:certificate"),
    ({"unanswered": False, "root_disk_refused": True}, None, None),
])
def test_physical_role_publishes_the_classification_without_relabeling_a_target_proof(result, reason, detail):
    role = Path(__file__).resolve().parents[2] / "roles" / "substrate_baremetal_machine"
    task, = [task for task in role_tasks.role_tasks(role, "apply.yml") if task.get("name") == "Report an unanswered physical proof"]
    published = []

    def execute(task, templar):
        arguments = templar.template(task["bootwright.core.substrate_physical_protocol"])
        published.append((arguments["reason"], arguments.get("detail")))
        return {"changed": False}

    role_tasks.Interpreter(role, {"substrate_baremetal_machine_observed": result}, execute).run_tasks([task])
    assert published == ([(reason, detail)] if reason else [])


@pytest.mark.parametrize("results,reason,detail", [
    ([{"refused": "file-unreachable", "transport_detail": "fault:credential"}], "file-unreachable", "fault:credential"),
    ([{"refused": "file-unreachable"}], "file-unreachable", None),
    ([{"refused": "file-digest-mismatch"}, {"refused": "file-unreachable", "transport_detail": "fault:dns"}], "file-digest-mismatch", None),
    ([{"changed": True}], None, None),
])
def test_mirror_role_preserves_digest_failure_precedence(results, reason, detail):
    role = Path(__file__).resolve().parents[2] / "roles" / "infrastructureservices_mirror_fill"
    task, = [
        item for item in role_tasks.flatten(role_tasks.role_tasks(role, "apply.yml"))
        if item.get("name") == "Name the refusal of a file that could not be published"
    ]
    variables = role_tasks.role_defaults(role)
    variables["infrastructureservices_mirror_fill_downloaded"] = {"results": results}
    published = []

    def execute(task, templar):
        arguments = templar.template(task["bootwright.core.infrastructureservices_mirror_files_protocol"])
        published.append((arguments["reason"], arguments.get("detail")))
        return {"changed": False}

    role_tasks.Interpreter(role, variables, execute).run_tasks([task])
    assert published == ([(reason, detail)] if reason else [])


def test_a_timed_out_local_mirror_write_is_still_a_storage_refusal(monkeypatch):
    monkeypatch.setattr(controller_files.os, "write", refused(TimeoutError()))
    with pytest.raises(controller_files.Refused) as outcome:
        controller_files.write_all(-1, b"synthetic")
    failure = controller_files.refused(outcome.value, "acquisition incomplete")
    assert failure.reason == "storage" and failure.fault is None


@pytest.mark.parametrize("inner,transient", [(OSError("synthetic private material"), False), (ConnectionRefusedError(), True)])
def test_ceph_connect_retains_the_outer_proxy_fault_and_the_original_retry_policy(monkeypatch, inner, transient):
    error = urllib3.exceptions.ProxyError("synthetic private material", inner)
    monkeypatch.setattr(urllib3, "ProxyManager",
                        lambda *_args, **_kwargs: SimpleNamespace(request=refused(error), clear=lambda: None))
    connection = ceph_registry_proxy.ProxyConnection("http://proxy.example.test", "registry.example.test",
                                                     object(), 5, lambda: None)
    client = ceph_registry_discovery.Registry.__new__(ceph_registry_discovery.Registry)
    client.request = {"image": "registry.example.test/release:1"}
    with pytest.raises(ceph_registry_discovery.DiscoveryRefusal) as outcome:
        client.exchange(connection, "/v2/", {}, 1024)
    assert outcome.value.fault == "proxy" and outcome.value.transport == transient


@pytest.mark.parametrize("plugin,reason,detail,return_legacy", [
    (substrate_physical_protocol, "target-unanswered", "private-sentinel", False),
    (infrastructureservices_mirror_files_protocol, "file-unreachable", "private-sentinel", False),
    (infrastructureservices_mirror_files_protocol, "file-digest-mismatch", "fault:dns", False),
    (infrastructureservices_mirror_files_protocol, "file-digest-mismatch", "private-sentinel", True),
    (substrate_vsphere_protocol, "adapter-transport", "dns", False),
    (substrate_kubevirt_protocol, "machine-drifted", "fault:dns", False),
    (ceph_image_protocol, "discovery", "private-sentinel", False),
])
def test_only_declared_transport_refusals_publish_closed_fault_details(monkeypatch, plugin, reason, detail, return_legacy):
    records = []
    monkeypatch.setattr(plugin, "emit", lambda record: records.append(record))
    action = plugin.ActionModule.__new__(plugin.ActionModule)
    action._task = SimpleNamespace(args={"phase": "refused", "reason": reason, "detail": detail})
    result = action.run()
    if return_legacy:
        assert result == {"changed": False}
        assert records == [{"phase": "refused", "reason": reason}]
    else:
        assert result["failed"] and records == []


@pytest.mark.parametrize("module", [redfish_system_read, redfish_boot])
def test_redfish_power_read_and_write_expose_the_closed_fault(monkeypatch, run_module, module):
    failure = redfish_control.ControllerError("synthetic refusal", fault="certificate")
    if module is redfish_system_read:
        monkeypatch.setattr(redfish_control, "Client", lambda *_args, **_kwargs: SimpleNamespace(power_state=refused(failure)))
    else:
        monkeypatch.setattr(redfish_boot, "drive", refused(failure))
    arguments = {"endpoint": "https://adapter.example.test/redfish/v1/Systems/1", "user": "user", "password": "synthetic"}
    if module is redfish_boot:
        arguments["operation"] = "power-on"
    result = run_module(module, arguments)
    assert result["failed"] and result["transport_fault"] == "certificate"

    root = Path(__file__).resolve().parents[2] / "roles" / "machine_power"
    records = []
    monkeypatch.setattr(machine_power_protocol, "emit", lambda record: records.append(record))

    def execute(task, templar):
        plugin = machine_power_protocol.ActionModule.__new__(machine_power_protocol.ActionModule)
        plugin._task = SimpleNamespace(args=templar.template(task["bootwright.core.machine_power_protocol"]))
        return plugin.run()

    variables = {"bootwright_machine_power_request": {"arm": "baremetal"}, "machine_power_transport_result": result}
    role_tasks.Interpreter(root, variables, execute).run("transport_refusal.yml")
    assert records == [{"phase": "refused", "reason": "adapter-transport", "detail": "fault:certificate"}]


@pytest.mark.parametrize("start_power", [False, True])
def test_kubevirt_prestart_observation_leaves_the_unproved_outcome_alone(start_power):
    root = Path(__file__).resolve().parents[2] / "roles" / "substrate_kubevirt_machine"
    task, = [task for task in role_tasks.role_tasks(root, "observe.yml")
             if task.get("name") == "Publish the classified host API transport refusal"]
    variables = {
        "bootwright_substrate_kubevirt_machine_values": {"startPower": start_power},
        "substrate_kubevirt_machine_result": {"transport_detail": "fault:dns"},
    }
    published = []

    def execute(task, templar):
        published.append(templar.template(task["bootwright.core.substrate_kubevirt_protocol"]))
        return {"changed": False}

    role_tasks.Interpreter(root, variables, execute).run_tasks([task])
    expected = {"phase": "refused", "reason": "adapter-transport", "detail": "fault:dns"}
    assert published == ([] if start_power else [expected])


def test_redfish_cached_media_probe_keeps_the_certificate_failure(monkeypatch):
    error = urllib.error.URLError(ssl.SSLCertVerificationError())
    monkeypatch.setattr(redfish_control, "_opener", lambda *_: SimpleNamespace(open=refused(error)))
    client = redfish_control.Client("https://adapter.example.test/redfish/v1/Systems/1", "user", "secret")
    monkeypatch.setattr(client, "_discover", lambda: client._read("/redfish/v1/Managers/1"))
    for _ in range(2):
        with pytest.raises(redfish_control.UnverifiedCertificate) as outcome:
            client.media_member()
        assert outcome.value.fault == "certificate"


@pytest.mark.parametrize("error,fault", [(TimeoutError(), "timeout"), (socket.gaierror(socket.EAI_NONAME), "dns")])
def test_redfish_accepted_reset_reports_the_last_failed_postcondition_read(monkeypatch, error, fault):
    methods = []

    def open_request(request, timeout):
        methods.append(request.get_method())
        if request.get_method() == "POST":
            response = io.BytesIO(b"{}")
            response.status, response.headers = 202, {}
            return response
        raise urllib.error.URLError(error)

    monkeypatch.setattr(redfish_control, "_opener", lambda *_: SimpleNamespace(open=open_request))
    client = redfish_control.Client("https://adapter.example.test/redfish/v1/Systems/1", "user", "secret")
    client.sleep = lambda _: None
    client._keep({"PowerState": "Off"}, {})
    monkeypatch.setattr(client, "_reset_request", lambda _: ("/redfish/v1/Systems/1/Actions/ComputerSystem.Reset", "On"))
    with pytest.raises(redfish_control.ControllerError) as outcome:
        client.power("On", "On", 3)
    assert outcome.value.fault == fault
    assert methods == ["POST", "GET", "GET", "GET"]
