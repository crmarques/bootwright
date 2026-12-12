# Infrastructure providers

An `InfraProvider` says where Machines come from and how Bootwright reaches
that place. It has one form: bare metal (Redfish), libvirt, vSphere or
KubeVirt. This file states what each form creates, how Bootwright proves that
it owns what it created, how it removes it, and which vendor tool it drives.

- **Area:** `providers` (rules `PROVIDERS-n`, codes `providers.*`)
- **Owns:** the kind `InfraProvider`; what each provider form creates, including what a managed `Network` gets on the hypervisor Machine; the ownership proof and the removal path of each provider object and each virtual machine; the KubeVirt namespace, service account, storage check, anti-affinity and `requires[]`; the libvirt capacity check; the rule that bare-metal paths are accepted on real hardware only.
- **Related:** [machines](machines.md), [networks](networks.md), [os](os.md), [controller](controller.md), [safety](../lifecycle/safety.md), [destroy](../lifecycle/destroy.md), [engine](../gitops/engine.md), [bindings](../gitops/bindings.md), [access](../trust/access.md), [objects](../api/objects.md)

## Scope

- The fields, the identity, the power commands, the discovery, the erase and the removal of a Machine: [machines](machines.md).
- `Network`, the fields and checks of its libvirt arm, and how a NIC attaches to it: [networks](networks.md).
- The install of the operating system, the guest data of a template clone and media trust: [os](os.md).
- The claim on a physical machine, holds, the identity check before a write and the classes of sensitive effects: [safety](../lifecycle/safety.md).
- The bootstrap set and the hand-off: [engine](../gitops/engine.md).
- TLS and the checks of vendor tools: [trust](../trust/trust.md).
- Sessions to a Machine: [access](../trust/access.md).

## Model

A provider is the place where Machines come from. A Machine names its
provider and, for a virtual provider, one of its machine profiles. A provider
holds machine profiles (the size of a virtual machine) and segments (the
provider networks that a NIC attaches to).

| Form | Machines are | Bootwright creates | Bootwright reaches it through |
| --- | --- | --- | --- |
| `baremetal` | Physical machines that the operator declares. | Nothing. | The BMC of each machine (Redfish). |
| `libvirt` | Virtual machines on one hypervisor Machine. | Libvirt networks, a virtual-media pool and one libvirt domain per Machine. | `virsh` on the hypervisor Machine. |
| `vsphere` | Virtual machines in a vCenter. | One virtual machine per Machine. | The vSphere API of the vCenter. |
| `kubevirt` | Virtual machines on a host cluster. | A namespace, a service account and one virtual machine per Machine. | The Kubernetes API of the host cluster. |

The hypervisor Machine is the Machine that `spec.libvirt.machineRef` names.
The host cluster is the OpenShift cluster that a KubeVirt provider runs its
virtual machines on.

```yaml
# excerpt of examples/cloud-platform/input-files/infra/providers/kubevirt-ocp-east.yaml
apiVersion: bootwright.io/v1alpha1
kind: InfraProvider
metadata:
  name: kubevirt-ocp-east

spec:
  kubevirt:
    hostClusterRef: ocp-east
    namespace: virtual-clusters

    namespaceLabels:
      virtual-clusters: cloud-platform

    requires:
      - virtualization
      - dataFoundation
      - secondaryNetworks

    storageClassName: ocs-external-storagecluster-ceph-rbd

    machineProfiles:
      - name: master
        cpu: 8
        memoryMiB: 32768
        diskGiB: 120

      - name: worker
        cpu: 8
        memoryMiB: 32768
        diskGiB: 120

  segments:
    - name: virtual-cluster-machine
      untaggedNetworkRef: machine-east

      kubevirt:
        hostNetwork:
          apiGroup: k8s.ovn.org
          kind: ClusterUserDefinedNetwork
          name: virtual-cluster-machine
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Read the identity of a physical machine | The Redfish `ComputerSystem` and `EthernetInterfaces` resources of its BMC |
| Install the hypervisor packages | `dnf` on the hypervisor Machine |
| Create libvirt networks, pools and domains | `virsh` with libvirt XML, `qemu-img create -f qcow2`, `swtpm` |
| Create a trunk and a VLAN leg on the hypervisor Machine | NetworkManager (`nmcli`) |
| Separate and route the VLAN legs of managed Networks | nftables (`nft`) |
| Create and remove a vSphere virtual machine, upload media | `govc`, the client of the vSphere API |
| Create the namespace, service account and rights | The Kubernetes API of the host cluster: `Namespace`, `ServiceAccount`, `Role`, `RoleBinding`, `TokenRequest` |
| Create and remove a KubeVirt virtual machine | The KubeVirt `VirtualMachine` and CDI `DataVolume` resources |
| Upload installation media to KubeVirt | `virtctl image-upload` |

## Ownership proof

The rules of [safety](../lifecycle/safety.md) apply to every row: a marked
object without a record is taken back first, and a name never proves
ownership.

| Native object | Proof | What absent means |
| --- | --- | --- |
| Libvirt network | The owner mark in the network's metadata, and the network UUID in the record. | Libvirt answers that no such network exists. No answer is `unknown`. |
| Libvirt storage pool for virtual media | The pool UUID in the record, and a marked directory. | Libvirt answers that no such pool exists. |
| Trunk bridge and VLAN leg | The owner mark in the NetworkManager connection, and the connection UUID in the record. | NetworkManager answers that no connection has the recorded UUID. |
| Isolation and routing between legs | One nftables table per context, with the owner mark in the table and the table name in the record. | nftables answers that no such table exists. |
| Libvirt domain, its disks and its TPM state | The owner mark in the domain's metadata, and the domain UUID in the record. The disks and the TPM state are parts of the domain, at their recorded paths. | Libvirt answers that no such domain exists. A silent hypervisor is `unknown`, never `absent`. |
| vSphere virtual machine | The owner mark in the machine's configuration, written in the task that creates or clones it. The recorded vCenter instance UUID, machine instance UUID and disk set. | The vCenter answers that no such machine exists. An unread inventory is `unknown`. |
| vSphere installation media file | Its path under `isoStaging.folder`, recorded at upload, with the owner mark in its name. | The vCenter answers that no such file exists. An unread datastore is `unknown`. |
| vSphere template, datastore, folder, portgroup | None: Bootwright never owns them. | Not asked. |
| KubeVirt namespace, service account, role and binding | The owner mark on the namespace, and the namespace UID in the record. The other three are parts of the namespace. | The host cluster answers `NotFound`. |
| Namespace of a `kubeconfigRef` provider | None: Bootwright never owns it. | Not asked. |
| KubeVirt virtual machine and its data volumes | The owner mark on the `VirtualMachine`, and its UID in the record. The data volumes are parts of the machine. | `NotFound`, or a complete listing without it. A failed listing is `unknown`. |

A physical machine is never created or owned: [machines](machines.md).

## Rules

### Declaration

- **PROVIDERS-1** Bootwright MUST refuse a provider that declares none, or
  more than one, of `baremetal`, `libvirt`, `vsphere` and `kubevirt`, with
  `input.invalid`.
- **PROVIDERS-2** Bootwright MUST refuse a segment that does not declare
  exactly one arm, or whose arm is not of the provider's form, with
  `input.invalid`.
- **PROVIDERS-3** Bootwright MUST refuse a KubeVirt provider that declares
  none, or both, of `hostClusterRef` and `kubeconfigRef`, with
  `input.invalid`.

### Every form

- **PROVIDERS-4** Bootwright MUST NOT create, change or remove what a provider
  only names: a physical machine, an existing bridge, a vCenter object, a
  template, a storage class or a host cluster.
- **PROVIDERS-5** Bootwright MUST create every virtual machine powered off and
  without autostart.
- **PROVIDERS-6** Bootwright MUST NOT resize a disk of an existing virtual
  machine.
- **PROVIDERS-7** When `destroy` removes a virtual machine, after its leave
  step or the removal of its cluster in the same plan, Bootwright MUST power
  it off with the provider's hard stop as part of the accepted removal.
- **PROVIDERS-8** If the provider does not report a virtual machine off
  after that stop, Bootwright MUST block the Machine with `safety.machine-on`
  and MUST NOT delete it.
- **PROVIDERS-9** Bootwright MUST show the removal of a virtual machine and
  its disks in the plan as a `data-loss` effect that names the native id of
  the machine.

A larger disk comes with a new virtual machine, after `destroy` of the
Machine.

### Bare metal

A bare-metal Machine's removal, firmware and disks follow
[machines](machines.md).

- **PROVIDERS-10** Where a Machine of a bare-metal provider leaves out its BMC
  credential, or its trust bundle for a verified BMC, Bootwright MUST use the
  default of the provider for that one.
- **PROVIDERS-11** A test that proves a rule of a bare-metal provider MUST
  drive a physical machine through its own BMC, and MUST NOT use an emulated
  BMC.
  `[hardware]`

### Libvirt

- **PROVIDERS-12** If `spec.libvirt.machineRef` names a Machine that is
  neither the controller nor a Machine whose OS is `install`, `validate` MUST
  refuse the provider (`input.invalid`).
  Rests on DEC-92.
- **PROVIDERS-13** Where a provider is libvirt, Bootwright MUST NOT start a
  step of the provider before its hypervisor Machine is ready and reachable.
- **PROVIDERS-14** Bootwright MUST install the hypervisor packages (libvirt,
  QEMU and KVM, `qemu-img`, `swtpm`) with `dnf` on the hypervisor Machine; on
  the controller it does so as [controller](controller.md) states for a
  package that a step needs.

A package that the repositories cannot supply fails the step
(`apply.step-failed`). Bootwright powers a libvirt Machine and changes its
media with `virsh` ([machines](machines.md)).

- **PROVIDERS-15** For each managed Network that names the provider,
  Bootwright MUST create on the hypervisor Machine one persistent libvirt
  network that carries the owner mark.
- **PROVIDERS-16** Where a managed Network is tagged, Bootwright MUST create
  its `bridge` as a trunk without an address, with a VLAN leg
  `<bridge>.<vlan>`, with NetworkManager.
- **PROVIDERS-17** Bootwright MUST give the bridge of a managed Network, or
  the leg of a tagged one, the address `libvirt.hostAddress` with the prefix
  length of the `cidr` of its family.
- **PROVIDERS-18** Where a managed Network declares both families, Bootwright
  MUST realize on the hypervisor Machine only the family of
  `libvirt.hostAddress`.
- **PROVIDERS-19** Bootwright MUST drop traffic between two managed Networks
  on the hypervisor Machine unless one of them names the other in
  `libvirt.routedNetworkRefs`.
- **PROVIDERS-20** Bootwright MUST make the isolation of PROVIDERS-19 start at
  boot of the hypervisor Machine before the legs and the libvirt networks.
- **PROVIDERS-21** If a change of an owned libvirt network or trunk needs a
  restart while a guest is attached to it, Bootwright MUST block the Network
  with `safety.machine-on` and MUST NOT restart it.
- **PROVIDERS-22** Bootwright MUST create one storage pool for virtual media
  per libvirt provider, with the owner mark.
- **PROVIDERS-23** Bootwright MUST remove the virtual-media pool only when it
  holds no file.
- **PROVIDERS-24** Bootwright MUST create each libvirt Machine as one libvirt
  domain with qcow2 disks, and with a TPM 2.0 only when the profile declares
  `tpm`.
- **PROVIDERS-25** Bootwright MUST derive the MAC address of each NIC of a
  libvirt Machine from the context id, the Machine name and the NIC name.
- **PROVIDERS-26** While an operation creates a Machine of a libvirt provider,
  Bootwright MUST hold that provider.
- **PROVIDERS-27** If the memory or the disk of all declared guests of a
  libvirt provider, plus `capacityReserve`, exceeds what the hypervisor
  Machine has, Bootwright MUST block each of its Machines that the plan would
  create, with `providers.capacity-exceeded`.
- **PROVIDERS-28** If a fact of the capacity check cannot be read, Bootwright
  MUST block each Machine that the plan would create on that provider, with
  `safety.unknown-state`.
- **PROVIDERS-29** When `destroy` would remove an owned libvirt network or
  trunk that a domain of another owner uses, Bootwright MUST refuse with
  `destroy.in-use`.
- **PROVIDERS-30** If the check right before the removal of an owned libvirt
  network or trunk finds a domain attached to it, Bootwright MUST block the
  removal with `safety.machine-on`.
- **PROVIDERS-31** When Bootwright removes a libvirt provider, it MUST remove
  the domains first, then the isolation, the legs, the trunks and the
  networks, and last the pool.

A trunk does not filter VLAN tags, so a guest attached to a trunk can reach
every tagged Network of that trunk.

### vSphere

- **PROVIDERS-32** Bootwright MUST create each vSphere Machine in the folder
  of its placement, as an empty virtual machine or as a full clone of the
  placement's template.
  Rests on DEC-94.
- **PROVIDERS-33** If the template of a clone has a snapshot, or has not
  exactly one root disk, Bootwright MUST block the Machine with
  `providers.host-not-ready`.
  Rests on DEC-94.
- **PROVIDERS-34** While a vCenter task runs on a virtual machine or on its
  folder, Bootwright MUST block the Machine with `providers.host-not-ready`
  and MUST NOT cancel the task.
- **PROVIDERS-35** If a virtual machine to be removed has a disk that
  Bootwright did not record, Bootwright MUST block the removal with
  `safety.identity-mismatch` and MUST NOT remove that disk.
- **PROVIDERS-36** When the install that used it is done, or when `destroy`
  removes the Machine, Bootwright MUST remove the media file that it uploaded
  for the Machine and MUST NOT remove another file of the folder.

### KubeVirt

- **PROVIDERS-37** Where the provider declares `hostClusterRef`, Bootwright
  MUST create its namespace with the declared `namespaceLabels` and the owner
  mark.
- **PROVIDERS-38** Bootwright MUST refuse a `namespaceLabels` key with the
  prefix `bootwright.io/`, with `input.invalid`.
- **PROVIDERS-39** Where the provider declares `hostClusterRef`, Bootwright
  MUST create one service account with rights only in the provider's
  namespace.
- **PROVIDERS-40** Where the provider declares `hostClusterRef`, Bootwright
  MUST do every effect on a KubeVirt virtual machine with a time-limited token
  of that service account, never with the administrator kubeconfig.
- **PROVIDERS-41** Where the provider declares `kubeconfigRef`, Bootwright
  MUST use the existing namespace `namespace` with the rights of that
  kubeconfig, and MUST NOT create, label or remove the namespace, a service
  account or a role.
- **PROVIDERS-42** If the host cluster lacks KubeVirt, CDI, a node that can
  run virtual machines, or the network of a segment, Bootwright MUST block the
  provider with `providers.host-not-ready`.
- **PROVIDERS-43** Where the root storage class of the provider does not offer
  shared access (ReadWriteMany), Bootwright MUST block the provider with
  `providers.host-not-ready`.

These two checks only read the host cluster. With `hostClusterRef`,
Bootwright reads with its own login to that cluster, so the service account
needs no right outside its namespace; with `kubeconfigRef`, it reads with
that kubeconfig.

- **PROVIDERS-44** Bootwright MUST create each KubeVirt virtual machine with
  run strategy `Manual`, EFI without Secure Boot, live migration on eviction,
  and a persistent vTPM only when the profile declares `tpm`.
- **PROVIDERS-45** Bootwright MUST ask, as a preference and never as a
  requirement, that virtual machines with the same role in one cluster run on
  different nodes of the host cluster.
- **PROVIDERS-46** If a later effect finds another host cluster identity than
  the one recorded at the first virtual machine, Bootwright MUST block the
  provider with `safety.identity-mismatch`.
- **PROVIDERS-47** Bootwright MUST upload installation media with
  `virtctl image-upload`, verified against the CA of the host cluster's
  ingress.
- **PROVIDERS-48** Bootwright MUST delete a KubeVirt virtual machine with its
  recorded UID as a precondition.
- **PROVIDERS-49** If the namespace of a provider to be removed holds a
  virtual machine or a data volume that the removal does not cover,
  Bootwright MUST refuse the `destroy` with `destroy.in-use`.

The root class is `storageClassName`, else the class that the host cluster
marks as the default for virtual machines, else its default class. Shared
access lets a node drain move a virtual machine.

### Required capabilities

- **PROVIDERS-50** Bootwright MUST NOT create a virtual machine of a KubeVirt
  provider before every add-on run that delivers a capability of `requires[]`
  on the host cluster is done.
- **PROVIDERS-51** Bootwright MUST directly apply the host prerequisites
  only for providers in the [bootstrap set](../gitops/engine.md). All other
  host prerequisites follow the normal GitOps path.
- **PROVIDERS-52** Bootwright MUST refuse a provider when no binding delivers
  a capability of its `requires[]` on the host cluster, with
  `bindings.not-delivered`.
- **PROVIDERS-53** Bootwright MUST refuse `requires[]` or `namespaceLabels` on
  a provider that declares `kubeconfigRef`, with `input.invalid`.

## Scenarios

### PROVIDERS-S1 The first apply of a KubeVirt provider

Proves: PROVIDERS-37, PROVIDERS-39, PROVIDERS-42, PROVIDERS-50, PROVIDERS-51.

- Given `kubevirt-ocp-east` with `hostClusterRef: ocp-east` and an installed `ocp-east`
- And this provider hosts `hub-east`, the hub that runs the managed Git server
- When the operator runs `bootwright apply`
- Then Bootwright applies the add-on runs of `requires[]` on `ocp-east` itself
- And it creates the namespace `virtual-clusters` with its label, the owner mark and the service account
- And it checks the host cluster
- And only then it creates the virtual machines, powered off

### PROVIDERS-S2 A namespace that Bootwright did not create

Proves: PROVIDERS-37, SAFETY-2.

- Given a namespace `virtual-clusters` on `ocp-east` without the owner mark
- When the operator runs `bootwright apply`
- Then Bootwright blocks the provider with `safety.foreign`
- And it changes nothing in the namespace

### PROVIDERS-S3 A storage class without shared access

Proves: PROVIDERS-43.

- Given a root storage class that offers only ReadWriteOnce
- When the operator runs `bootwright apply`
- Then Bootwright blocks the provider with `providers.host-not-ready`
- And no virtual machine is created

### PROVIDERS-S4 A libvirt provider that does not fit

Proves: PROVIDERS-27, PROVIDERS-28.

- Given declared guests that need more memory than the hypervisor Machine has
- When the operator runs `bootwright apply`
- Then Bootwright blocks the Machines that it would create with `providers.capacity-exceeded`
- And when the memory of the hypervisor Machine cannot be read, it blocks them with `safety.unknown-state`

### PROVIDERS-S5 Removing the running virtual machine of a worker that left

Proves: PROVIDERS-7, PROVIDERS-8, PROVIDERS-9.

- Given the Machine `hub-east-worker-02`, whose virtual machine runs
- When the operator runs `bootwright destroy --kind Machine --name hub-east-worker-02`
- Then the plan shows the leave step and a `data-loss` effect with the machine's native id and the acceptance id
- And after the operator accepts it, the worker leaves `hub-east` and Bootwright stops the virtual machine with the hard stop
- And it deletes the virtual machine and its disks only after the provider reports it off

### PROVIDERS-S6 A vSphere machine with an extra disk

Proves: PROVIDERS-35.

- Given a vSphere virtual machine with a disk that Bootwright did not record
- When the operator destroys its Machine
- Then Bootwright blocks the removal with `safety.identity-mismatch` and removes no disk

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `providers.host-not-ready` | blocked | PROVIDERS-33, PROVIDERS-34, PROVIDERS-42, PROVIDERS-43: the controller host, the hypervisor or the host cluster is not ready for the step: KubeVirt, CDI, a node, a segment network, a template, a running vendor task or a storage class. | Fix, or wait for, what the message names, or change the declaration that names it. Then run the same command again. |
| `providers.capacity-exceeded` | blocked | PROVIDERS-27 | Declare fewer or smaller guests, lower `capacityReserve`, or use a larger hypervisor Machine. |

## Fields

A provider's form and its host references are `immutable`: to change one,
destroy the provider's Machines and the provider, then apply. In the Req
column, `form` means that exactly one form is present, `arm` means that
exactly one arm of the segment is present, and `one of two` means exactly one
of the pair.

### InfraProvider

One provider and how Bootwright reaches it. `spec.segments[]` is a list keyed
by `name`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.baremetal` | object | form | | immutable | Physical machines with a BMC. May be `{}`. |
| `spec.baremetal.defaults.bmc.credentialsRef` | string | no | | live | `Secret` of type `usernamePassword`. The BMC login of a Machine that declares none. |
| `spec.baremetal.defaults.bmc.tls.trustBundleRef` | string | no | | live | `Secret` of type `caBundle`. Verifies the BMC certificate of a Machine whose BMC is verified and that declares no bundle. |
| `spec.libvirt` | object | form | | immutable | Virtual machines on one hypervisor Machine. |
| `spec.libvirt.machineRef` | string | yes | | immutable | The hypervisor `Machine`: the controller, or a Machine whose OS is `install`. |
| `spec.libvirt.capacityReserve.memoryMiB` | integer | no | `0` | live | Memory that the capacity check keeps free on the hypervisor Machine. |
| `spec.libvirt.capacityReserve.diskGiB` | integer | no | `0` | live | Disk space that the capacity check keeps free. |
| `spec.libvirt.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.vsphere` | object | form | | immutable | Virtual machines in a vCenter. |
| `spec.vsphere.vcenters[].server` | string | yes | | immutable | The vCenter address. Unique in the provider. |
| `spec.vsphere.vcenters[].port` | integer | no | `443` | live | The HTTPS port. |
| `spec.vsphere.vcenters[].credentialsRef` | string | yes | | live | `Secret` of type `usernamePassword`. |
| `spec.vsphere.vcenters[].trustBundleRef` | string | no | | live | `Secret` of type `caBundle`. Replaces the system trust for this vCenter. |
| `spec.vsphere.placements[].name` | string | yes | | immutable | Unique in the provider. |
| `spec.vsphere.placements[].server` | string | yes | | initial | The `server` of a vCenter. |
| `spec.vsphere.placements[].datacenter` | string | yes | | initial | Absolute inventory path of an existing datacenter. |
| `spec.vsphere.placements[].computeCluster` | string | yes | | initial | Absolute inventory path of an existing compute cluster. |
| `spec.vsphere.placements[].resourcePool` | string | yes | | initial | Absolute inventory path of an existing resource pool. |
| `spec.vsphere.placements[].datastore` | string | yes | | initial | Absolute inventory path of an existing datastore. |
| `spec.vsphere.placements[].folder` | string | yes | | initial | Absolute inventory path of the folder for the virtual machines. |
| `spec.vsphere.placements[].template` | string | no | | initial | Absolute inventory path of the template for a full clone. |
| `spec.vsphere.placements[].isoStaging.datastore` | string | no | the placement datastore | initial | The datastore where Bootwright puts installation media. |
| `spec.vsphere.placements[].isoStaging.folder` | string | no | `bootwright-vmedia` | initial | The folder for installation media. |
| `spec.vsphere.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.kubevirt` | object | form | | immutable | Virtual machines on a host cluster. |
| `spec.kubevirt.hostClusterRef` | string | one of two | | immutable | The `OpenShiftCluster` that runs the virtual machines. |
| `spec.kubevirt.kubeconfigRef` | string | one of two | | immutable | `Secret` of type `opaque` with the part `kubeconfig`: a cluster that is not in the environment. |
| `spec.kubevirt.namespace` | string | yes | | immutable | A DNS label. With `hostClusterRef`, the namespace that Bootwright creates. With `kubeconfigRef`, an existing namespace that Bootwright only uses. |
| `spec.kubevirt.namespaceLabels` | map | no | `{}` | live | Labels of the namespace, for example the label that a secondary network selects. Only with `hostClusterRef`. |
| `spec.kubevirt.requires[]` | list of string | no | `[]` | live | Capabilities that add-on runs deliver on the host cluster before the first virtual machine. Only with `hostClusterRef`. |
| `spec.kubevirt.storageClassName` | string | no | | initial | The name of a Kubernetes storage class on the host cluster for the root disks. |
| `spec.kubevirt.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.segments[].name` | string | yes | | immutable | Unique in the provider. A Machine NIC names it. |
| `spec.segments[].untaggedNetworkRef` | string | no | | live | The `Network` that the segment carries untagged. Required on `kubevirt` and `vsphere`. |
| `spec.segments[].taggedNetworkRefs[]` | list | no | `[]` | live | `Network` objects that the segment carries tagged. A KubeVirt segment carries none. |
| `spec.segments[].baremetal` | object | arm | | initial | A physical network. `{}`. |
| `spec.segments[].libvirt.bridge` | string | arm | | initial | An existing bridge on the hypervisor Machine. Bootwright never creates it. |
| `spec.segments[].vsphere.portgroup` | string | arm | | initial | Inventory path of an existing portgroup. |
| `spec.segments[].kubevirt.hostNetwork.apiGroup` | string | no | by kind | initial | `k8s.ovn.org` for `ClusterUserDefinedNetwork`, `k8s.cni.cncf.io` for `NetworkAttachmentDefinition`. |
| `spec.segments[].kubevirt.hostNetwork.kind` | string | no | `ClusterUserDefinedNetwork` | initial | `ClusterUserDefinedNetwork` or `NetworkAttachmentDefinition`. |
| `spec.segments[].kubevirt.hostNetwork.name` | string | arm | | initial | The name of the network on the host cluster. |
| `spec.segments[].kubevirt.hostNetwork.namespace` | string | no | the provider namespace | initial | Only for `NetworkAttachmentDefinition`. |

A managed libvirt Network that names the provider is a segment under the
Network's own name. [networks](networks.md) owns its fields. The MTU
capability of a segment is the `mtu` of the Networks that it carries.

### Machine profile

The same fields in every `machineProfiles[]` list. A Machine selects a profile
by name. Every field is `initial`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `name` | string | yes | | initial | Unique in the provider. |
| `cpu` | integer | yes | | initial | Virtual CPUs, 1 to 1024. |
| `memoryMiB` | integer | yes | | initial | Memory in MiB, at least 1. |
| `diskGiB` | integer | yes | | initial | Size of the root disk in GiB, 1 to 65536. |
| `dataDisks[]` | list | no | `[]` | initial | `libvirt` and `vsphere` only. At most 7 disks on libvirt, 59 on vSphere. |
| `dataDisks[].name` | string | yes | | initial | A DNS label, unique in the profile. `root` is reserved. |
| `dataDisks[].sizeGiB` | integer | yes | | initial | Size in GiB, 1 to 65536. |
| `dataDisks[].media` | string | no | | initial | `libvirt` only: `ssd` or `hdd`. The guest sees that kind of disk. |
| `tpm` | object | no | | initial | Asks for a TPM 2.0. On vSphere it needs a key provider. |
| `tpm.persistent` | boolean | no | `true` | initial | `kubevirt` only. Keeps the TPM state across restarts. |
| `placementRef` | string | no | the only placement | initial | `vsphere` only. The `name` of a placement. |
