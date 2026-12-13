"""Run one KubeVirt arm operation against the host cluster, on the controller.

The controller is every KubeVirt effect's placement: it holds the lent
kubeconfig, and this plugin reads it, accepts or refuses its form before any
request, and speaks the host's API through the collection's bounded client. The
one process the arm runs, virtctl image-upload, runs through the paired upload
module. Nothing this returns carries the kubeconfig, a token or a key; every
result is censored.
"""

from __future__ import annotations

import base64
import os
import re
import tempfile
import time

from ansible.module_utils.common.yaml import yaml_load
from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_fault
from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_machine as arm
from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_bootstrap, kubevirt_root_reset, kubevirt_seed, kubevirt_template
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_api import Answered, Client, Refused, Unanswered, UnverifiedServer, load
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_causes import failure

BLOCKS = ("proof", "apply", "observe", "destroy")
ROOT = ("root_reset", "root_read")
SEED = ("seed_attach", "seed_start", "seed_stop", "seed_withdraw", "seedless_start")
PORTS = ("pre_boot", "state_read", "power", "boot_media", "boot_disk", "media_insert", "media_eject")
READ_BLOCKS_AND_PORTS = ("proof", "observe", "state_read", "pre_boot")
UPLOAD_SECONDS = 1200


def connect(kubeconfig, scratch, transport=None):
    return Client(load(kubeconfig, yaml_load), scratch=scratch, transport=transport)


def block(operation, client, arguments, clock=time.time, sleep=time.sleep):
    """One block operation: its evidence and whether it changed anything."""
    request = arguments["request"]
    host = arm.Host(client, request["namespace"], clock() + int(arguments.get("seconds", 600)), clock, sleep)
    if operation == "proof":
        evidence = arm.proof(client, request, clock, sleep)
        if evidence["postcondition"] and request.get("templateSnapshots"):
            prove_template_snapshots(client, request, evidence)
        return False, evidence
    if operation == "observe" and arguments.get("power_only"):
        return False, arm.observe_power(host, request)
    context = {"operation": arguments["apply_operation"], "block": arguments["block"], "registered": arguments["registered"],
               "pinned": arguments["pinned"]}
    if operation == "observe":
        return False, arm.observe(host, request, context)
    if operation == "apply":
        return arm.apply(host, request, context)
    return arm.destroy(host, request, context)


def prove_template_snapshots(client, request, evidence):
    snapshots = []
    grants = set()
    for reference in request["templateSnapshots"]:
        namespace = reference["namespace"]
        if namespace != request["namespace"] and namespace not in grants:
            arm.allowed(client, arm.Host(client, namespace, 0), {
                "group": "cdi.kubevirt.io", "resource": "datavolumes", "subresource": "source", "verb": "create",
            }, evidence["failures"])
            if evidence["failures"]:
                evidence["postcondition"] = False
                break
            grants.add(namespace)
        try:
            snapshots.append(kubevirt_template.read_template_source(client, evidence["kubeSystemUID"], reference))
        except (Refused, Answered, Unanswered) as error:
            evidence["failures"].append(snapshot_failure(error, "%s/%s" % (reference["namespace"], reference["name"])))
            evidence["postcondition"] = False
            break
    evidence["templateSnapshots"] = snapshots


def snapshot_failure(error, where):
    if isinstance(error, Answered):
        return arm.answered_failure(error, where)
    return failure("read-unanswered" if isinstance(error, Unanswered) else "template-snapshot-unproved", where)


def root(operation, client, arguments, clock=time.time, sleep=time.sleep):
    """A kept machine's root disk reset, or its reading: whether it changed anything and its evidence."""
    request = arguments["request"]
    if request.get("templateSnapshot"):
        raise Refused("a template-backed root cannot be reset to a blank disk")
    host = arm.Host(client, request["namespace"], clock() + int(arguments.get("seconds", 600)), clock, sleep)
    context = {"operation": "", "block": "", "registered": "", "pinned": arguments["pinned"]}
    mark = kubevirt_root_reset.mark_of(arguments["removal"], arguments["step"])
    if operation == "root_read":
        return False, kubevirt_root_reset.read(host, request, context, mark)
    return kubevirt_root_reset.reset(host, request, context, arguments["removal"], arguments["step"])


def port(operation, client, arguments, upload, clock=time.time, sleep=time.sleep):
    """One machine port entry point over the VirtualMachine the endpoint names."""
    namespace, vm = arm.endpoint(arguments["endpoint"])
    slots = pinned(arguments)
    pin = arm.port_pin(slots["cluster"], slots["vm"])
    host = arm.Host(client, namespace, clock() + int(arguments.get("seconds", 900)), clock, sleep, pin=pin)
    if operation == "pre_boot":
        return arm.pre_boot(host, vm, bool(arguments.get("require_tpm")), arguments.get("expected") or (), arguments.get("firmware"))
    if operation == "state_read":
        return arm.state_read(host, vm, arguments.get("media_identity") or "", bool(arguments.get("media", True)))
    if operation == "power":
        return arm.change_power(host, vm, arguments["power"], bool(arguments.get("force")))
    if operation == "boot_media":
        live = arm.port_vm(host, vm)
        volume = arm.media_volume(arguments.get("media_volume"), vm)
        if arm.presented(live) != volume or arm.media_of(host, live, volume) is None:
            raise Refused("the VirtualMachine does not present its owned media DataVolume, so it was not started")
        return arm.change_power(host, vm, "on")
    if operation == "boot_disk" and arguments.get("power_on"):
        return arm.change_power(host, vm, "on")
    if operation == "boot_disk":
        return {}
    volume = arm.media_volume(arguments.get("media_volume"), vm)
    if operation == "media_eject":
        return arm.eject(host, vm, volume, arguments.get("media_identity"))
    image, virtctl = arguments.get("image_path") or "", arguments.get("virtctl") or ""
    if not image or not virtctl:
        raise Refused("a KubeVirt machine is pushed its image: media_insert takes image_path and the controller's virtctl")
    reuse, ignored_value = arm.upload_volume(host, vm, volume, arguments.get("media_identity") or "", os.path.getsize(image))
    if not reuse:
        proxy, authority = arm.upload_trust(host)
        upload(namespace, volume, image, proxy, authority, max(1, min(UPLOAD_SECONDS, int(host.remaining()))))
        done = host.wait(lambda: client.get(host.dv(volume)),
                         lambda value: value is not None and (value.get("status") or {}).get("phase") == "Succeeded", arm.VOLUME_SECONDS)
        if done is None or (done.get("status") or {}).get("phase") != "Succeeded":
            raise Refused("the upload to DataVolume %s/%s did not succeed" % (namespace, volume))
    return arm.attach(host, vm, volume)


def pinned(arguments):
    """Decode the two transport slots before checking the operation-specific evidence."""
    decoded = {}
    for key, name in (("pinned_uuid_base64", "cluster"), ("pinned_serial_base64", "vm")):
        try:
            decoded[name] = base64.b64decode(str(arguments.get(key) or ""), validate=True).decode("ascii").strip()
        except (ValueError, UnicodeError):
            decoded[name] = ""
    return decoded


def bootstrap_pin(arguments):
    return dict(pinned(arguments), rootVolume=arguments["root_volume_uid"], rootClaim=arguments["root_claim_uid"])


def bootstrap_seed(operation, client, arguments):
    namespace, vm = arm.endpoint(arguments["endpoint"])
    host = arm.Host(client, namespace, time.time() + 600, pin=bootstrap_pin(arguments))
    identity = arguments["apply_operation"], arguments["block"]
    if operation == "seed_withdraw":
        return kubevirt_seed.withdraw(host, vm, *identity)
    if operation == "seed_start":
        return kubevirt_seed.start(host, vm, *identity, arguments["seed_uid"])
    if operation == "seed_stop":
        return kubevirt_seed.stop(host, vm, *identity, arguments["seed_uid"], arguments["first_instance_uid"])
    if operation == "seedless_start":
        return kubevirt_seed.start_seedless(host, vm, *identity, arguments["first_instance_uid"])
    data = kubevirt_bootstrap.material_seed(
        arguments["bootstrap"], arguments["fleet_public_key"], arguments["host_public_key"],
        arguments["bootstrap_certificate"], arguments["bootstrap_url"],
    )
    return kubevirt_seed.attach(host, vm, *identity, data, arguments["bootstrap"]["mac"])


def running_clone(host, vm, arguments, seeded):
    live = kubevirt_seed.clone(host, vm)
    kubevirt_seed.prove_mac(live, arguments["bootstrap"]["mac"])
    identity = arguments["apply_operation"], arguments["block"]
    if seeded:
        kubevirt_seed.prove_mounted(host, vm, live, *identity, arguments["seed_uid"])
    else:
        kubevirt_seed.prove_seedless(host, vm, live, *identity)
    instance = kubevirt_seed.owned_instance(host, vm, live)
    if arm.phase_of(instance) != "Running":
        raise Refused("the pinned template VM has no owned running instance")
    return arm.uid(instance)


def bootstrap_verify(client, arguments, *, seeded=True):
    namespace, vm = arm.endpoint(arguments["endpoint"])
    host = arm.Host(client, namespace, time.time() + 600, pin=bootstrap_pin(arguments))
    instance = running_clone(host, vm, arguments, seeded)
    if not seeded:
        previous, identity = arguments["first_instance_uid"], arguments["first_guest_identity"]
        if not isinstance(previous, str) or not previous or previous == instance or not re.fullmatch(r"[0-9a-f]{64}", identity):
            raise Refused("the seedless verification requires a different instance and a recorded guest identity")
    source = kubevirt_bootstrap.verify_guest(arguments["bootstrap"], arguments["scratch"], arguments["bootstrap_fleet_key"],
                                             arguments["host_public_key"], seeded=seeded)
    if running_clone(host, vm, arguments, seeded) != instance:
        raise Refused("the template VM instance changed during first-boot verification")
    if not seeded and source["guestIdentity"] != identity:
        raise Refused("the seedless VM did not prove the same guest identity")
    return dict(source, instanceUID=instance, seedWithdrawn=not seeded)


def failed(error):
    if isinstance(error, arm.MachineDrifted):
        return {"failed": True, "msg": str(error), "refusal": "machine-drifted", "detail": error.field}
    if isinstance(error, arm.PortRefused):
        return {"failed": True, "msg": str(error), "refusal": error.code}
    fault = None
    if isinstance(error, UnverifiedServer):
        message, fault = str(error), "certificate"
    elif isinstance(error, Refused):
        message = str(error)
    elif isinstance(error, Answered):
        message, fault = arm.answered_reason(error), adapter_fault.from_status(error.status)
    elif isinstance(error, Unanswered):
        message, fault = "the host cluster did not answer: " + error.reason, error.fault
    else:
        message = "the host cluster did not answer"
    result = {"failed": True, "msg": message}
    if fault:
        result["transport_detail"] = adapter_fault.detail(fault)
    return result


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        arguments = dict(self._task.args)
        operation = arguments.get("operation")
        try:
            if operation in SEED and self._task.check_mode:
                result = {"failed": True, "msg": "a template seed mutation does not run in check mode"}
            elif operation in BLOCKS + PORTS and operation not in READ_BLOCKS_AND_PORTS and self._task.check_mode:
                result = {"failed": True, "msg": "a KubeVirt mutation does not run in check mode"}
            elif operation in SEED:
                try:
                    result = bootstrap_seed(operation, connect(arguments["kubeconfig"], arguments["scratch"]), arguments)
                except Answered as error:
                    raise Refused("the template seed API refused the request (HTTP %d)" % error.status) from None
            elif operation in ("bootstrap_verify", "seedless_verify"):
                source = bootstrap_verify(connect(arguments["kubeconfig"], arguments["scratch"]), arguments,
                                          seeded=operation == "bootstrap_verify")
                result = {"changed": False, "observation": source}
            elif operation == "template_source_read":
                client = connect(arguments["kubeconfig"], arguments["scratch"])
                source = kubevirt_template.read_template_source(client, arguments["cluster_uid"], arguments["snapshot_ref"])
                result = {"changed": False, "observation": source}
            elif operation not in BLOCKS and operation not in ROOT and operation not in PORTS:
                result = {"failed": True, "msg": "unsupported KubeVirt operation"}
            elif operation == "root_reset" and self._task.check_mode:
                result = {"failed": True, "msg": "a root disk reset does not run in check mode"}
            elif operation in ROOT:
                changed, evidence = root(operation, connect(arguments["kubeconfig"], arguments["scratch"]), arguments)
                result = {"changed": changed, "observation": evidence}
            elif operation in BLOCKS:
                changed, evidence = block(operation, connect(arguments["kubeconfig"], arguments["scratch"]), arguments)
                result = {"changed": changed, "observation": evidence}
            else:
                client = connect(arguments["kubeconfig"], arguments["scratch"])
                result = dict(port(operation, client, arguments, self._upload(arguments, task_vars)), changed=False)
        except (Refused, Answered, Unanswered) as error:
            result = failed(error)
        except (KeyError, TypeError, ValueError, OSError):
            result = {"failed": True, "msg": "the KubeVirt request or the host's answer is invalid"}
        result["_ansible_no_log"] = True
        return result

    def _upload(self, arguments, task_vars):
        def upload(namespace, volume, image, proxy, authority, seconds):
            descriptor, trust = tempfile.mkstemp(prefix="kubevirt-ingress-", suffix=".pem", dir=arguments["scratch"])
            with os.fdopen(descriptor, "w") as handle:
                handle.write(authority)
            try:
                answer = self._execute_module(module_name="bootwright.core.substrate_kubevirt_upload", module_args={
                    "virtctl": arguments["virtctl"], "kubeconfig": arguments["kubeconfig"], "trust": trust,
                    "namespace": namespace, "volume": volume, "image": image, "proxy": proxy, "seconds": seconds,
                }, task_vars=task_vars)
            finally:
                os.unlink(trust)
            if answer.get("failed"):
                raise Refused(str(answer.get("msg") or "virtctl image-upload failed")[:512])
        return upload
