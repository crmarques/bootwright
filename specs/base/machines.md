# Machines

- **Area:** `machines` (rules `MACHINES-n`, codes `machines.*`)
- **Owns:** `BareMetalHost` inventory and `Machine` claims, OS selection, disks,
  discovery, firmware, power and erase
- **Related:** [providers](providers.md), [networks](networks.md), [os](os.md),
  [safety](../lifecycle/safety.md)

## Model

A cluster or service assigns a role to a Machine by referencing it.

| Way (`spec.os`) | Who writes the operating system | What Bootwright does with the Machine |
| --- | --- | --- |
| `install` | Bootwright, by [media or full clone](os.md). | Identifies or creates it, installs it, reaches it, removes it. |
| `clusterInstalled` | The cluster's installer ([openshift](openshift.md)). | Identifies or creates it and boots the cluster's installer on it. |
| `uninstalled` | No installer. | Allocate a blank VM, verify its owner and disks, and leave it off. |
| `provided` | Whoever provides the machine. | Only reaches it with a declared login and runs add-ons on it. |

| Provider | The Machine is | Hardware fields |
| --- | --- | --- |
| bare metal | A physical machine behind a Redfish BMC. Bootwright never creates it. | `hostRef`, `firmware`, `rootDisk`, `dataDisks`, `maintenanceImageRef` |
| libvirt, KubeVirt | A virtual machine that the provider creates. | `providerRef`, `profileRef`, `nics` without MAC addresses |
| vSphere | A virtual machine that the provider creates. | `providerRef`, `profileRef`, `nics` with optional MAC addresses |
| none | A `provided` machine that no provider manages, for example the controller. | none |

A virtual Machine declares no `dataDisks`: its data disks are those of its
profile, which the provider creates and identifies ([providers](providers.md),
PROVIDERS-59). A Ceph OSD on such a disk is proved against that declaration,
never as bare metal ([ceph](ceph.md), CEPH-105).

The [full machine declaration](../../examples/cloud-platform/input-files/infra/machines/ceph-stretch/machine-01.yaml)
includes disk and network intent. The [host inventory](../../examples/cloud-platform/input-files/infra/hosts/ceph-bare-metal/ceph-dc1-01.yaml)
supplies its BMC and physical NICs.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: ceph-dc1-01

  labels:
    role: ceph

spec:
  siteRef: dc1

  hardware:
    hostRef: ceph-dc1-01

    rootDisk:
      discover:
        match:
          maxSizeBytes: 960197124096

    dataDisks:
      - serialNumber: EXAMPLE-CEPH-DC1-01-D01
        wwn: "0x5000c500000000d1"
        sizeBytes: 3840755982336
        onRemoval: metadataClear

      - serialNumber: EXAMPLE-CEPH-DC1-01-D02
        wwn: "0x5000c500000000d2"
        sizeBytes: 3840755982336
        onRemoval: metadataClear

  os:
    install:
      profileRef: rhel-ceph-node

  network:
    configRef: ceph-network
    installAddressRef: ssh

    addresses:
      - name: ssh
        address: 198.51.100.11
        interface: bond0.200

      - name: cluster
        address: 203.0.113.11
        interface: bond0.201
```

The [host](../../examples/cloud-platform/input-files/infra/hosts/ceph-bare-metal/ceph-dc1-01.yaml)
supplies its NICs and BMC URL. It inherits its login from its provider.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Read the identity of a physical machine | Redfish `ComputerSystem` (`UUID`, `SerialNumber`, `PowerState`) and its `EthernetInterfaces` |
| Read the disks of a physical machine | Redfish `Storage`, `Volume` and `Drive`; when they are not complete, a RAM-only Linux image built from the RHEL boot media with Lorax `mkksiso` |
| Set or prove firmware | Redfish `Bios` with its settings object, `SecureBoot`, `Boot.BootSourceOverrideMode` |
| Insert and eject media | Redfish `VirtualMedia` `InsertMedia` and `EjectMedia`; libvirt `virsh change-media`; a KubeVirt CD-ROM disk from a CDI DataVolume filled with `virtctl image-upload`; a vSphere CD-ROM device on a datastore file |
| Power a physical machine | Redfish `ComputerSystem.Reset`: `On`, `GracefulShutdown`, `ForceOff`, `GracefulRestart`, `ForceRestart` |
| Power a libvirt machine | `virsh start`, `shutdown`, `destroy`, `reboot`, `reset` |
| Power a KubeVirt machine | The `start`, `stop` and `restart` subresources of the `VirtualMachine`, as `virtctl` uses them |
| Power a vSphere machine | vCenter `PowerOnVM`, `ShutdownGuest`, `PowerOffVM`, `RebootGuest`, `ResetVM`, through the pinned pyVmomi SDK |
| Restart a BMC | Redfish `Manager.Reset` |
| Erase a disk | A RAM-only Linux worker booted from the RHEL boot media, which writes and reads back the disk through the kernel block device |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A physical machine | Never owned. It is claimed ([safety](../lifecycle/safety.md)) and identified by the BMC address, system UUID, serial number and MAC set that Bootwright recorded at the first contact. | Not used. A physical machine is only released: after `destroy` the claim is gone and the machine stays. |
| A virtual machine | The owner mark and the native id that Bootwright recorded at creation. [providers](providers.md) says where each provider keeps them. | The provider answers, by positive proof, that no machine with the recorded id or the expected name exists. |
| Media that a step inserted | The media address that Bootwright recorded at insertion. | The slot is empty, or holds other media. |
| The system on a Machine | [os](os.md) for `install`, [openshift](openshift.md) for `clusterInstalled`. A `provided` system is never owned. | As those files say. |

## Rules

### Who installs the operating system

- **MACHINES-1** Bootwright MUST refuse a Machine whose `spec.os` holds
  none, or more than one, of `install`, `clusterInstalled`, `uninstalled` and `provided`.
- **MACHINES-2** For each Machine except `provided`, Bootwright MUST require
  exactly one of `spec.hardware.hostRef` for physical inventory or
  `spec.hardware.providerRef` with `profileRef` for a VM. Only a VM may
  request NICs on Machine. A provided Machine has no hardware block.
- **MACHINES-3** Where `clusterInstalled` is declared, Bootwright MUST NOT
  write the machine's operating system itself; it boots the cluster's
  installer on it.
- **MACHINES-4** Where `provided` is declared, Bootwright MUST NOT power the
  machine on; [safety](../lifecycle/safety.md) forbids the other effects.
- **MACHINES-5** Where `provided` is declared on a Machine that is not the
  controller, Bootwright MUST change its host name, time, registration and
  firewall only through an add-on run that a binding declares
  ([OS-63 to OS-66](os.md#day-2-host-settings)). On the
  controller Machine, the steps of [services](services.md),
  [providers](providers.md) and [controller](controller.md) act directly.
- **MACHINES-6** When `destroy` removes a `provided` Machine, Bootwright
  MUST keep the machine and drop only its records, its claim
  ([SAFETY-58](../lifecycle/safety.md)) and the add-on runs on it.
- **MACHINES-7** Bootwright MUST refuse `spec.access` on a Machine that is
  not `provided`.
- **MACHINES-8** Bootwright MUST refuse a `provided` Machine whose
  `spec.access` holds none, or both, of `local` and `ssh`.
- **MACHINES-9** Bootwright MUST refuse `spec.access.local` on more than one
  Machine of the environment.

An installed Machine gets its login from its install. The SSH host keys of
an installed Machine are generated by Bootwright ([os](os.md)). A cluster
member is reached through its cluster ([access](../trust/access.md)).

- **MACHINES-55** A Machine with `spec.os.uninstalled` MUST use a virtual
  provider and a machine profile. Refuse a BMC, OS configuration, login,
  guest network settings, add-on or cluster membership (`input.invalid`).
  Hardware NIC attachments are allowed. Verify allocation, the owner mark,
  native VM and disk identities, unused disks and a stopped guest before
  recording completion. Re-observe the same VM on retry. Never reformat,
  attach installation media or power it on as part of allocation.
- **MACHINES-56** Bootwright MUST keep contacts separate from interface
  assignments. Names are unique across both lists. Before using a changed
  contact, re-prove the recorded Machine identity and connection trust.
  Reordering entries changes no assignment. Only the installation owner
  configures interfaces. A `provided` Machine may declare contacts only.

### Hardware by provider

- **MACHINES-57** A BareMetalHost MUST name a bare-metal MachineProvider.
  Resolve its controller, credentials, trust and NICs before planning.
  Refuse two machines claiming the same host and inventory entries sharing
  an endpoint, UUID, serial or MAC. Recheck expected identity and the recorded
  hardware proof on resume, recovery and release. Credential rotation grants
  no authority to substitute hardware.

- **MACHINES-10** Bootwright MUST refuse a hardware field that the Machine's
  provider does not admit (table in [Model](#model)), and name the field and
  the provider.
- **MACHINES-11** A BareMetalHost MUST have `spec.bmc.address`, a BMC login
  declared locally or inherited from its provider and at least one NIC.
  Each NIC requires `macAddress`.
- **MACHINES-12** Bootwright MUST refuse a BMC address that is not
  `https://<host>[:<port>]/redfish/v1/Systems/<id>` or the same with
  `http://`, and MUST NOT rewrite the address.
- **MACHINES-13** Bootwright MUST refuse an `http://` BMC address unless the
  BareMetalHost declares `bmc.tls.verification: unverified`.
- **MACHINES-14** Bootwright MUST refuse a libvirt, KubeVirt or vSphere
  Machine without `profileRef`.
- **MACHINES-15** Bootwright MUST refuse two NICs of one Machine with the
  same name or the same MAC address.

### Trust of the BMC

- **MACHINES-16** For `verified`, Bootwright MUST verify the BMC's HTTPS
  hostname and certificate against the host's trust bundle, then the
  provider default, then system trust, selecting the first configured source.
  For explicit `certificate`, require HTTPS and a host-specific Secret
  containing exactly one valid non-CA server certificate. Reject a missing
  or shared pin. Validate the certificate and match its exact DER bytes
  before sending credentials on every connection. Omit hostname matching
  only for this pin. Never fall back to another trust source. A certificate
  rotation requires replacing the pin through the controller Secret store.
  Neither policy changes virtual media verification.
- **MACHINES-17** Bootwright MUST connect to a BMC directly at the host of
  `bmc.address`, never through a proxy, and MUST NOT follow a redirect to
  another host.
- **MACHINES-18** With `virtualMedia.verification: verified`, the default,
  Bootwright MUST make the BMC verify the artifact server's TLS certificate
  before it attaches media (MACHINES-66). A BareMetalHost MAY declare
  `virtualMedia.verification: unverified` as an explicit exception for every
  media kind it boots, including private, discovery, erase, OS install and
  `clusterInstalled` media (DEC-145). Under the exception Bootwright MUST
  import and remove no certificate. Before each insert it MUST turn the BMC's
  media certificate verification off where it reads on, and prove by
  read-back that it reads off, over a verified HTTPS management connection.
  With `virtualMedia.restoreVerification: true` it MUST turn that
  verification on again once the BMC reports the media ejected; otherwise it
  leaves it off. Bootwright MUST refuse `restoreVerification` beside
  `verified` (`input.invalid`). The plan shows the exception on each
  Machine it affects, with the warning that the media path can read or
  replace the secrets the image carries.
  `[hardware]`
- **MACHINES-19** Where verification is required and a BMC can neither
  verify the artifact server nor import its CA certificate, Bootwright
  MUST block the Machine before publishing or inserting media (`machines.media-trust-unavailable`).
  Under `unverified`, a BMC that refuses to turn its verification off, or
  whose read-back does not prove it off, blocks the Machine the same way.
- **MACHINES-20** Bootwright MUST refuse `unverified` and
  `restoreVerification` in a default of a provider or of the environment;
  they are valid only on the BareMetalHost itself.
- **MACHINES-66** For `virtualMedia.verification: verified`, before it
  attaches media Bootwright MUST import the certificate that the
  `ArtifactServer` serves with into the BMC, through the virtual-media
  device's certificate collection or, where the device publishes none, the
  manager's security service, unless the BMC already holds it. It MUST give
  the BMC that certificate followed by its issuer chain, the Secret's
  `ca.crt`, since the security service trusts the authority at the end of
  the chain. Through the security service it MUST import that issuer into a
  file-transfer slot that no authority holds, leave every other slot as it
  found it and prove that the issuer arrived in a slot that was free. An
  authority that the BMC already trusts, such as the issuer of an earlier
  context, MUST NOT block the import (DEC-144). Bootwright MUST refuse
  before the write when every file-transfer slot holds another authority,
  naming the remedy of removing an unused authority on the BMC, and MUST
  refuse an import that replaced another authority. It MUST then
  enable the BMC's verification of that server and read both back. Once the
  BMC reports the media of that boot ejected, Bootwright MUST remove the
  certificate or authority it imported, found by its fingerprint, and
  nothing else, so the BMC keeps no trust for a context that ends. It MUST
  choose the route from the resources and actions that the BMC publishes,
  never from a vendor or firmware version. A BMC that publishes neither route
  or refuses the write is MACHINES-19, with the missing capability in the
  message. For `unverified`, Bootwright imports, enables and removes nothing
  and follows MACHINES-18 instead.
- **MACHINES-67** How the BMC trusts the artifact server MUST NOT be part of
  the identity of a managed OS installation. A change to it, or to the way
  Bootwright establishes that trust, takes effect at the next boot of the
  installer and MUST NOT report drift or plan a reinstall of an installed
  Machine.
  `[hardware]`

A new or changed `unverified` value is a `trust` effect
([safety](../lifecycle/safety.md)).

### Identity of a physical machine

- **MACHINES-21** At the first contact with a bare-metal Machine, Bootwright
  MUST read its system UUID, serial number and complete MAC set through the
  BMC and record them.
  `[hardware]`
- **MACHINES-22** If the MAC set that the BMC reports differs from the
  declared `nics`, Bootwright MUST block the Machine
  (`safety.identity-mismatch`) and MUST NOT record its identity.
- **MACHINES-23** If the BMC answers with an incomplete inventory, Bootwright
  MUST block the Machine as `unknown` (`safety.unknown-state`) and MUST NOT
  record its identity.

- **MACHINES-62** When `spec.bmc.address` of a BareMetalHost changes, and
  its Machine has a recorded identity, Bootwright MUST use the new address
  only after the check of SAFETY-16 at the new address reports the recorded
  system UUID and MAC set. In the same step it MUST move the claim of
  SAFETY-13 to the new endpoint. Until then it MUST keep the recorded
  address. If the new address reports another identity, Bootwright MUST block
  the Machine (`safety.identity-mismatch`) and MUST NOT record the new
  address.

### Disks

- **MACHINES-24** Bootwright MUST refuse a bare-metal Machine with `install`
  or `clusterInstalled` unless `rootDisk` selects discovery or an explicit
  disk. Use a WWN, a serial number with exact size, or both identifiers
  with exact size. Match every declared field. Discovery excludes all three.
- **MACHINES-25** Bootwright MUST refuse a `dataDisks` entry whose
  `onInstall` and `onRemoval` are both `retain` and that no other object
  names.
- **MACHINES-26** Bootwright MUST refuse a `dataDisks` entry whose serial
  number or WWN is also the root disk's, or another entry's. Key data disks
  by serial number and NICs by name. Reordering either list changes no
  identity, permission or removal policy.
- **MACHINES-27** Bootwright MUST refuse `onInstall: metadataClear` on a
  Machine that is not `install`.
- **MACHINES-28** Bootwright MUST refuse an `onRemoval` other than `retain`
  on a Machine that is not bare metal with `install` or `clusterInstalled`,
  or whose BMC is `unverified`.
- **MACHINES-29** Bootwright MUST refuse a bare-metal `clusterInstalled`
  Machine with an erasing `onRemoval` or with `rootDisk.discover`, and no
  `maintenanceImageRef`.
- **MACHINES-30** During the install of a Machine with `install`, after the
  identity proof of `SAFETY-6` and before the installer writes the root disk,
  Bootwright MUST clear each data disk with `onInstall: metadataClear` as
  MACHINES-49 states, read-back included. Approve the exact set separately
  from root installation and later OSD initialization. Limit clearing to the
  first installation attempt for that Machine. Observation, continuation
  after an uncertain write and ordinary reconciliation MUST NOT repeat it.
  A new Machine installation requires a new review.

No field takes a device path. A disk that is not listed is never touched.
Each disk that an install overwrites or clears, or that an erase names, is
its own `data-loss` effect. Identify a physical target by system UUID
and disk serial number or WWN. For a virtual target use native machine
and disk IDs. When allocation is part of this plan, use the approved
creation request until verified receipts supply those IDs, following
[creation and recovery checks](../lifecycle/safety.md#identities-first-learned-during-execution).

### Root-disk discovery

- **MACHINES-31** Where `rootDisk.discover` is declared, Bootwright MUST
  select exactly one fixed whole disk that matches `match` and has a unique
  serial number or WWN, and record its serial number, WWN and size.
- **MACHINES-32** If no disk, or more than one disk, matches, Bootwright
  MUST block the Machine (`machines.disk-ambiguous`) and MUST NOT pick one.
- **MACHINES-33** Redfish storage is an optional shortcut (DEC-140). If
  Redfish does not prove a qualified inventory that selects every declared
  disk (MACHINES-58), Bootwright MUST take the inventory from the RAM-only
  inventory image (MACHINES-48), after SAFETY-26 proved the Machine off, or
  block discovery if the image or permission to boot it is missing.

  For a bare-metal Machine with `rootDisk.onInstall: overwrite`, the plan
  (DEC-146)
  MUST hold the inventory boot as its own step, `Machine/<name>/inventory`,
  that needs the `MachineImage` and the `ArtifactServer` that serve the
  inventory image (MACHINES-48) and the Machine's own inputs, and the
  Machine's installation step MUST need it. The step decides when it
  runs whether a boot is needed: a qualified Redfish inventory, a fresh
  Linux report bound to this request, or a Machine that MACHINES-35
  protects needs none. A preview and a dry run list the step with its
  effect (boot the RAM-only inventory image, power the Machine off and
  eject its media) under the same acceptance as the rest of the plan, and
  never boot. Steps of different Machines run in parallel within the
  operation's parallelism; only their dependencies order them.

  Every disk of an `overwrite` Machine is pinned by exact identity (a WWN,
  or a serial number and an exact size, MACHINES-65), so the approval of
  the plan names those identities and covers the report: a Linux report
  that matches every declared disk exactly lets the installation go on in
  the same operation without a second approval, and one that does not
  blocks the Machine (`machines.disk-ambiguous`, MACHINES-58) before
  any write. A root selected by `rootDisk.discover.match` is no exact
  identity: `machine discover` reports what it selected, and the operator
  approves that identity before an installation uses it.
- **MACHINES-34** After Bootwright recorded a root disk, it MUST install
  only on that disk, also when a later discovery selects another one.
- **MACHINES-35** Bootwright MUST NOT boot the inventory image on a
  Machine whose system is recorded as installed, or whose installation or
  a step that needs it has started; its inventory step then needs no
  boot.

- **MACHINES-58** `machine discover --name <list>` MUST read Redfish first
  and report the claim digest and the selected disk. Read each eligible
  host independently of installer readiness. Preserve successful inventories
  in selection order, name every failed Machine with a safe reason and
  return a nonzero status for any failure. A failed connection, identity or
  ownership check MUST NOT fall back to a disk report. It MUST boot the
  inventory image only when MACHINES-33 needs it, and never on a Machine
  that MACHINES-35 protects. The boot is an ordinary change of the plan;
  SAFETY-26 stops it on a Machine that is not off. `machine discover`
  plans the inventory steps of MACHINES-33 for the selected Machines with
  every step they need, the serving `ArtifactServer` included, shows them
  for one acceptance and runs them as a recorded operation (STATE-31),
  so `operation list` and `logs` show it; it remains the command that
  runs discovery alone. A refusal of an inventory step names, as next, the
  command that resolves it and is admitted in that state: while the
  operation is unfinished, `operation resume` of it, or `machine power
  stop` for a Machine that is not off; an `apply` or a `destroy` takes over
  an unfinished discover (DESTROY-55). A dry run, and a step that did not
  run, report no inventory.

  Redfish qualifies an inventory only with positive evidence for every
  listed drive: state `Enabled`, no health but `OK`, no spare designation, a
  serial number and an exact capacity, and either `Removable: false` or
  `HDD`, `SSD` or `SMR` media, the `SAS`, `SATA` or `NVMe` protocol and a
  chassis link matching the system. A reverse link from the system chassis
  to the exact drive stands for an omitted forward link. Logical volumes
  qualify only as the one local RAID root of MACHINES-65. A qualified
  inventory that selects every declared disk skips the boot.

  Any other Redfish answer means that Linux decides, never a refusal: a
  missing, null or placeholder value (`Unknown`, `N/A`, `NA` or `0` in any
  case, blank text or zero capacity), a malformed or unrecognized value, a
  missing state, health or chassis link, an unproved volume or an
  incomplete collection. On a powered-off Machine the inventory step boots
  it. On a powered-on Machine the step blocks (`safety.machine-on`,
  SAFETY-26) with `bootwright machine power stop` as its `next`, because
  a powered-off inventory is confirmed by a RAM-only Linux boot. Found by
  the preview, the blocked step stops the operation like any blocked step
  ([OUTPUT-31](../cli/output.md)); found when the step runs, after a
  Machine was powered on since the preview, it stops only that step and
  the steps that need it.
  Only a positive contradiction refuses before any boot: `Removable:
  true`, a network link, a network or removable protocol (`USB`, `UHCI`,
  `FC`, `FCoE`, `FCP`, `FICON`, `iSCSI`, `NVMeOverFabrics`, `SMB`,
  `NFSv3`, `NFSv4`, `HTTP`, `HTTPS`, `FTP`, `SFTP`, `TFTP`, `iWARP`,
  `RoCE`, `RoCEv2`, `InfiniBand`, `Ethernet`, `TCP`, `UDP` or `GenZ`),
  `Critical` health or a predicted failure of a drive or volume, a spare
  designation (`Dedicated`, `Global` or `Chassis`), a forward link to
  another chassis or links from more than one chassis. A missing, null or
  `None` `HotspareType` is no spare designation. A gap in one controller,
  volume or drive never ends the walk: check every readable drive of every
  controller for a contradiction first. Name the unproved or contradicting evidence and
  the power, state and health from a bounded vocabulary, never a raw BMC
  value.

  The Linux report is authoritative. Select the root and data disks from
  it by their declared selectors, exactly (MACHINES-31, MACHINES-32), and
  require each selected disk to be fixed, whole, writable and on local
  SCSI or NVMe transport, never removable, USB or network storage. Never
  compare the number of Linux disks with the Redfish drives or the
  declared disks: a RAID volume is one Linux disk over several member
  drives. Never select a Linux disk without a serial number, and refuse
  when one carries a declared WWN. Refuse when a drive or volume that
  Redfish identified appears in Linux with the same serial number or WWN
  and another size.

  Dry runs, previews and preflight MUST NOT initiate a discovery boot;
  only an accepted inventory step does. Require a reserved or held,
  powered-off, uninstalled host, trusted RHEL media and a ready local
  HTTPS artifact server, which the step's dependencies prepare first.
  Resume only the same interrupted inventory. Accept only a cleaned,
  authenticated Linux report bound to the context, blueprint, hardware
  claim, boot request and media, and expire it 30 minutes after boot. An
  installation that starts within one operation uses the report of its
  inventory step; a resume or a later apply whose report expired before
  the installation started boots the inventory again. Installation MUST
  check the
  approved identities again: before the boot it re-reads Redfish for
  contradictions only, and the installer proves the root again before it
  writes (MACHINES-65). A report never proves blankness or grants
  permission to erase a disk.

  When the inventory boot stops, its diagnostic MUST give the cause first:
  the phase it stopped in and the collection's bounded description of the
  failure (OUTPUT-33), then the play's task. Its `next` MUST follow the
  phase: the artifact listener and the private publication name the apply
  of the serving `ArtifactServer`; the request custody, the media
  construction and the SSH preparation name `bootwright controller check`;
  the BMC phases (controller inspection, drive inventory, media insertion,
  boot selection, power-on and cleanup) name `bootwright machine bmc info`
  for the Machine; the wait for the RAM boot's inventory names the
  Machine's declared install address, `bootwright get --kind Machine`.
  A refusal whose cause is a step that has not run, such as the serving
  `ArtifactServer`, MUST give that cause first and the Redfish reason
  after it, and its `next` MUST name the command that runs the step,
  `bootwright apply`, never `bootwright machine bmc info`.
- **MACHINES-59** Before an install writes a root disk that Bootwright did
  not create, the default `requireBlank` policy MUST require evidence tied to the current
  machine and disk identities: a provider's verified creation of an unused
  disk, or a read-only inspection that proves the target blank, made from
  trusted inventory or the RAM-only image. Bootwright MUST NOT infer
  blankness from a disk list, from Redfish or from a missing filesystem
  signature. If the evidence is missing or conflicts, Bootwright MUST block
  the write (`safety.isolation-required`).
- **MACHINES-65** An explicit `rootDisk.onInstall: overwrite` on a physical
  Machine permits the native installer to repartition the selected root
  without blank-disk evidence. Require an exact size and a WWN or serial.
  Refuse inherited overwrite, discovery and unverified BMC TLS. Before
  installation, Bootwright MUST verify the powered-off host, match exactly
  one root and all declared data disks in a qualified Redfish inventory or
  a fresh Linux report (MACHINES-58) and reject changes to the reviewed
  identity. Approval reviews the inventory that exists at the preview;
  where the plan's inventory step has yet to boot, it reviews the declared
  identities, which the report must then match exactly (MACHINES-33).
  For an existing local hardware RAID root, declare the volume WWN and
  exact size, and a serial number only as Linux reads it from the logical
  disk; a member serial cannot stand in for it. Redfish qualifies the
  volume only as one healthy enabled volume with its own unique NAA WWN,
  exact capacity, complete local member links and retention on removal;
  bind the volume and member identities to approval and recheck them
  before boot. Otherwise the root is the Linux disk with that WWN. Do not
  infer a volume from a member, select it by discovery, create or modify
  the array, or expose members as data disks. Keep direct data disks
  subject to their own checks and approvals. Refuse ambiguous layouts.
  The installer proves the root again before it writes: the Agent through
  `rootDeviceHints` with the WWN, and with the serial number unless the
  root is a logical volume (an NAA type 6 WWN) that the Linux report bound
  to that serial number, and the RHEL kickstart `%pre` by WWN, serial
  number, exact size and a writable, non-removable, non-USB whole disk,
  unique among the whole disks Linux shows there (OS-17).
  The Agent formats other bootable disks, so before an OpenShift install
  onto an overwrite root from a Linux report, every fixed, whole, writable,
  visible local SCSI or NVMe disk that Linux shows MUST be the root or a
  declared data disk; otherwise refuse (`machines.disk-ambiguous`) and
  advise declaring the disk as a data disk or removing it. The RHEL
  installer touches only the declared disks and ignores the others. Distinguish a
  failed disk read from a failed system identity check. When a cluster
  lacks machine proof, identify the affected Machine without disclosing
  raw controller responses. Name the overwrite
  as a separate data-loss effect. Approval covers only that installation.
  It grants no data disk, removal or reinstallation rights. Overwrite does
  not guarantee sanitization.
- **MACHINES-60** Bootwright MUST take the inspection of MACHINES-59 from
  `/etc/bootwright/inventory/<context-id>/<machine>.json` only if the file
  passes the checks of [Protected evidence
  files](../lifecycle/safety.md#protected-evidence-files). The file expires at
  most 30 minutes after `checked`. A new disk needs a new file. If the file
  is missing, unsafe, expired or bound to another context or claim digest,
  or does not list a blank root disk that matches the declaration,
  Bootwright MUST block the write (`safety.isolation-required`). During
  apply and observed preflight, identify the affected machines, expected
  inventory paths and failed checks, including when a cluster owns the
  installation. Explain that the active blueprint requires a blank root
  and how to inspect the declaration before updating it. A change to
  rendered files alone grants no destructive permission.
  Discovery supplies identity and selection, never proof
  that a disk is blank.

| Field | Required value |
| --- | --- |
| `context` | The context id of the path. |
| `claim` | The claim digest of the Machine: 64 lower-case hex digits, as `machine discover` reports it. |
| `checked` | The RFC 3339 time of the inspection, not later than now. |
| `expires` | An RFC 3339 time at most 30 minutes after `checked`. |
| `disks[].serialNumber` | A serial number without surrounding space, unique in the file. At most 256 entries. |
| `disks[].wwn` | The WWN of the disk, unique in the file, or absent. |
| `disks[].model` | The model of the disk. |
| `disks[].sizeBytes` | The size of the disk, above zero. |
| `disks[].blank` | `true` only for a disk that the inspection read in full as all zero. Exactly one disk matches the declared root disk and has `true`. A listed data disk matches its declaration. |

The controller administrator makes this file. In a trusted RAM boot of the
host, the [read-only collector](../../scripts/inspect-root.py) uses the
discovery helpers under `/run/discovery`. The administrator supplies the context ID as `context`,
`claim`, `uuid`, sorted `macs` and `rootSerial` as JSON on standard input, taken from
independently verified inventory. The collector checks the RAM boundary, the
hardware and the disk sequence and reads the selected disk in full. It
reports only an all-zero disk without holders or partitions as blank. The
administrator checks the report, powers off the host and installs the file in
the protected directory. The file is a root attestation of checks done
outside Bootwright, as the shared section states: Bootwright does not
enforce the independence of its author.

[Safety](../lifecycle/safety.md) still requires consent
for the write and a final identity check.

### Firmware

- **MACHINES-36** Where `firmware.mode` is `enforce`, Bootwright MUST set
  each declared firmware setting and read it back before the installer
  boots. This holds for an `install` Machine and for an OpenShift node
  (`clusterInstalled`) alike: the settings are part of the install request
  and are applied in the pre-boot proof of the powered-off machine. BIOS
  attributes go through the `Bios` settings object, which applies at a
  firmware setup boot.
  `[hardware]`
- **MACHINES-37** Where `firmware.mode` is `prove`, Bootwright MUST NOT
  write a firmware setting; it only reads and compares.
- **MACHINES-38** If a declared firmware setting does not read back as
  declared, Bootwright MUST fail the step (`apply.step-failed`, with the
  setting in the message) and MUST NOT boot the installer.
- **MACHINES-39** Bootwright MUST refuse a BIOS attribute whose name
  contains `password`, in any letter case.
- **MACHINES-40** Bootwright MUST NOT revert a firmware setting or clear a
  TPM, also at `destroy`.

### Power, media and the BMC

| Command | Bare metal | libvirt | KubeVirt | vSphere |
| --- | --- | --- | --- | --- |
| `machine power start` | `On` | `virsh start` | `start` | `PowerOnVM` |
| `machine power stop` | `GracefulShutdown` | `virsh shutdown` | `stop` | `ShutdownGuest` |
| `machine power stop --hard` | `ForceOff` | `virsh destroy` | `stop` with no grace period | `PowerOffVM` |
| `machine power restart` | `GracefulRestart` | `virsh reboot` | `restart` | `RebootGuest` |
| `machine power restart --hard` | `ForceRestart` | `virsh reset` | `restart` with no grace period | `ResetVM` |
| `machine media eject` | `EjectMedia` | `virsh change-media --eject` | remove the CD-ROM disk | disconnect the CD-ROM |
| `machine bmc restart` | `Manager.Reset` | refused | refused | refused |

Before a power, media or BMC command acts through the BMC, the identity check
of [safety](../lifecycle/safety.md) applies.

- **MACHINES-41** Bootwright MUST refuse, before any change, a power, media
  or BMC command on a `provided` Machine that is not the controller, and
  `machine bmc restart` on a Machine without a BMC
  (`machines.power-refused`).

- **MACHINES-42** A power command MUST report the power state that it reads
  after the request, never the request itself.
- **MACHINES-43** If the expected power state does not appear within the
  command's time, Bootwright MUST report the state as `unknown`.
- **MACHINES-44** `machine bmc info` MUST report the declared Redfish
  endpoint's observations using verified TLS and the referenced credentials.
  Allow this read before installation or hardware identification. Mark
  machine identity unchecked. Exclude raw responses, links, identifiers
  and credentials. Report drive protocol, media type, state, health and
  hot spare designation separately. Report a drive protocol or media type
  as its Redfish enum value, or as `missing`, `empty` or `unrecognized`,
  never as another BMC string. Report drive identity from its serial
  number and capacity as `reported`, `missing`, `placeholder` or
  `invalid` (the worst of the two), never the values themselves. Show
  unavailable fields explicitly and preserve other readings if an
  optional resource fails. Never claim hardware, change media or power,
  or use this report as installation or control evidence: a sparse
  report only means that `machine discover` needs the Linux inventory
  (MACHINES-58).
  `machine check` MUST only read power, hardware identity
  and media. Validate the selection before probing. Check the declaration
  and any existing hardware record for each distinct name in input order.
  An individual probe failure MUST leave other checks running. Return
  successful readings and a diagnostic for each failure with a nonzero
  exit if any failed. Never reserve hardware during a check.
  When hardware inspection fails during a check or apply, report the
  verified transport failure category if available. Never infer a cause
  from native text or use an unverified response as proof of absence.
- **MACHINES-45** `machine media eject` MUST match the insertion receipt
  when one exists. With no receipt, only a direct operator command on bare
  metal may eject a known image after accepting a `data-loss` effect
  bound to its address digest and the host identity. Never expose the
  address. Refuse unknown media, changed receipts and changed images.
  An empty slot needs no action.
- **MACHINES-63** For a direct operator command on a non-provided physical
  Machine, Bootwright MUST allow inspection and hardware control before
  installation. Except for the diagnostic read in MACHINES-44,
  verify Redfish TLS, declared MACs, system UUID, serial,
  controller exclusion and claims (SAFETY-13 through SAFETY-16). Honor
  existing records. Reserve the host before a write without recording a
  completed install. Guests still require matching allocation records.
  This grants no automatic shutdown authority to an install step.
- **MACHINES-64** Bootwright MUST check the whole selection before any
  change, recheck it after consent and verify each target at the write.
  Bind acceptance to the ordered targets, identities, observed states and
  force setting. Report post-approval rechecks in text output even when
  redirected. Schedule independent checks and changes under
  [PLAN-23](../lifecycle/plan.md). Serialize disruptive power changes
  within a recorded cluster. Refuse a busy hardware claim store
  after a bounded wait. Identify the failing Machine and reason. Refuse start,
  restart and BMC restart unless the slot is empty. A restart needs power
  on. A write failure stops new dispatch. Join in-flight changes and
  report failed and unattempted targets separately in selection order.

- **MACHINES-61** When `machine power stop --hard` or `machine power
  restart --hard` selects a Machine that the records show as a member of an
  OpenShiftCluster or a CephCluster, Bootwright MUST list a `data-loss`
  effect that names the cluster and the Machine, and MUST act only after the
  operator accepted the acceptance id (SAFETY-4). Without `--hard`, and for
  a Machine that is no member, the command stays an ordinary change.

For interrupted OpenShift installation, a successful insertion records
the address digest or native image identity in a private file inside
the attempt's work area. Ejection requires the same context, attempt,
machine, hardware identity and image. A damaged or conflicting receipt
cannot be treated as missing. See DEC-124.

The refusal of the controller host (`safety.controller-target`), the power
rules of steps, the claim and holds: [safety](../lifecycle/safety.md). Steps
that use one BMC or one media slot never run together ([plan](../lifecycle/plan.md)).

### Libvirt guests

A libvirt Machine with `install` or `clusterInstalled` is installed through
the hypervisor, with `virsh`, never through an emulated BMC. It is
emulated hardware: a libvirt install proves the guest path only, never the
bare-metal path (DEC-32, PROVIDERS-11).

- **MACHINES-69** Bootwright MUST create every libvirt domain with one empty
  SATA CD-ROM, and with the boot order disk first, CD-ROM second. A blank
  root disk then falls through to inserted media, and an installed root
  boots itself, so no boot runs through a one-time override. A domain
  defined without the CD-ROM is drift, not custody.
- **MACHINES-70** To insert media into a libvirt Machine, Bootwright MUST
  prove the owner mark, the UUID and the disks of the domain and that the
  domain is shut off, copy the image into the provider's virtual-media
  pool under a name derived from the domain and the media identity, insert
  it with `virsh change-media --insert --config`, and read the persistent
  definition back. A running domain is refused (`safety.machine-on`).
- **MACHINES-71** To eject media from a libvirt Machine, Bootwright MUST
  eject it with `virsh change-media --eject`, read the CD-ROM back empty,
  and then remove the file from the pool. Media other than the file that
  MACHINES-70 names is foreign: Bootwright refuses it and removes nothing
  (`apply.step-failed`).
- **MACHINES-72** `validate` MUST refuse an `install` or `clusterInstalled`
  Machine of a libvirt provider whose hypervisor Machine is not the
  controller (`machines.invalid`). The install steps run on the controller and
  reach the hypervisor only as `qemu:///system`.
- **MACHINES-73** Bootwright MUST give the root disk of an `install` libvirt
  Machine a SCSI bus and a WWN derived from the context id and the Machine
  name, so that the Kickstart proves it as OS-17 requires. The root of any
  other libvirt Machine is the virtio disk `vda`, which an OpenShift node
  names in its root-device hint (OPENSHIFT-66).
- **MACHINES-74** An `install` libvirt Machine MUST be allocated by its own
  step before its install step, as a vSphere Machine is
  ([os](os.md)). The allocation leaves the domain off.

### Erase

- **MACHINES-46** When `destroy` removes a bare-metal Machine, Bootwright
  MUST erase each disk with an `onRemoval` other than `retain`, after the
  system on it is removed, after the identity proof of `SAFETY-6`, and
  before the claim is released. For `clusterInstalled`, the root is the disk
  that the cluster installation recorded for the Machine's identity, and the
  cluster's removal has powered the machine off; a machine found on is not
  erased.
- **MACHINES-47** Bootwright MUST take `onRemoval` from the pinned
  `blueprint` commit of the `destroy`, or, for a Machine that this commit no
  longer declares, from the request in its record.
- **MACHINES-48** Bootwright MUST boot the inventory image and the erase
  worker from the `MachineImage` of the install profile for `install`, or of
  `maintenanceImageRef` for `clusterInstalled`, served by the `ArtifactServer` of
  the Machine's install, as its record names them. When the install, the
  inventory image or the erase worker of a Machine first uses a
  `MachineImage` and an `ArtifactServer` endpoint, Bootwright MUST record both
  in the Machine's record. For discovery before installation, use the
  Machine's encrypted inventory record so that a read-only disk report
  cannot be mistaken for an installed system. The inventory image MUST
  answer the controller with SSH on port 22 at the Machine's install
  address, the port that reaches the installed system there; it runs no
  other SSH server.
- **MACHINES-49** For `metadataClear`, the erase worker MUST overwrite the
  regions that make the disk read as empty to the vendor's probes, and read
  them back.
  `[hardware]`
- **MACHINES-50** For `logicalOverwrite`, the erase worker MUST overwrite
  every addressable byte of the disk, and read it back.
  `[hardware]`
- **MACHINES-51** Bootwright MUST record an erase as done only when the
  worker reports a complete read-back of every declared disk, never from the
  power state or from a missing system.
- **MACHINES-52** If the read-back of an erase or of an install clear is
  short or fails, Bootwright MUST fail the step (`machines.erase-incomplete`)
  and MUST NOT release the claim or boot the installer.
- **MACHINES-53** After a complete erase, Bootwright MUST power the Machine
  off.

`onRemoval` acts only when the Machine itself is removed; the removal of a
Ceph cluster zaps its OSD disks ([ceph](ceph.md)). `metadataClear` is not
sanitization: the data stays readable to a tool that looks for it.

### Removal

| Machine | What `destroy` does, after its add-on runs and its system are removed |
| --- | --- |
| bare metal, `install` or `clusterInstalled` | Erases the declared disks, ejects the media it inserted, powers the machine off, releases the claim. The machine and every retained disk stay. |
| libvirt, KubeVirt, vSphere | Deletes the machine with its disks, as [providers](providers.md) says. A `data-loss` effect. An installed vSphere or libvirt guest follows MACHINES-68. A libvirt domain also loses its media files in the pool (MACHINES-75). |
| `uninstalled` | Remove the verified owned VM and its recorded disks only through an approved provider removal. |
| `provided` | MACHINES-6. |

- **MACHINES-54** When `destroy` removes a cluster, Bootwright MUST keep that
  fact in the record of each node Machine of the cluster.
- **MACHINES-68** When `destroy` removes an `install` Machine whose VM has
  its own allocation record, a vSphere VM by media or by
  [full clone](os.md#template-clone) or a libvirt domain (MACHINES-74),
  Bootwright MUST retire the install record and the allocation as one step.
  It MUST unregister the recorded consumer first (OS-50), then stop the VM
  with the provider's hard stop (PROVIDERS-7), `virsh destroy` for libvirt,
  and delete it through the provider's removal, for libvirt the domain with
  its disks. It MUST retire both records only after the provider
  reads the VM back absent. A VM without this context's owner mark, or with
  other recorded identities, MUST block the removal with
  `safety.identity-mismatch`. An allocation never retires on its own while
  its install record exists (`destroy.in-use`). An install record without a
  recorded identity, from a failed or partial install, proves no system, so
  its removal blocks with `destroy.in-use` and deletes nothing.
- **MACHINES-75** When `destroy` removes a libvirt domain, Bootwright MUST,
  before it undefines the domain, prove that no other domain reads a file of
  the provider's virtual-media pool whose name MACHINES-70 derives from this
  domain, and MUST, after the domain and its disks are gone, delete each such
  file, inserted or left behind by an install that did not eject it, and read
  the pool back without them. A file that another domain reads blocks the
  removal before any effect and stays. The pool can then be removed
  (PROVIDERS-23). When an interrupted removal undefined the domain but left
  its disks or such a file, the next `destroy` MUST read them under the
  domain's frozen name, UUID and this context's pool, plan the removal again
  for the record that proves the domain, and finish it with the same
  refusals: no other domain reads a file, no file is a link, the pool is this
  context's. It MUST NOT retire the record while one of them remains. A
  subscription consumer still registered blocks it (OS-54).

## Scenarios

### MACHINES-S1 A Ceph machine is installed on a discovered root disk

Proves: MACHINES-21, MACHINES-31, MACHINES-34.

- Given `ceph-dc1-01` with `rootDisk.discover` and a BMC that lists every
  disk with its serial number and size, and proof of a blank root disk
- When the operator runs `bootwright apply`
- Then Bootwright records the system UUID, serial number and MAC set
- And it selects the one disk below the size limit and records it
- And the install writes only to that disk

### MACHINES-S2 A cable is moved to another server

Proves: MACHINES-22.

- Given `ocp-east-01` whose BMC reports a MAC set other than its `nics`
- When the operator runs `bootwright apply`
- Then Bootwright blocks `ocp-east-01` with `safety.identity-mismatch`
- And `ocp-east` waits for it, while `ceph-stretch` continues

### MACHINES-S3 Two disks match the discovery

Proves: MACHINES-32.

- Given a Machine with `rootDisk.discover` and two disks that match
- When the operator runs `bootwright apply`
- Then Bootwright blocks the Machine with `machines.disk-ambiguous`
- And the message names both disks, and the next step is to narrow `match`
  or to declare `rootDisk.serialNumber` and `rootDisk.sizeBytes`

### MACHINES-S4 A provided machine cannot be stopped

Proves: MACHINES-41.

- Given a `provided` Machine that is not the controller
- When the operator runs `bootwright machine power stop --name <m>`
- Then Bootwright refuses with `machines.power-refused` and changes nothing

### MACHINES-S5 A Ceph machine is removed with an erase

Proves: MACHINES-46, MACHINES-49, MACHINES-51, MACHINES-53.

- Given `ceph-dc1-01` with two data disks with `onRemoval: metadataClear`
- When the operator runs `bootwright destroy --kind Machine --name ceph-dc1-01`
  and types the acceptance id
- Then the machine leaves `ceph-stretch` and its system is removed
- And the worker clears both disks and reads them back
- And Bootwright powers the machine off and releases the claim

### MACHINES-S6 A failed server is replaced

Proves: MACHINES-21.

- Given the server of `ceph-dc1-01` died and a new server took its place
- When the operator removes `ceph-dc1-01` from `blueprint`, runs `destroy
  --undeclared` and then `forget` for the parts that stay `unknown`
- And adds a Machine for the new server with its BMC address and MAC set
- Then the next `apply` records the new identity and installs it

### MACHINES-S7 An erase is interrupted

Proves: MACHINES-51.

- Given an erase of `ceph-dc1-01` that the controller lost during writing
- When the operator runs the same `destroy` again
- Then Bootwright observes the step, which is `unknown`, before it acts
- And it erases again, and never takes the power state as proof

### MACHINES-S8 A provided machine stays

Proves: MACHINES-4, MACHINES-6.

- Given a `provided` Machine with an add-on run of the `tuned-profile` add-on
- When the operator destroys the Machine
- Then Bootwright removes the add-on run and its records
- And it does not power the machine on or off, erase it or change it

### MACHINES-S9 Allocate one blank guest

Proves: MACHINES-1, MACHINES-55.

- Given an `uninstalled` libvirt Machine with a profile and no guest settings
- When a creation reply is lost and the approved operation resumes
- Then Bootwright verifies the owned, stopped VM and disk IDs before completion
- And it starts neither an installer nor a second guest

### MACHINES-S10 A changed SSH contact

Proves: MACHINES-56.

- Given a provided Machine with a new address under its existing contact name
- When the endpoint presents an unrecognized host key
- Then Bootwright blocks access without assigning any address or accepting the new identity

### MACHINES-S11 A BMC login without certificate rights boots private media

Proves: MACHINES-18, MACHINES-19, MACHINES-20.

- Given a BareMetalHost with `virtualMedia.verification: unverified` whose BMC
  login may change the media verification setting but not write certificates,
  and whose BMC reads that verification on
- When the operator runs `bootwright apply` for its discovery, OpenShift or
  RHEL installation
- Then the plan shows the exception on that Machine with its warning
- And before each insert Bootwright turns the BMC's verification off, reads
  it back off and attaches the image, writing no certificate and importing
  no authority into the security service
- And after the eject it leaves the verification off, or turns it on again
  when the host declares `restoreVerification: true`
- And a BMC that refuses to turn its verification off blocks the Machine with
  `machines.media-trust-unavailable` before any image is attached
- And `unverified` in an environment default, or `restoreVerification` beside
  `verified`, is refused at validation

### MACHINES-S21 A BMC left at its vendor default trusts the artifact server

Proves: MACHINES-19, MACHINES-66.

- Given a bare-metal Machine with the default `virtualMedia.verification`
  whose BMC does not yet hold the artifact server's certificate and does not
  verify media fetches
- When the operator runs `bootwright apply`
- Then Bootwright imports the certificate into the BMC, enables
  verification, reads both back and then attaches the installer image
- And a BMC that publishes only a security service import receives the
  serving certificate with its issuer and trusts that issuer
- And a BMC whose security service still trusts the issuer of an earlier
  context imports this context's issuer into a free slot and keeps the
  earlier one, while a BMC with no free file-transfer slot refuses before
  any write and names the removal of an unused authority on the BMC
- And after the media is ejected Bootwright removes the authority it
  imported and leaves the earlier one
- And a BMC that publishes no certificate collection and no security service
  import blocks the Machine with `machines.media-trust-unavailable` before
  the image is attached

### MACHINES-S24 An installed host keeps its install identity

Proves: MACHINES-67.

- Given an installed bare-metal Machine with managed RHEL
- When the operator changes how its BMC verifies the artifact server, so the
  trust is left as found or the certificate is imported
- Then the Machine reports no drift and Bootwright plans no reinstall
- And the next boot of the installer uses the new trust

### MACHINES-S22 Firmware is proved before an OpenShift node boots

Proves: MACHINES-36, MACHINES-37, MACHINES-38.

- Given a bare-metal OpenShift node whose firmware declares `mode: prove`
  and `secureBoot: true`
- When the operator runs `bootwright apply` and the BMC reports Secure Boot off
- Then Bootwright fails the install step with `apply.step-failed`, naming
  `firmware.secureBoot`, writes no firmware setting and boots no installer
- And with `mode: enforce` Bootwright sets Secure Boot, reads it back and
  then boots the installer

### MACHINES-S23 An OpenShift node is erased when it is removed

Proves: MACHINES-46, MACHINES-48, MACHINES-52.

- Given a bare-metal OpenShift node whose root disk declares
  `onRemoval: metadataClear` and whose `maintenanceImageRef` names a
  `MachineImage`
- When the operator destroys the cluster and the Machine
- Then the cluster's removal powers the node off, and Bootwright boots the
  erase worker from that image on the root disk the cluster installed to
- And it releases the claim only after the worker reports a complete
  read-back; a short read-back fails the step with
  `machines.erase-incomplete` and keeps the claim

### MACHINES-S25 An installed vSphere guest is destroyed

Proves: MACHINES-68, OS-50, PROVIDERS-7.

- Given `rhel-01`, a vSphere Machine installed and registered by
  Bootwright, by media or by full clone, and running
- When the operator runs `bootwright destroy --kind Machine --name rhel-01`
  and gives the acceptance id
- Then the plan shows one step for `Machine/rhel-01` that names the VM's
  instance UUID as a `data-loss` effect
- And Bootwright unregisters the recorded consumer, stops the VM hard and
  deletes it with its recorded disks
- And it retires the install record and the allocation together once
  vCenter reports the VM absent
- And a VM whose owner mark names another context blocks the step with
  `safety.identity-mismatch` and stays

### MACHINES-S28 An installed libvirt guest is destroyed

Proves: MACHINES-68, MACHINES-75, OS-50, PROVIDERS-7.

- Given `rhel-01`, an `install` Machine of a libvirt provider on the
  controller, installed and registered by Bootwright, and running
- When the operator runs `bootwright destroy --kind Machine --name rhel-01`
  and gives the acceptance id
- Then the plan shows one step for `Machine/rhel-01` that names the domain
  UUID as a `data-loss` effect
- And Bootwright unregisters the recorded consumer, stops the domain and
  undefines it, then deletes its disks and the install image the pool still
  holds for it
- And it retires the install record and the allocation together once the
  hypervisor reads the domain back absent
- And a domain whose owner mark names another apply or context blocks the
  step with `safety.identity-mismatch` and stays
- And when the run is interrupted after the domain is undefined, the next
  `destroy` plans the same step again, deletes the disks and the install
  image it left, and only then retires both records

### MACHINES-S12 Exclusive host inventory

Proves: MACHINES-2, MACHINES-11, MACHINES-57.

- Given a physical Machine referencing one host with two wired ports
- When another Machine claims that host, or a host duplicates a port MAC
- Then validation fails before a provider acts
- And an unexpected system UUID at the same URL blocks recovery

### MACHINES-S13 Verified BMC defaults

Proves: MACHINES-11, MACHINES-16, MACHINES-17, PROVIDERS-10.

Give a host an explicit login and a provider with a different login and
a default CA. The connection uses the host login and provider CA directly.
A redirect to another host stops the request before forwarding credentials.
Removing both login references fails validation.

With `verification: certificate`, omitting the host's own trust reference
fails even with a provider CA. A valid pin accepts that exact BMC certificate
at the declared address even when the name differs. A replacement certificate
blocks the first HTTP request until the operator updates the pin.

### MACHINES-S14 Discovery boots only a Machine that is off

Proves: MACHINES-33, MACHINES-35, MACHINES-58.

- Given a bare-metal Machine whose BMC lists no disk serial numbers, and a
  second Machine recorded as installed
- When the operator runs `bootwright machine discover --name <both>`
- Then Bootwright reads Redfish first and proves the first Machine off before it boots
  the inventory image on it
- And it does not boot the installed Machine
- And it reports the claim digest and the selected disk of the first Machine

### MACHINES-S29 A powered-off BMC reports its drives sparsely

Proves: MACHINES-33, MACHINES-44, MACHINES-58, MACHINES-65, SAFETY-26.

- Given a powered-off bare-metal Machine whose BMC lists two drives with
  protocol `Unknown` and no state, serial number, capacity, media type or
  chassis link, and whose Machine declares a RAID root by its volume WWN,
  serial number and size with `onInstall: overwrite` and no data disks
- When the operator runs `bootwright machine discover --dry-run`
- Then Bootwright plans the RAM-only inventory boot and names the
  unproved evidence, for example `protocol not reported as SAS, SATA or
  NVMe`
- And `machine discover` admits the Linux report that shows one fixed,
  whole, writable local disk with the declared WWN, serial number and
  size, without comparing it with the two Redfish drives
- And the next `bootwright apply` plans the installation without
  `safety.isolation-required`, the pre-boot check passes on the same
  Redfish answer, and the installer proves the root again by its WWN
  before it writes (MACHINES-65)
- And a Linux report whose root is missing, ambiguous, removable, on USB
  or of another identity is refused, also at installation
- And before an OpenShift install, an undeclared fixed local disk in the
  Linux report is refused (`machines.disk-ambiguous`), while a RHEL
  install ignores it
- And `Removable: true`, a network or removable protocol such as `USB` or
  `iSCSI`, `Critical` health, a spare designation or a link from another
  chassis is refused before any boot
- And the same sparse answer on a powered-on Machine blocks its inventory
  step with `safety.machine-on` and the advice to power the Machine off
  for a RAM-only Linux inventory
- And a qualified Redfish inventory that selects the declared disks skips
  the boot
- And an inventory boot whose listener returns HTTP 403 stops with
  `disk discovery stopped during private HTTPS media delivery` and the
  HTTP 403 description first, and its `next` names the apply of the
  `ArtifactServer`; a stop during the wait for the inventory names the
  Machine's declared address instead
- And `bootwright machine bmc info` shows each drive's protocol and media
  type as a Redfish enum value or as `missing`, `empty` or
  `unrecognized`, and its identity as `reported`, `missing`,
  `placeholder` or `invalid`

### MACHINES-S30 One apply installs bare metal that Redfish cannot inventory

Proves: MACHINES-33, MACHINES-35, MACHINES-58, MACHINES-65, SAFETY-26, SAFETY-44.

- Given a fresh context whose managed `ArtifactServer` has not run, an
  OpenShift Agent cluster on two powered-off bare-metal Machines and a
  RHEL Ceph host, all with `onInstall: overwrite` roots pinned by WWN,
  serial number and size, whose BMCs list their drives sparsely, and a
  third powered-off Machine whose Redfish inventory qualifies
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists the `ArtifactServer`, then
  `Machine/<name>/inventory` for each Machine, each needing the
  `ArtifactServer` and its `MachineImage`, then the Machines'
  installation steps and the cluster's install, and the effects name the
  inventory boot and the declared root identities; nothing boots
- When the operator runs `bootwright apply --yes`
- Then each inventory step runs after the `ArtifactServer` and its
  `MachineImage`, each installation starts from its Machine's fresh
  report without a second approval, and the Machine whose Redfish
  inventory qualifies does not boot
- And a Linux report whose root differs from the declared identity blocks
  that Machine's installation with `machines.disk-ambiguous`
- And a Machine that is powered on blocks its inventory step with
  `safety.machine-on` and the advice `bootwright machine power stop`;
  in the preview this stops the apply, and when it is powered on after
  the preview only that Machine's steps and their dependents stop
- And when the operation is interrupted after the boots, a resume within
  30 minutes uses the reports; after they expired, the inventory steps
  boot again before any installation
- And a boot that stops names the collection's phase text first and, as
  next, the command that continues the operation; `apply` and
  `destroy` may also take over an unfinished discover
- And `bootwright machine discover --name <machine> --dry-run` in the
  same fresh context plans the `ArtifactServer` and the inventory step
  as one plan instead of refusing

### MACHINES-S15 A stale blank-disk inspection

Proves: MACHINES-59, MACHINES-60.

- Given an inspection file for `ceph-dc1-01` whose `expires` has passed
- When the operator runs `bootwright apply`
- Then Bootwright blocks the install with `safety.isolation-required` and writes nothing to the disk
- And a fresh file that lists the root disk as blank lets the next `apply` go on

### MACHINES-S16 A hard power-off of a cluster member

Proves: MACHINES-61.

- Given `ceph-dc1-01` is recorded as a member of `ceph-stretch`
- When the operator runs `bootwright machine power stop --name ceph-dc1-01 --hard --yes`
- Then Bootwright refuses with `safety.acceptance-required` before any power command
- And the same command with the acceptance id of its `data-loss` effect, which names `ceph-stretch`, powers the machine off

### MACHINES-S17 A BMC address moves

Proves: MACHINES-62.

- Given `ceph-dc1-01` is recorded, and its host declares a new BMC address
- When the new address reports another system UUID and the operator runs `bootwright apply`
- Then Bootwright blocks the Machine with `safety.identity-mismatch` and keeps the recorded address and claim
- And when the new address reports the recorded identity, the next `apply` uses it and moves the claim

### MACHINES-S18 Install-time data disk reuse

Proves: MACHINES-30, MACHINES-49, SAFETY-6, SAFETY-20.

- Given a blank root, two declared disks marked for clearing and one retained disk
- When the operator reviews a fresh physical installation
- Then the installer lists the two clears separately from the root write
- And a missing disk, changed target set or root alias blocks installation
- And a later apply cannot repeat the clears on the installed Machine

### MACHINES-S19 Prepare physical hosts before installation

Proves: MACHINES-41, MACHINES-44, MACHINES-45, MACHINES-63, MACHINES-64.

- Given declared bare metal without an installation record
- When the operator runs `machine bmc info` with incomplete NIC inventory
- Then show endpoint status with identity unchecked and allow no changes
- When the operator checks power or previews a stop
- Then read the hardware without taking a claim or changing power
- And a rejected BMC certificate identifies the TLS check without disclosing the response
- And a check of two hosts returns the second reading even if the first BMC fails
- And a conflicting or changed target prevents the entire batch from starting
- And an approved stop reserves hardware without completing installation
- And ejecting unrecorded media needs approval for the same host and image
- And no preview or error exposes the image address

### MACHINES-S20 Reuse an explicitly selected physical OS disk

Proves: MACHINES-24, MACHINES-59, MACHINES-65, SAFETY-6, SAFETY-20.

- Given a RHEL or OpenShift Machine with an explicit root overwrite
- When the powered-off host reports the selected identity and capacity
- Then approval names the disk and does not require a blank inspection
- And a different disk or missing data disk blocks the handoff
- And for a verified local RAID volume, both installers select the volume
  by WWN and reject a change to its backing drives before boot
- And a powered-off direct drive with a missing state needs the Linux inventory
- And a later drive with `Critical` health blocks discovery even after an entry with missing state
- And if Redfish lacks the volume serial, an approved RAM boot must
  show the same WWN, serial number and capacity before installer selection
- And a Machine without that policy still needs proof of a blank root

### MACHINES-S26 RHEL is installed on a libvirt guest

Proves: MACHINES-69, MACHINES-70, MACHINES-71, MACHINES-73, MACHINES-74.

- Given an `install` Machine of a libvirt provider on the controller
- When the operator runs `bootwright apply`
- Then the allocation step creates the domain off, with its root disk on
  SCSI with a derived WWN and one empty CD-ROM
- And the install step copies the install image into the media pool,
  inserts it with `virsh change-media` while the domain is off and starts
  the domain
- And after the installer powers the guest off, Bootwright ejects the
  media, removes the file from the pool and boots the installed disk

### MACHINES-S27 A libvirt guest on a remote hypervisor is not installed

Proves: MACHINES-72.

- Given a libvirt provider whose hypervisor Machine is an `install` Machine
- And a `clusterInstalled` Machine of that provider
- When the operator runs `bootwright validate`
- Then Bootwright refuses the Machine with `machines.invalid`

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `machines.discovery-unavailable` | refused | MACHINES-33, MACHINES-58: the selected target cannot supply the requested hardware inventory. | Resolve the named contradiction, connection or identity failure. When Redfish cannot prove the drives, power the Machine off and run `machine discover` for the RAM-only Linux inventory. When the inventory boot stopped, follow the `next` of its phase (MACHINES-58). For the default policy, check the trusted inspection. |
| `machines.invalid` | refused | MACHINES-1, MACHINES-2, MACHINES-7, MACHINES-8, MACHINES-9, MACHINES-10, MACHINES-11, MACHINES-12, MACHINES-13, MACHINES-14, MACHINES-15, MACHINES-20, MACHINES-24, MACHINES-25, MACHINES-26, MACHINES-27, MACHINES-28, MACHINES-29, MACHINES-39, MACHINES-72 | Fix the field that the message names in the input file, then run the command again. |
| `machines.media-trust-unavailable` | blocked | MACHINES-19, MACHINES-66 | Make the BMC trust the CA of the artifact server. For `virtualMedia.verification: unverified`, give the BMC login the right to change its media verification setting, or turn that setting off on the BMC. Then run `bootwright apply`. |
| `machines.disk-ambiguous` | blocked | MACHINES-32 | Check the root WWN or direct drive serial and exact capacity. Narrow `rootDisk.discover.match` for discovery. Repeat `machine discover --dry-run` for the named machine. |
| `machines.power-refused` | refused | MACHINES-41, MACHINES-45, MACHINES-63, MACHINES-64. The selected Machine, its record or its power or media state does not permit this operation. | Check the named Machine with `bootwright machine check --name <machine>` and inspect `bootwright status`. Use the owner's tools for a provided host. Resolve conflicting records or unknown media before retrying. |
| `machines.erase-incomplete` | failed | MACHINES-52: an erase or the install clear of MACHINES-30 did not read back complete. | Run `bootwright machine check --name <m>`, then the same command again. If Bootwright cannot reach the Machine, run `forget`. |

## Fields

### BareMetalHost

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.providerRef` | string | yes | | immutable | A bare-metal MachineProvider. |
| `spec.uuid` | string | no | observed | immutable | Expected system UUID. |
| `spec.serialNumber` | string | no | observed | immutable | Expected system serial number. |
| `spec.bmc.address` | string | on bare metal | | live | The Redfish address of one `ComputerSystem` (MACHINES-12). A change follows MACHINES-62. |
| `spec.bmc.credentialsRef` | string | on bare metal, unless the provider declares a default | the provider's default | live | The BMC login. A `usernamePassword` Secret. |
| `spec.bmc.tls.verification` | string | no | `verified` | live | `verified`, `certificate` (explicit pin) or `unverified`, for the controller's connection to the BMC. A new or changed `unverified` value is a `trust` effect. |
| `spec.bmc.tls.trustBundleRef` | string | no | the provider's default, else the system trust | live | A `caBundle` Secret. Required directly on the host for `certificate` (one server certificate). Only `verified` can inherit trust. Refused with `unverified`. |
| `spec.bmc.virtualMedia.verification` | string | no | `verified` | live | `verified` or `unverified`, for the BMC's connection to the artifact server under MACHINES-18. `verified` imports the server certificate and enables verification (MACHINES-66). `unverified` imports no certificate and turns the BMC's media verification off before each insert, for every media kind; it is valid only on the host itself (MACHINES-20). The plan shows it on each Machine as a `trust` effect. |
| `spec.bmc.virtualMedia.restoreVerification` | boolean | no | `false` | live | Only with `unverified`: `true` turns the BMC's media verification on again after each eject; `false` leaves it off. Refused with `verified` and in a default (MACHINES-20). |
| `spec.nics[].name` | string | yes | | immutable | Unique physical port name. |
| `spec.nics[].macAddress` | string | yes | | immutable | Expected physical MAC address in lower case with colons. |
| `spec.nics[].attachmentRef` | string | no | the provider's only attachment | immutable | The attachment of the provider that the NIC is attached to. |

### Machine

One machine, physical or virtual: its provider, hardware, disks, site,
network addresses and the way its operating system arrives.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.siteRef` | string | no | | immutable | A site of `Environment.spec.sites` ([environment](../api/environment.md)). [ceph](ceph.md) says when a member needs it. |
| `spec.hardware.hostRef` | string | physical | | immutable | Exclusive claim on a BareMetalHost. |
| `spec.hardware.providerRef` | string | virtual | | immutable | VM MachineProvider. |
| `spec.hardware.profileRef` | string | on libvirt, KubeVirt, vSphere | | immutable | A machine profile of the provider ([providers](providers.md)). Refused on bare metal. |
| `spec.hardware.firmware.mode` | string | no | `enforce` | immutable | `enforce` sets and proves; `prove` only compares. |
| `spec.hardware.firmware.secureBoot` | boolean | no | | immutable | The declared Secure Boot state. |
| `spec.hardware.firmware.biosAttributes` | map | no | | immutable | BIOS attribute names to a string, integer or boolean, passed as they are. |
| `spec.hardware.nics[].name` | string | yes | | immutable | The name of the NIC in this Machine. On a virtual machine it is the interface name. |
| `spec.hardware.nics[].macAddress` | string | optional on vSphere | | immutable | Virtual MAC, assigned by the provider if omitted. |
| `spec.hardware.nics[].attachmentRef` | string | no | the provider's only attachment | immutable | The attachment of the provider that the NIC is attached to. |
| `spec.hardware.rootDisk.wwn` | string | explicit identity | | immutable | Use `0x` and 16 or 32 lower-case hex digits. For hardware RAID use the logical volume WWN (MACHINES-65). |
| `spec.hardware.rootDisk.serialNumber` | string | explicit identity | | immutable | The OS-visible serial number. Needs `sizeBytes`. For RAID verify it through Linux inventory. |
| `spec.hardware.rootDisk.sizeBytes` | integer | with `serialNumber` or `overwrite` | | immutable | The exact size of the root disk, in bytes. |
| `spec.hardware.rootDisk.discover` | object | without explicit identity | | immutable | Select the root disk at the first contact. `{}` takes any disk that MACHINES-31 admits. |
| `spec.hardware.rootDisk.discover.match.model` | string | no | | immutable | Only a disk of this model is selected. |
| `spec.hardware.rootDisk.discover.match.minSizeBytes` | integer | no | | immutable | Only a disk of at least this size is selected. |
| `spec.hardware.rootDisk.discover.match.maxSizeBytes` | integer | no | | immutable | Only a disk of at most this size is selected. |
| `spec.hardware.rootDisk.onInstall` | string | no | `requireBlank` | immutable | `requireBlank` or explicit `overwrite` for one verified OS target (MACHINES-65). |
| `spec.hardware.rootDisk.onRemoval` | string | no | `retain` | live | `retain`, `metadataClear` or `logicalOverwrite`. |
| `spec.hardware.dataDisks[].serialNumber` | string | yes | | immutable | The serial number of the data disk. |
| `spec.hardware.dataDisks[].wwn` | string | no | | immutable | The WWN of the data disk. |
| `spec.hardware.dataDisks[].sizeBytes` | integer | yes | | immutable | The exact size of the data disk, in bytes. |
| `spec.hardware.dataDisks[].onInstall` | string | no | `retain` | immutable | `retain` or `metadataClear`. Only `install` permits `metadataClear`. |
| `spec.hardware.dataDisks[].onRemoval` | string | no | `retain` | live | `retain`, `metadataClear` or `logicalOverwrite`. |
| `spec.hardware.maintenanceImageRef` | string | with `clusterInstalled` and an erase or `rootDisk.discover` | | live | The `MachineImage` that the inventory image and the erase worker boot from (MACHINES-48). |
| `spec.os.install` | object | one of four | | immutable | Bootwright installs the OS selected by the profile. |
| `spec.os.install.profileRef` | string | with `install` | | initial | The `MachineInstallProfile` of the install ([os](os.md)). |
| `spec.os.clusterInstalled` | object | one of four | | immutable | `{}`. The cluster's installer writes the system. |
| `spec.os.uninstalled` | object | one of four | | immutable | Empty. Allocate a VM with no installed system (MACHINES-55). |
| `spec.os.provided` | object | one of four | | immutable | `{}`. The machine is only reached. |
| `spec.network.configRef` | string | no | | immutable | The `MachineNetworkConfig` of the machine. Refused with `provided`. |
| `spec.network.installAddressRef` | string | no | as [networks](networks.md) selects the install address | immutable | The `name` of an entry of `spec.network.addresses[]` that the install uses. |
| `spec.network.addresses[].name` | string | yes | | immutable | An assignment name unique in this Machine. |
| `spec.network.addresses[].address` | string | yes | | immutable | A static IP address. |
| `spec.network.addresses[].interface` | string | yes | | immutable | The interface that gets the address. |
| `spec.network.contacts[].name` | string | yes | | live | A contact name. When `fqdn` is absent, derive it from the Machine name and machines domain. |
| `spec.network.contacts[].address` | string | yes | | live | An IP address or DNS name used to reach the Machine. No interface assignment. |
| `spec.network.interfaceMatches[].interface` | string | yes | | immutable | An interface name of the system. |
| `spec.network.interfaceMatches[].nicRef` | string | yes | | immutable | The NIC of this Machine that has that interface. |
| `spec.access.local` | object | one of two, with `provided` | | live | `{}`. This Machine is the controller host: Bootwright runs commands on it directly. |
| `spec.access.ssh.addressRef` | string | no | `ssh`, else `fqdn` | live | The `name` of an entry of `spec.network.contacts[]` used for the login. |
| `spec.access.ssh.port` | integer | no | `22` | live | The SSH port. |
| `spec.access.ssh.user` | string | with `ssh` | | live | The account of the lifecycle login. |
| `spec.access.ssh.keyPairRef` | string | with `ssh` | | live | The key pair of the lifecycle login. An `sshKeyPair` Secret. |
| `spec.access.ssh.privilege` | string | no | `sudo` | live | `root` (the user is `root`) or `sudo` (sudo without a password). |
| `spec.egressProfileRef` | string | no | direct | live | Select one EgressProfile. Null suppresses inheritance. |
