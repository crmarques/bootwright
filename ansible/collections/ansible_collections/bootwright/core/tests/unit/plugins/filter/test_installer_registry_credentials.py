"""The registry credential merge never changes another credential or discloses a refusal's input."""
import base64
import json

import pytest
from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_config import merge_registry_credentials

MIRROR = {"host": "mirror.example.test:5000", "credentialsRef": "mirror", "credentialsType": "usernamePassword"}


def test_username_password_merge_preserves_original_and_password_whitespace():
    original = {"auths": {"other.example.test": {"auth": "existing"}}, "extra": True}
    result = json.loads(merge_registry_credentials(json.dumps(original), [(MIRROR, "user", " secret ")]))
    assert result["auths"][MIRROR["host"]] == {"auth": base64.b64encode(b"user: secret ").decode()}
    assert result["auths"]["other.example.test"] == original["auths"]["other.example.test"]
    assert result["extra"] is True
    again = merge_registry_credentials(json.dumps(result), [(MIRROR, "user", " secret ")])
    assert again == json.dumps(result, sort_keys=True, separators=(",", ":"))


def test_docker_config_merges_only_selected_host():
    mirror = dict(MIRROR, credentialsType="dockerConfigJson")
    docker = json.dumps({"auths": {mirror["host"]: {"auth": "selected"}, "other": {"auth": "unselected"}}})
    result = json.loads(merge_registry_credentials('{"auths":{}}', [(mirror, docker, "")]))
    assert result == {"auths": {mirror["host"]: {"auth": "selected"}}}


@pytest.mark.parametrize("original,credential", [
    ('{"auths":{"mirror.example.test:5000":{"auth":"sensitive-sentinel"}}}', "user"),
    ("sensitive-sentinel", "user"),
])
def test_refusals_never_echo_material(original, credential):
    with pytest.raises(AnsibleFilterError) as caught:
        merge_registry_credentials(original, [(MIRROR, credential, "sensitive-sentinel")])
    assert "sensitive-sentinel" not in str(caught.value)


def test_missing_host_in_docker_credential_refuses():
    with pytest.raises(AnsibleFilterError):
        merge_registry_credentials('{"auths":{}}', [(dict(MIRROR, credentialsType="dockerConfigJson"), '{"auths":{}}', "")])


IBM = {"host": "cp.icr.io", "credentialsRef": "ibm", "credentialsType": "usernamePassword"}
QUAY = {"host": "quay.example.test", "credentialsRef": "quay", "credentialsType": "dockerConfigJson"}


def test_one_credential_joins_beside_another_and_existing_auth():
    original = json.dumps({"auths": {"other.example.test": {"auth": "existing"}}})
    result = json.loads(merge_registry_credentials(original, [(MIRROR, "user", " secret "), (IBM, "cp", "entitlement")]))
    assert result["auths"][IBM["host"]] == {"auth": base64.b64encode(b"cp:entitlement").decode()}
    assert result["auths"][MIRROR["host"]] == {"auth": base64.b64encode(b"user: secret ").decode()}
    assert result["auths"]["other.example.test"] == {"auth": "existing"}


def test_two_credentials_join_in_order_and_a_docker_config_keeps_only_its_host():
    docker = json.dumps({"auths": {QUAY["host"]: {"auth": "selected"}, "other": {"auth": "unselected"}}})
    result = json.loads(merge_registry_credentials('{"auths":{}}', [(IBM, "cp", "entitlement"), (QUAY, docker, "")]))
    assert result == {"auths": {IBM["host"]: {"auth": base64.b64encode(b"cp:entitlement").decode()}, QUAY["host"]: {"auth": "selected"}}}


def test_an_identical_existing_credential_is_admitted_and_a_different_one_refused():
    existing = json.dumps({"auths": {IBM["host"]: {"auth": base64.b64encode(b"cp:entitlement").decode()}}})
    assert json.loads(merge_registry_credentials(existing, [(IBM, "cp", "entitlement")])) == json.loads(existing)
    with pytest.raises(AnsibleFilterError, match="conflicts"):
        merge_registry_credentials(existing, [(IBM, "cp", "other-sentinel")])


def test_two_declared_credentials_for_one_host_that_differ_refuse():
    with pytest.raises(AnsibleFilterError, match="conflicts"):
        merge_registry_credentials('{"auths":{}}', [(IBM, "cp", "first-sentinel"), (IBM, "cp", "second-sentinel")])


def test_no_credential_returns_the_secret_untouched():
    assert merge_registry_credentials("  {\"auths\": {}}\n", []) == "  {\"auths\": {}}\n"


@pytest.mark.parametrize("original,bindings", [
    ('{"auths":{"cp.icr.io":{"auth":"existing-sentinel"}}}', [(IBM, "cp", "entitlement-sentinel")]),
    ('{"auths":{}}', [(QUAY, "not-json-entitlement-sentinel", "")]),
    ('{"auths":{}}', [(dict(IBM, credentialsType="other"), "cp", "entitlement-sentinel")]),
])
def test_credential_refusals_never_echo_material(original, bindings):
    with pytest.raises(AnsibleFilterError) as caught:
        merge_registry_credentials(original, bindings)
    assert "sentinel" not in str(caught.value)
