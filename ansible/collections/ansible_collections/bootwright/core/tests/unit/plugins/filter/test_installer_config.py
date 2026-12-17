"""The install configuration writer refuses without disclosing a path or a secret."""
import base64
import json

import pytest
from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_config import installer_config as render_installer_config

REQUEST = {"installConfig": {"metadata": {"name": "ocp"}, "pullSecret": "", "sshKey": ""}}


def material(tmp_path, **files):
    bound = {}
    for key, text in dict({"pullSecret": '{"auths": {}}\n'}, **files).items():
        (tmp_path / key).write_text(text)
        bound[key] = str(tmp_path / key)
    return bound


def installer_config(request, files):
    return render_installer_config(request, files, {"sshKey": "ssh-ed25519 AAAA core"})


def test_a_selected_trust_bundle_the_runner_did_not_bind_refuses(tmp_path):
    with pytest.raises(AnsibleFilterError, match="trust bundle is not bound"):
        installer_config(dict(REQUEST, trustBundleRefs=["ca"]), material(tmp_path))


def test_a_bound_file_that_cannot_be_read_names_no_path(tmp_path):
    bound = material(tmp_path)
    bound["pullSecret"] = str(tmp_path / "missing-secret-path")
    with pytest.raises(AnsibleFilterError) as refused:
        installer_config(REQUEST, bound)
    assert "missing-secret-path" not in str(refused.value)


def test_a_registry_credential_that_does_not_parse_discloses_nothing(tmp_path):
    declared = [{"host": "mirror.example.test", "credentialsRef": "mirror", "credentialsType": "dockerConfigJson"}]
    with pytest.raises(AnsibleFilterError) as refused:
        installer_config(dict(REQUEST, registryCredentials=declared), material(tmp_path, registryCredential0Auth="not-json-s3cret"))
    assert "s3cret" not in str(refused.value)


def test_the_frozen_request_is_never_changed(tmp_path):
    request = dict(REQUEST, installConfig=dict(REQUEST["installConfig"]))
    installer_config(request, material(tmp_path))
    assert request["installConfig"] == REQUEST["installConfig"]


def test_declared_registry_credentials_join_the_pull_secret_in_order(tmp_path):
    declared = [{"host": "mirror.example.test", "credentialsRef": "mirror", "credentialsType": "usernamePassword"},
                {"host": "cp.icr.io", "credentialsRef": "ibm", "credentialsType": "usernamePassword"},
                {"host": "quay.example.test", "credentialsRef": "quay", "credentialsType": "dockerConfigJson"}]
    docker = json.dumps({"auths": {"quay.example.test": {"auth": "quay-auth"}}})
    bound = material(tmp_path, registryCredential0Username="mirror", registryCredential0Password="mirror-pass",
                     registryCredential1Username="cp", registryCredential1Password="entitlement", registryCredential2Auth=docker)
    rendered = installer_config(dict(REQUEST, registryCredentials=declared), bound)
    pull_secret = json.loads(json.loads(rendered)["pullSecret"])["auths"]
    assert pull_secret == {"mirror.example.test": {"auth": base64.b64encode(b"mirror:mirror-pass").decode()},
                           "cp.icr.io": {"auth": base64.b64encode(b"cp:entitlement").decode()},
                           "quay.example.test": {"auth": "quay-auth"}}


def test_a_declared_registry_credential_the_runner_did_not_bind_refuses(tmp_path):
    declared = [{"host": "cp.icr.io", "credentialsRef": "ibm", "credentialsType": "usernamePassword"}]
    with pytest.raises(AnsibleFilterError, match="registry credential is not bound"):
        installer_config(dict(REQUEST, registryCredentials=declared), material(tmp_path))


def test_a_registry_credential_that_conflicts_discloses_nothing(tmp_path):
    declared = [{"host": "cp.icr.io", "credentialsRef": "ibm", "credentialsType": "usernamePassword"}]
    bound = material(tmp_path, registryCredential0Username="cp", registryCredential0Password="entitlement-s3cret")
    (tmp_path / "pullSecret").write_text('{"auths": {"cp.icr.io": {"auth": "existing-s3cret"}}}\n')
    with pytest.raises(AnsibleFilterError) as refused:
        installer_config(dict(REQUEST, registryCredentials=declared), bound)
    assert "s3cret" not in str(refused.value)
