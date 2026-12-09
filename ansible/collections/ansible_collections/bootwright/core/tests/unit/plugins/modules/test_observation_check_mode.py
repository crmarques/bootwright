"""Observation entrypoints must reject effect selectors before calling native code."""

import importlib

import pytest


class Refused(Exception):
    """The module ended at its check-mode guard."""


@pytest.mark.parametrize(("name", "params"), (
    ("ceph_cluster", {"operation": "apply"}),
    ("ceph_export", {"operation": "destroy"}),
    ("ceph_host", {"operation": "apply"}),
    ("ceph_image_resolve", {"operation": "apply"}),
    ("ceph_replication", {"operation": "destroy"}),
    ("ceph_smb", {"operation": "apply"}),
    ("containercluster_install_placement", {"operation": "place"}),
    ("containercluster_media_token", {"operation": "publish"}),
    ("hosted_area", {"state": "present"}),
    ("infrastructureservices_mirror_image", {"observe": False}),
    ("infrastructureservices_mirror_release", {"mode": "copy", "release": {}, "client": {}, "mirror": "example.test:443",
                                                "egress": {"noProxy": []}, "scratch": "/tmp/run", "trust": "test", "auth": "test"}),
    ("lifecycle_scratch", {"state": "present"}),
    ("managedos_disk_discovery", {"operation": "apply"}),
    ("managedos_firewall", {"operation": "remove"}),
    ("managedos_guest_command", {}),
    ("managedos_guest_session", {"state": "present"}),
    ("managedos_host_firewall", {"operation": "apply"}),
    ("managedos_host_selinux", {"operation": "apply"}),
    ("managedos_host_selinux", {"operation": "complete"}),
    ("managedos_provided_hostname", {"operation": "apply"}),
    ("managedos_provided_registration", {"operation": "apply"}),
    ("managedos_provided_time", {"operation": "apply"}),
    ("managedos_provided_update", {"operation": "apply"}),
    ("managedos_registration", {"operation": "register"}),
    ("managedos_update", {"operation": "apply"}),
    ("physical_erase", {"phase": "start"}),
))
def test_effect_calls_refuse_check_mode(monkeypatch, name, params):
    module = importlib.import_module("ansible_collections.bootwright.core.plugins.modules." + name)

    class Module:
        check_mode = True

        def __init__(self, **kwargs):
            assert kwargs["supports_check_mode"] is True
            assert all(key in kwargs["argument_spec"] for key in params)
            self.params = params

        def fail_json(self, *, msg, **details):
            assert not details
            raise Refused(msg)

    monkeypatch.setattr(module, "AnsibleModule", Module)
    with pytest.raises(Refused, match="^check mode "):
        module.main()
