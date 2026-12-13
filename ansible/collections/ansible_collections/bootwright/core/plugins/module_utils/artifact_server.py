"""Bounded host observation and readiness proof for one managed artifact server.

The unit, container and content root are observed exactly as every managed
service's are; only the listeners and their probe are the artifact server's.
"""

from __future__ import annotations

import hashlib
import os
import socket
import ssl

from ansible_collections.bootwright.core.plugins.module_utils import infra_service


def digest_file(path):
    if not os.path.isfile(path):
        return ""
    digest = hashlib.sha256()
    with open(path, "rb") as stream:
        for chunk in iter(lambda: stream.read(65536), b""):
            digest.update(chunk)
    return digest.hexdigest()


def probe(target, connect_address):
    """Prove one listener answers, and for HTTPS which certificate it presents.

    A refused or unanswered socket raises; the caller decides whether that is a
    failure or an unproved outcome.
    """
    address, port, protocol = target["address"], int(target["port"]), target["protocol"]
    with socket.create_connection((connect_address, port), timeout=infra_service.PROBE_TIMEOUT) as raw:
        raw.settimeout(infra_service.PROBE_TIMEOUT)
        if protocol == "http":
            return {"address": address, "fingerprint": "", "name": target["name"], "port": port,
                    "protocol": protocol, "status": infra_service.read_status_line(raw, address)}
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        context.check_hostname = False
        context.verify_mode = ssl.CERT_NONE
        with context.wrap_socket(raw, server_hostname=address) as secured:
            presented = secured.getpeercert(binary_form=True) or b""
            fingerprint = hashlib.sha256(presented).hexdigest() if presented else ""
            return {"address": address, "fingerprint": fingerprint, "name": target["name"], "port": port,
                    "protocol": protocol, "status": infra_service.read_status_line(secured, address)}


def foreign(request, observation, read=None):
    """Every socket another daemon holds on a port this server binds."""
    ports = sorted({int(listener["port"]) for listener in request["listeners"]})
    return infra_service.foreign_on(request, ports, ("tcp",), observation, read)


def probe_targets(request):
    """Every socket readiness must answer on, matching the Go contract exactly."""
    targets = [{"address": address, "name": listener["name"], "port": listener["port"], "protocol": listener["protocol"]}
               for listener in request["listeners"] for address in infra_service.probe_addresses(request, listener["name"])]
    return sorted(targets, key=lambda item: (item["name"], item["address"]))


def running_files(request):
    paths = [request["contentRoot"] + "/config/nginx.conf"]
    if any(listener["protocol"] == "https" for listener in request["listeners"]):
        paths.extend(request["contentRoot"] + "/tls/" + name for name in ("server.crt", "server.key"))
    return paths


def observe(runner, request):
    """Bounded read-only observation of everything this capability owns."""
    observation = infra_service.observe(runner, request, running_files(request))
    observation["unitDigest"] = digest_file(infra_service.UNIT_DIRECTORY + request["unit"] + ".container")
    return observation
