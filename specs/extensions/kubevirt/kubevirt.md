# KubeVirt

- **Area:** `kubevirt` (rules `KUBEVIRT-n`, codes `kubevirt.*`)
- **Owns:** `MachineProvider` for virtual machines on a Kubernetes cluster with KubeVirt
- **Related:** `specs/infra/providers.md`,
  `specs/infra/machines.md`, `specs/infra/networks.md`,
  `specs/lifecycle/safety.md`
- **Background:** `knowledge_base/openshift/virtual-machines-as-nodes.md`

## Model

The **host cluster** is the `KubernetesCluster` that `config.hostClusterRef` names.
Bootwright built it, or others run it (`managed: false`). `config.requires[]` names the
capabilities that add-ons must deliver there before the first machine, for example
virtualization, storage and networks.

One Machine becomes these objects in `config.namespace`:

| Object | Name | Lives |
| --- | --- | --- |
| `VirtualMachine` | That of the Machine | Until `remove` |
| `DataVolume` with its claim, the root disk | `<machine>-root` | As long as the machine |
| `DataVolume` with its claim, the boot medium | `<machine>-medium` | From `start` until the end of the install |

| Operation | What it does here |
| --- | --- |
| `create` | Checks the host cluster, makes the namespace when it is missing, creates the machine, stopped |
| `start` | Uploads the medium, adds it as a CD-ROM, starts the machine |
| `eject` | Takes the CD-ROM out of the machine, removes the medium |
| `power` | Starts or stops the machine |
| `remove` | Stops and deletes the machine, waits until all volumes are gone |

| | During the install | After it |
| --- | --- | --- |
| Run strategy | `Manual`: a guest that turns itself off stays off, as an installer needs it | `Always`: the machine starts again by itself, whatever ended it |
| Start order | The root disk is empty, so the firmware goes on to the CD-ROM | The root disk |

When a node fails and stays away, the host cluster starts its machines on another node
only after somebody or something proved to it that the node is off. Until then `read`
says that they are on. Nothing here gives this proof.

## Rules

### Declaration

- **KUBEVIRT-1** An attachment MUST name a host network in `config.hostNetwork` and an
  untagged Network, and MUST carry no tagged Network (`input.invalid`).
- **KUBEVIRT-7** The name of a Machine on this provider MUST have at most 50 characters
  (`input.invalid`), because names of volumes follow from it.

### Host cluster

- **KUBEVIRT-8** Bootwright MUST reach the host cluster with the login of that
  `KubernetesCluster` object: the one that its install gave, or its `kubeconfigRef`. The
  provider declares no login of its own.
- **PROVIDERS-42** Before it creates anything, `create` MUST check this list. When
  something is missing, it refuses and names it (`kubevirt.host-not-ready`).

  | On the host cluster | Must be |
  | --- | --- |
  | KubeVirt and CDI | They answer, and CDI has an address for uploads. |
  | A node | At least one takes virtual machines and offers KVM. |
  | The storage class | It exists, and its CDI storage profile offers `ReadWriteMany`. |
  | The network of each attachment | It exists and is reported as created. |

- **KUBEVIRT-9** Bootwright MUST create the namespace with `config.namespaceLabels` when
  it is missing, and never removes it. One that exists stays unchanged. When a declared
  label is missing there, `create` refuses (`kubevirt.host-not-ready`).

The storage class is `config.storageClassName`, else the class that the host cluster
marks as default for virtual machines, else its default class. Shared access is needed
to move a running machine to another node.

### The machine

- **KUBEVIRT-10** Each `VirtualMachine` MUST have these values.

  | Part | Value |
  | --- | --- |
  | Run strategy | `Manual` |
  | Root disk | A data volume template with an empty source, bound at once, bus `virtio`, first in the start order |
  | Storage of each volume | `spec.storage` with only size and class, never `spec.pvc`. So CDI chooses the access and volume mode that fit the class. |
  | CPU and memory | Cores in one socket, and the memory of the profile |
  | Firmware | EFI without Secure Boot |
  | NICs | Each a `bridge` interface with its fixed MAC address (PROVIDERS-69), on the network of its attachment |
  | Eviction | `LiveMigrate` |
  | Stop | The guest has 5 minutes to end in order (MACHINES-111). By itself, KubeVirt kills it after 30 seconds. A stop without this time waits up to 10 minutes: a node ends a process that hangs only after these 5 minutes. |

- **PROVIDERS-45** Machines of one spread group (PROVIDERS-70) MUST have an
  anti-affinity between nodes: a rule for `required`, a wish for `preferred`. When a
  machine finds no node, `start` fails and gives the reason of the scheduler.
- **KUBEVIRT-11** Each object that Bootwright creates MUST carry the owner mark in the
  annotation `bootwright.io/owner` from its creation on. A machine counts as ours only
  with this mark and, when the record has one, with the recorded UID.
- **PROVIDERS-48** Bootwright MUST delete an object only with its UID as a precondition.

### The medium

- **PROVIDERS-47** The medium MUST be sent to the upload service of the host cluster, for
  the volume of this one machine, with the token of an `UploadTokenRequest` for only this
  volume. The connection is verified with the authority of the ingress of the host
  cluster. Each try reads this authority again, because the certificate can change
  meanwhile. For 4 minutes, a router can still show the old one.
- **KUBEVIRT-12** Bootwright MUST NOT run a program that the host cluster offers, also not
  its `virtctl`. The program would have all rights of Bootwright on the controller.
- **KUBEVIRT-13** Before `start` makes the volume of the medium, it MUST wait until an
  earlier claim of this name is gone, at most 5 minutes. Otherwise the upload never
  begins.
- **KUBEVIRT-14** `start` MUST refuse a machine that runs (`safety.machine-on`) and one
  with a CD-ROM without our mark (`kubevirt.foreign-medium`).
- **KUBEVIRT-19** Before a further start from a medium, `start` MUST replace the root
  disk of a machine that was started before, and set the run strategy back to `Manual`.
  Else the firmware starts the half written system of the earlier try.
- **KUBEVIRT-21** When the answer to its request is lost, `start` MUST NOT start the
  machine a second time. A new instance of this machine that ended in order then counts
  as started. Else the new system would run with the medium still in. One that failed is
  started again.
- **KUBEVIRT-15** While the machine runs, `eject` MUST take the CD-ROM out of the
  definition of the machine, and make the running instance the owner of the volume. So
  the host cluster deletes it when this instance ends. It never deletes the volume of a
  running machine, because no node can then take the machine over. When the machine is
  off, `eject` deletes the volume at once, and waits until its claim is gone too. When
  something else still holds the claim, it fails (`kubevirt.not-gone`), also at a
  repeated call. Before that, it deletes the instance of our machine that ended:
  KubeVirt keeps it until the next start, and its pod holds the volumes.
- **KUBEVIRT-16** The run strategy MUST become `Always` when the machine is on and the
  medium is out of its definition: at `eject` of a running machine, else at the next
  `power` `on`. With `RerunOnFailure` a guest that ended in order stays off, for example
  after a planned stop of its node. `virtctl stop` turns `Always` into `Halted`, so a
  machine that somebody stops stays off.
- **KUBEVIRT-20** A machine with `Always` MUST count as on, also in the moment after its
  guest ended and before the host cluster starts it again. A `power` `off` in this
  moment MUST make it `Halted`. Else a member of a cluster that was just shut down from
  inside would run again.

### Reading and removing

- **KUBEVIRT-17** `read` MUST give as `profileRef` the declared profile when its CPU,
  memory and disk are the real ones, else the only profile that has them, else nothing.
  It gives the attachment and the MAC address of each NIC where the input declares one.
- **KUBEVIRT-18** `remove` MUST stop the machine without a grace period, wait until no
  instance runs, delete the machine, and wait until the machine, both volumes and both
  claims are gone (PROVIDERS-72). It also deletes volumes with our mark whose machine is
  already gone. When something stays, it fails and names the object
  (`kubevirt.not-gone`). It also works after an upload that broke off, and so does `eject`.
  A machine that is gone counts as `off`, so a cluster that lost it can still be removed
  (CLUSTERS-22). Not when its instance still runs: then it is `on`, and `remove` deletes
  nothing.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `kubevirt.host-not-ready` | PROVIDERS-42, KUBEVIRT-9 | Add the named thing on the host cluster, or correct the provider. |
| `kubevirt.no-answer` | The host cluster does not answer or refuses the login | Check the API of the host cluster and the login of its object. |
| `kubevirt.upload-failed` | PROVIDERS-47: the medium did not arrive | Read the log. Check the upload service of CDI, its route and the free space of the storage. |
| `kubevirt.foreign-medium` | KUBEVIRT-14 | Take the CD-ROM out of the virtual machine with the tools of KubeVirt. |
| `kubevirt.not-running` | The machine did not run within 5 minutes after its start | Read the condition in the message: often no node has room, or a required spread cannot be met. |
| `kubevirt.not-gone` | KUBEVIRT-13, KUBEVIRT-15, KUBEVIRT-18 | Look at the finalizers of the named object. Often a pod still uses its volume. An instance that runs without its machine stops when you delete it. |

## Kinds

- `MachineProvider`, `KubernetesCluster`; the schemas of `config` are in
  `extensions/kubevirt/MachineProvider/implementation.yaml`
