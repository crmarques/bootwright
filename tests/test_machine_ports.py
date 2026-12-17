"""Render OpenShift's machine-port calls against the installed Ansible role schemas."""

import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml


ANSIBLE = Path(__file__).resolve().parents[1] / "ansible"
ROLES = ANSIBLE / "collections/ansible_collections/bootwright/core/roles"
AGENT = ROLES / "containercluster_install_agent/tasks"


def read(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def calls(tree):
    if isinstance(tree, list):
        for item in tree:
            yield from calls(item)
    if isinstance(tree, dict):
        if "bootwright_machine_port" in tree.get("vars", {}):
            yield tree
        for value in tree.values():
            yield from calls(value)


def fixture(provider):
    port = dict(userVariable="user", verify=True, endpoint="https://test.invalid",
                pinnedUUIDVariable="uuid", pinnedSerialVariable="serial")
    if provider != "baremetal":
        port.update(mediaVolume="test")
    if provider != "kubevirt":
        port.update(passwordVariable="password")
    if provider == "baremetal":
        port.update(verification="full")
    media = dict(restoreVerification=False, removeCertificate=False,
                 enableVerification=False, trust="established")
    node = dict(machine="fixture", physical=provider == "baremetal", machinePort=port,
                controller=dict(virtualMedia=media), substrate=provider, requireTPM=False)
    if provider != "kubevirt":
        node.update(hardware=dict(interfaces=[dict(macAddress="02:00:00:00:00:01")]))
    values = dict(mediaAttempt="fixture", uuid="dGVzdA==", serial="dGVzdA==")
    if provider == "kubevirt":
        values.update(virtctl="/test")
    request = dict(deliveryKind="fetch" if provider == "baremetal" else "push",
                   imageIdentity="test", image=dict(path="/test"))
    return dict(bootwright_cluster_install_values=values,
                bootwright_cluster_install_request=request,
                bootwright_cluster_install_material=dict(user="/login", password="/secret"),
                containercluster_install_agent_node=node,
                containercluster_install_agent_keeps_hosts=False,
                bootwright_run_scratch="/tmp", containercluster_install_agent_index=0)


MACHINE = ROLES / "substrate_machine"
POWER = ROLES / "machine_power/tasks"
PORT_ENTRIES = ("power", "state_read", "media_insert", "media_eject", "controller_restart")


def tasks(tree):
    if isinstance(tree, list):
        for item in tree:
            yield from tasks(item)
    if isinstance(tree, dict):
        yield tree
        for key in ("block", "rescue", "always"):
            yield from tasks(tree.get(key, []))


def facts(tree):
    for task in tasks(tree):
        yield from (task.get("ansible.builtin.set_fact") or {})


def arm_roles():
    arms = read(MACHINE / "defaults/main.yml")["substrate_machine_arms"]
    return {arm: role.split(".")[-1] for arm, role in arms.items()}


def redfish(tree):
    return any(task.get("ansible.builtin.include_role", {}).get("name") == "bootwright.core.substrate_machine"
               and str(task["ansible.builtin.include_role"].get("tasks_from", "")).startswith("redfish_")
               for task in tasks(tree))


class AnswerTests(unittest.TestCase):
    # Proves: MACHINES-44
    def test_arms_publish_their_refusal_under_the_name_the_dispatcher_reads(self):
        dispatch = (MACHINE / "tasks/dispatch.yml").read_text(encoding="utf-8")
        self.assertIn("substrate_machine_prefix ~ '_refusal'", dispatch)
        for arm, prefix in arm_roles().items():
            for path in sorted((ROLES / prefix / "tasks").glob("*.yml")):
                for fact in facts(read(path)):
                    with self.subTest(arm=arm, file=path.name, fact=fact):
                        self.assertFalse(fact.endswith("refusal") and fact != f"{prefix}_refusal"
                                         and fact.startswith(prefix + "_"), "a refusal nothing reads")
            for entry in PORT_ENTRIES:
                path = ROLES / prefix / f"tasks/{entry}.yml"
                if not path.exists():
                    continue
                with self.subTest(arm=arm, entry=entry):
                    first = read(path)[0].get("ansible.builtin.set_fact", {})
                    self.assertEqual(first.get(f"{prefix}_refusal"), "", "an earlier entry's refusal would be republished")

    # The port answer itself carries the classified fault, so the report names
    # no arm and reaches every arm that drives Redfish.
    # Proves: MACHINES-44
    def test_every_redfish_arm_reports_its_transport_failure(self):
        driven = {arm for arm, prefix in arm_roles().items()
                  if any(redfish(read(path)) for path in (ROLES / prefix / "tasks").glob("*.yml"))}
        self.assertTrue({"baremetal", "libvirt"} <= driven)
        (report,) = read(POWER / "transport_refusal.yml")
        self.assertIn("machine_power_transport_result.transport_fault | default('', true) | length > 0", report["when"])
        self.assertFalse([condition for condition in report["when"] if ".arm" in condition])


PLUGINS = ANSIBLE / "collections/ansible_collections/bootwright/core/plugins"


class MediaTrustTests(unittest.TestCase):
    # An insert the controller refused for want of trust in the artifact
    # server reaches the runner as its own refusal, from both installers.
    # Proves: MACHINES-19, MACHINES-66
    def test_installers_name_an_untrusted_artifact_server(self):
        boot = (PLUGINS / "modules/redfish_boot.py").read_text(encoding="utf-8")
        self.assertIn("cause=failure.cause", boot)
        sources = "".join((PLUGINS / "module_utils" / name).read_text(encoding="utf-8")
                          for name in ("redfish_control.py", "redfish_remote_ca.py", "redfish_media_verification.py"))
        named = {
            "managedos": [task for task in tasks(read(ROLES / "managedos_install_anaconda/tasks/boot.yml"))
                          if (task.get("ansible.builtin.set_fact") or {}).get("managedos_install_anaconda_insert_refusal")],
            "cluster": [task for task in tasks(read(AGENT / "boot.yml"))
                        if "media-trust-unavailable" in str((task.get("ansible.builtin.set_fact") or {}).get(
                            "containercluster_install_agent_lifecycle_refusal", ""))],
        }
        for installer, found in named.items():
            with self.subTest(installer=installer):
                self.assertEqual(len(found), 1)
                (causes,) = found[0]["vars"].values()
                self.assertEqual(set(causes), {"media-verification", "media-verification-config", "trust-metadata", "trust-inventory"})
                for cause in causes:
                    self.assertIn('"%s"' % cause, sources)
        apply = (ROLES / "managedos_install_anaconda/tasks/apply.yml").read_text(encoding="utf-8")
        self.assertIn("managedos_install_anaconda_insert_refusal | default(substrate_machine_refusal", apply)
        for protocol in ("managedos_install_protocol.py", "containercluster_install_protocol.py"):
            with self.subTest(protocol=protocol):
                self.assertIn('"media-trust-unavailable"', (PLUGINS / "action" / protocol).read_text(encoding="utf-8"))

    # The installer reads the media trust from the values, which the request
    # identity of an installed host does not cover.
    # Proves: MACHINES-67
    def test_install_media_trust_is_outside_the_request_identity(self):
        defaults = read(ROLES / "managedos_install_anaconda/defaults/main.yml")
        self.assertEqual(defaults["managedos_install_anaconda_media_trust"], "{{ bootwright_os_install_values.virtualMedia }}")


class FirmwareController:
    """A controller that reports Secure Boot off and one BIOS attribute, and refuses any write."""

    def __init__(self):
        self.resources = {
            "/redfish/v1/Systems/1/SecureBoot": {"SecureBootEnable": False},
            "/redfish/v1/Systems/1/Bios": {"Attributes": {"SriovGlobalEnable": "Enabled"}},
        }
        self.writes = []

    def clock(self):
        return 0.0

    def system(self):
        return {"SecureBoot": {"@odata.id": "/redfish/v1/Systems/1/SecureBoot"},
                "Bios": {"@odata.id": "/redfish/v1/Systems/1/Bios"}, "PowerState": "Off"}

    def _read(self, url, doing):
        return self.resources[url], 200

    def __getattr__(self, name):
        def write(*args, **kwargs):
            self.writes.append(name)
            raise AssertionError("prove mode wrote through " + name)
        return write


class FirmwareTests(unittest.TestCase):
    # The request Bootwright freezes, as the firmware step reads it.
    # Proves: MACHINES-37, MACHINES-38
    def test_prove_only_compares_and_names_the_setting(self):
        sys.path.insert(0, str(ANSIBLE / "collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_firmware

        controller = FirmwareController()
        declared = {"mode": "prove", "secureBoot": True,
                    "biosAttributes": [{"name": "SriovGlobalEnable", "string": "Enabled"}]}
        outcome = redfish_firmware.converge(controller, declared)
        self.assertEqual(controller.writes, [])
        self.assertEqual(outcome["refusal"], "firmware-setting-mismatch")
        self.assertEqual(outcome["fields"], ["firmware.secureBoot"])
        controller.resources["/redfish/v1/Systems/1/SecureBoot"]["SecureBootEnable"] = True
        self.assertEqual(redfish_firmware.converge(controller, declared)["refusal"], "")


@unittest.skipUnless(shutil.which("ansible-playbook"), "ansible-playbook is not on PATH")
class PortTests(unittest.TestCase):
    def test_agent_calls(self):
        direct = {}
        for file in ("boot.yml", "release.yml"):
            for task in calls(read(AGENT / file)):
                direct[task["ansible.builtin.include_role"]["tasks_from"]] = task["vars"]
        self.assertEqual(set(direct), {"pre_boot", "boot_media", "boot_disk"})
        (shared,) = calls(read(AGENT / "port.yml"))
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        marker = Path(scratch.name) / ".bootwright-media-fixture-fixture"
        marker.write_text("f" * 64, encoding="utf-8")
        plays = []
        for provider in ("vsphere", "kubevirt", "baremetal"):
            role = ROLES / f"substrate_{provider}_machine"
            schema = read(role / "meta/argument_specs.yml")["argument_specs"]
            defaults = read(role / "defaults/main.yml") if provider == "baremetal" else {}
            checks = []
            for operation in (*direct, "media_insert", "media_eject", "power", "state_read"):
                args = dict(direct.get(operation, shared["vars"]),
                            containercluster_install_agent_port_operation=operation)
                options = schema[operation]["options"]
                provided = {key: defaults[key] for key in options if key in defaults}
                provided["bootwright_machine_port"] = "{{ bootwright_machine_port }}"
                # Execute the validator only. Never include the native role or contact its target.
                checks.append({
                    "name": f"{provider} {operation}",
                    "vars": args,
                    "ansible.builtin.validate_argument_spec": {
                        "argument_spec": options, "provided_arguments": provided,
                    },
                })
            plays.append(dict(hosts="localhost", gather_facts=False, vars=dict(fixture(provider), containercluster_install_agent_work=scratch.name), tasks=checks))

        self.run_plays(plays)

    # A libvirt machine's Redfish port takes the access the shared filter
    # builds, with no media volume, at every entry the Redfish adapter answers.
    # Proves: MACHINES-44
    def test_libvirt_redfish_calls(self):
        role = ROLES / "substrate_libvirt_machine"
        schema = read(role / "meta/argument_specs.yml")["argument_specs"]
        defaults = read(role / "defaults/main.yml")
        port = dict(userVariable="user", passwordVariable="password", caVariable="ca", verify=True,
                    endpoint="https://test.invalid", pinnedUUIDVariable="uuid", pinnedSerialVariable="serial")
        access = ("{{ fixture_port | bootwright.core.machine_port_access(fixture_material, "
                  "values={'uuid': 'dGVzdA==', 'serial': 'dGVzdA=='}) | combine(fixture_operation) }}")
        operations = dict(power=dict(power="on"), state_read=dict(media=True),
                          media_insert=dict(image_url_file="/media-url", trust="established", private=False),
                          media_eject=dict(restore_verification=False, remove_certificate=False))
        checks = []
        for entry, operation in operations.items():
            self.assertTrue(redfish(read(role / f"tasks/{entry}.yml")), entry)
            options = schema[entry]["options"]
            provided = {key: defaults[key] for key in options if key in defaults}
            provided["bootwright_machine_port"] = "{{ bootwright_machine_port }}"
            checks.append({
                "name": f"libvirt {entry}",
                "vars": {"bootwright_machine_port": access, "fixture_operation": operation},
                "ansible.builtin.validate_argument_spec": {"argument_spec": options, "provided_arguments": provided},
            })
        material = dict(user="/login", password="/secret", ca="/ca")
        self.run_plays([dict(hosts="localhost", gather_facts=False,
                             vars=dict(fixture_port=port, fixture_material=material), tasks=checks)])

    # Proves: MACHINES-44, MACHINES-45, MACHINES-63
    def test_physical_power_read(self):
        call, collect = read(ROLES / "machine_power_read/tasks/read_one.yml")
        facts = fixture("baremetal")
        node = facts["containercluster_install_agent_node"]
        values = facts["bootwright_cluster_install_values"]
        mac = node["hardware"]["interfaces"][0]["macAddress"]
        values["expectedMACsBase64"] = base64.b64encode(mac.encode()).decode()
        image = "https://media.example.test/fixture.iso"
        variables = dict(
            machine_power_read_target=dict(object="fixture", arm="baremetal", machinePort=node["machinePort"]),
            machine_power_read_readings=[],
            bootwright_machine_power_read_values=values,
            bootwright_machine_power_read_request=dict(media=True),
            bootwright_machine_power_read_material=facts["bootwright_cluster_install_material"],
            substrate_machine_port_result=dict(media=image, power="Off", media_state="foreign"),
        )
        validate = {"vars": call["vars"], "ansible.builtin.assert": {"that": [
            f"bootwright_machine_port.prove_macs | first == '{mac}'",
            "bootwright_machine_port.media",
        ]}}
        expected = hashlib.sha256(image.encode()).hexdigest()
        check = {"ansible.builtin.assert": {"that": [
            f"machine_power_read_readings[0].media_digest == '{expected}'",
            "'fixture.iso' not in machine_power_read_readings | string",
        ]}}
        self.run_plays([dict(hosts="localhost", gather_facts=False, vars=variables, tasks=[validate, collect, check])])

    def run_plays(self, plays):
        with tempfile.TemporaryDirectory() as folder:
            play = Path(folder) / "ports.json"
            play.write_text(json.dumps(plays), encoding="utf-8")
            env = dict(os.environ, ANSIBLE_CONFIG=str(ANSIBLE / "ansible.cfg"),
                       ANSIBLE_COLLECTIONS_PATH=str(ANSIBLE / "collections"),
                       ANSIBLE_HOME=folder, ANSIBLE_STDOUT_CALLBACK="default")
            subprocess.run(["ansible-playbook", "-i", "localhost,", "-c", "local", play],
                           env=env, timeout=120, check=True)


if __name__ == "__main__":
    unittest.main()
