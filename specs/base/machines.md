# Machines

This file governs the `Machine` kind: one declared machine, physical or
virtual. It says which fields identify the hardware and its disks, who
installs the operating system, how Bootwright finds a root disk, how each
provider powers a machine, and how a disk is erased when its Machine is
removed.

- **Area:** `machines` (rules `MACHINES-n`, codes `machines.*`)
- **Owns:** the `Machine` fields; the three ways an operating system arrives
  (`install`, `clusterInstalled`, `provided`); placement on a site; what each
  provider admits; hardware identity at the first contact; disk naming,
  `onInstall` and `onRemoval`; root-disk discovery; firmware settings; the
  power, media and BMC commands; the erase of a physical disk
- **Related:** [providers](providers.md), [os](os.md),
  [networks](networks.md), [controller](controller.md),
  [safety](../lifecycle/safety.md), [destroy](../lifecycle/destroy.md),
  [access](../trust/access.md), [trust](../trust/trust.md)

## Scope

- Ownership, the claim on a physical machine, two Machines with one hardware
  identity, the identity check before a write (`SAFETY-6`), the general power
  rules, holds and sensitive effects: [safety](../lifecycle/safety.md).
- What each provider creates for a virtual Machine, and how it removes it:
  [providers](providers.md).
- The RHEL install, its registration, its SSH host keys, the lifecycle login
  of an installed Machine: [os](os.md).
- The install of a cluster member and its role: [openshift](openshift.md),
  [ceph](ceph.md).
- Addresses in networks, NMState and cross-object network checks:
  [networks](networks.md).
- Selection, the order across objects, a member leaving its cluster,
  `forget`: [destroy](../lifecycle/destroy.md).
- Sessions, `machine enroll`, `machine trust`: [access](../trust/access.md),
  [trust](../trust/trust.md).
- Add-ons that target a Machine: [bindings](../gitops/bindings.md).

## Model

A Machine names its provider, its hardware and the way its operating system
arrives. It never declares a role: it is a cluster member because a cluster
names it, and a service machine because a service names it.

| Way (`spec.os`) | Who writes the operating system | What Bootwright does with the Machine |
| --- | --- | --- |
| `install` | Bootwright, with the RHEL installer ([os](os.md)). | Identifies or creates it, installs it, reaches it, removes it. |
| `clusterInstalled` | The cluster's installer ([openshift](openshift.md)). | Identifies or creates it and boots the cluster's installer on it. |
| `provided` | Whoever provides the machine. | Only reaches it with a declared login and runs add-ons on it. |

| Provider | The Machine is | Hardware fields |
| --- | --- | --- |
| bare metal | A physical machine behind a Redfish BMC. Bootwright never creates it. | `bmc`, `firmware`, `nics` with MAC addresses, `rootDisk`, `dataDisks`, `workerImageRef` |
| libvirt, KubeVirt | A virtual machine that the provider creates. | `profileRef`, `nics` without MAC addresses |
| vSphere | A virtual machine that the provider creates. | `profileRef`, `nics` with optional MAC addresses |
| none | A `provided` machine that no provider manages, for example the controller. | none |

```yaml
# excerpt of examples/cloud-platform/input-files/infra/machines/ceph-stretch/machine-01.yaml
apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: ceph-dc1-01
  labels:
    role: ceph
spec:
  site: dc1
  hardware:
    providerRef: bare-metal
    bmc:
      address: https://bmc-ceph-dc1-01.example.test/redfish/v1/Systems/1
      tls:
        trustBundleRef: ceph-bmc-ca-bundle
    nics:
      - name: ens65f0
        macAddress: 00:00:5e:00:53:11
        segmentRef: ceph-network
      - name: ens65f1
        macAddress: 00:00:5e:00:53:12
        segmentRef: ceph-network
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

The BMC login comes from the provider's default here (`ceph-bmc-credentials`).

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Read the identity of a physical machine | Redfish `ComputerSystem` (`UUID`, `SerialNumber`, `PowerState`) and its `EthernetInterfaces` |
| Read the disks of a physical machine | Redfish `Storage` and `Drive`; when they are not complete, a RAM-only Linux image built from the RHEL boot media with Lorax `mkksiso` |
| Set or prove firmware | Redfish `Bios` with its settings object, `SecureBoot`, `Boot.BootSourceOverrideMode` |
| Insert and eject media | Redfish `VirtualMedia` `InsertMedia` and `EjectMedia`; libvirt `virsh change-media`; a KubeVirt CD-ROM disk from a CDI DataVolume filled with `virtctl image-upload`; a vSphere CD-ROM device on a datastore file |
| Power a physical machine | Redfish `ComputerSystem.Reset`: `On`, `GracefulShutdown`, `ForceOff`, `GracefulRestart`, `ForceRestart` |
| Power a libvirt machine | `virsh start`, `shutdown`, `destroy`, `reboot`, `reset` |
| Power a KubeVirt machine | The `start`, `stop` and `restart` subresources of the `VirtualMachine`, as `virtctl` uses them |
| Power a vSphere machine | vCenter `PowerOnVM`, `ShutdownGuest`, `PowerOffVM`, `RebootGuest`, `ResetVM`, through `govc vm.power` |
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
  none, or more than one, of `install`, `clusterInstalled` and `provided`.
- **MACHINES-2** Bootwright MUST refuse a Machine with `install` or
  `clusterInstalled` that names no `spec.hardware.providerRef`.
- **MACHINES-3** Where `clusterInstalled` is declared, Bootwright MUST NOT
  write the machine's operating system itself; it boots the cluster's
  installer on it.
- **MACHINES-4** Where `provided` is declared, Bootwright MUST NOT power the
  machine on; [safety](../lifecycle/safety.md) forbids the other effects.
  Rests on DEC-79.
- **MACHINES-5** Where `provided` is declared on a Machine that is not the
  controller, Bootwright MUST change its host name, time, registration and
  firewall only through an add-on run that a binding declares. On the
  controller Machine, the steps of [services](services.md),
  [providers](providers.md) and [controller](controller.md) act directly.
  Rests on DEC-79.
  Rests on DEC-92.
- **MACHINES-6** When `destroy` removes a `provided` Machine, Bootwright
  MUST keep the machine and drop only its records and the add-on runs on it.
  Rests on DEC-79.
- **MACHINES-7** Bootwright MUST refuse `spec.access` on a Machine that is
  not `provided`.
- **MACHINES-8** Bootwright MUST refuse a `provided` Machine whose
  `spec.access` holds none, or both, of `local` and `ssh`.
  Rests on DEC-79.
- **MACHINES-9** Bootwright MUST refuse `spec.access.local` on more than one
  Machine of the environment.

An installed Machine gets its login from its install. The SSH host keys of
an installed Machine are generated by Bootwright ([os](os.md)). A cluster
member is reached through its cluster ([access](../trust/access.md)).

### Hardware by provider

- **MACHINES-10** Bootwright MUST refuse a hardware field that the Machine's
  provider does not admit (table in [Model](#model)), and name the field and
  the provider.
- **MACHINES-11** Bootwright MUST refuse a bare-metal Machine with `install`
  or `clusterInstalled` that has no `bmc.address`, no BMC credentials, no NIC,
  or a NIC without `macAddress`.
- **MACHINES-12** Bootwright MUST refuse a BMC address that is not
  `https://<host>[:<port>]/redfish/v1/Systems/<id>` or the same with
  `http://`, and MUST NOT rewrite the address.
- **MACHINES-13** Bootwright MUST refuse an `http://` BMC address unless the
  Machine declares `bmc.tls.verification: unverified`.
- **MACHINES-14** Bootwright MUST refuse a libvirt, KubeVirt or vSphere
  Machine without `profileRef`.
- **MACHINES-15** Bootwright MUST refuse two NICs of one Machine with the
  same name or the same MAC address.

### Trust of the BMC

- **MACHINES-16** Bootwright MUST verify the TLS certificate of a BMC
  against `tls.trustBundleRef`, else the provider's
  `spec.baremetal.defaults.bmc.tls.trustBundleRef`, else the system trust,
  unless the Machine declares `tls.verification: unverified`.
- **MACHINES-17** Bootwright MUST connect to a BMC directly at the host of
  `bmc.address`, never through a proxy, and MUST NOT follow a redirect to
  another host.
- **MACHINES-18** Before it inserts media, Bootwright MUST make the BMC
  verify the TLS certificate of the artifact server, unless the Machine
  declares `virtualMedia.verification: unverified`.
  `[hardware]`
- **MACHINES-19** If a BMC can neither verify the artifact server already
  nor import its CA certificate, Bootwright MUST block the Machine before it
  inserts media (`machines.media-trust-unavailable`).
- **MACHINES-20** Bootwright MUST refuse `unverified` in a default of a
  provider or of the environment; it is valid only on the Machine itself.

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

### Disks

- **MACHINES-24** Bootwright MUST refuse a bare-metal Machine with `install`
  or `clusterInstalled` whose `rootDisk` holds none, or more than one, of
  `wwn`, `serialNumber` with `sizeBytes`, and `discover`.
- **MACHINES-25** Bootwright MUST refuse a `dataDisks` entry whose
  `onInstall` and `onRemoval` are both `retain` and that no other object
  names.
- **MACHINES-26** Bootwright MUST refuse a `dataDisks` entry whose serial
  number or WWN is also the root disk's, or another entry's.
- **MACHINES-27** Bootwright MUST refuse `onInstall: metadataClear` on a
  Machine that is not `install`.
- **MACHINES-28** Bootwright MUST refuse an `onRemoval` other than `retain`
  on a Machine that is not bare metal with `install` or `clusterInstalled`,
  or whose BMC is `unverified`.
- **MACHINES-29** Bootwright MUST refuse a bare-metal `clusterInstalled`
  Machine with an erasing `onRemoval` or with `rootDisk.discover`, and no
  `workerImageRef`.
- **MACHINES-30** During the install of a Machine with `install`, after the
  identity proof of `SAFETY-6` and before the installer writes the root disk,
  Bootwright MUST clear each data disk with `onInstall: metadataClear` as
  MACHINES-49 states, read-back included.

No field takes a device path. A disk that is not listed is never touched.
Each disk that an install overwrites or clears, or that an erase names, is
its own `data-loss` effect, with the machine UUID and the disk's serial number.

### Root-disk discovery

- **MACHINES-31** Where `rootDisk.discover` is declared, Bootwright MUST
  select exactly one fixed whole disk that matches `match` and has a unique
  serial number or WWN, and record its serial number, WWN and size.
- **MACHINES-32** If no disk, or more than one disk, matches, Bootwright
  MUST block the Machine (`machines.disk-ambiguous`) and MUST NOT pick one.
- **MACHINES-33** If the BMC inventory does not list every disk with its
  serial number and size, Bootwright MUST boot the RAM-only inventory image
  (MACHINES-48) to read the disks.
- **MACHINES-34** After Bootwright recorded a root disk, it MUST install
  only on that disk, also when a later discovery selects another one.
- **MACHINES-35** `machine discover` MUST NOT boot the inventory image on a
  Machine whose system is recorded as installed.

### Firmware

- **MACHINES-36** Where `firmware.mode` is `enforce`, Bootwright MUST set
  each declared firmware setting and read it back before the installer
  boots.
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
| `machine start` | `On` | `virsh start` | `start` | `PowerOnVM` |
| `machine stop` | `GracefulShutdown` | `virsh shutdown` | `stop` | `ShutdownGuest` |
| `machine stop --hard` | `ForceOff` | `virsh destroy` | `stop` with no grace period | `PowerOffVM` |
| `machine restart` | `GracefulRestart` | `virsh reboot` | `restart` | `RebootGuest` |
| `machine restart --hard` | `ForceRestart` | `virsh reset` | `restart` with no grace period | `ResetVM` |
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
- **MACHINES-44** `machine check` MUST only read: power state, hardware
  identity against the record, and inserted media.
- **MACHINES-45** `machine media eject` MUST eject only media whose address
  Bootwright recorded at insertion, and MUST NOT eject other media.

The refusal of the controller host (`safety.controller-target`), the power
rules of steps, the claim and holds: [safety](../lifecycle/safety.md). Steps
that use one BMC or one media slot never run together ([plan](../lifecycle/plan.md)).

### Erase

- **MACHINES-46** When `destroy` removes a bare-metal Machine, Bootwright
  MUST erase each disk with an `onRemoval` other than `retain`, after the
  system on it is removed, after the identity proof of `SAFETY-6`, and
  before the claim is released.
- **MACHINES-47** Bootwright MUST take `onRemoval` from the pinned
  `foundation` commit of the `destroy`, or, for a Machine that this commit no
  longer declares, from the request in its record.
- **MACHINES-48** Bootwright MUST boot the inventory image and the erase
  worker from the `MachineImage` of the install profile for `install`, or of
  `workerImageRef` for `clusterInstalled`, served by the `ArtifactServer` of
  the Machine's install, as its record names them. When the install, the
  inventory image or the erase worker of a Machine first uses a
  `MachineImage` and an `ArtifactServer` endpoint, Bootwright MUST record both
  in the Machine's record.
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
| libvirt, KubeVirt, vSphere | Deletes the machine with its disks, as [providers](providers.md) says. A `data-loss` effect. |
| `provided` | MACHINES-6. |

- **MACHINES-54** When `destroy` removes a cluster, Bootwright MUST keep that
  fact in the record of each node Machine of the cluster.

## Scenarios

### MACHINES-S1 A Ceph machine is installed on a discovered root disk

Proves: MACHINES-21, MACHINES-31, MACHINES-34.

- Given `ceph-dc1-01` with `rootDisk.discover` and a BMC that lists every
  disk with its serial number and size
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
- When the operator runs `bootwright machine stop --name <m>`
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
- When the operator removes `ceph-dc1-01` from `foundation`, runs `destroy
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

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `machines.invalid` | refused | MACHINES-1, 2, 7 to 15, 20, 24 to 29, 39 | Fix the field that the message names in the input file, then run the command again. |
| `machines.media-trust-unavailable` | blocked | MACHINES-19 | Make the BMC trust the CA of the artifact server, or declare `virtualMedia.verification: unverified` on the Machine. Then run `bootwright apply`. |
| `machines.disk-ambiguous` | blocked | MACHINES-32 | Narrow `rootDisk.discover.match`, or declare `rootDisk.serialNumber` and `rootDisk.sizeBytes`. Then run `bootwright apply`. |
| `machines.power-refused` | refused | MACHINES-41 | Power the machine with its owner's own tools. |
| `machines.erase-incomplete` | failed | MACHINES-52: an erase or the install clear of MACHINES-30 did not read back complete. | Run `bootwright machine check --name <m>`, then the same command again. If Bootwright cannot reach the Machine, run `forget`. |

## Fields

### Machine

One machine, physical or virtual: its provider, hardware, disks, site,
network addresses and the way its operating system arrives.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.site` | string | no | | immutable | A site of `Environment.spec.sites` ([environment](../api/environment.md)). [ceph](ceph.md) says when a member needs it. |
| `spec.hardware.providerRef` | string | with `install` or `clusterInstalled` | | immutable | The `InfraProvider` of the machine. |
| `spec.hardware.profileRef` | string | on libvirt, KubeVirt, vSphere | | immutable | A machine profile of the provider ([providers](providers.md)). Refused on bare metal. |
| `spec.hardware.bmc.address` | string | on bare metal | | immutable | The Redfish address of one `ComputerSystem` (MACHINES-12). |
| `spec.hardware.bmc.credentialsRef` | string | on bare metal, unless the provider declares a default | the provider's default | live | The BMC login. A `usernamePassword` Secret. |
| `spec.hardware.bmc.tls.verification` | string | no | `verified` | live | `verified` or `unverified`, for the controller's connection to the BMC. A new or changed `unverified` value is a `trust` effect. |
| `spec.hardware.bmc.tls.trustBundleRef` | string | no | the provider's default, else the system trust | live | The CA of the BMC. A `caBundle` Secret. Refused with `unverified`. |
| `spec.hardware.bmc.virtualMedia.verification` | string | no | `verified` | live | `verified` or `unverified`, for the BMC's connection to the artifact server. A new or changed `unverified` value is a `trust` effect. |
| `spec.hardware.firmware.mode` | string | no | `enforce` | initial | `enforce` sets and proves; `prove` only compares. |
| `spec.hardware.firmware.secureBoot` | boolean | no | | initial | The declared Secure Boot state. |
| `spec.hardware.firmware.biosAttributes` | map | no | | initial | BIOS attribute names to a string, integer or boolean, passed as they are. |
| `spec.hardware.nics[].name` | string | yes | | immutable | The name of the NIC in this Machine. On a virtual machine it is the interface name. |
| `spec.hardware.nics[].macAddress` | string | on bare metal | | immutable | The MAC address, lower case, with colons. Refused on libvirt and KubeVirt, which derive it. Optional on vSphere. |
| `spec.hardware.nics[].segmentRef` | string | no | the provider's only segment | immutable | The segment of the provider that the NIC is attached to. |
| `spec.hardware.rootDisk.wwn` | string | one form of three | | immutable | The WWN of the root disk: `0x` and 16 or 32 lower-case hex digits. |
| `spec.hardware.rootDisk.serialNumber` | string | one form of three | | immutable | The serial number of the root disk. Needs `sizeBytes`. |
| `spec.hardware.rootDisk.sizeBytes` | integer | with `serialNumber` | | immutable | The exact size of the root disk, in bytes. |
| `spec.hardware.rootDisk.discover` | object | one form of three | | immutable | Select the root disk at the first contact. `{}` takes any disk that MACHINES-31 admits. |
| `spec.hardware.rootDisk.discover.match.model` | string | no | | immutable | Only a disk of this model is selected. |
| `spec.hardware.rootDisk.discover.match.minSizeBytes` | integer | no | | immutable | Only a disk of at least this size is selected. |
| `spec.hardware.rootDisk.discover.match.maxSizeBytes` | integer | no | | immutable | Only a disk of at most this size is selected. |
| `spec.hardware.rootDisk.onRemoval` | string | no | `retain` | live | `retain`, `metadataClear` or `logicalOverwrite`. |
| `spec.hardware.dataDisks[].serialNumber` | string | yes | | immutable | The serial number of the data disk. |
| `spec.hardware.dataDisks[].wwn` | string | no | | immutable | The WWN of the data disk. |
| `spec.hardware.dataDisks[].sizeBytes` | integer | yes | | immutable | The exact size of the data disk, in bytes. |
| `spec.hardware.dataDisks[].onInstall` | string | no | `retain` | initial | `retain` or `metadataClear`. Only with `install`. |
| `spec.hardware.dataDisks[].onRemoval` | string | no | `retain` | live | `retain`, `metadataClear` or `logicalOverwrite`. |
| `spec.hardware.workerImageRef` | string | with `clusterInstalled` and an erase or `rootDisk.discover` | | live | The `MachineImage` that the inventory image and the erase worker boot from (MACHINES-48). |
| `spec.os.install.profileRef` | string | with `install` | | initial | The `MachineInstallProfile` of the install ([os](os.md)). |
| `spec.os.clusterInstalled` | object | one of three | | immutable | `{}`. The cluster's installer writes the system. |
| `spec.os.provided` | object | one of three | | immutable | `{}`. The machine is only reached. |
| `spec.network.configRef` | string | no | | initial | The `NetworkConfig` of the machine. Refused with `provided`. |
| `spec.network.installAddressRef` | string | no | as [networks](networks.md) selects the install address | initial | The `name` of an entry of `spec.network.addresses[]` that the install uses. |
| `spec.network.addresses[].name` | string | yes | | initial | A name, unique in this Machine. Without a declared `fqdn` address, Bootwright adds one: `<Machine name>.<machines domain>`. |
| `spec.network.addresses[].address` | string | yes | | initial | An IP address, or a DNS name for an address without an interface. |
| `spec.network.addresses[].interface` | string | no | | initial | The interface that gets the address. Without it, the address is only a contact. |
| `spec.network.interfaceMatches[].interface` | string | yes | | initial | An interface name of the system. |
| `spec.network.interfaceMatches[].nicRef` | string | yes | | initial | The NIC of this Machine that has that interface. |
| `spec.access.local` | object | one of two, with `provided` | | live | `{}`. This Machine is the controller host: Bootwright runs commands on it directly. |
| `spec.access.ssh.addressRef` | string | no | `ssh`, else `fqdn` | live | The `name` of an entry of `spec.network.addresses[]`: the address of the login. |
| `spec.access.ssh.port` | integer | no | `22` | live | The SSH port. |
| `spec.access.ssh.user` | string | with `ssh` | | live | The account of the lifecycle login. |
| `spec.access.ssh.keyPairRef` | string | with `ssh` | | live | The key pair of the lifecycle login. An `sshKeyPair` Secret. |
| `spec.access.ssh.privilege` | string | no | `sudo` | live | `root` (the user is `root`) or `sudo` (sudo without a password). |
| `spec.proxy.proxyRef` | string | no | | live | The `Proxy` that Bootwright's own traffic from this Machine uses. With `provided` only. |
| `spec.proxy.endpointRef` | string | no | | live | One endpoint of a managed `Proxy`. Required when it has several ([services](services.md)); refused for an external one. |
| `spec.proxy.noProxy` | list of strings | no | `[]` | live | Names and CIDRs that this Machine reaches without the proxy. |
