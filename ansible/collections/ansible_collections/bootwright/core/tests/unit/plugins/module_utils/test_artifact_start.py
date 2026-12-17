"""Artifact readback proves the daemon started from each file it consumes."""
from __future__ import annotations

import hashlib

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import artifact_server, infra_service, unit_content


@pytest.mark.parametrize("https", [False, True])
@pytest.mark.parametrize("bad", [None, "unit", "config", "certificate", "key", "unreadable", "start"])
def test_artifact_start_covers_only_consumed_files(monkeypatch, https, bad):
    root = "/synthetic/artifact"
    unit = "/etc/containers/systemd/example.container"
    paths = {unit: "unit", root + "/config/nginx.conf": "config"}
    if https:
        paths.update({root + "/tls/server.crt": "certificate", root + "/tls/server.key": "key"})
    seen = []

    def read(path):
        seen.append(path)
        assert path in paths
        if bad == "unreadable":
            raise OSError("synthetic unavailable file")
        return ("published %s%s\n" % (paths[path], " again" if paths[path] == bad else "")).encode()

    started = unit_content.content_digest("published unit\n", {
        path: hashlib.sha256(("published %s\n" % name).encode()).hexdigest() for path, name in paths.items() if name != "unit"})

    def runner(argv, **options):
        assert argv[-1] == "example"
        assert argv[-2] == '{{index .Config.Labels "run-content-sha256"}}'
        return (1, "", "") if bad == "start" else (0, started, "")

    monkeypatch.setattr(infra_service, "unit_state", lambda *args: "active")
    monkeypatch.setattr(artifact_server, "digest_file", lambda *args: "a" * 64)
    monkeypatch.setattr(infra_service, "container_image", lambda *args: "image")
    monkeypatch.setattr(infra_service, "container_present", lambda *args: True)
    monkeypatch.setattr(artifact_server.os.path, "isdir", lambda *args: True)
    monkeypatch.setattr(infra_service, "read_regular", read)
    request = {"unit": "example", "contentRoot": root, "listeners": [{"protocol": "https" if https else "http"}]}
    observation = artifact_server.observe(runner, request)
    expected = bad is None or not https and bad in ("certificate", "key")
    assert observation["startedAfterFiles"] is expected
    if expected:
        assert set(seen) == set(paths)


def test_a_host_without_podman_holds_no_artifact_container():
    def without_podman(argv, check_rc=False, environ_update=None, handle_exceptions=True):
        assert argv[0] == infra_service.PODMAN and handle_exceptions is False
        raise FileNotFoundError(2, "No such file or directory", infra_service.PODMAN)

    assert infra_service.container_image(without_podman, "example") == ""
    assert infra_service.container_present(without_podman, "example") is False
