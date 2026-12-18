"""The ssh_policy_refusal filter prints only the bound key check's own refusal text."""

from __future__ import annotations

import pytest
from ansible.errors import AnsibleFilterError

from ansible_collections.bootwright.core.plugins.filter.ssh_policy_refusal import LEAD, ssh_policy_refusal
from ansible_collections.bootwright.core.plugins.module_utils import ssh_key_policy

POLICY = {"configuration": "", "hostKeyAlgorithms": "ssh-ed25519", "fleetKeyAlgorithms": "ssh-ed25519"}


def raised(keys, policy=POLICY):
    with pytest.raises(ssh_key_policy.PolicyError) as refused:
        ssh_key_policy.check_keys(policy, keys)
    return str(refused.value)


# Proves: OS-72.
@pytest.mark.parametrize("keys", [
    [{"ref": "Machine/metal-01/ssh-host-keys", "type": "ecdsa-sha2-nistp256", "usage": "host"}],
    [{"ref": "Secret/lifecycle-key", "type": "ssh-rsa", "usage": "fleet"}],
    [{"ref": "Machine/metal-01", "type": "ssh-ed25519", "usage": "host"}],
])
def test_each_refusal_of_the_check_reaches_the_message(keys):
    text = raised(keys)
    assert ssh_policy_refusal({"failed": True, "msg": text}) == LEAD + ": " + text


@pytest.mark.parametrize("message", [
    None, "", "Secret/value key type", "Secret/a key type ssh-rsa is excluded by the placement host SSH host key policy",
    "Secret/A key type ssh-rsa is excluded by the placement host SSH host key policy; nothing was booted",
    "Secret/a key type ssh-dss is excluded by the placement host SSH host key policy; nothing was booted",
    "native output \x1b[31m",
])
def test_any_other_text_stays_out(message):
    assert ssh_policy_refusal({"failed": True, "msg": message}) == LEAD


def test_only_a_registered_result_is_judged():
    with pytest.raises(AnsibleFilterError):
        ssh_policy_refusal("Secret/a")
