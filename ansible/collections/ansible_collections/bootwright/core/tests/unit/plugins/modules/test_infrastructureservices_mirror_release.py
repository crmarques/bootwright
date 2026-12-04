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


def prepared(fetch, scratch, tmp_path, now=None):
    return mirror_release.prepare(fetch, CLIENT, scratch, AUTH, "anchor", secrets_base=str(tmp_path / "run"), now=now)


def test_prepare_lends_only_a_verified_oc_the_auth_document_the_anchor_and_a_private_home(tmp_path):
    scratch = private(tmp_path)
    publisher = Publisher()
    lent = prepared(publisher.fetch, scratch, tmp_path)
    assert publisher.reads == [CLIENT["checksums"], CLIENT["url"]]
    assert sorted(os.listdir(scratch)) == ["bin", "cache", "config", "data", "home", "runtime"], "no secret on the persistent disk"
    assert os.path.dirname(lent) == str(tmp_path / "run") and os.path.basename(lent).startswith("bootwright-release-")
    assert sorted(os.listdir(lent)) == ["auth.json", "trust"] and stat.S_IMODE(os.stat(lent).st_mode) == 0o700
    assert os.listdir(os.path.join(scratch, "bin")) == ["oc"], "only oc leaves the archive, which is removed"
    assert stat.S_IMODE(os.stat(os.path.join(scratch, "bin", "oc")).st_mode) == 0o700
    assert stat.S_IMODE(os.stat(os.path.join(lent, "auth.json")).st_mode) == 0o600
    assert json.loads(open(os.path.join(lent, "auth.json")).read())["auths"].keys() == {"quay.io", MIRROR}
    assert open(os.path.join(lent, "trust", "mirror.pem")).read() == "anchor"
    for name in ("home", "config", "cache", "data", "runtime"):
        assert stat.S_IMODE(os.stat(os.path.join(scratch, name)).st_mode) == 0o700


def test_prepare_sweeps_what_a_killed_copy_left_once_no_run_can_still_hold_it(tmp_path):
    scratch = private(tmp_path)
    old, recent = private(tmp_path, "bootwright-scratch-7-1"), private(tmp_path, "bootwright-scratch-8-1")
    other = tmp_path / "runs" / "bootwright-scratch-9-1" / "managedos-install"
    other.mkdir(mode=0o700, parents=True)
    os.utime(str(other), (1, 1))
    for path in (old, recent):
        open(os.path.join(path, "auth.json"), "w").close()
    stale_lent, fresh_lent = tmp_path / "run" / "bootwright-release-old", tmp_path / "run" / "bootwright-release-new"
    for path in (stale_lent, fresh_lent):
        path.mkdir(mode=0o700)
        (path / "auth.json").write_text(AUTH)
    now = 10 * 3600 + 100
    for path in (old, str(stale_lent)):
        os.utime(path, (100, 100))
    for path in (recent, str(fresh_lent)):
        os.utime(path, (now - 60, now - 60))
    prepared(Publisher().fetch, scratch, tmp_path, now=now)
    assert not os.path.exists(old) and not os.path.exists(os.path.dirname(old)), "a stale copy's scratch and its emptied job are gone"
    assert not stale_lent.exists() and fresh_lent.exists(), "only a lent directory older than any run is swept"
    assert os.path.exists(os.path.join(recent, "auth.json")) and other.exists(), "a live run and another role's scratch stay"


def test_an_archive_its_publisher_does_not_list_is_never_extracted_or_lent(tmp_path):
    other, ambiguous = "%s  %s\n" % ("0" * 64, CLIENT["file"]), "%s  %s\n%s  %s\n" % ("0" * 64, CLIENT["file"], "1" * 64, CLIENT["file"])
    for listed in (other.encode(), b"", ambiguous.encode()):
        scratch = private(tmp_path / ("x" + str(len(listed))))
        with pytest.raises(mirror_release.Refused) as refused:
            prepared(Publisher(listed=listed).fetch, scratch, tmp_path / ("x" + str(len(listed))))
        assert refused.value.reason == "client-digest-mismatch"
        assert os.listdir(scratch) == [] and os.listdir(str(tmp_path / ("x" + str(len(listed))) / "run")) == [], "nothing was lent"
    scratch = private(tmp_path / "unreachable")
    with pytest.raises(mirror_release.Refused) as refused:
        prepared(Publisher(unreachable=True).fetch, scratch, tmp_path / "unreachable")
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


def prepared_slowly(publisher, tmp_path, pauses):
    scratch = private(tmp_path)
    return scratch, mirror_release.prepare(publisher.fetch, CLIENT, scratch, AUTH, "anchor", secrets_base=str(tmp_path / "run"), pause=pauses.append)


@pytest.mark.parametrize("wrapped", [False, True])
@pytest.mark.parametrize("partial", [0, 7])
def test_a_client_download_lost_in_transport_is_read_again_into_a_clean_scratch(tmp_path, partial, wrapped):
    publisher, pauses = Flaky(2, ConnectionResetError("reset by peer"), partial, wrapped), []
    scratch, lent = prepared_slowly(publisher, tmp_path, pauses)
    assert publisher.reads.count(CLIENT["url"]) == 3 and len(pauses) == 2
    assert sorted(os.listdir(scratch)) == ["bin", "cache", "config", "data", "home", "runtime"]
    assert os.listdir(os.path.join(scratch, "bin")) == ["oc"] and sorted(os.listdir(lent)) == ["auth.json", "trust"]


def test_a_client_download_lost_in_every_try_refuses_after_three_and_leaves_nothing_behind(tmp_path):
    for error in (URLError(ConnectionResetError("reset")), ConnectionAbortedError("aborted")):
        base = tmp_path / type(error).__name__
        publisher, pauses = Flaky(10, error, 5), []
        scratch = private(base)
        with pytest.raises(mirror_release.Refused) as refused:
            mirror_release.prepare(publisher.fetch, CLIENT, scratch, AUTH, "anchor", secrets_base=str(base / "run"), pause=pauses.append)
        assert refused.value.reason == "client-unreachable"
        assert publisher.reads.count(CLIENT["url"]) == 3 and len(pauses) == 2
        assert os.listdir(scratch) == [] and os.listdir(str(base / "run")) == []


def test_a_client_download_that_is_not_lost_in_transport_is_not_read_again(tmp_path):
    for error in (URLError("refused"), ssl.SSLCertVerificationError("bad certificate"), HTTPError(CLIENT["url"], 503, "busy", {}, None)):
        base = tmp_path / type(error).__name__
        publisher, pauses = Flaky(1, error), []
        scratch = private(base)
        with pytest.raises(Exception):
            mirror_release.prepare(publisher.fetch, CLIENT, scratch, AUTH, "anchor", secrets_base=str(base / "run"), pause=pauses.append)
        assert publisher.reads.count(CLIENT["url"]) == 1 and pauses == [] and os.listdir(scratch) == []


def test_a_checksum_mismatch_is_never_read_again(tmp_path):
    publisher, pauses = Publisher(listed=("%s  %s\n" % ("0" * 64, CLIENT["file"])).encode()), []
    scratch = private(tmp_path)
    with pytest.raises(mirror_release.Refused) as refused:
        mirror_release.prepare(publisher.fetch, CLIENT, scratch, AUTH, "anchor", secrets_base=str(tmp_path / "run"), pause=pauses.append)
    assert refused.value.reason == "client-digest-mismatch" and publisher.reads.count(CLIENT["url"]) == 1 and pauses == []


def test_prepare_refuses_a_run_directory_another_user_could_read_or_one_already_used(tmp_path):
    shared = tmp_path / "shared"
    shared.mkdir(mode=0o755)
    shared.chmod(0o755)
    used = tmp_path / "used"
    used.mkdir(mode=0o700)
    (used / "auth.json").write_text("{}")
    for scratch in (shared, used):
        with pytest.raises(ValueError):
            mirror_release.prepare(Publisher().fetch, CLIENT, str(scratch), AUTH, "anchor", secrets_base=str(tmp_path))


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


def test_clean_removes_the_lent_directory_and_empties_the_run_directory_without_following_a_link(tmp_path):
    scratch = private(tmp_path)
    lent = prepared(Publisher().fetch, scratch, tmp_path)
    outside = tmp_path / "outside"
    outside.mkdir()
    (outside / "kept").write_text("kept")
    os.symlink(str(outside), os.path.join(scratch, "home", "link"))
    mirror_release.clean(scratch, lent, secrets_base=str(tmp_path / "run"))
    assert os.listdir(scratch) == [] and not os.path.exists(lent) and (outside / "kept").read_text() == "kept"
    with pytest.raises(ValueError):
        mirror_release.clean(scratch, str(outside), secrets_base=str(tmp_path / "run"))


@pytest.mark.parametrize(("egress", "route"), [
    ({"noProxy": []}, None),
    ({"httpsProxy": "http://proxy.example.test:3128", "noProxy": []}, "http://proxy.example.test:3128"),
    ({"httpsProxy": "http://proxy.example.test:3128", "noProxy": ["mirror.openshift.com"]}, None),
])
def test_prepare_selects_a_route_from_the_egress_go_freezes_without_its_empty_endpoints(tmp_path, monkeypatch, run_module, egress, route):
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

    def prepare(fetch, client, *_args):
        fetch(client["url"], 4096)
        return "/run/lent"

    reads = tmp_path / "reads"
    reads.mkdir()
    monkeypatch.setattr(mirror_release.controller_files, "Routes", Routes)
    monkeypatch.setattr(mirror_release, "checked", lambda *_args: None)
    monkeypatch.setattr(mirror_release, "mirror_reads", lambda *_args: (None, None, str(reads)))
    monkeypatch.setattr(mirror_release, "prepare", prepare)
    result = run_module(mirror_release, {
        "mode": "prepare", "release": RELEASE, "client": CLIENT, "mirror": MIRROR, "egress": egress,
        "username": "mirror", "password": "s3cret", "trust": "anchor", "auth": AUTH, "scratch": str(tmp_path / "run"),
    })
    assert result["lent"] == "/run/lent" and seen == [route]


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
