"""The hosted-service module's read-only admission through its Ansible entry point."""

from contextlib import nullcontext
import os

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, infra_service, lent_custody, service_claims
from ansible_collections.bootwright.core.plugins.modules import infra_service_ownership


REQUEST = {
    "version": "managed-service-v1",
    "kind": "DNSServer",
    "identity": {"ownershipId": "ctx-" + "1" * 32, "context": "lab"},
    "unit": "bootwright-lab-dns-resolver",
    "contentRoot": "/var/lib/bootwright-hosted/lab/services/dns/resolver",
    "bindAddress": "192.0.2.11",
    "port": 53,
}
CREATOR = "op-" + "2" * 32


def test_module_reads_the_frozen_owner_and_refuses_foreign_presence(monkeypatch, run_module, tmp_path):
    directory = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        monkeypatch.setattr(service_claims, "hosted_root", lambda: nullcontext(directory))
        arguments = {"request": REQUEST, "creator": CREATOR, "state": "proved"}
        answers = []

        def absent(runner, claim, transports, read_sockets):
            assert callable(runner) and read_sockets is None
            assert claim == service_claims.for_request(REQUEST, CREATOR)
            assert transports == ("tcp", "udp")
            answers.append(claim)
            return len(answers) == 1

        monkeypatch.setattr(infra_service, "footprint_absent", absent)
        first = run_module(infra_service_ownership, arguments)
        assert first["changed"] is False and first["held"] is False and first["owned"] is False
        second = run_module(infra_service_ownership, arguments)
        assert second["failed"] is True and "without a matching claim" in second["msg"]
        assert list(tmp_path.iterdir()) == []
    finally:
        os.close(directory)


def test_removing_a_registry_collects_abandoned_lends(monkeypatch, run_module, tmp_path):
    request = dict(REQUEST, kind="Registry", unit="bootwright-lab-registry-mirror",
                   contentRoot="/var/lib/bootwright-hosted/lab/services/registry/mirror")
    root = tmp_path / "locks"
    root.mkdir(mode=0o700)
    abandoned = root / ("lend-" + "a" * 32)
    abandoned.mkdir(mode=0o700)
    monkeypatch.setattr(lent_custody, "ROOT", str(root))
    exclusive = host_lock.exclusive
    monkeypatch.setattr(host_lock, "exclusive", lambda name, holder, wait, root=str(root): exclusive(name, holder, wait, root))
    arguments = {"request": request, "creator": CREATOR, "state": "released"}

    monkeypatch.setattr(infra_service, "footprint_absent", lambda *_arguments: False)
    directory = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        monkeypatch.setattr(service_claims, "hosted_root", lambda **_options: nullcontext(directory))
        service_claims.publish(directory, [service_claims.for_request(request, CREATOR)])
        refused = run_module(infra_service_ownership, arguments)
        assert refused["failed"] is True
        assert "target remains present" in refused["msg"]
        assert abandoned.is_dir()

        monkeypatch.setattr(infra_service, "footprint_absent", lambda *_arguments: True)
        first = run_module(infra_service_ownership, arguments)
    finally:
        os.close(directory)
    assert first["changed"] is True
    assert not abandoned.exists()
    monkeypatch.setattr(service_claims, "hosted_root", lambda **_options: nullcontext(None))
    second = run_module(infra_service_ownership, arguments)
    assert second["changed"] is False
