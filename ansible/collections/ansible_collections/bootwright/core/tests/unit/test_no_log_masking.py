"""The actual argument specs keep public adapter vocabulary outside output masking."""

from __future__ import annotations

import importlib
from pathlib import Path

import pytest

from ansible.module_utils.basic import AnsibleModule
from ansible.module_utils.common.arg_spec import ArgumentSpecValidator
from ansible.module_utils.common.parameters import _list_no_log_values, remove_values
from ansible.template import Templar
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER, flatten

PACKAGE = "ansible_collections.bootwright.core.plugins.modules"
COLLECTION = Path(__file__).resolve().parents[2]
MODULES, ROLES = COLLECTION / "plugins" / "modules", COLLECTION / "roles"
PUBLIC_WORDS = {"selection": "tiebreaker", "yes": "true", "no": "false", "state": "absent", "version": "v1", "deadline": "120"}
PUBLIC_RESULT = {"reason": "tiebreaker-unreachable", "evidence": {"version": "tiebreaker-v1", "owner": "op-120", "state": "absent"}}
VALUE_MODULES = {"ceph_admin_credentials", "ceph_cluster", "ceph_host", "ceph_image_resolve", "managedos_disk_discovery", "physical_erase"}
MASKED_OPTIONS = {
    "ceph_admin_credentials": {"material", "output"},
    "ceph_cluster": {"material", "outputs"},
    "ceph_export": {"material", "outputs"},
    "ceph_host": {"material"},
    "ceph_image_resolve": {"material"},
    "ceph_replication": {"material"},
    "ceph_smb": {"material"},
    "containercluster_admin_credentials": {"kubeconfig", "update", "output"},
    "containercluster_media_token": {"source", "image", "presented"},
    "image_acquire": {"username", "password", "auth"},
    "infra_service_inspect": {"authorization"},
    "infrastructureservices_mirror_image": {"username", "password", "trust"},
    "infrastructureservices_mirror_release": {"username", "password", "trust", "auth"},
    "managedos_disk_discovery": {"material"},
    "managedos_provided_registration": {"ca_bundle"},
    "managedos_provided_update": {"tree_ca"},
    "physical_erase": {"material"},
    "private_file": {"content"},
    "hosted_publication_owner": {"request"},
    "redfish_boot": {"password", "installation.publication"},
    "redfish_firmware": {"password"},
    "redfish_system_inspect": {"password"},
    "redfish_system_read": {"password"},
    "substrate_kubevirt_upload": {"kubeconfig"},
}


class Captured(Exception):
    """Stop at AnsibleModule construction, before the adapter can read or act."""


def argument_spec(module):
    captured = {}

    def stop(*args, **kwargs):
        captured.update(kwargs["argument_spec"] if "argument_spec" in kwargs else args[0])
        raise Captured()

    original = module.AnsibleModule
    try:
        module.AnsibleModule = stop
        try:
            module.main()
        except Captured:
            return captured
    finally:
        module.AnsibleModule = original
    raise AssertionError(f"{module.__name__} did not construct its argument spec")


def private_cases(spec, scope=""):
    for name, option in spec.items():
        label = scope + name
        if option.get("no_log"):
            path = "/run/bootwright/private/" + label
            if option.get("type") == "dict":
                yield {name: {"file": path}}, path, label
            elif option.get("type") == "list":
                yield {name: [path]}, path, label
            else:
                yield {name: path}, path, label
        for values, path, nested in private_cases(option.get("options", {}), label + "."):
            yield {name: [values] if option.get("type") == "list" else values}, path, nested


def test_no_log_options_mask_bound_inputs_without_changing_published_fields():
    found_values, found_masks = set(), {}
    for path in sorted(MODULES.glob("*.py")):
        if path.name.startswith("_"):
            continue
        module = importlib.import_module(PACKAGE + "." + path.stem)
        if getattr(module, "AnsibleModule", None) is not AnsibleModule:
            continue
        spec = argument_spec(module)
        if "values" in spec:
            found_values.add(path.stem)
        for arguments, private, option in private_cases(spec):
            found_masks.setdefault(path.stem, set()).add(option)
            if "values" in spec:
                arguments["values"] = dict(PUBLIC_WORDS)
            hidden = _list_no_log_values(spec, arguments)
            result = remove_values(dict(PUBLIC_RESULT, private=private), hidden)
            assert result.pop("private") == "VALUE_SPECIFIED_IN_NO_LOG_PARAMETER", (path.name, option)
            assert result == PUBLIC_RESULT, (path.name, option, result)
    assert found_values == VALUE_MODULES
    assert found_masks == MASKED_OPTIONS


@pytest.mark.parametrize("role,task,module,prefix,values,reply", [
    ("storage_ceph_admin_credentials", "prepare", "ceph_admin_credentials", "ceph", {"login": "dashboard"}, {"login": "dashboard"}),
    ("storage_ceph_core", "destroy", "ceph_cluster", "ceph", {"retirement": "tiebreaker"},
     {"reason": "tiebreaker-unreachable", "evidence": {"version": "ceph-tiebreaker-v1"}}),
    ("storage_ceph_host", "observe", "ceph_host", "ceph_host", {"removal": "true"}, {"evidence": {"absent": True}}),
    ("storage_ceph_image", "resolve", "ceph_image_resolve", "ceph_image", {"egress": "{}"}, {"reason": "discovery"}),
    ("managedos_disk_discovery", "observe", "managedos_disk_discovery", "disk_discovery", {"bindingBase64": "e30="},
     {"evidence": {"version": "disk-discovery-v1", "cleaned": False}}),
    ("physical_erase", "observe", "physical_erase", "physical_erase", {"applyOperation": "op-" + "a" * 32},
     {"evidence": {"receipt": {"applyOperation": "op-" + "a" * 32}}}),
])
def test_the_role_passes_public_values_beside_its_material_files(role, task, module, prefix, values, reply):
    variable = "bootwright_" + prefix
    bound_path = "/private/run/key"
    files = {"knownHosts": bound_path}
    variables = {variable + "_values": values, variable + "_material": files}
    rendering = Templar(loader=LOADER, variables=variables)
    tasks = flatten(LOADER.load_from_file(str(ROLES / role / "tasks" / (task + ".yml")), trusted_as_template=True))
    wire = next(entry["bootwright.core." + module] for entry in tasks if "bootwright.core." + module in entry)
    parameters = {key: rendering.template(wire[key]) for key in ("values", "material")}
    assert parameters == {"values": values, "material": files}
    spec = argument_spec(importlib.import_module(PACKAGE + "." + module))
    masked = remove_values(dict(reply, file=bound_path), _list_no_log_values(spec, parameters))
    assert masked.pop("file") == "VALUE_SPECIFIED_IN_NO_LOG_PARAMETER"
    assert masked == reply


@pytest.mark.parametrize("role,entries,prefix,files,values", [
    ("substrate_vsphere_machine", ("apply", "observe", "destroy"), "substrate_vsphere",
     {"controllerUser": "/private/user", "controllerPassword": "/private/password"},
     {"operation": "op-example", "block": "machine-node", "registered": "", "pinned": "{}", "intents": "[]"}),
    ("managedos_provided_update", ("apply", "observe"), "provided_update",
     {"identity": "/private/identity", "knownHosts": "/private/known-hosts"},
     {"owner": "op-example", "ledgerContext": "lab", "ledgerOwnership": "ctx-" + "0" * 32, "ledgerOperation": "op-" + "1" * 32,
      "ledgerRollback": "false", "ledgerDestroy": "", "ledgerRelease": ""}),
    ("infra_managed_service", ("artifact_server_apply", "artifact_server_observe", "artifact_server_destroy"), "artifact_server",
     {"certificate": "/private/certificate", "privateKey": "/private/key"}, {"fingerprint": "a" * 64, "creator": "op-" + "d" * 32}),
])
def test_role_argument_validation_admits_the_split_maps(role, entries, prefix, files, values):
    material_var, values_var = "bootwright_" + prefix + "_material", "bootwright_" + prefix + "_values"
    specs = LOADER.load_from_file(str(ROLES / role / "meta" / "argument_specs.yml"))["argument_specs"]
    for entry in entries:
        validator = ArgumentSpecValidator({key: specs[entry]["options"][key] for key in (material_var, values_var)})
        assert not validator.validate({material_var: files, values_var: values}).error_messages
        assert validator.validate({material_var: files | values, values_var: {}}).error_messages
