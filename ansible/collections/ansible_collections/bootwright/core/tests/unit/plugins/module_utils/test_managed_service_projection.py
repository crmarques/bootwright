"""Only live, bounded settings of the qualified startup instance are projected."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    infra_service, managed_service_projection as projection, unit_content,
)


IMAGE = "registry.example.test/services/dns@sha256:" + "1" * 64
UNIT = "bootwright-test-dns"
OLD_FORWARDER = "no-resolv\nserver=192.0.2.10\n"
NEW_FORWARDER = "no-resolv\nserver=192.0.2.11\n"
PROXY = """acl bootwright_local_destinations dst 127.0.0.0/8 0.0.0.0/32 ::1/128 ::/128
acl bootwright_link_local_destinations dst 169.254.0.0/16 fe80::/10
acl bootwright_destination_1 dstdomain -n mirror.example.test
acl bootwright_port_web port 80 443
http_access deny manager
http_access deny bootwright_local_destinations
http_access deny bootwright_link_local_destinations
http_access allow bootwright_clients bootwright_destination_1 bootwright_port_web
http_access deny all
"""
NGINX = """http {
    include /etc/nginx/mime.types;
    server {
        listen 192.0.2.1:8443 ssl;
        location ~ (^|/)([.]service-[^/]+|[.]bootwright-service-owner|[.]stage(-[^/]+)?|tree[.]staging)(/|$) {
            return 404;
        }
        ssl_protocols TLSv1.3;
        location / {
            try_files $uri =404;
        }
    }
    server {
        listen 192.0.2.1:8080;
        location ^~ /private/ {
            return 404;
        }
        location ~ (^|/)([.]service-[^/]+|[.]bootwright-service-owner|[.]stage(-[^/]+)?|tree[.]staging)(/|$) {
            return 404;
        }
    }
}
"""
DISTRIBUTION = """version: 0.1
http:
  addr: 192.0.2.1:5000
  tls:
    certificate: /etc/distribution/tls/tls.crt
    key: /etc/distribution/tls/tls.key
    minimumtls: tls1.3
"""


def test_projected_settings_match_the_golden():
    golden = Path(__file__).resolve().parents[2] / "goldens/templates/infra_managed_service/service-projections.json"
    readings = {
        "artifact": projection.artifact_settings(NGINX),
        "dns": projection.dns_settings(NEW_FORWARDER + "server=/docs.example.test/192.0.2.12\n"),
        "ntp": projection.ntp_settings("cmdport 0\nserver time.example.test iburst\n"),
        "proxy": projection.proxy_settings(PROXY),
        "registry": projection.registry_settings(DISTRIBUTION),
    }
    assert readings == json.loads(golden.read_text(encoding="utf-8"))


@pytest.mark.parametrize("read, configuration", [
    (projection.dns_settings, NEW_FORWARDER + "conf-dir=/other\n"),
    (projection.dns_settings, "no-resolv\nserver=/not a zone/192.0.2.11\n"),
    (projection.ntp_settings, "server opaque:value:discard iburst\n"),
    (projection.ntp_settings, "".join("server node-%d.example.test iburst\n" % index for index in range(257))),
    (projection.proxy_settings, PROXY.replace("http_access deny all", "http_access\tallow all\nhttp_access deny all")),
    (projection.proxy_settings, PROXY.replace("mirror.example.test", "name@credential")),
    (projection.proxy_settings, PROXY.replace("127.0.0.0/8", "0.0.0.0/0")),
    (projection.registry_settings, DISTRIBUTION + '    "minimumtls": tls1.2\n'),
    (projection.artifact_settings, NGINX.replace("include /etc/nginx/mime.types;", "include /elsewhere.conf;")),
    (projection.artifact_settings, NGINX.replace("include /etc/nginx/mime.types;", "include /etc/nginx/mime.types; include /other.conf;")),
    (projection.artifact_settings, NGINX.replace("ssl_protocols TLSv1.3;", "ssl_protocols TLSv1.3;\nssl_conf_command MinProtocol TLSv1.2;")),
    (projection.artifact_settings, NGINX.replace("listen 192.0.2.1:8080;", "listen 192.0.2.1:8080 ssl;")),
    (projection.artifact_settings, NGINX.replace("    server {",
                                                 "    server { listen 192.0.2.1:8444 ssl; ssl_protocols TLSv1.2; } server {", 1)),
    (projection.artifact_settings, NGINX.replace("ssl_protocols TLSv1.3;", "").replace("http {", "http {\nssl_protocols TLSv1.3;")),
])
def test_unknown_configuration_forms_prove_no_projected_setting(read, configuration):
    assert read(configuration) is None


@pytest.fixture
def dns_container(tmp_path, monkeypatch):
    config = tmp_path / "config"
    config.mkdir()
    configuration = config / "dnsmasq.conf"
    configuration.write_text(OLD_FORWARDER)
    unit = tmp_path / (UNIT + ".container")
    template = ("[Container]\nEntrypoint=/usr/sbin/dnsmasq\nExec=--keep-in-foreground --conf-file=/etc/dnsmasq.conf\n"
                "Volume=%s:/etc/dnsmasq.conf:ro,Z\n" % configuration)
    unit.write_text(template)
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(tmp_path) + "/")
    request = {"implementation": "dns-server-dnsmasq-v1", "contentRoot": str(tmp_path), "unit": UNIT, "image": IMAGE}
    observed = {"unit": "active", "container": IMAGE, "startedAfterFiles": True}
    return unit, configuration, request, observed


def inspect_answer(unit, configuration, instance="a" * 64):
    digest = unit_content.content_digest(unit.read_text(), {str(configuration): hashlib.sha256(configuration.read_bytes()).hexdigest()})
    return [instance, "true", IMAGE, digest]


def test_an_edited_forwarder_appears_only_after_the_container_starts_with_it(dns_container):
    unit, configuration, request, observed = dns_container
    started = inspect_answer(unit, configuration)

    def runner(argv, **_kw):
        return (0, " ".join(started), "")

    first = projection.observe_projection(runner, request, observed, [str(configuration)])
    assert first["settings"]["forwarders"] == ["192.0.2.10"]
    configuration.write_text(NEW_FORWARDER)
    assert projection.observe_projection(runner, request, observed, [str(configuration)]) == {"version": "1", "image": IMAGE}
    started[:] = inspect_answer(unit, configuration, "b" * 64)
    assert projection.observe_projection(runner, request, observed, [str(configuration)])["settings"]["forwarders"] == ["192.0.2.11"]


@pytest.mark.parametrize("override", [
    "\nEnvironmentHost=true\n",
    "\nVolume=/synthetic/alternate:/etc/nginx/mime.types:ro,Z\n",
    "\n[Service]\nExecStart=/synthetic/alternate\n",
])
def test_unqualified_startup_units_do_not_release_configuration(dns_container, override):
    unit, configuration, request, observed = dns_container
    unit.write_text(unit.read_text() + override)

    def runner(argv, **_kw):
        return (0, " ".join(inspect_answer(unit, configuration)), "")

    assert projection.observe_projection(runner, request, observed, [str(configuration)]) == {"version": "1", "image": IMAGE}


def test_a_replaced_container_cannot_supply_the_first_instances_settings(dns_container):
    unit, configuration, request, observed = dns_container
    snapshots = iter([inspect_answer(unit, configuration), inspect_answer(unit, configuration, "b" * 64)])

    def runner(argv, **_kw):
        return (0, " ".join(next(snapshots)), "")

    assert projection.observe_projection(runner, request, observed, [str(configuration)]) is None


def test_route_projection_requires_only_the_frozen_incarnations_mirror():
    location = "location /mirror/example/ {"
    alias = "alias /var/lib/bootwright-hosted/sample/services/artifact-server/artifacts/public/mirror/example/ctx-" + "c" * 32 + "/;"
    configured = NGINX.replace("server {", "server {\n" + location + "\n" + alias + "\n}")
    assert projection.artifact_settings(configured, (location, alias)) == {"minVersion": "TLSv1.3"}
    assert projection.artifact_settings(configured) is None
    assert projection.artifact_settings(configured.replace("ctx-" + "c" * 32, "ctx-" + "d" * 32), (location, alias)) is None
    assert projection.artifact_settings(configured.replace(alias, alias + "\n" + alias), (location, alias)) is None


def test_projection_refuses_a_served_housekeeping_directory():
    assert projection.artifact_settings(NGINX.replace("return 404;", "return 200;", 1)) is None


def test_the_plain_listener_must_prove_the_private_subtree_is_denied():
    assert projection.artifact_settings(NGINX.replace(
        "        location ^~ /private/ {\n            return 404;\n        }\n", ""
    )) is None
