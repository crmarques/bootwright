# KubeVirt

- **Extension:** `kubevirt` (rules `KUBEVIRT-n`, codes `kubevirt.*`)
- **Implements:** `MachineProvider`, with `machines: created` and
  `mediaBy: file`
- **Owns:** Virtual machines on a Kubernetes cluster, with their namespace and
  their access
- **Related:** `infra/providers.md`,
  `infra/clusters.md`, `infra/machines.md`,
  `infra/downloads.md`

## Model

The **host cluster** is the host of the provider: the `KubernetesCluster` that
`config.hostClusterRef` names.

| Host cluster | Meaning | Namespace of the provider |
| --- | --- | --- |
| **installed** | Bootwright installed it. | Bootwright creates it, or gets access to one that exists (`config.namespaceSource`). |
| **external** | A `KubernetesCluster` with `managed: false` and its `kubeconfigRef`. | It exists. Bootwright only uses it (PROVIDERS-41). |

`config.requires[]` names capabilities on `config.hostClusterRef`
(`x-capability-on`), for example `virtualization` and storage. PROVIDERS-50 to
PROVIDERS-52 decide who delivers them and when.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Create the namespace, service account and rights | The Kubernetes API of the host cluster: `Namespace`, `ServiceAccount`, `Role`, `RoleBinding`, `TokenRequest` | [Kubernetes RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/), [TokenRequest](https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/) |
| Bind each token to a Secret, and delete it (PROVIDERS-40, KUBEVIRT-2) | A `Secret` of the namespace, named in `TokenRequest.spec.boundObjectRef` | [TokenRequest](https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/) |
| Create and remove a virtual machine | KubeVirt `VirtualMachine` and CDI `DataVolume` | [KubeVirt API operations](https://kubevirt.io/api-reference/main/operations.html), [Containerized Data Importer](https://kubevirt.io/user-guide/storage/containerized_data_importer/) |
| Upload installation media | `virtctl image-upload` into a CDI `DataVolume` that is annotated with the SHA-256 of the medium (PROVIDERS-63), attached as a CD-ROM disk | [Containerized Data Importer](https://kubevirt.io/user-guide/storage/containerized_data_importer/) |
| `machine power start`, `stop`, `restart` | The `start`, `stop` and `restart` subresources of the `VirtualMachine`, as `virtctl` uses them, with its [run strategy](https://kubevirt.io/user-guide/compute/run_strategies/). `--hard`: `stop` or `restart` with no grace period. | [VM lifecycle](https://kubevirt.io/user-guide/user_workloads/lifecycle/), [KubeVirt API operations](https://kubevirt.io/api-reference/main/operations.html) |
| Hard stop of a removal (PROVIDERS-7) | The `stop` subresource with no grace period | [KubeVirt API operations](https://kubevirt.io/api-reference/main/operations.html) |
| `machine media eject` | Remove the CD-ROM disk | [KubeVirt API operations](https://kubevirt.io/api-reference/main/operations.html) |
| Observe machines and the host cluster | `GET` of `VirtualMachine`, `VirtualMachineInstance` and `DataVolume`; `/apis/subresources.kubevirt.io/v1/version` | [KubeVirt API operations](https://kubevirt.io/api-reference/main/operations.html) |
| Remove the namespace, service account and rights (PROVIDERS-57) | `DELETE` in the Kubernetes API, with the recorded UID as a precondition | [Kubernetes API reference](https://kubernetes.io/docs/reference/kubernetes-api/) |

There is no hardware controller, so `machine bmc restart` is refused
(MACHINES-41).

`virtctl` is the KubeVirt release download, with the artifact name
`virtctl-<version>` and the one executable `virtctl`. Its vendor signs
nothing, so no signer covers it and Bootwright does not download it by itself:
the operator adds it with `catalog artifact add`.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Namespace, service account, role and binding | The namespace UID and either the owner mark or verified existing namespace labels. The service account, roles and bindings carry the owner mark, and each UID is in the record. | The host cluster answers `NotFound` for each recorded object. |
| Namespace on an external host cluster | None: Bootwright never owns it. | Not asked. |
| Virtual machine and its data volumes | The owner mark on the `VirtualMachine`, and its UID in the record. The data volumes are parts of the machine. | `NotFound`, or a complete listing without it. A failed listing is `unknown`. |

An add-on that delivers `virtualization` installs KubeVirt and CDI on the host
cluster, for example `openshift-virtualization`.

## Rules

### Declaration

- **KUBEVIRT-1** An attachment MUST name a host network in
  `config.hostNetwork` and an untagged Network, and MUST carry no tagged
  Network (`input.invalid`).
- **PROVIDERS-38** Bootwright MUST refuse a `config.namespaceLabels` key with
  the prefix `bootwright.io/`, with `input.invalid`.
- **PROVIDERS-53** Bootwright MUST refuse `config.namespaceLabels` and
  `config.requires` on a provider whose host cluster is external, with
  `input.invalid`.

A profile has no `dataDisks`. A Machine NIC has no `macAddress` (MACHINES-10).

### Namespace and access

- **PROVIDERS-37** On an installed host cluster, Bootwright MUST create the
  namespace with the declared `config.namespaceLabels` and the owner mark,
  unless `config.namespaceSource` is `existing`. In that case it MUST require
  a dedicated non-system namespace, matching labels and a stable UID before it
  grants access. The existing owner alone manages or removes that namespace.
- **PROVIDERS-39** On an installed host cluster, Bootwright MUST create one
  service account with rights only in the provider's namespace.
- **PROVIDERS-40** On an installed host cluster, Bootwright MUST do every
  effect on a virtual machine with a time-limited token of that service
  account, never with the administrator kubeconfig. It MUST bind each token to
  a marked Secret that the run creates in the provider's namespace, and MUST
  delete that Secret by its UID when the run returns, so the host cluster
  stops accepting the token.
- **KUBEVIRT-2** The next command that mints a token or removes the provider
  MUST delete the marked Secrets that an interrupted run left. A Secret that it
  cannot delete blocks the removal with `kubevirt.lend-not-revoked`.
- **PROVIDERS-41** On an external host cluster, Bootwright MUST use the
  existing namespace `config.namespace` with the rights of the kubeconfig of
  that cluster. It MUST NOT create, label or remove the namespace, a service
  account or a role, whatever `config.namespaceSource` says.
- **KUBEVIRT-3** Bootwright MUST freeze the observed identity of the namespace
  together with that of the host cluster (PROVIDERS-54), and verify a new
  kubeconfig against both and the needed rights before it switches
  (PROVIDERS-55). Another host cluster or namespace blocks with
  `safety.identity-mismatch`.

### Readiness of the host cluster

- **PROVIDERS-42** If the host cluster lacks KubeVirt, CDI, a node that can run
  virtual machines, or the network of an attachment, Bootwright MUST block the
  provider with `providers.host-not-ready`.
- **PROVIDERS-43** Where the root storage class of the provider does not offer
  shared access (ReadWriteMany), Bootwright MUST block the provider with
  `providers.host-not-ready`.

The root storage class is `config.storageClassName`, else the class that the
host cluster marks as default for virtual machines, else its default class.
Shared access lets a node drain move a virtual machine.

These checks only read the host cluster. On an installed one, Bootwright reads
with its own login to that cluster, so the service account needs no right
outside its namespace. On an external one, it reads with that kubeconfig.

- **KUBEVIRT-4** Bootwright MUST select `virtctl` for the hosting provider and
  check both the client and the host version before an upload. The approval is
  the entry `clients.MachineProvider/<name>` of
  `tools.json` (`infra/downloads.md`): `version` is the full
  version of the `virtctl` artifact, `sha256` its digest, and `serverVersion`
  the version that the virtualization host reports.

### Virtual machines

- **PROVIDERS-44** Bootwright MUST create each virtual machine with run
  strategy `Manual`, and give it `RerunOnFailure` while it is turned on
  (PROVIDERS-64). Each has EFI without Secure Boot, live migration on
  eviction, and a vTPM only when the profile declares `tpm`. Its state is
  persistent unless the profile sets `config.tpmPersistent: false`.
- **PROVIDERS-45** By default, Bootwright MUST prefer separate host nodes for
  virtual machines with the same cluster role. It honors the explicit spread
  rules of the cluster. A required constraint needs verified capacity, native
  enforcement and observed placement. Bootwright MUST block an unsupported or
  unmet requirement with `providers.host-not-ready` before it allows the
  cluster install.
- **PROVIDERS-46** For a blank allocation, Bootwright MUST bind the UIDs of the
  virtual machine, root DataVolume and persistent volume claim to the approved
  request and creator. Before boot, it verifies that the machine still mounts
  that root and that the ownership chain still connects all three UIDs. A
  later effect that finds another host cluster than the one recorded at the
  first virtual machine blocks the provider (`safety.identity-mismatch`).
- **PROVIDERS-47** Bootwright MUST upload installation media with
  `virtctl image-upload`, verified against the CA of the host cluster's
  ingress.
- **PROVIDERS-48** Bootwright MUST delete a virtual machine with its recorded
  UID as a precondition.

### Removal

- **PROVIDERS-49** If the namespace of a provider to be removed holds a virtual
  machine, a data volume or a persistent volume claim that the removal does
  not cover, Bootwright MUST refuse the `destroy` with `destroy.in-use`, name
  each object, and delete nothing.
- **PROVIDERS-57** On an installed host cluster, `destroy` MUST delete exactly
  the namespace, service account, roles and bindings that the apply recorded,
  each with its recorded UID as a precondition and the namespace last. It MUST
  NOT delete a namespace with `config.namespaceSource: existing`. A provider
  on an external host cluster created nothing and is released.
- **KUBEVIRT-5** That `destroy` MUST block with `safety.identity-mismatch` when
  a recorded object has another UID or lacks the owner mark. It MUST record
  the removal only after the host cluster answers `NotFound` for every object
  that it deletes.

- **KUBEVIRT-6** The descriptor of the extension MUST list
  `kubevirt.io/VirtualMachine` and `cdi.kubevirt.io/DataVolume` in
  `protectedResources`, so that no cascade deletes a machine or its disk
  (DESTROY-64).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `kubevirt.lend-not-revoked` | blocked | KUBEVIRT-2, PROVIDERS-40: Bootwright could not delete a Secret that a service account token is bound to. | Delete the named Secret in the provider's namespace, then run the same command again. |

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| Each virtual machine with its data volumes | `virtctl start`, `stop`, `restart`. One that runs starts again after a failure of its node (run strategy `RerunOnFailure`, PROVIDERS-44). | Nothing to renew | With KubeVirt, by its operator on the host cluster | `VirtualMachineSnapshot` before; `VirtualMachineRestore` |

The namespace and the rights stay, and nothing runs for them: each token ends
with its run (PROVIDERS-40). Vendor document: [Snapshot and
restore](https://kubevirt.io/user-guide/storage/snapshot_restore_api/).

## Kinds

- `MachineProvider`, `KubernetesCluster`
- `MachineProvider/implementation.yaml`: the implementation, with its `config`
  schemas
