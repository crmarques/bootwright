#!/usr/bin/python
"""Drive one machine's power, boot device, virtual media and controller restart through its controller.

Every power operation goes through the management controller, never through the
hypervisor, so a consumer takes the same path to a virtual and a physical
server. A request is not evidence: each operation polls the resource to its
expected state within a bounded window, and an answer the controller does not
give readably fails the operation rather than reading as empty.

Each operation's worst case, from the bounds in redfish_control:

- insert: at most 2,000 s of pauses and attach timeouts, 3 x (MEDIA_TIMEOUT
  300 + TASK_POLLS 60 x 2 + MEDIA_PROBES 24 x 5) + 2 x (24 x 5 +
  INSERT_RETRY_DELAY 10) + 24 x 5 releasing other media before the first
  attach, and at most 11,810 s when every request also times out, 3 x (300 +
  60 x 32 + 24 x 35) + 2 x (30 + 24 x 35 + 10) + (30 + 24 x 35); plus one
  REQUEST_TIMEOUT for each discovery read, for each read before an attach or
  an eject, and for each security service a private delivery reads. A fetch
  the controller reports failed is attempted again after INSERT_FETCH_DELAYS
  15, 30, 60 and 120 s in place of the flat pause, 25 s more than the first two
  flat pauses, and the attempts past the third begin only while the insert still
  fits INSERT_WINDOW, the 1,880 s of the three attempts and their pauses above.
- eject: at most 120 s of pauses, and 870 s when every request after discovery
  times out (the detach and 24 probes).
- the virtual-media trust an insert sets before its first attach, and what an
  eject settles once the device is proved empty: no pause, and at most
  CERTIFICATE_MEMBERS 8 + 5 requests, each under REQUEST_TIMEOUT, plus one
  retry of a PATCH answered 412. established makes none.
- boot: at most 60 s, and 570 s with timeouts (the system read, two PATCHes,
  12 read-backs and the two PATCHes the read-back poll may send again after a
  PATCH lost in transport, WRITE_ATTEMPTS 3 sends in all). A PATCH answered
  409, 429 or 503, or 412 again after its retry with `*`, is sent again after
  BOOT_BUSY_DELAYS 5 and 10 s, so at most three busy sends
  (len(BOOT_BUSY_DELAYS) + 1, not WRITE_ATTEMPTS), each with a system read for
  its tag and each with its own retry with `*` after a 412: up
  to 3 system reads and 6 PATCHes, 15 s of pauses and, when every request times
  out, 180 s (four PATCHes and two system reads) beyond what is counted above.
- power-on, power-off and shutdown: at most attempts x 2 s, and attempts x 32 s
  with timeouts, plus three requests (the system read, an ActionInfo and the
  reset) and the two resets the poll may send again after one that never
  reached the controller.
- restart-controller: at most RESTART_DOWN_WINDOW 120 + RESTART_DOWN_SPAN 10 +
  RESTART_UP_WINDOW 600 = 730 s of polls, each probe cut to what its window has
  left, and 1,390 s with RESTART_REQUESTS 22 requests at REQUEST_TIMEOUT beyond
  them (the system read twice, the media discovery, the service's systems, the
  manager read, the reset's metadata, the reset, the system read after the
  return and three proofs of the machine's identity). The reset is sent once
  and never again.
"""

from __future__ import annotations

DOCUMENTATION = r"""
module: redfish_boot
short_description: Drive one machine through its management controller
version_added: "0.1.0"
description:
  - Inserts or ejects virtual media, sets a one-time boot device, asks the
    operating system to shut down, powers a machine on or off, and restarts the
    management controller without changing the host's power.
  - Every operation may change the machine. A read goes through
    redfish_system_read, which cannot.
options:
  endpoint:
    description: The exact ComputerSystem resource this machine is managed through.
    type: str
    required: true
  user:
    description: The account the controller answers.
    type: str
    required: true
  password:
    description: That account's password.
    type: str
    required: true
  operation:
    description: What to drive.
    type: str
    required: true
    choices:
      - insert
      - eject
      - eject-installation
      - boot
      - power-on
      - power-off
      - shutdown
      - restart
      - force-restart
      - restart-controller
  image:
    description: The media URL to insert.
    type: str
    required: false
  media_digest:
    type: str
    description: SHA256 of the exact image address recorded at insertion.
  installation:
    description: Frozen publication proof. Required for C(eject-installation) and forbidden otherwise.
    type: dict
    suboptions:
      publication:
        description: Exact public image URL or private publication parent.
        type: str
        required: true
      machine:
        description: Frozen Machine name.
        type: str
        required: true
      owner:
        description: Frozen context incarnation.
        type: str
        required: true
      private:
        description: Whether the image is in a minted child of the publication parent.
        type: bool
        default: false
  target:
    description: The one-time boot device a boot operation selects.
    type: str
    default: Cd
    choices:
      - Cd
      - Hdd
  attempts:
    description: Bounded polls before the outcome is unproved.
    type: int
    default: 60
  verify:
    description: Whether the controller's own transport is verified.
    type: bool
    default: true
  verification:
    description:
      - Client TLS policy; V(certificate) requires the exact declared server certificate without matching its name.
      - O(verify) must agree; V(none) requires O(verify=false) and no O(ca_data).
    type: str
    choices:
      - full
      - certificate
      - none
  ca_data:
    description:
      - Public PEM CA or server certificates that are the only anchors the controller's own
        transport is verified against.
      - Empty verifies against the system trust store. Refused beside I(verify=false).
    type: str
    default: ""
  trust:
    description:
      - How an insert makes the controller trust the server it fetches the image
        from. Applies only to insert.
      - C(established) imports no certificate; I(enable_verification) controls
        whether deciding verification is configured automatically.
      - C(importCertificate) adds the first certificate of I(certificate) to the
        device's certificate collection unless it is there. Verification is
        enabled through the shared conditional-write procedure only when
        I(enable_verification) is true; otherwise it must already be on.
      - Without that collection, a qualified discovered SecurityService imports
        the terminal issuer from the full chain into an unused FileTransfer
        slot and reads it back. Transfer verification is enabled first when
        I(enable_verification) is true, and otherwise must already be on.
      - C(disableVerification) explicitly disables the deciding manager switches,
        or the device flag when no manager publishes a switch. Private media
        may use this declared exception under verified BMC-management TLS.
    type: str
    default: established
    choices:
      - established
      - importCertificate
      - disableVerification
  certificate:
    description:
      - The artifact server's PEM certificate chain. Device collections use the
        first certificate; a qualified SecurityService uses the terminal issuer.
      - Required by insert under C(importCertificate) and by eject with
        I(remove_certificate).
    type: str
    default: ""
  restore_verification:
    description:
      - Whether eject restores deciding verification after media is proved empty,
        including interrupted insertion. Conditional writes and read-back are
        required. Applies only to eject.
    type: bool
    default: false
  enable_verification:
    description:
      - Authorize insert to enable deciding media-fetch certificate verification
        through conditional writes and read-back. Requires verified HTTPS BMC
        access and established or importCertificate trust.
      - Manager-wide changes remain enabled after eject and cleanup.
    type: bool
    default: false
  remove_certificate:
    description:
      - Whether an eject deletes the device certificate equal to I(certificate)
        once the device is proved empty. Applies only to eject.
    type: bool
    default: false
  private_delivery:
    description:
      - Whether the image URL carries private material. Under C(established)
        the insert requires a published manager HttpsTransferCertVerification
        to read true; only without that switch does the device's
        VerifyCertificate decide. Explicit C(disableVerification) instead proves
        the deciding setting false and weakens boot-media provenance.
    type: bool
    default: false
  require_off:
    description: Require the identified system to report Off before issuing the operation.
    type: bool
    default: false
  expected_macs:
    description: Declared hardware addresses to prove before using this physical system.
    type: list
    elements: str
  pinned_uuid_base64:
    description: Recorded system UUID encoded as base64, when present.
    type: str
    default: ""
  pinned_serial_base64:
    description: Recorded system serial encoded as base64, when present.
    type: str
    default: ""
  allow_continuous:
    description: Accept a persistent selection where the caller can boot correctly without a one-shot override.
    type: bool
    default: false
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Eject the installer media
  bootwright.core.redfish_boot:
    endpoint: '{{ endpoint }}'
    user: '{{ user }}'
    password: '{{ password }}'
    operation: eject
"""

RETURN = r"""
power:
  description: The reported power state, or the empty string when unproved.
  returned: always
  type: str
media:
  description:
    - The image the virtual-media device last reported for insert and eject,
      or the empty string when it presents none or none is offered.
    - Always empty for boot and power operations, which never look for media.
  returned: always
  type: str
certificate_slot:
  description: The exact SecurityService FileTransfer slot proved before use or removal.
  returned: when a SecurityService certificate slot was proved
  type: int
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_manager

MAX_ATTEMPTS = 600
# Each power operation's reset type and the state it must reach.
RESETS = {"restart": ("GracefulRestart", "On"), "force-restart": ("ForceRestart", "On"),
          "power-on": ("On", "On"), "power-off": ("ForceOff", "Off"), "shutdown": ("GracefulShutdown", "Off")}
# Every operation, each of which may change the machine.
RESTART_CONTROLLER = "restart-controller"
DRIVES = ("insert", "eject", "boot", RESTART_CONTROLLER) + tuple(RESETS)
EJECT_INSTALLATION = "eject-installation"
TRUSTS = (redfish_control.TRUST_ESTABLISHED, redfish_control.TRUST_IMPORT, redfish_control.TRUST_DISABLED)


def main():
    module = AnsibleModule(
        argument_spec={
            "require_off": {"type": "bool", "default": False},
            "expected_macs": {"type": "list", "elements": "str"},
            "pinned_uuid_base64": {"type": "str", "default": ""},
            "pinned_serial_base64": {"type": "str", "default": ""},
            "allow_continuous": {"type": "bool", "default": False},
            "endpoint": {"type": "str", "required": True},
            "user": {"type": "str", "required": True},
            "password": {"type": "str", "required": True, "no_log": True},
            "operation": {"type": "str", "required": True, "choices": [*DRIVES, EJECT_INSTALLATION]},
            "installation": {"type": "dict", "options": {
                "publication": {"type": "str", "required": True, "no_log": True},
                "machine": {"type": "str", "required": True},
                "owner": {"type": "str", "required": True},
                "private": {"type": "bool", "default": False},
            }},
            "media_digest": {"type": "str", "default": ""},
            "image": {"type": "str", "required": False},
            "target": {"type": "str", "default": "Cd", "choices": ["Cd", "Hdd"]},
            "attempts": {"type": "int", "default": 60},
            "verify": {"type": "bool", "default": True},
            "ca_data": {"type": "str", "default": ""},
            "verification": {"type": "str", "choices": ["full", "certificate", "none"]},
            "trust": {"type": "str", "default": redfish_control.TRUST_ESTABLISHED, "choices": list(TRUSTS)},
            "certificate": {"type": "str", "default": ""},
            "restore_verification": {"type": "bool", "default": False},
            "enable_verification": {"type": "bool", "default": False},
            "remove_certificate": {"type": "bool", "default": False},
            "private_delivery": {"type": "bool", "default": False},
        },
        supports_check_mode=False,
    )
    params = module.params
    operation = params["operation"]
    attempts = max(1, min(int(params["attempts"]), MAX_ATTEMPTS))
    try:
        installation = params.get("installation")
        if operation == EJECT_INSTALLATION:
            if not installation or not params.get("expected_macs"):
                raise redfish_control.ControllerError("an installation eject needs its publication and a physical target proof")
        elif installation is not None:
            raise redfish_control.ControllerError("installation ownership applies only to an installation eject")
        client = redfish_control.Client(params["endpoint"], params["user"], params["password"],
                                        verify=bool(params["verify"]), ca_data=params["ca_data"] or "", verification=params.get("verification") or "")
        if params.get("expected_macs") is not None:
            client.write_proof = (params["expected_macs"], params.get("pinned_uuid_base64", ""),
                                  params.get("pinned_serial_base64", ""), bool(params.get("require_off")))
            client.prove_write(*client.write_proof)
        elif params.get("require_off"):
            raise redfish_control.ControllerError("a powered-off write requires a physical target proof")
        if operation == "eject":
            redfish_control.require_media(client, params["media_digest"])
        if operation == EJECT_INSTALLATION:
            changed, state, origin = client.eject_installation(
                **installation, certificate=params["certificate"] or "",
                restore_verification=bool(params["restore_verification"]), remove_certificate=bool(params["remove_certificate"]))
            result = {"changed": changed, "power": client.last_power, "media": "", "media_state": state, "media_origin": origin}
        else:
            changed, power, media = drive(
                client, operation, attempts, params["image"] or "", params["target"], trust=params["trust"],
                certificate=params["certificate"] or "", restore_verification=bool(params["restore_verification"]),
                remove_certificate=bool(params["remove_certificate"]), private_delivery=bool(params["private_delivery"]),
                enable_verification=bool(params["enable_verification"]), allow_continuous=bool(params.get("allow_continuous")),
                pins=(params.get("pinned_uuid_base64") or "", params.get("pinned_serial_base64") or ""))
            result = {"changed": changed, "power": power, "media": media}
    except redfish_control.ControllerError as failure:
        module.fail_json(msg="the management controller did not complete %s: %s" % (operation, failure), transport_fault=failure.fault,
                         cause=failure.cause)
    else:
        if client.last_trust_slot is not None:
            result["certificate_slot"] = client.last_trust_slot
        module.exit_json(**result)


def drive(client, operation, attempts, image="", target="Cd", trust=redfish_control.TRUST_ESTABLISHED,
          certificate="", restore_verification=False, remove_certificate=False, private_delivery=False, enable_verification=False,
          allow_continuous=False, pins=("", "")):
    """Perform exactly the one operation asked for, prove it, and report it.

    Returns whether it changed anything, the power state the invocation's last
    system read reported, and the image the device last reported. Only insert
    and eject look for media; boot and power operations never do, so they
    report no image. Anything else is refused before a request is made: this
    module drives, and a read goes through redfish_system_read. An insert
    carries the virtual-media trust and an eject what it settles; by default
    neither asks the controller for anything more. An explicit unverified-media
    policy is frozen by the caller, including for private media.
    """
    if operation not in DRIVES:
        raise redfish_control.ControllerError("%s is not an operation this module drives" % operation)
    if enable_verification and operation != "insert":
        raise redfish_control.ControllerError("media verification setup applies only to insert")
    if operation == "insert" and not image:
        raise redfish_control.ControllerError("insert needs an image")
    if operation == "insert" and trust == redfish_control.TRUST_IMPORT and not certificate:
        raise redfish_control.ControllerError("insert under importCertificate needs the server's certificate")
    if operation == "eject" and remove_certificate and not certificate:
        raise redfish_control.ControllerError("an eject removing a certificate needs that certificate")
    if operation == "boot":
        client.boot_once(target, allow_continuous=allow_continuous)
        return True, client.last_power, ""
    if operation == RESTART_CONTROLLER:
        # The controller's reset does not touch the host: its power is held and
        # proved the same afterwards, and the restart is proved by observation.
        return redfish_manager.restart(client, *pins), client.last_power, ""
    if operation in RESETS:
        # A graceful request asks the operating system to stop; forcing the
        # power off does not. Both are polled to the state they asked for, so
        # neither is reported as settled before the controller says it is.
        kind, expected = RESETS[operation]
        return client.power(kind, expected, attempts), client.last_power, ""
    power = client.power_state()
    if operation == "insert":
        changed = client.insert(image, trust, certificate, private=private_delivery, enable_verification=enable_verification)
    else:
        changed = client.eject(restore_verification, remove_certificate, certificate)
    return changed, power, client.last_image


if __name__ == "__main__":
    main()
