"""The release's signatures are verified with the declared signers through skopeo alone, in private scratch, before any copy.

skopeo is stubbed by a runner that records each argv and environment and answers
as skopeo does for the case. Fixed public-key fixtures let the same tests run
on the managed-host Python without a key-generation library.
"""

from __future__ import annotations

import base64
import hashlib
import json
import os
import secrets

import pytest

from ansible_collections.bootwright.core.plugins.modules import infrastructureservices_mirror_release_signature as module

MANIFEST = '{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","layers":[]}'
DIGEST = "sha256:" + hashlib.sha256(MANIFEST.encode()).hexdigest()
IDENTITY = module.RELEASE + ":4.21.15-x86_64"
RELEASE = {"components": "quay.io/openshift-release-dev/ocp-v4.0-art-dev", "repository": module.RELEASE, "tag": "4.21.15-x86_64", "version": "4.21.15"}
EGRESS = {"httpProxy": "", "httpsProxy": "http://proxy.example.test:3128", "noProxy": [".example.test"]}
LOOKASIDE = "openshift-release-dev/ocp-release@sha256=" + DIGEST[7:]


SIGSTORE_KEY = """-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE9SgEOcEoTN0D/CO3JG80eDfkh6KZ
Yi9AdANX0Uj2ENE1Gv/ZXRXHx5UPRoG59Du1s3PcdqXRRMNiKFd3g16DDQ==
-----END PUBLIC KEY-----
"""
SECOND_SIGSTORE_KEY = """-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEFViOkeJEV54JNiaL41C4WhNmG5Nb
QOyhYPjvVCDeue54IkfR30C8fyvUNY/5/ha1RzhhH80/kDdUF5jXulw+Tg==
-----END PUBLIC KEY-----
"""


def openpgp_key():
    packet = b"\x99" + secrets.token_bytes(64)
    return "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + base64.b64encode(packet).decode("ascii") + "\n-----END PGP PUBLIC KEY BLOCK-----\n"


def signature(*signers):
    return {"identity": IDENTITY, "stores": list(module.STORES), "signers": list(signers)}


class Skopeo:
    """A stand-in for /usr/bin/skopeo: inspect serves MANIFEST, and each copy answers by its policy's requirement type.

    Each copy records its argv, environment, policy and the simple signatures staged in the lookaside its
    registries.d names, as skopeo would read them.
    """

    def __init__(self, copy=(0, ""), inspect=None):
        self.copy, self.inspect, self.calls = copy, inspect, []

    def __call__(self, argv, seconds, environment):
        self.calls.append((list(argv), dict(environment)))
        command = next(word for word in argv[1:] if word in ("inspect", "copy"))
        if command == "inspect":
            return self.inspect or (0, MANIFEST, "")
        with open(argv[argv.index("--policy") + 1], encoding="utf-8") as stream:
            policy = json.load(stream)
        registries = argv[argv.index("--registries.d") + 1]
        with open(os.path.join(registries, "release.yaml"), encoding="utf-8") as stream:
            entry = json.load(stream)["docker"][module.RELEASE]
        staged = []
        if "lookaside" in entry:
            directory = os.path.join(entry["lookaside"][len("file://"):], LOOKASIDE)
            staged = [open(os.path.join(directory, name), "rb").read() for name in sorted(os.listdir(directory))]
        self.calls[-1] += (policy, entry, staged)
        kind = policy["transports"]["docker"][module.RELEASE][0]["type"]
        code, errors = self.copy.get(kind, (0, "")) if isinstance(self.copy, dict) else self.copy
        return code, "", errors


class Stores:
    """Signature stores answering by URL prefix: a list of signatures, or unreachable; an absent prefix holds none."""

    def __init__(self, answers):
        self.answers, self.urls = answers, []

    def __call__(self, url):
        self.urls.append(url)
        for prefix, answer in self.answers.items():
            if url.startswith(prefix):
                if answer == "unreachable":
                    raise module.Unreachable(url)
                number = int(url.rsplit("-", 1)[1])
                return answer[number - 1] if number <= len(answer) else None
        return None


@pytest.fixture(name="scratch")
def private_scratch(tmp_path):
    path = tmp_path / "mirror-release"
    path.mkdir(mode=0o700)
    return str(path)


def verified(skopeo, stores, scratch, release=None, *signers):
    return module.verify(skopeo, stores, release or RELEASE, signature(*signers), scratch, EGRESS,
                         drop_ins=os.path.join(os.path.dirname(scratch), "no-drop-ins"))


def sigstore(name="release"):
    return {"name": name, "type": "sigstoreSigned", "keyData": SECOND_SIGSTORE_KEY if name == "second" else SIGSTORE_KEY}


def simple(name="legacy"):
    return {"name": name, "type": "signedBy", "keyData": openpgp_key()}


def test_the_module_main_returns_the_verified_digest_and_signer(run_module, monkeypatch, scratch, tmp_path):
    skopeo = Skopeo()
    verify = module.verify

    def without_host_drop_ins(run, fetch, release, signed, run_directory, egress):
        return verify(run, fetch, release, signed, run_directory, egress, drop_ins=str(tmp_path / "no-drop-ins"))

    monkeypatch.setattr(module, "verify", without_host_drop_ins)
    monkeypatch.setattr(module, "skopeo_runner", skopeo)
    result = run_module(module, {"release": RELEASE, "signature": signature(sigstore()),
                                 "egress": EGRESS, "scratch": scratch})
    assert result["changed"] is False
    assert result["digest"] == DIGEST and result["signer"] == "release"
    assert len(skopeo.calls) == 2


def test_a_sigstore_signature_of_a_declared_key_verifies_under_a_policy_naming_that_key_and_the_versions_tag(scratch):
    signer = sigstore()
    skopeo = Skopeo()
    assert verified(skopeo, Stores({}), scratch, None, signer) == {"digest": DIGEST, "signer": "release"}
    argv, _environment, policy, entry, _staged = skopeo.calls[1]
    assert argv[-2:] == ["docker://%s@%s" % (module.RELEASE, DIGEST), "dir:" + os.path.join(scratch, "signature", "verified")]
    assert policy == {"default": [{"type": "reject"}], "transports": {"docker": {module.RELEASE: [{
        "type": "sigstoreSigned", "keyData": base64.b64encode(signer["keyData"].encode()).decode(),
        "signedIdentity": {"type": "exactReference", "dockerReference": IDENTITY}}]}}}
    assert entry == {"use-sigstore-attachments": True}
    assert os.listdir(scratch) == []


def test_a_simple_signature_is_staged_in_the_lookaside_layout_and_verified_under_a_signed_by_policy(scratch):
    signer = simple()
    skopeo = Skopeo()
    stores = Stores({module.STORES[0]: [b"first", b"second"], module.STORES[1]: [b"second", b"third"]})
    assert verified(skopeo, stores, scratch, None, signer) == {"digest": DIGEST, "signer": "legacy"}
    argv, _environment, policy, entry, staged = skopeo.calls[1]
    assert policy["transports"]["docker"][module.RELEASE] == [{
        "type": "signedBy", "keyType": "GPGKeys", "keyData": base64.b64encode(signer["keyData"].encode()).decode(),
        "signedIdentity": {"type": "exactReference", "dockerReference": IDENTITY}}]
    assert entry == {"lookaside": "file://" + os.path.join(scratch, "signature", "lookaside")}
    assert staged == [b"first", b"second", b"third"]
    assert argv[-2] == "docker://%s@%s" % (module.RELEASE, DIGEST)
    assert os.listdir(scratch) == []


def test_a_bad_signature_refuses_before_the_copy(scratch):
    skopeo = Skopeo(copy=(1, "Source image rejected: None of the signatures were accepted, reasons: cryptographic signature verification failed"))
    with pytest.raises(module.Refused) as refused:
        verified(skopeo, Stores({}), scratch, None, sigstore())
    assert refused.value.reason == "signature-invalid" and os.listdir(scratch) == []
    skopeo = Skopeo(copy=(1, "Source image rejected: Malformed packet: Truncated packet"))
    with pytest.raises(module.Refused) as refused:
        verified(skopeo, Stores({module.STORES[0]: [b"tampered"]}), scratch, None, simple())
    assert refused.value.reason == "signature-invalid" and os.listdir(scratch) == []


def test_a_wrong_identity_refuses(scratch):
    rejected = (1, 'Source image rejected: None of the signatures were accepted, reasons: Signature for identity "%s:4.21.14-x86_64" is not accepted; '
                   'cryptographic signature verification failed: crypto/rsa: verification error' % module.RELEASE)
    with pytest.raises(module.Refused) as refused:
        verified(Skopeo(copy=rejected), Stores({}), scratch, None, sigstore())
    assert refused.value.reason == "signature-identity"
    with pytest.raises(module.Refused) as refused:
        verified(Skopeo(copy=rejected), Stores({module.STORES[0]: [b"signed"]}), scratch, None, simple())
    assert refused.value.reason == "signature-identity"


def test_a_missing_signature_refuses(scratch):
    skopeo = Skopeo(copy=(1, "Source image rejected: A signature was required, but no signature exists"))
    with pytest.raises(module.Refused) as refused:
        verified(skopeo, Stores({}), scratch, None, sigstore())
    assert refused.value.reason == "signature-missing"
    stores, skopeo = Stores({}), Skopeo()
    with pytest.raises(module.Refused) as refused:
        verified(skopeo, stores, scratch, None, simple())
    assert refused.value.reason == "signature-missing" and len(skopeo.calls) == 1
    assert stores.urls == ["%s/sha256=%s/signature-1" % (store, DIGEST[7:]) for store in module.STORES]


def test_an_unreachable_source_refuses(scratch):
    stores = Stores({module.STORES[0]: "unreachable", module.STORES[1]: "unreachable"})
    skopeo = Skopeo()
    with pytest.raises(module.Refused) as refused:
        verified(skopeo, stores, scratch, None, simple())
    assert refused.value.reason == "signature-unreachable" and len(skopeo.calls) == 1
    with pytest.raises(module.Refused) as refused:
        verified(Skopeo(inspect=(1, "", "pinging container registry quay.io: dial tcp: i/o timeout")), Stores({}), scratch, None, sigstore())
    assert refused.value.reason == "signature-unreachable"
    with pytest.raises(module.Refused) as refused:
        verified(Skopeo(copy=(1, "reading signatures: dial tcp: lookup quay.io: no such host")), Stores({}), scratch, None, sigstore())
    assert refused.value.reason == "signature-unreachable"


def test_the_second_store_is_read_when_the_first_does_not_answer(scratch):
    stores = Stores({module.STORES[0]: "unreachable", module.STORES[1]: [b"signed"]})
    skopeo = Skopeo()
    assert verified(skopeo, stores, scratch, None, simple()) == {"digest": DIGEST, "signer": "legacy"}
    assert stores.urls[0].startswith(module.STORES[0]) and stores.urls[1:] == ["%s/sha256=%s/signature-%d" % (module.STORES[1], DIGEST[7:], number)
                                                                               for number in (1, 2)]
    assert skopeo.calls[-1][4] == [b"signed"]


def test_a_digest_release_is_verified_too(scratch):
    pinned = dict(RELEASE, digest=DIGEST)
    skopeo = Skopeo()
    assert verified(skopeo, Stores({}), scratch, pinned, sigstore())["digest"] == DIGEST
    assert skopeo.calls[0][0][-1] == "docker://%s@%s" % (module.RELEASE, DIGEST) and len(skopeo.calls) == 2
    with pytest.raises(module.Refused) as refused:
        verified(Skopeo(), Stores({}), scratch, dict(RELEASE, digest="sha256:" + "f" * 64), sigstore())
    assert refused.value.reason == "release-digest-mismatch"


def test_the_first_declared_signer_that_verifies_is_named(scratch):
    skopeo = Skopeo(copy={"sigstoreSigned": (1, "cryptographic signature verification failed")})
    assert verified(skopeo, Stores({module.STORES[0]: [b"signed"]}), scratch, None, sigstore(), simple()) == {"digest": DIGEST, "signer": "legacy"}
    skopeo = Skopeo()
    assert verified(skopeo, Stores({}), scratch, None, sigstore("first"), sigstore("second"))["signer"] == "first" and len(skopeo.calls) == 2


def test_verification_reads_no_host_containers_config(scratch):
    skopeo = Skopeo(copy={"sigstoreSigned": (1, "cryptographic signature verification failed")})
    verified(skopeo, Stores({module.STORES[0]: [b"signed"]}), scratch, None, sigstore(), simple())
    private = os.path.join(scratch, "signature") + "/"
    for call in skopeo.calls:
        argv, environment = call[0], call[1]
        assert argv[0] == module.SKOPEO and not any("/etc/" in value for value in argv + list(environment.values())), argv
        for name in ("HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
                     "TMPDIR", "CONTAINERS_CONF", "CONTAINERS_REGISTRIES_CONF"):
            assert environment[name].startswith(private), name
        assert environment["HTTPS_PROXY"] == "http://proxy.example.test:3128" and environment["NO_PROXY"] == ".example.test"
        assert not any(name in environment for name in ("REGISTRY_AUTH_FILE", "DOCKER_CONFIG", "GNUPGHOME"))
        assert not any("auth" in value for value in argv if value.startswith("--")), argv
        for flag in ("--policy", "--registries.d", "--registries-conf", "--tmpdir"):
            assert argv[argv.index(flag) + 1].startswith(private), flag
        assert "--no-creds" in argv or "--src-no-creds" in argv
        assert ("--cert-dir" if "inspect" in argv else "--src-cert-dir") in argv


def test_a_host_drop_in_that_configures_the_release_registry_refuses_before_any_run(scratch, tmp_path):
    """skopeo 1.22 reads /etc/containers/registries.conf.d beside --registries-conf and offers no option to skip it."""
    drop_ins = tmp_path / "registries.conf.d"
    drop_ins.mkdir()
    (drop_ins / "000-shortnames.conf").write_text('[aliases]\n  "fedora" = "registry.fedoraproject.org/fedora"\n  "quay" = "quay.io/x/y"\n')
    (drop_ins / "010-other.conf").write_text('[[registry]]\nprefix = "registry.example.test"\nlocation = "mirror.example.test"\n')
    (drop_ins / "020-notes.txt").write_text('[[registry]]\nlocation = "quay.io"\n')
    skopeo = Skopeo()
    assert module.verify(skopeo, Stores({}), RELEASE, signature(sigstore()), scratch, EGRESS, drop_ins=str(drop_ins))["digest"] == DIGEST
    for content in ('[[registry]]\nprefix = "quay.io"\nlocation = "mirror.example.test/quay"\ninsecure = true\n',
                    "[[registry]]\nlocation='quay.io/openshift-release-dev'\n", '[[registry]]\nprefix = "*.io"\nlocation = "mirror.example.test"\n',
                    'registry = [{ location = "QUAY.IO", blocked = true }]\n', '[registries.insecure]\nregistries = ["quay.io"]\n'):
        (drop_ins / "500-redirect.conf").write_text(content)
        skopeo = Skopeo()
        with pytest.raises(module.Refused) as refused:
            module.verify(skopeo, Stores({}), RELEASE, signature(sigstore()), scratch, EGRESS, drop_ins=str(drop_ins))
        assert refused.value.reason == "registry-configuration" and "500-redirect.conf" in str(refused.value), content
        assert skopeo.calls == [] and os.listdir(scratch) == []
    assert module.DROP_INS == "/etc/containers/registries.conf.d"
    assert module.verify(Skopeo(), Stores({}), RELEASE, signature(sigstore()), scratch, EGRESS, drop_ins=str(tmp_path / "absent"))["digest"] == DIGEST


def test_a_request_naming_another_identity_store_or_signer_shape_is_refused_before_any_run(scratch):
    good = sigstore()
    for changed in (dict(signature(good), identity=module.RELEASE + ":4.21.14-x86_64"), dict(signature(good), stores=["https://example.test/signatures"]),
                    signature(), signature(good, good), signature(dict(good, type="signedBy")), signature(dict(good, fingerprints=[])),
                    signature(dict(good, name="Release")), signature(dict(simple(), keyData=good["keyData"])),
                    signature(*[sigstore("s%d" % number) for number in range(module.MAX_SIGNERS + 1)])):
        skopeo = Skopeo()
        with pytest.raises(ValueError):
            module.verify(skopeo, Stores({}), RELEASE, changed, scratch, EGRESS)
        assert skopeo.calls == [] and os.listdir(scratch) == []
