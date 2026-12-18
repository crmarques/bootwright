"""The bound key check names each key by the reference the request gives it."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ssh_key_policy

POLICY = {"configuration": "", "hostKeyAlgorithms": "ecdsa-sha2-nistp256", "fleetKeyAlgorithms": "ssh-ed25519,rsa-sha2-512"}


# Proves: OS-72.
@pytest.mark.parametrize("ref", [
    "Secret/lifecycle-key", "Machine/metal-01/ssh-host-keys", "Machine/m/discovery-host-key", "Secret/" + "a" * 63,
])
def test_the_reference_shapes_of_installs_discovery_and_erase_are_admitted(ref):
    ssh_key_policy.check_keys(POLICY, [{"ref": ref, "type": "ecdsa-sha2-nistp256", "usage": "host"}])


@pytest.mark.parametrize("ref", [
    "lifecycle-key", "Machine/metal-01", "Machine/metal-01/host-keys/extra", "Secret/Lifecycle", "Secret/-a",
    "Secret/a-", "Secret/" + "a" * 64, "Node/a/b", "Secret/a\n", None, 7,
])
def test_any_other_reference_is_refused_as_unavailable(ref):
    with pytest.raises(ssh_key_policy.PolicyError) as refused:
        ssh_key_policy.check_keys(POLICY, [{"ref": ref, "type": "ecdsa-sha2-nistp256", "usage": "host"}])
    assert refused.value.reason == "ssh-policy-unavailable"


@pytest.mark.parametrize("ref, usage", [("Machine/metal-01/ssh-host-keys", "host"), ("Secret/lifecycle-key", "fleet")])
def test_an_excluded_key_is_named_by_its_reference_as_given(ref, usage):
    policy = dict(POLICY, hostKeyAlgorithms="ssh-ed25519", fleetKeyAlgorithms="ssh-ed25519")
    with pytest.raises(ssh_key_policy.PolicyError) as refused:
        ssh_key_policy.check_keys(policy, [{"ref": ref, "type": "ecdsa-sha2-nistp256", "usage": usage}])
    assert refused.value.reason == "ssh-policy-%s-excluded" % usage
    assert str(refused.value).startswith(ref + " key type ecdsa-sha2-nistp256 is excluded")
    assert ssh_key_policy.operator_text(str(refused.value)) == str(refused.value)


def test_an_unknown_usage_is_refused():
    with pytest.raises(ssh_key_policy.PolicyError):
        ssh_key_policy.check_keys(POLICY, [{"ref": "Secret/a", "type": "ssh-ed25519", "usage": "other"}])


def test_every_fixed_refusal_is_one_the_operator_may_read():
    for text in ssh_key_policy.REFUSALS:
        assert ssh_key_policy.operator_text(text) == text
    assert ssh_key_policy.operator_text("the SSH policy check requires a Secret name") == ""
