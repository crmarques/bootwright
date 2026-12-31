# Machine providers

- **Area:** `providers` (rules `PROVIDERS-n`; no codes of its own)
- **Owns:** `MachineProvider`: attachments, profiles, defaults, and the life of a
  virtual machine
- **Related:** [machines](machines.md), [networks](networks.md),
  [its interface](../../apis/core/interfaces/MachineProvider.yaml),
  [safety](../lifecycle/safety.md)

## Model

A **provider** is where machines come from. `spec.extension` names the product. Its
`implementation.yaml` says which of two sorts it is.

| `physical` | The machines are | A Machine names | Bootwright creates |
| --- | --- | --- | --- |
| `true` | Physical hosts that the operator declares | `hostRef`: a `BareMetalHost` that names the provider | Nothing. It identifies the host ([machines](machines.md)). |
| `false` | Virtual machines | `providerRef` and `profileRef` | One virtual machine with one empty disk |

| Part of `spec` | Holds |
| --- | --- |
| `networkAttachments[]` | The places where a NIC can connect, each with the [Networks](networks.md) that it carries, untagged or tagged. A NIC names one. |
| `machineProfiles[]` | Only virtual: sizes of machines, with CPU, memory and disk. |
| `defaults` | Only physical: login and trust for each `BareMetalHost` that has none of its own. |
| `config` | What only this product has: the host, a place, a storage class. |

The **host** of a provider is what runs its virtual machines, for example a cluster of
the same input. `config` names it, and so its machines wait for it
([order](../lifecycle/build.md#order)).

`mediaBy` of the implementation says how a boot medium gets into a machine: the
machine fetches it from the artifact server (`url`), or the provider takes the file
from the controller (`file`).

## Rules

### Declaration

- **PROVIDERS-2** Each attachment MUST carry at least one Network and none twice.
  `machineProfiles` on a provider of physical machines, and `defaults` on one that
  creates its machines, MUST be refused (`input.invalid`).
- **PROVIDERS-10** The login and the trust of `defaults.bmc` MUST be resolved each on
  its own, and the value of the host wins. A host with `verification: certificate`
  names its own certificate and never takes the default one. A host without any login
  is refused (`input.invalid`).
- **PROVIDERS-67** A NIC without `attachmentRef` MUST use the only attachment of the
  provider. When there are several, the input is refused (`input.invalid`).

### The life of a virtual machine

- **PROVIDERS-4** Bootwright MUST NOT change or remove what a provider only names: a
  host, a network, a storage class or a place that others made.
- **PROVIDERS-60** When the host lacks what a machine needs, the implementation MUST
  refuse before it creates anything, and name what is missing.
- **PROVIDERS-68** `create` MUST make the machine with new, empty disks and leave it
  off. It never takes a machine or a disk that is there already, also not one with the
  right name.
- **PROVIDERS-69** Each NIC MUST have a fixed MAC address, known when `create` ends:
  the declared one, else one that follows from the owner mark and the name of the NIC.
  So the next try gets the same one, and an install medium can name it. Such an address
  is a locally administered one.
- **PROVIDERS-70** When a cluster names the Machine, Bootwright MUST give `create` the
  spread of its role: a group that all members with this role share, and `required` or
  `preferred`. Without a spread rule it is `preferred`.
- **PROVIDERS-71** Each machine MUST get its own copy of a medium, with the owner mark.
  The copy goes when the medium goes out.
- **PROVIDERS-64** While an install medium is in, the machine MUST NOT start again by
  itself. After that, one that was on MUST start again when its host is back after a
  failure or a stop in order, and one that was turned off through its provider MUST stay
  off. It starts on another host only when it is proved that the lost one is off.
- **PROVIDERS-8** `remove` MUST NOT delete a machine that the provider still reports as
  running.
- **PROVIDERS-72** `remove` MUST end only when the provider answers that the machine,
  each of its disks and each medium are gone. Otherwise the next `create` meets the
  rest under the same name.

## Kinds

- [MachineProvider](../../apis/core/MachineProvider.yaml)
