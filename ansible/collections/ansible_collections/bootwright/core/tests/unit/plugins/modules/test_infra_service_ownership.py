"""The hosted-service module's read-only admission through its Ansible entry point."""

from contextlib import nullcontext
import os

from ansible_collections.bootwright.core.plugins.module_utils import infra_service, service_claims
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
