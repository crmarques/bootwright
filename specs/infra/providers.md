# Machine providers

- **Area:** `providers` (rules `PROVIDERS-n`, codes `providers.*`)
- **Owns:** `MachineProvider`: its extension, network attachments, machine
  profiles, the life of a virtual machine, and the host of a provider
- **Related:** [machines](machines.md), [networks](networks.md),
  [its interface](../../apis/core/interfaces/MachineProvider.yaml),
  [safety](../lifecycle/safety.md)

## Model

A **provider** is where machines come from. `spec.extension` names the product.
The [implementation](../core/interfaces.md) of that extension states which of
two sorts the provider is:

| `machines` | The machines are | A Machine names | Bootwright creates |
| --- | --- | --- | --- |
| `created` | Virtual machines that the provider makes. | `providerRef` and `profileRef` | One virtual machine with its disks per Machine. |
| `physical` | Physical hosts that the operator declares. | `hostRef`, a `BareMetalHost` that names the provider | Nothing. It [claims](../lifecycle/safety.md) the host. |

A `physical` provider can emulate its hosts, controllers included
(`emulated: true`), so that a lab runs the same steps as production. What is
proved there says nothing about physical hardware (PROVIDERS-11).

| Part of `spec` | Holds |
| --- | --- |
| `extension` | The product. |
| `networkAttachments[]` | The places where a NIC can connect, each with the [Networks](networks.md) that it carries untagged or tagged. A NIC names one. |
| `machineProfiles[]` | Sizes of virtual machines: CPU, memory, root disk, data disks, TPM. |
| `defaults.bmc` | The login and the trust that the hosts of a `physical` provider take when they declare none (PROVIDERS-10). |
| `config` | What only this product has: addresses, logins, the host, placement. The implementation gives its schema. An attachment and a profile can have a `config` of their own. |

The **host** of a provider is what runs its virtual machines: a Machine, a
cluster, or a system that others run. When it is an object of the
environment, `config` references it, and that reference orders the work.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: MachineProvider
metadata:
  name: cloud

spec:
  extension: demo-cloud

  networkAttachments:
    - name: machine
      untaggedNetworkRef: machine-east

  machineProfiles:
    - name: member
      cpu: 8
      memoryMiB: 32768
      diskGiB: 120

  config:
    # The virtual machines of hub run on the cluster west.
    clusterRef: west

    requires:
      - virtualization
      - storage
```

Proof of ownership, under the rules of [safety](../lifecycle/safety.md):

| Native object | Proof | What absent means |
| --- | --- | --- |
| A virtual machine with its disks and TPM state | The owner mark in the machine, and its native id in the record. The disks and the TPM state are parts of the machine. | The provider answers that no such machine exists. A silent provider or an unread inventory is `unknown`. |
| Another thing that a provider makes, such as a network, a namespace or an uploaded medium | The owner mark, and the native id or path in the record. | The same. |
| A thing that a provider only names | None: Bootwright never owns it. | Not asked. |

A physical host is never created or owned: [machines](machines.md).

## Rules

### Declaration

- **PROVIDERS-1** Bootwright MUST refuse a provider whose `extension` does not
  serve `MachineProvider`, as [EXTENSIONS-1](../core/extensions.md) states, or
  whose `config` that implementation refuses (`input.invalid`).
- **PROVIDERS-2** Each attachment MUST have a unique name, carry at least one
  Network and name no Network twice. Attachments, profiles and the data disks
  of a profile are keyed by name. Bootwright MUST refuse a duplicate, and a
  reference that finds none or several (`input.invalid`). `validate` MUST refuse
  `machineProfiles` on a provider of physical machines, and `defaults` on one
  that creates its machines (`input.invalid`).
- **PROVIDERS-10** Where a physical provider declares a default login or
  default trust for hardware controllers, Bootwright MUST resolve each of the
  two separately, and the host's own value wins. It MUST NOT inherit a
  certificate pin. Without a default, MACHINES-11 and MACHINES-77 decide.
- **PROVIDERS-11** Evidence from an emulated hardware controller MUST NOT
  count as evidence for physical hardware. A rule marked `[hardware]` is
  proved only on a physical machine through its own controller. For a host of
  a provider with `emulated: true`, the plan, `get` and each evidence record
  say `emulated`. Beside SECRETS-71, the core uses that field for nothing
  else.
  `[hardware]`

### The life of a virtual machine

- **PROVIDERS-4** Bootwright MUST NOT create, change or remove what a provider
  only names: a physical machine, an existing network or bridge, a template,
  storage, a folder or a resource pool, a host cluster, or any other object of
  the product.
- **PROVIDERS-5** Bootwright MUST create every virtual machine powered off, so
  that nothing starts it before PROVIDERS-64; PROVIDERS-66 is the only
  exception. Before the first use it MUST
  check the provider's receipt against the approved creation request and
  record the ids of the machine and its disks
  ([SAFETY-45](../lifecycle/evidence.md)). It MUST NOT accept an existing
  guest or a reused disk.
- **PROVIDERS-64** With `machines: created`, the operation `power` MUST also
  set what the machine does when its host starts again or fails over: one that
  was turned on starts again, one that was turned off stays off (PRODUCT-21).
  `power` to `on` for a machine that already runs only sets that. While an
  install medium is inserted, the machine does not start again by itself.
- **MACHINES-74** When Bootwright installs the operating system of a machine
  that its provider creates, the creation MUST be a step of its own,
  `Machine/<name>/allocate`. It leaves the machine off, except under
  PROVIDERS-66, and the install step needs it.
- **PROVIDERS-63** With `mediaBy: file`, a provider MUST keep the SHA-256 of
  the medium with its copy, for example in its name, so that `observe` can say
  which medium is inserted without reading it again.
- **PROVIDERS-65** A provider that starts no machine from a medium, such as a
  cloud, MUST have neither the feature `boot` nor `mediaBy`. It creates its
  machines and has the feature `clone`. Bootwright MUST refuse a Machine on it
  whose `MachineOS` has an `image`, whose cluster installs its operating
  system, or that is `uninstalled` (`interfaces.unsupported`, INTERFACES-2). See
  DEC-255.
- **PROVIDERS-66** Where `clone` cannot leave the new machine off, the
  implementation MUST state the feature `startsOnCreation`. Bootwright then
  MUST keep this order:

  1. Check the template, and record the creation request.
  2. Send it. The same request gives the machine its owner mark and what OS-20
     names. After a cut, `observe` finds the machine by that mark, and no second
     one is created.
  3. Before the first login, check the receipt (PROVIDERS-5) and the disks
     (PROVIDERS-62). When one does not fit, block the Machine
     (`safety.identity-mismatch`). Stop the machine that has the mark of this
     request, and delete what OS-20 names of it from the provider. Leave any other
     machine alone, and say in the message that it may hold these data.

- **PROVIDERS-62** A full clone MUST prove the approved template, and disks
  that are newly allocated and separate from those of the template.
- **PROVIDERS-61** Bootwright MUST record the selected profile with the
  creation intent, before it allocates storage. It uses the recorded profile
  when a reply was lost, when it observes the guest and when it removes it. A
  changed profile applies only to new machines and is reported as
  `apply.initial-field-changed` on existing ones.
- **PROVIDERS-6** Bootwright MUST NOT resize a disk of an existing virtual
  machine. A larger disk needs `destroy` of the Machine and a new one.
- **PROVIDERS-7** When `destroy` removes a virtual machine, after its leave
  step or the removal of its cluster in the same plan, Bootwright MUST power
  it off with the provider's hard stop, as part of the accepted removal.
- **PROVIDERS-8** If the provider does not report the virtual machine off
  after that stop, Bootwright MUST block the Machine (`safety.machine-on`)
  and MUST NOT delete it.
- **PROVIDERS-9** Bootwright MUST show the removal of a virtual machine and
  its disks in the plan as a `data-loss` effect that names the native id of
  the machine.

### The host of a provider

- **PROVIDERS-13** Bootwright MUST NOT start a step of a provider before the
  Machine or cluster that its `config` references as host is ready and
  reachable.
- **PROVIDERS-60** If the host lacks what a step needs, or is busy with a task
  of its own, the implementation MUST refuse before any change, and Bootwright
  MUST block the provider or the Machine (`providers.host-not-ready`). It MUST
  NOT cancel that task.
- **PROVIDERS-50** Where the host is a cluster, Bootwright MUST NOT create a
  virtual machine before every add-on run that delivers a capability that the
  provider requires on that cluster is done.
- **PROVIDERS-51** Bootwright MUST respect who delivers each such capability.
  A directly managed add-on prepares the host without GitOps. An add-on that
  Git owns is run directly only as part of the
  [bootstrap set](../gitops/engine.md), and its transfer is then verified.
- **PROVIDERS-52** Bootwright MUST refuse a provider when no binding delivers
  a required capability on the host cluster (`bindings.not-delivered`).

### Change of identity and access

- **PROVIDERS-54** Bootwright MUST freeze the `extension` of a provider and the
  native identity of its host as first observed. A host with another identity
  MUST block with `safety.identity-mismatch`. To replace the host, retire the
  provider and its Machines first.
- **PROVIDERS-55** Before Bootwright uses a changed address, login or trust of
  a provider, it MUST verify through the new access the recorded host identity
  and the rights that it needs. It MUST keep the working access until the
  [rotation](../trust/rotation.md) is complete.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `providers.host-not-ready` | blocked | PROVIDERS-60, or a rule of the implementation: the host of the provider, a network, a template or storage there is missing, unsuitable or busy. | Fix, or wait for, what the message names, or change the declaration that names it. Then run the same command again. |

## Kinds

- [MachineProvider](../../apis/core/MachineProvider.yaml)
