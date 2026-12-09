"""The release is read back from the mirror's own layers, and the copy's oc is verified before anything is lent to it."""

import hashlib
import io
import json
import os
import ssl
import stat
import tarfile
from urllib.error import HTTPError, URLError

import pytest

from ansible_collections.bootwright.core.plugins.modules import infrastructureservices_mirror_release as mirror_release

MIRROR = "203.0.113.20:5000"
RELEASE = {"components": mirror_release.COMPONENTS, "repository": mirror_release.RELEASE, "tag": "4.21.15-x86_64", "version": "4.21.15"}
CLI, INSTALLER = "sha256:" + "1" * 64, "sha256:" + "2" * 64
CLIENT = {"checksums": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/sha256sum.txt",
          "file": "openshift-client-linux-4.21.15.tar.gz",
          "url": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/openshift-client-linux-4.21.15.tar.gz"}
AUTH = '{"auths":{"quay.io":{"auth":"cXVheTp0b2tlbg=="},"203.0.113.20:5000":{"auth":"bWlycm9yOnMzY3JldA=="}}}'


GZIP = "application/vnd.docker.image.rootfs.diff.tar.gzip"


def archive(members, mode="w:gz", fmt=tarfile.DEFAULT_FORMAT, pax=None):
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode=mode, format=fmt, pax_headers=pax or {}) as tar:
        for name, content in members.items():
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(content), 0o755
            tar.addfile(info, io.BytesIO(content))
    return data.getvalue()


def blob_digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def image_references(*components):
    tags = [{"name": name, "from": {"kind": "DockerImage", "name": repository + "@" + digest}} for name, repository, digest in components]
    return json.dumps({"kind": "ImageStream", "spec": {"tags": tags}}).encode()


class Mirror:
    """A registry holding a release whose last layer carries its image references."""

    def __init__(self, references=None, held=(CLI, INSTALLER)):
        references = references or image_references(("cli", mirror_release.COMPONENTS, CLI), ("installer", mirror_release.COMPONENTS, INSTALLER))
        base, manifests = archive({"usr/bin/true": b"x"}), archive({"release-manifests/image-references": references})
        self.blobs = {blob_digest(base): base, blob_digest(manifests): manifests}
        self.layers = [{"digest": blob_digest(base), "mediaType": GZIP}, {"digest": blob_digest(manifests), "mediaType": GZIP}]
        self.publish()
        self.held = set(held)

    def publish(self):
        body = json.dumps({"mediaType": "application/vnd.docker.distribution.manifest.v2+json", "layers": self.layers}).encode()
        self.digest = "sha256:" + hashlib.sha256(body).hexdigest()
        self.manifests = {RELEASE["tag"]: body, self.digest: body}

    def get(self, url, accept, bound):
        prefix = "https://%s/v2/%s/" % (MIRROR, mirror_release.RELEASE)
        assert url.startswith(prefix)
        kind, reference = url[len(prefix):].split("/", 1)
        if kind == "manifests":
            body = self.manifests.get(reference)
            return (200, {}, body) if body is not None else (404, {}, b"")
        return (200, {}, io.BytesIO(self.blobs[reference])) if reference in self.blobs else (404, {}, None)

    def head(self, url):
        digest = url.rsplit("/", 1)[1]
        assert url == "https://%s/v2/%s/manifests/%s" % (MIRROR, mirror_release.COMPONENTS, digest)
        return digest if digest in self.held else None


def test_a_release_held_whole_reports_every_component_and_none_missing():
    mirror = Mirror()
    digest, components, missing = mirror_release.held(mirror.get, mirror.head, MIRROR, RELEASE)
    assert digest == mirror.digest and missing == 0
    assert components == [{"name": "cli", "digest": CLI}, {"name": "installer", "digest": INSTALLER}]
    assert mirror_release.held(mirror.get, mirror.head, MIRROR, dict(RELEASE, digest=mirror.digest))[0] == mirror.digest


def test_a_component_the_mirror_lacks_is_counted_and_an_absent_release_holds_nothing():
    assert mirror_release.held(Mirror(held=(CLI,)).get, Mirror(held=(CLI,)).head, MIRROR, RELEASE)[2] == 1
    empty = Mirror()
    empty.manifests = {}
    assert mirror_release.held(empty.get, empty.head, MIRROR, RELEASE) == ("", [], 0)


def test_a_release_at_another_digest_or_naming_a_foreign_component_refuses():
    mirror = Mirror()
    pinned = "sha256:" + "f" * 64
    assert mirror_release.held(mirror.get, mirror.head, MIRROR, dict(RELEASE, digest=pinned)) == ("", [], 0), "a pin the mirror lacks is not held"
    mirror.manifests[pinned] = mirror.manifests[RELEASE["tag"]]
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.held(mirror.get, mirror.head, MIRROR, dict(RELEASE, digest=pinned))
    assert refused.value.reason == "release-digest-mismatch", "a manifest served for a pin it does not hash to"
    foreign = Mirror(references=image_references(("cli", "quay.io/example/other", CLI)))
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.held(foreign.get, foreign.head, MIRROR, RELEASE)
    assert refused.value.reason == "release-incomplete"
    bare = Mirror()
    bare.blobs[bare.layers[1]["digest"]] = archive({"release-manifests/other": b"{}"})
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.held(bare.get, bare.head, MIRROR, RELEASE)
    assert refused.value.reason == "release-incomplete", "a layer that does not hash to its digest is never read"


def damaged(change):
    mirror = Mirror()
    change(mirror)
    mirror.publish()
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.held(mirror.get, mirror.head, MIRROR, RELEASE)
    return refused.value.reason


def test_a_layer_past_its_bounds_or_in_another_form_refuses_before_it_is_read_whole(monkeypatch):
    def replace(mirror, data, media=GZIP):
        mirror.blobs[blob_digest(data)] = data
        mirror.layers[1] = {"digest": blob_digest(data), "mediaType": media}
    long_header = archive({"release-manifests/image-references": b"{}"}, fmt=tarfile.PAX_FORMAT, pax={"comment": "x" * (2 << 20)})
    assert damaged(lambda mirror: replace(mirror, long_header)) == "release-incomplete"
    assert damaged(lambda mirror: replace(mirror, archive({"a": b"b"}), "application/vnd.oci.image.layer.v1.tar+zstd")) == "release-incomplete"
    assert damaged(lambda mirror: mirror.blobs.pop(mirror.layers[1]["digest"])) == "release-incomplete"
    plain = archive({"release-manifests/image-references": image_references(("cli", mirror_release.COMPONENTS, CLI))}, mode="w")
    mirror = Mirror()
    replace(mirror, plain, "application/vnd.oci.image.layer.v1.tar")
    mirror.publish()
    assert mirror_release.held(mirror.get, mirror.head, MIRROR, RELEASE)[1] == [{"name": "cli", "digest": CLI}]
    monkeypatch.setattr(mirror_release, "MAX_EXPANDED", 1024)
    big = archive({"filler": b"0" * 8192, "release-manifests/image-references": b"{}"})
    assert damaged(lambda mirror: replace(mirror, big)) == "release-incomplete"


def test_a_read_past_its_time_bound_names_the_mirror_unreadable():
    mirror = Mirror()
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.held(mirror.get, mirror.head, MIRROR, RELEASE, budget=-1)
    assert refused.value.reason == "mirror-unreadable"


def test_a_request_for_another_release_never_reads_the_mirror():
    for release in (dict(RELEASE, repository="quay.io/example/release"), dict(RELEASE, tag="latest"), dict(RELEASE, digest="sha256:short")):
        with pytest.raises(ValueError):
            mirror_release.checked(release, MIRROR)


class Publisher:
    def __init__(self, listed=None, unreachable=False):
        self.archive = archive({"oc": b"#!oc\n", "kubectl": b"#!kubectl\n", "README.md": b"readme"})
        digest = hashlib.sha256(self.archive).hexdigest()
        self.listed = listed if listed is not None else ("%s  %s\n%s  openshift-install-linux-4.21.15.tar.gz\n" % (digest, CLIENT["file"], "0" * 64)).encode()
        self.unreachable, self.reads = unreachable, []

    def fetch(self, url, _bound):
        self.reads.append(url)
        if self.unreachable:
            raise URLError("refused")
        return io.BytesIO(self.listed if url == CLIENT["checksums"] else self.archive)


def private(tmp_path, job="bootwright-scratch-1-1"):
    scratch = tmp_path / "runs" / job / "mirror-release"
    scratch.mkdir(mode=0o700, parents=True)
    scratch.chmod(0o700)
    (tmp_path / "run").mkdir(exist_ok=True)
    return str(scratch)


def copied(fetch, scratch, pause=lambda _seconds: None):
    return mirror_release.copy_release(
        fetch, CLIENT, scratch, AUTH, "anchor", dict(RELEASE, digest=CLI), MIRROR,
        {"httpProxy": "", "httpsProxy": "", "noProxy": []}, 120, pause=pause)


@pytest.fixture(autouse=True)
def copy_custody(tmp_path, monkeypatch):
    (tmp_path / "run").mkdir(mode=0o700)
    monkeypatch.setattr(mirror_release.lent_custody, "ROOT", str(tmp_path / "run"))
    monkeypatch.setattr(mirror_release.bounded_process, "run", lambda *args, **kwargs: mirror_release.bounded_process.Result(0, b"", b""))


def test_the_copy_retries_the_same_verified_digest_with_its_auth_lease_held(tmp_path, monkeypatch):
    scratch = private(tmp_path)
    publisher, calls, delays = Publisher(), [], []
    outside = tmp_path / "kept"
    outside.write_text("kept")

    def run(argv, *, timeout, limit, environment, cwd, umask, pass_fds):
        calls.append((cwd, pass_fds))
        assert len(pass_fds) == 1 and os.fstat(pass_fds[0]).st_ino
        assert os.path.dirname(cwd) == str(tmp_path / "run")
        assert stat.S_IMODE(os.stat(cwd).st_mode) == 0o700
        assert sorted(os.listdir(scratch)) == ["oc"]
        assert stat.S_IMODE(os.stat(argv[0]).st_mode) == 0o700
        assert argv == [os.path.join(scratch, "oc"), "adm", "release", "mirror", "-a", os.path.join(cwd, "auth.json"),
                        "--from=" + RELEASE["repository"] + "@" + CLI,
                        "--to=" + MIRROR + "/" + RELEASE["components"],
                        "--to-release-image=" + MIRROR + "/" + RELEASE["repository"] + ":" + RELEASE["tag"],
                        "--insecure=false"]
        assert 0 < timeout <= 120 and limit > 0 and umask == 0o077
        assert environment["REGISTRY_AUTH_FILE"] == argv[5]
        assert environment["SSL_CERT_DIR"].split(":") == [cwd + "/trust", "/etc/pki/tls/certs", "/etc/ssl/certs"]
        assert environment["NO_PROXY"] == "203.0.113.20"
        for name in ("HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "DOCKER_CONFIG"):
            assert environment[name].startswith(cwd + "/")
        assert stat.S_IMODE(os.stat(argv[5]).st_mode) == 0o600
        with open(argv[5], encoding="utf-8") as auth:
            assert set(json.load(auth)["auths"]) == {"quay.io", MIRROR}
        with open(os.path.join(cwd, "trust", "mirror.pem"), encoding="utf-8") as anchor:
            assert anchor.read() == "anchor"
        if len(calls) == 1:
            os.symlink(str(outside), os.path.join(cwd, "home", "link"))
        return mirror_release.bounded_process.Result(int(len(calls) == 1), b"", b"")

    monkeypatch.setattr(mirror_release.bounded_process, "run", run)
    copied(publisher.fetch, scratch, pause=delays.append)
    assert publisher.reads == [CLIENT["checksums"], CLIENT["url"]]
    assert len(calls) == 2 and calls[0] == calls[1] and delays == [mirror_release.COPY_DELAY]
    assert os.listdir(tmp_path / "run") == [mirror_release.lent_custody.POOL_LOCK]
    assert outside.read_text() == "kept"


def test_the_copy_uses_the_declared_proxy_and_bypasses_the_mirror_by_address():
    egress = {"httpProxy": "", "httpsProxy": "http://proxy.example.test:3128", "noProxy": [".example.test"]}
    environment = mirror_release.copy_environment("/run/loan", egress, "[2001:db8::20]:5000")
    assert environment["HTTPS_PROXY"] == environment["https_proxy"] == egress["httpsProxy"]
    assert environment["NO_PROXY"] == environment["no_proxy"] == ".example.test,2001:db8::20"


def test_an_archive_its_publisher_does_not_list_is_never_extracted_or_lent(tmp_path):
    other, ambiguous = "%s  %s\n" % ("0" * 64, CLIENT["file"]), "%s  %s\n%s  %s\n" % ("0" * 64, CLIENT["file"], "1" * 64, CLIENT["file"])
    for listed in (other.encode(), b"", ambiguous.encode()):
        scratch = private(tmp_path / ("x" + str(len(listed))))
        with pytest.raises(mirror_release.Refused) as refused:
            copied(Publisher(listed=listed).fetch, scratch)
        assert refused.value.reason == "client-digest-mismatch"
        assert os.listdir(scratch) == [] and os.listdir(str(tmp_path / ("x" + str(len(listed))) / "run")) == [], "nothing was lent"
    scratch = private(tmp_path / "unreachable")
    with pytest.raises(mirror_release.Refused) as refused:
        copied(Publisher(unreachable=True).fetch, scratch)
    assert refused.value.reason == "client-unreachable" and os.listdir(scratch) == [] and os.listdir(str(tmp_path / "unreachable" / "run")) == []


class Flaky(Publisher):
    """A publisher whose archive read fails `failures` times, each after `partial` bytes, with the error the route reports."""

    def __init__(self, failures, error, partial=0, wrapped=False):
        super().__init__()
        self.failures, self.error, self.partial, self.wrapped = failures, error, partial, wrapped

    def fetch(self, url, bound):
        stream = super().fetch(url, bound)
        if url != CLIENT["url"] or not self.failures:
            return stream
        self.failures -= 1
        head, error, wrapped = stream.read(self.partial), self.error, self.wrapped

        class Broken:
            def read(self, size):
                if head and not getattr(self, "sent", False):
                    self.sent = True
                    return head
                if wrapped:
                    try:
                        raise error
                    except Exception as cause:
                        raise mirror_release.controller_files.refused(cause, "the publisher could not be read") from None
                raise error

            def close(self):
                pass

        return Broken()


@pytest.mark.parametrize("wrapped", [False, True])
@pytest.mark.parametrize("partial", [0, 7])
def test_a_client_download_lost_in_transport_is_read_again_into_a_clean_scratch(tmp_path, partial, wrapped):
    publisher, pauses = Flaky(2, ConnectionResetError("reset by peer"), partial, wrapped), []
    scratch = private(tmp_path)
    copied(publisher.fetch, scratch, pause=pauses.append)
    assert publisher.reads.count(CLIENT["url"]) == 3 and len(pauses) == 2
    assert os.listdir(scratch) == ["oc"]


def test_a_client_download_lost_in_every_try_refuses_after_three_and_leaves_nothing_behind(tmp_path):
    for error in (URLError(ConnectionResetError("reset")), ConnectionAbortedError("aborted")):
        base = tmp_path / type(error).__name__
        publisher, pauses = Flaky(10, error, 5), []
        scratch = private(base)
        with pytest.raises(mirror_release.Refused) as refused:
            copied(publisher.fetch, scratch, pause=pauses.append)
        assert refused.value.reason == "client-unreachable"
        assert publisher.reads.count(CLIENT["url"]) == 3 and len(pauses) == 2
        assert os.listdir(scratch) == [] and os.listdir(str(base / "run")) == []


def test_a_client_download_that_is_not_lost_in_transport_is_not_read_again(tmp_path):
    for error in (URLError("refused"), ssl.SSLCertVerificationError("bad certificate"), HTTPError(CLIENT["url"], 503, "busy", {}, None)):
        base = tmp_path / type(error).__name__
        publisher, pauses = Flaky(1, error), []
        scratch = private(base)
        with pytest.raises(Exception):
            copied(publisher.fetch, scratch, pause=pauses.append)
        assert publisher.reads.count(CLIENT["url"]) == 1 and pauses == [] and os.listdir(scratch) == []


def test_a_checksum_mismatch_is_never_read_again(tmp_path):
    publisher, pauses = Publisher(listed=("%s  %s\n" % ("0" * 64, CLIENT["file"])).encode()), []
    scratch = private(tmp_path)
    with pytest.raises(mirror_release.Refused) as refused:
        copied(publisher.fetch, scratch, pause=pauses.append)
    assert refused.value.reason == "client-digest-mismatch" and publisher.reads.count(CLIENT["url"]) == 1 and pauses == []


def test_copy_refuses_a_run_directory_another_user_could_read_or_one_already_used(tmp_path):
    shared = tmp_path / "shared"
    shared.mkdir(mode=0o755)
    shared.chmod(0o755)
    used = tmp_path / "used"
    used.mkdir(mode=0o700)
    (used / "auth.json").write_text("{}")
    for scratch in (shared, used):
        with pytest.raises(ValueError):
            copied(Publisher().fetch, str(scratch))


def test_publisher_fetch_selects_the_route_for_the_exact_url():
    from types import SimpleNamespace

    seen = []

    class Routes:
        def manager(self, route, host):
            seen.append((route, host))
            return SimpleNamespace(request=lambda *_args, **_kwargs: SimpleNamespace(status=200, headers={}))

    proxy = "http://proxy.example.test:3128"
    fetch = mirror_release.publisher_fetch({"httpProxy": "", "httpsProxy": proxy,
                                            "noProxy": ["192.0.2.0/24", "*.example.test", "exact.test:8443"]}, Routes(), 1)
    for url in ("https://192.0.2.8/client", "https://sub.example.test/client",
                "https://example.test/client", "https://exact.test/client"):
        fetch(url, 4096)
    assert seen == [(None, "192.0.2.8"), (None, "sub.example.test"), (proxy, "example.test"), (proxy, "exact.test")]


@pytest.mark.parametrize(("egress", "route"), [
    ({"noProxy": []}, None),
    ({"httpsProxy": "http://proxy.example.test:3128", "noProxy": []}, "http://proxy.example.test:3128"),
    ({"httpsProxy": "http://proxy.example.test:3128", "noProxy": ["mirror.openshift.com"]}, None),
])
def test_copy_selects_a_route_from_the_egress_go_freezes_without_its_empty_endpoints(tmp_path, monkeypatch, run_module, egress, route):
    from types import SimpleNamespace

    seen = []

    class Routes:
        def __enter__(self):
            return self

        def __exit__(self, *_exc):
            return False

        def manager(self, selected, _host):
            seen.append(selected)
            return SimpleNamespace(request=lambda *_args, **_kwargs: SimpleNamespace(status=200, headers={}))

    def copy_release(fetch, client, *_args):
        fetch(client["url"], 4096)

    reads = tmp_path / "reads"
    reads.mkdir()
    monkeypatch.setattr(mirror_release.controller_files, "Routes", Routes)
    monkeypatch.setattr(mirror_release, "copy_release", copy_release)
    result = run_module(mirror_release, {
        "mode": "copy", "release": RELEASE, "client": CLIENT, "mirror": MIRROR, "egress": egress,
        "username": "mirror", "password": "s3cret", "trust": "anchor", "auth": AUTH, "scratch": str(tmp_path / "run"),
    })
    assert result["changed"] is True and seen == [route]


def test_a_publisher_body_that_fails_mid_read_refuses_through_the_declared_route():
    from types import SimpleNamespace

    class ReadTimeoutError(Exception):
        pass

    def read(_size):
        raise ReadTimeoutError("read timed out")

    class Routes:
        def manager(self, _route, _host):
            response = SimpleNamespace(status=200, headers={}, read=read, close=lambda: None)
            return SimpleNamespace(request=lambda *_args, **_kwargs: response)

    body = mirror_release.publisher_fetch({"httpProxy": "", "httpsProxy": "", "noProxy": []}, Routes(), 1)(CLIENT["url"], 4096)
    with pytest.raises(mirror_release.controller_files.AcquisitionRefused) as refused:
        body.read(4096)
    assert str(refused.value) == "the publisher could not be read through the declared route"


def test_mirror_reads_lend_only_the_private_anchor_and_refuse_unproved_transport(tmp_path, monkeypatch):
    status, payload = 200, b"manifest"
    expected = "https://mirror.example.test/v2/release/manifests/latest"
    anchors = []

    def opened(url, **options):
        assert url == expected and options["validate_certs"] and not options["use_proxy"]
        assert options["follow_redirects"] == "none" and options["force_basic_auth"]
        assert options["url_username"] == "synthetic-user" and options["url_password"] == "synthetic-token"
        with open(options["ca_path"], encoding="utf-8") as anchor:
            assert anchor.read() == "fixture anchor"
        anchors.append(options["ca_path"])
        if status == 0:
            raise OSError("unpublished transport detail")
        if status >= 400:
            raise HTTPError(url, status, "synthetic", {}, io.BytesIO())
        body = io.BytesIO(payload)
        body.getcode = lambda: status
        body.headers = {"docker-content-digest": CLI}
        return body

    monkeypatch.setattr(mirror_release, "open_url", opened)
    with mirror_release.mirror_reads("synthetic-user", "synthetic-token", "fixture anchor", 2, str(tmp_path / "run")) as (get, head):
        assert get(expected, mirror_release.MANIFESTS, 10) == (200, {}, payload)
        assert head(expected) == CLI
        with pytest.raises(mirror_release.Refused) as too_large:
            get(expected, mirror_release.MANIFESTS, 1)
        assert too_large.value.reason == "release-incomplete"
        status = 404
        assert head(expected) is None
        assert get(expected, mirror_release.MANIFESTS, 10)[0] == 404
        for status in (503, 0):
            with pytest.raises(mirror_release.Refused) as unavailable:
                head(expected)
            assert unavailable.value.reason == "mirror-unreadable"
            assert "unpublished" not in str(unavailable.value)
    assert anchors and not any(os.path.exists(anchor) for anchor in anchors)


def test_cleaning_verification_never_follows_an_unowned_link(tmp_path, run_module):
    scratch = private(tmp_path)
    kept = tmp_path / "kept"
    kept.write_text("outside the scratch")
    os.symlink(kept, os.path.join(scratch, "link"))
    os.mkdir(os.path.join(scratch, "client"))
    with open(os.path.join(scratch, "client", "scratch"), "wb") as handle:
        handle.write(b"fixture")
    result = run_module(mirror_release, {"mode": "clean", "scratch": scratch})
    assert result["changed"] and os.listdir(scratch) == []
    assert kept.read_text() == "outside the scratch"
    os.chmod(scratch, 0o755)
    refused = run_module(mirror_release, {"mode": "clean", "scratch": scratch})
    assert refused["failed"] and "could not be safely emptied" in refused["msg"]


@pytest.mark.parametrize("shape", ["no checksum", "repeated checksum", "oversized checksum", "oversized archive", "no client", "not an archive"])
def test_copy_refuses_unusable_publisher_material_and_clears_its_stage(tmp_path, monkeypatch, shape):
    publisher = Publisher()
    if shape == "no checksum":
        publisher.listed = b""
    elif shape == "repeated checksum":
        publisher.listed *= 2
    elif shape == "oversized checksum":
        monkeypatch.setattr(mirror_release, "MAX_CHECKSUMS", 8)
    elif shape == "oversized archive":
        monkeypatch.setattr(mirror_release, "MAX_CLIENT", 8)
    elif shape in ("no client", "not an archive"):
        publisher.archive = archive({"readme": b"no client"}) if shape == "no client" else b"not a tarfile"
        publisher.listed = ("%s  %s\n" % (hashlib.sha256(publisher.archive).hexdigest(), CLIENT["file"])).encode()
    scratch = private(tmp_path)
    with pytest.raises(mirror_release.Refused) as refused:
        copied(publisher.fetch, scratch)
    assert refused.value.reason == "client-digest-mismatch"
    assert os.listdir(scratch) == [] and list((tmp_path / "run").iterdir()) == []


@pytest.mark.parametrize(("status", "encoding"), [(503, ""), (200, "gzip")])
def test_publisher_rejects_other_responses_and_closes_them(status, encoding):
    from types import SimpleNamespace

    closed = []
    response = SimpleNamespace(status=status, headers={"Content-Encoding": encoding}, close=lambda: closed.append(True))

    class Routes:
        def manager(self, _route, _host):
            return SimpleNamespace(request=lambda *_args, **_kwargs: response)

    fetch = mirror_release.publisher_fetch({"httpProxy": "", "httpsProxy": "", "noProxy": []}, Routes(), 1)
    with pytest.raises(mirror_release.Refused) as refused:
        fetch(CLIENT["url"], 4096)
    assert refused.value.reason == "client-unreachable" and closed == [True]
