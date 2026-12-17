"""The proxy that an installed RHEL system registers through."""

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import managedos_rhsm_worker as worker
from ansible_collections.bootwright.core.plugins.modules import managedos_registration as module

PROXY = {"hostname": "proxy.example.test", "port": "3128", "scheme": "http"}
DIGEST = "a" * 64
UUID = "11111111-2222-3333-4444-555555555555"


class FakeGuest:
    def __init__(self):
        self.calls = []

    def state(self, request):
        return ("absent", False, "", None)

    def trust(self, bundle):
        self.calls.append("trust")
        return False

    def configure(self, satellite):
        self.calls.append("configure")

    def configure_proxy(self, proxy):
        self.calls.append(("proxy", proxy))

    def write(self, common, request, registering=False):
        self.calls.append("write")

    def register(self, organization, key, satellite=None):
        self.calls.append("register")
        return UUID

    def certificate(self):
        return (True, UUID)

    def release(self, release, satellite=False):
        return ""

    def repositories(self, enable, disable):
        self.calls.append("repositories")


def payload(**extra):
    return dict({"operation": "register", "request": DIGEST, "organization": "org", "activationKey": "key", "enable": [], "disable": [],
                 "release": "", "satellite": None, "proxy": None}, **extra)


class RegistrationProxy(unittest.TestCase):
    # Proves: OS-11
    def test_proxy_is_set_before_the_registration(self):
        guest = FakeGuest()
        worker.register_operation(guest, payload(proxy=PROXY))
        self.assertEqual(guest.calls.index(("proxy", PROXY)), 0)
        self.assertLess(guest.calls.index(("proxy", PROXY)), guest.calls.index("register"))

    # Proves: OS-11
    def test_no_proxy_leaves_the_configuration_alone(self):
        guest = FakeGuest()
        worker.register_operation(guest, payload())
        self.assertFalse([call for call in guest.calls if isinstance(call, tuple)])

    # Proves: OS-11
    def test_a_malformed_proxy_is_refused(self):
        for bad in ({"hostname": "proxy.example.test", "port": "3128"},
                    dict(PROXY, scheme="https"),
                    dict(PROXY, port="0"),
                    dict(PROXY, port="70000"),
                    dict(PROXY, port="80; rm"),
                    dict(PROXY, hostname="user@proxy.example.test"),
                    dict(PROXY, hostname="proxy example"),
                    dict(PROXY, extra="x"),
                    "http://proxy.example.test:3128"):
            with self.assertRaises(worker.Refused, msg=str(bad)):
                worker.proxy_of(bad)
        self.assertIsNone(worker.proxy_of(None))
        self.assertEqual(worker.proxy_of(PROXY), PROXY)

    # Proves: OS-11
    def test_the_guest_writes_the_proxy_with_subscription_manager(self):
        calls = []
        guest = worker.Guest(run=lambda argv, ceiling: calls.append(argv) or 0)
        guest.configure_proxy(PROXY)
        self.assertEqual(calls, [[worker.SUBSCRIPTION_MANAGER, "config", "--server.proxy_hostname=proxy.example.test",
                                  "--server.proxy_port=3128", "--server.proxy_scheme=http"]])
        for code, reason in ((None, "registration-unavailable"), (1, "registration-unavailable")):
            with self.assertRaises(worker.Refused) as caught:
                worker.Guest(run=lambda argv, ceiling, code=code: code).configure_proxy(PROXY)
            self.assertEqual(caught.exception.reason, reason)

    # Proves: OS-11
    def test_the_module_sends_the_proxy_only_complete_and_only_to_register(self):
        params = {"operation": "register", "proxy_hostname": "proxy.example.test", "proxy_port": "3128", "proxy_scheme": "http"}
        self.assertEqual(module.proxy_of(params), PROXY)
        self.assertIsNone(module.proxy_of({}))
        with self.assertRaises(module.ArgumentError):
            module.check_arguments(dict(params, proxy_scheme=None, request=DIGEST, timeout=60, organization_file="a", activation_key_file="b"))
        with self.assertRaises(module.ArgumentError):
            module.check_arguments(dict(params, operation="inspect", request=DIGEST, timeout=60))


if __name__ == "__main__":
    unittest.main()
