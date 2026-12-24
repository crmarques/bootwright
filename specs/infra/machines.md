# Machines

- **Area:** `machines` (rules `MACHINES-n`, codes `machines.*`)
- **Owns:** `Machine` and `BareMetalHost`: who installs the system, hardware
  identity, firmware, power, media and removal
- **Related:** [disks](disks.md), [providers](providers.md),
  [networks](networks.md), [os](os.md), [safety](../lifecycle/safety.md)

## Model

A **Machine** is one computer. A cluster or a service gives it a role by
referencing it. A **BareMetalHost** is the inventory of one physical computer:
its hardware controller (`bmc`) and its NICs. A `BareMetalHost`, and a Machine
that is not `provided`, take the extension of their `MachineProvider`
([OBJECTS-34](../api/objects.md)). The install of a Machine takes that of its
`MachineOS`.

| `spec.os` | Who writes the operating system | What Bootwright does |
| --- | --- | --- |
| `install` | Bootwright ([os](os.md)). | Identifies or creates, installs, reaches and removes it. |
| `clusterInstalled` | The installer of its [cluster](clusters.md). | Identifies or creates it, and boots that installer on it. |
| `uninstalled` | Nobody. | Allocates a blank virtual machine and leaves it off. |
| `provided` | Whoever provides the machine. | Only reaches it and runs add-ons on it. |

| Machine | Hardware fields |
| --- | --- |
| Physical | `hostRef`, `firmware`, `rootDisk`, `dataDisks`, `maintenanceOSRef` |
| Virtual | `providerRef`, `profileRef`, `nics`. Its data disks are those of its profile. |
| `provided` | none |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: store-01

spec:
  hardware:
    hostRef: store-01

    rootDisk:
      discover:
        match:
          maxSizeBytes: 960197124096

  os:
    install:
      osRef: storage-node
      keyPairRef: store-01-key
```

A physical machine is never owned. It is [claimed](../lifecycle/safety.md),
and identified by its controller address, system UUID, serial number and MAC
set. For virtual machines see [providers](providers.md).

## Rules

### Who installs the operating system

- **MACHINES-1** Bootwright MUST refuse a Machine whose `spec.os` does not hold
  exactly one of the four ways above.
- **MACHINES-3** For `clusterInstalled`, Bootwright MUST NOT write the
  operating system itself.
- **MACHINES-4** Bootwright MUST NOT power a `provided` Machine on (see also
  SAFETY-28).
- **MACHINES-5** Bootwright MUST change the host name, time, registration and
  firewall of a `provided` Machine only through a declared add-on run. The
  controller Machine is the exception: the steps of services, providers and the
  controller act there directly.
- **MACHINES-6** When `destroy` removes a `provided` Machine, Bootwright MUST
  keep the machine and drop only its records, its claim and its add-on runs.
- **MACHINES-7** Bootwright MUST refuse `spec.access` on a Machine that is not
  `provided`.
- **MACHINES-8** `spec.access` of a `provided` Machine MUST hold exactly one of
  `local` and `ssh`.
- **MACHINES-9** Bootwright MUST refuse a second Machine with
  `spec.access.local`.
- **MACHINES-55** An `uninstalled` Machine MUST be virtual, without a login,
  operating system or guest network settings, an add-on or a cluster
  (`input.invalid`). It is done only after the owner mark, the native ids,
  unused disks and a stopped guest are proved. A retry observes the same
  machine. Bootwright never formats it, attaches a medium or powers it on.
- **MACHINES-56** `network.contacts` MUST stay separate from
  `network.addresses`, with names unique across both. Bootwright proves the
  recorded identity and the connection trust again before it uses a changed
  contact. Only the one who installed the system configures its interfaces, so
  a `provided` Machine declares only contacts.

### Hardware and its controller

- **MACHINES-2** A Machine that is not `provided` MUST have exactly one of
  `hardware.hostRef` and `hardware.providerRef`. Only a virtual Machine
  declares `hardware.nics`. A `provided` Machine has no `hardware`.
- **MACHINES-14** Bootwright MUST refuse a virtual Machine without
  `profileRef`.
- **MACHINES-10** Bootwright MUST refuse a hardware field that the provider of
  the Machine does not admit, and name the field and the provider.
- **MACHINES-15** Bootwright MUST refuse two NICs of one Machine with the same
  name or MAC address.
- **MACHINES-11** A BareMetalHost MUST have `bmc.address`, a login of its own
  or from its provider, and at least one NIC. Each NIC has a `macAddress`.
- **MACHINES-57** A BareMetalHost MUST name a provider of physical machines.
  Bootwright refuses two Machines on one host, and two hosts that share an
  endpoint, UUID, serial number or MAC address. It checks the recorded
  hardware identity again on resume, recovery and release. A new login never
  permits other hardware.
- **MACHINES-77** Bootwright MUST verify the controller as `bmc.tls` declares
  before it sends the login. It connects directly to the host of
  `bmc.address`: no proxy, no redirect to another host, no fallback to other
  trust.
- **MACHINES-76** Before a physical machine takes a medium over the network,
  its controller MUST verify the certificate of the artifact server. Only the
  BareMetalHost itself can declare an exception. It is a `trust` effect, shown
  on each Machine with a warning that the path can read or replace the secrets
  of the medium. Without verification or exception, Bootwright blocks before
  it publishes the medium (`trustMedia`, `machines.media-trust-unavailable`).
- **MACHINES-67** How a hardware controller trusts the artifact server MUST NOT
  be part of the identity of an installation. A change of it, or of how
  Bootwright establishes it, takes effect at the next boot of the installer. It
  is never reported as drift and never plans a reinstall. `[hardware]`

### Identity of a physical machine

- **MACHINES-21** At the first contact, Bootwright MUST read the system UUID,
  serial number and complete MAC set through the controller and record them.
  `[hardware]`
- **MACHINES-22** If that MAC set differs from the declared `nics`, Bootwright
  MUST block the Machine (`safety.identity-mismatch`) and record no identity.
- **MACHINES-23** If the hardware controller answers with an incomplete
  identity or an incomplete inventory of NICs, Bootwright MUST block the
  Machine as `unknown` (`safety.unknown-state`) and record no identity.
- **MACHINES-62** Bootwright MUST use a changed `bmc.address` of a recorded
  Machine only after the new address reports the recorded UUID and MAC set
  ([SAFETY-16](../lifecycle/safety.md)). It moves the claim in the same step.
  Until then it keeps the recorded address. Another identity blocks the
  Machine (`safety.identity-mismatch`).

### Firmware

- **MACHINES-36** With `firmware.mode: enforce`, Bootwright MUST set each
  declared firmware setting on the powered-off machine and read it back before
  the installer boots, for `install` and `clusterInstalled` alike. The
  settings are part of the install request.
  `[hardware]`
- **MACHINES-37** With `firmware.mode: prove`, Bootwright MUST only read and
  compare, never write a setting.
- **MACHINES-38** If a declared setting does not read back as declared,
  Bootwright MUST fail the step (`apply.step-failed`, with the setting) and
  MUST NOT boot the installer.
- **MACHINES-39** Bootwright MUST refuse a firmware attribute whose name
  contains `password`, in any letter case.
- **MACHINES-40** Bootwright MUST NOT revert a firmware setting or clear a TPM,
  also at `destroy`.

### Power, media and controller commands

`machine power start|stop|restart`, `machine media eject` and
`machine bmc restart` call the operations `power`, `eject` and
`restartController` of the provider. `--hard` does not wait for the guest.

- **MACHINES-41** Bootwright MUST refuse these commands, before any change, on
  a `provided` Machine that is not the controller, and `machine bmc restart`
  on a Machine without a hardware controller (`machines.power-refused`).
- **MACHINES-42** A power command MUST report the state that it reads after the
  request, never the request itself.
- **MACHINES-43** If the expected state does not appear in the time of the
  command, Bootwright MUST report it as `unknown`.
- **MACHINES-63** On a physical Machine that is not `provided`, Bootwright MUST
  allow these commands before an installation, after it verified the
  controller, the declared identity and the claims (SAFETY-13 to SAFETY-16).
  It reserves the host before a write and records no installation. A virtual
  machine needs its allocation record. Install steps gain no right to power
  off.
- **MACHINES-64** Bootwright MUST check the whole selection before any change,
  again after consent, and each target at its write. The acceptance binds the
  ordered targets, identities, observed states and `--hard`. Start, restart
  and controller restart need an empty media slot; a restart needs a machine
  that is on.
- **MACHINES-88** After a failed write, Bootwright MUST start no new one. It
  waits for those in flight, then reports failed and unattempted targets
  separately, in the order of the selection. Power changes in one recorded
  cluster run one at a time. A claim store that stays busy after a bounded
  wait refuses the command.
- **MACHINES-61** A `--hard` stop or restart of a Machine that the records show
  as a member of a cluster MUST be a `data-loss` effect that names the cluster
  and the Machine. Any other power command is an ordinary change.
- **MACHINES-45** `machine media eject` MUST match the insertion receipt when
  one exists. Without one, only a direct command on a physical machine may
  eject a known image, as a `data-loss` effect bound to the `id` of the image
  and the host identity. Its private address is never shown. Unknown media, or
  a changed receipt or image, is refused. An empty slot needs no action.
- **MACHINES-78** Before a step inserts a medium, Bootwright MUST save the `id`
  of the medium and the hardware identity with the attempt: the **insertion
  receipt**. A step ejects only the medium of that receipt, for the same
  context and hardware identity. A damaged or conflicting receipt is not a
  missing one.
- **MACHINES-44** `machine bmc info` MUST read the declared controller with
  verified trust, also before an installation, and mark the identity as
  unchecked. It names a missing field and keeps the other readings. It shows
  no raw response, link, identifier or credential. It claims and changes
  nothing, and is no evidence for an install or a command.
- **MACHINES-94** `machine check` MUST only read power, hardware identity and
  media, compare them with the declaration and the record, in input order, and
  reserve nothing. A failed check leaves the others running, and exits nonzero
  with a diagnostic. As in an `apply`, it gives the verified transport
  category, never a guess from native text. An unverified answer never proves
  absence.

### Removal

After the add-on runs and the system of a physical Machine are removed,
`destroy` powers it off, erases the declared disks, ejects its media and
releases the claim. A virtual machine is deleted with its recorded disks.

- **MACHINES-54** When `destroy` removes a cluster, Bootwright MUST keep that
  fact in the record of each Machine that was a member.
- **MACHINES-68** When `destroy` removes an `install` Machine whose virtual
  machine has an allocation record, Bootwright MUST retire the install record
  and the allocation in one step: first `undo` of the installer, which gives
  back registrations, then the hard stop (PROVIDERS-7), then the provider's
  removal. It retires both only after the provider reads the machine and each
  of its parts absent.
- **MACHINES-93** That removal MUST block (`safety.identity-mismatch`) when the
  virtual machine lacks this context's owner mark or has another recorded
  identity. It blocks with `destroy.in-use`, and deletes nothing, for an
  allocation alone while its install record exists, and for an install record
  without a recorded identity, except under OS-86.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `machines.invalid` | refused | MACHINES-1, MACHINES-2, MACHINES-7, MACHINES-8, MACHINES-9, MACHINES-10, MACHINES-11, MACHINES-14, MACHINES-15, MACHINES-24, MACHINES-25, MACHINES-26, MACHINES-27, MACHINES-28, MACHINES-29, MACHINES-39, or a rule of the implementation | Fix the field that the message names in the input file, then run the command again. |
| `machines.media-trust-unavailable` | blocked | MACHINES-76 | Correct the trust or the exception that the message names. Then run `bootwright apply`. |
| `machines.power-refused` | refused | MACHINES-41, MACHINES-45, MACHINES-63, MACHINES-64, MACHINES-88 | Run `bootwright machine check --name <machine>` and `bootwright status`. Resolve what they show. Use the owner's tools for a `provided` host. |

## Kinds

- [Machine](../../apis/core/Machine.yaml)
- [BareMetalHost](../../apis/core/BareMetalHost.yaml)
