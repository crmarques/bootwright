"""A media decision trusts only the exact publication and reports only a foreign host."""

import pytest

from ansible_collections.bootwright.core.plugins.module_utils.installer_media_ownership import Decision, decide

EXPECTED = "https://artifacts.example.test:443/private/attempt-a/install.iso?revision=1"
ECHO = "https://ARTIFACTS.example.test/private/attempt-a/install.iso?revision=1"


@pytest.mark.parametrize("observed", [EXPECTED, ECHO])
def test_own_media_is_ejected(observed):
    alternatives = ["https://other.example.test/alternate/install.iso", EXPECTED]
    assert decide({"Inserted": True, "Image": observed}, alternatives) == Decision("own", True, True)


@pytest.mark.parametrize(("observed", "host"), [
    ("https://other.example.test:8443/private/other/install.iso", "https://other.example.test:8443"),
    (EXPECTED.replace("/private/", "/public/"), "https://artifacts.example.test:443"),
    (EXPECTED.replace("revision=1", "revision=2"), "https://artifacts.example.test:443"),
    (EXPECTED.replace(":443", ":8443"), "https://artifacts.example.test:8443"),
    ("", ""),
    (EXPECTED.replace(":443", ":bad"), ""),
    ("https://[2001:db8::2]/install.iso", "https://[2001:db8::2]"),
])
def test_foreign_media_is_reported_and_not_ejected(observed, host):
    assert decide({"Inserted": True, "Image": observed}, [EXPECTED]) == Decision("foreign", foreign_host=host)


def test_an_omitted_port_cannot_prove_a_nondefault_publication():
    expected = EXPECTED.replace(":443", ":8443")
    assert decide({"Inserted": True, "Image": expected}, [expected]) == Decision("own", True, True)
    assert decide({"Inserted": True, "Image": ECHO}, [expected]) == Decision(
        "foreign", foreign_host="https://artifacts.example.test",
    )


def test_a_bracketed_host_does_not_match_a_dns_name():
    expected = EXPECTED.replace("artifacts.example.test", "v1.example.test")
    observed = expected.replace("v1.example.test", "[v1.example.test]")
    assert decide({"Inserted": True, "Image": observed}, [expected]) == Decision("foreign")


def test_a_private_token_mismatch_is_foreign():
    observed = EXPECTED.replace("attempt-a", "attempt-ab")
    assert decide({"Inserted": True, "Image": observed}, [EXPECTED]) == Decision(
        "foreign", foreign_host="https://artifacts.example.test:443",
    )


@pytest.mark.parametrize("member", [{}, {"Inserted": "maybe", "Image": EXPECTED}, None])
def test_an_unknown_insertion_state_touches_nothing(member):
    assert decide(member, [EXPECTED]) == Decision("unknown")


@pytest.mark.parametrize("member", [{"Inserted": False}, {"ConnectedVia": "NotConnected"}])
def test_no_media_settles_trust_only(member):
    assert decide(member, [EXPECTED]) == Decision("none", settle_trust=True)


def test_a_report_never_carries_a_path_or_query():
    observed = "https://username:password@artifacts.example.test:443/private/foreign/install.iso?secret=value"
    result = decide({"ConnectedVia": "URI", "Image": observed}, [EXPECTED])
    assert result == Decision("foreign", foreign_host="https://artifacts.example.test:443")
    assert all(part not in repr(result) for part in ("/private/", "install.iso", "secret=value", "username", "password"))


@pytest.mark.parametrize("expected", [
    [], [EXPECTED] * 17, [None], ["relative"], ["file://artifacts.example.test/install.iso"],
    [EXPECTED.replace("://", "://username@")],
])
def test_expected_urls_are_bounded(expected):
    with pytest.raises(ValueError, match="expected"):
        decide({"Inserted": False}, expected)
