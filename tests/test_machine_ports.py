"""Render OpenShift's machine-port calls against the installed Ansible role schemas."""

import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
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
