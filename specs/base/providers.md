# Machine providers

- **Area:** `providers` (rules `PROVIDERS-n`, codes `providers.*`)
- **Owns:** `MachineProvider` backends, network attachments, VM profiles and native VM
  lifecycle
- **Related:** [machines](machines.md), [networks](networks.md), [os](os.md),
  [safety](../lifecycle/safety.md)

## Model

A virtual Machine selects a provider and machine profile. A physical
Machine selects a BareMetalHost whose provider supplies shared BMC defaults
and wiring. Each backend declares its own named `networkAttachments`.
A NIC selects an attachment by local name. A Network describes what the
attachment carries, including whether the host must process VLAN tags.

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
apiVersion: bootwright.io/v1alpha1
kind: MachineProvider
metadata:
  name: kubevirt-ocp-east

spec:
  # The virtual machines of hub-east run on ocp-east.
  kubevirt:
    hostClusterRef: ocp-east
    namespace: virtual-clusters

    # The secondary networks admit the namespaces that carry this label.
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

      - name: infra
        cpu: 16
        memoryMiB: 65536
        diskGiB: 200

    networkAttachments:
      - name: virtual-cluster-machine
        untaggedNetworkRef: machine-east
        hostNetwork:
          apiGroup: k8s.ovn.org
          kind: ClusterUserDefinedNetwork
          name: virtual-cluster-machine

      - name: virtual-cluster-ceph-public
        untaggedNetworkRef: ceph-public
        hostNetwork:
          apiGroup: k8s.ovn.org
          kind: ClusterUserDefinedNetwork
          name: virtual-cluster-ceph-public
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Read the identity of a physical machine | The Redfish `ComputerSystem` and `EthernetInterfaces` resources of its BMC |
| Install the hypervisor packages | `dnf` on the hypervisor Machine |
| Create libvirt networks, pools and domains | `virsh` with libvirt XML, `qemu-img create -f qcow2`, `swtpm` |
| Create a trunk and a VLAN leg on the hypervisor Machine | NetworkManager (`nmcli`) |
| Separate and route the VLAN legs of managed Networks | nftables (`nft`) |
| Create and remove a vSphere virtual machine, upload media | The vCenter API through the controller’s pinned pyVmomi SDK. Verify the instance UUID and persist the creation intent before starting a task. |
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
| KubeVirt namespace, service account, role and binding | The namespace UID and either the owner mark or verified existing namespace labels. The service account, roles and bindings carry the owner mark, and each UID is in the record. | The host cluster answers `NotFound` for each recorded object. |
| Namespace of a `kubeconfigRef` provider | None: Bootwright never owns it. | Not asked. |
| KubeVirt virtual machine and its data volumes | The owner mark on the `VirtualMachine`, and its UID in the record. The data volumes are parts of the machine. | `NotFound`, or a complete listing without it. A failed listing is `unknown`. |

A physical machine is never created or owned: [machines](machines.md).

## Rules

### Declaration

- **PROVIDERS-1** Bootwright MUST refuse a provider that declares none, or
  more than one, of `baremetal`, `libvirt`, `vsphere` and `kubevirt`, with
  `input.invalid`.
- **PROVIDERS-2** Each attachment MUST have a unique name and carry at
  least one network. Refuse duplicate network references and fields of a
  different backend. Require a bridge for libvirt, a portgroup for vSphere
  and a host network for KubeVirt. A physical attachment needs only wiring.
- **PROVIDERS-3** Bootwright MUST refuse a KubeVirt provider that declares
  none, or both, of `hostClusterRef` and `kubeconfigRef`, with
  `input.invalid`.

### Every form

- **PROVIDERS-4** Bootwright MUST NOT create, change or remove what a provider
  only names: a physical machine, an existing bridge, a vCenter object, a
  template, a storage class or a host cluster.
- **PROVIDERS-5** Bootwright MUST create every virtual machine powered off and
  without autostart. Before first use, verify the provider receipt against
  the approved creation request and record the VM and disk IDs under
  [creation approval](../lifecycle/safety.md#identities-first-learned-during-execution).
  A full clone requires proof of the approved template and distinct, newly
  allocated backing disks. Never accept an existing guest or reused disk.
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

- **PROVIDERS-10** For a [BareMetalHost](machines.md#baremetalhost), Bootwright
  MUST resolve omitted BMC credentials and verified TLS trust separately
  from `spec.baremetal.defaults.bmc`. Never inherit a certificate pin. If no default exists, apply
  MACHINES-11 and MACHINES-16.
- **PROVIDERS-11** A test that proves a rule of a bare-metal provider MUST
  drive a physical machine through its own BMC, and MUST NOT use an emulated
  BMC.
  `[hardware]`

### Libvirt

- **PROVIDERS-12** If `spec.libvirt.machineRef` names a Machine that is
  neither the controller nor a Machine whose OS is `install`, `validate` MUST
  refuse the provider (`input.invalid`).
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
- **PROVIDERS-56** Where the hypervisor Machine already carried a route
  through a gateway that covers the `cidr` of a managed Network, Bootwright
  MUST keep that route and report it as a `providers.network-shadowed` note
  of the step. The network's connected route wins by longest prefix, so
  only the hosts of that prefix stop being reached through the broader route.
- **PROVIDERS-16** Where a managed Network is tagged, Bootwright MUST create
  its `bridge` as a trunk without an address, with a VLAN leg
  `<bridge>.<vlan>`, with NetworkManager.
- **PROVIDERS-17** Bootwright MUST give the bridge of a managed Network, or
  the leg of a tagged one, the address `libvirt.hostAddress` with the prefix
  length of the `cidr` of its family, unless `libvirt.hostAddressing` is
  `none` (PROVIDERS-58).
- **PROVIDERS-58** Where `libvirt.hostAddressing` is `none`, Bootwright MUST
  create the leg with IPv4 and IPv6 disabled and no address, MUST drop the
  traffic that the hypervisor Machine would receive from it and reject
  forwarding to or from it, and MUST treat the step as unobserved while the
  leg holds a live address or route or the read does not answer.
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
  domain with qcow2 disks and one empty CD-ROM (MACHINES-69), and with a
  TPM 2.0 only when the profile declares `tpm`. Media for an install is a
  file of the virtual-media pool while it is inserted (MACHINES-70,
  MACHINES-71).
- **PROVIDERS-25** Bootwright MUST derive the MAC address of each NIC of a
  libvirt Machine from the context id, the Machine name and the NIC name.
- **PROVIDERS-59** Bootwright MUST give each data disk of a libvirt Machine
  the serial `bw` and 18 hex digits derived from the context id, the
  Machine name and the disk name. A disk that declares `media` is a SCSI
  disk whose rotation rate reports that media; on an `install` Machine the
  root takes `sda` (MACHINES-73) and these disks follow from `sdb` in
  profile order. A disk without `media` is a virtio disk. The domain
  request records each disk with its serial and target, and its receipt is
  the provider's own declaration of those disks: a Ceph host proves its OSD
  disks against it (CEPH-106).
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
  of its placement. A profile selecting `vsphereClone` requires a full clone
  of its named template. All other requests create an empty VM.
- **PROVIDERS-33** If the template of a clone has a snapshot, or has not
  exactly one root disk, Bootwright MUST block the Machine with
  `providers.host-not-ready`.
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
  mark unless `namespaceSource` is `existing`. In that case require a
  dedicated non-system namespace, matching labels and a stable UID.
  The existing owner alone manages or removes the namespace.
- **PROVIDERS-38** Bootwright MUST refuse a `namespaceLabels` key with the
  prefix `bootwright.io/`, with `input.invalid`.
- **PROVIDERS-39** Where the provider declares `hostClusterRef`, Bootwright
  MUST create one service account with rights only in the provider's
  namespace.
- **PROVIDERS-40** Where the provider declares `hostClusterRef`, Bootwright
  MUST do every effect on a KubeVirt virtual machine with a time-limited token
  of that service account, never with the administrator kubeconfig. It MUST
  bind each token to a marked Secret that the run creates in the provider's
  namespace, and MUST delete that Secret by its UID when the run returns, so
  the host cluster stops accepting the token. The next command that mints a
  token or removes the provider MUST delete the marked Secrets that an
  interrupted run left, and a Secret it cannot delete blocks the removal with
  `providers.lend-not-revoked`.
- **PROVIDERS-41** Where the provider declares `kubeconfigRef`, Bootwright
  MUST use the existing namespace `namespace` with the rights of that
  kubeconfig, and MUST NOT create, label or remove the namespace, a service
  account or a role.
- **PROVIDERS-42** If the host cluster lacks KubeVirt, CDI, a node that can
  run virtual machines, or the network of an attachment, Bootwright MUST block the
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
- **PROVIDERS-45** By default Bootwright MUST prefer separate host nodes for
  VMs with the same cluster role. Honor explicit [spread](openshift.md)
  rules. A required constraint needs verified capacity, native enforcement
  and observed placement. Block unsupported or unmet requirements with
  `providers.host-not-ready` before allowing the cluster install.
- **PROVIDERS-46** If a later effect finds another host cluster identity than
  the one recorded at the first virtual machine, Bootwright MUST block the
  provider with `safety.identity-mismatch`. For a blank allocation, bind
  the VM, root DataVolume and persistent volume claim UIDs to the approved
  request and creator. Before boot, verify the VM still mounts that root
  and the ownership chain still connects all three UIDs.
- **PROVIDERS-47** Bootwright MUST upload installation media with
  `virtctl image-upload`, verified against the CA of the host cluster's
  ingress.
- **PROVIDERS-48** Bootwright MUST delete a KubeVirt virtual machine with its
  recorded UID as a precondition.
- **PROVIDERS-49** If the namespace of a provider to be removed holds a
  virtual machine, a data volume or a persistent volume claim that the
  removal does not cover, Bootwright MUST refuse the `destroy` with
  `destroy.in-use`, name each object, and delete nothing.
- **PROVIDERS-57** Where the provider declares `hostClusterRef`, `destroy`
  MUST delete exactly the namespace, service account, roles and bindings
  that the apply recorded, each with its recorded UID as a precondition and
  the namespace last. It MUST NOT delete a namespace with
  `namespaceSource: existing`. It MUST block with `safety.identity-mismatch`
  when a recorded object has another UID or lacks the owner mark. It MUST
  record the removal only after the host cluster answers `NotFound` for every
  one of them. A provider that declares `kubeconfigRef` creates nothing and
  is released.

The root class is `storageClassName`, else the class that the host cluster
marks as the default for virtual machines, else its default class. Shared
access lets a node drain move a virtual machine.

### Required capabilities

- **PROVIDERS-50** Bootwright MUST NOT create a virtual machine of a KubeVirt
  provider before every add-on run that delivers a capability of `requires[]`
  on the host cluster is done.
- **PROVIDERS-51** Bootwright MUST honor the delivery owner of each host
  prerequisite. A directly managed package can prepare a host without
  GitOps. Directly execute a Git-owned prerequisite only for the
  [bootstrap set](../gitops/engine.md), then verify transfer.
- **PROVIDERS-52** Bootwright MUST refuse a provider when no binding delivers
  a capability of its `requires[]` on the host cluster, with
  `bindings.not-delivered`.
- **PROVIDERS-53** Bootwright MUST refuse `requires[]` or `namespaceLabels` on
  a provider that declares `kubeconfigRef`, with `input.invalid`.

### Identity and access changes

- **PROVIDERS-54** Bootwright MUST freeze the provider type, the KubeVirt
  host selection method and the observed host and namespace identities.
  Verify a replacement `kubeconfigRef` or Secret version against both
  identities and required rights before switching access. Keep working
  access until [rotation](../trust/secrets.md#rotation) completes. A
  replacement host or namespace blocks with `safety.identity-mismatch`.
- **PROVIDERS-55** Bootwright MUST resolve each vSphere placement by
  `vCenterRef` within that provider. Key profiles, placements, vCenters,
  attachments and profile disks by name. Refuse duplicate identities and
  unresolved or ambiguous selections. Before switching a server address or
  credentials, verify the same recorded vCenter instance UUID and required
  rights. Block a different instance with `safety.identity-mismatch`.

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

### PROVIDERS-S7 Renew external KubeVirt access

Proves: PROVIDERS-46, PROVIDERS-54.

- Given an external host with recorded cluster and namespace identities
- When the operator renews its kubeconfig
- Then Bootwright verifies rights and both identities before switching
- And a different namespace UID blocks the change without recreating the VM

### PROVIDERS-S8 A vCenter changes address

Proves: PROVIDERS-55.

- Given a placement referencing a named vCenter
- When its server address changes
- Then the placement still resolves by name and a different instance UUID blocks access

### PROVIDERS-S9 Removing a KubeVirt provider

Proves: PROVIDERS-49, PROVIDERS-57.

- Given `kubevirt-ocp-east` that Bootwright created and whose Machines are removed
- When the operator runs `bootwright destroy` for the provider
- Then Bootwright deletes the recorded roles, bindings, service account and namespace by UID, the namespace last
- And it records the removal after the host cluster answers `NotFound` for each
- And a virtual machine or claim that remains in the namespace refuses the `destroy` with `destroy.in-use` before any deletion

### PROVIDERS-S10 A token that dies with its run

Proves: PROVIDERS-40.

- Given an effect on a KubeVirt virtual machine of a provider with `hostClusterRef`
- When Bootwright mints the service account token
- Then the token is bound to a marked Secret of the namespace
- And the Secret is deleted by UID when the effect returns
- And a Secret that an interrupted run left is deleted by the next run

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `providers.lend-not-revoked` | blocked | PROVIDERS-40: Bootwright could not delete a Secret that a service account token is bound to. | Delete the named Secret in the provider's namespace, then run the same command again. |
| `providers.host-not-ready` | blocked | PROVIDERS-33, PROVIDERS-34, PROVIDERS-42, PROVIDERS-43: the controller host, the hypervisor or the host cluster is not ready for the step: KubeVirt, CDI, a node, an attachment network, a template, a running vendor task or a storage class. | Fix, or wait for, what the message names, or change the declaration that names it. Then run the same command again. |
| `providers.capacity-exceeded` | blocked | PROVIDERS-27 | Declare fewer or smaller guests, lower `capacityReserve`, or use a larger hypervisor Machine. |
| `providers.network-shadowed` | note | PROVIDERS-56: a route the hypervisor Machine carried covers the `cidr` of a managed Network. | Nothing, if the hosts of that prefix need not be reached through the broader route. Otherwise give the managed Network another `cidr`. |

## Fields

The provider form and the host identity are immutable. A change of
credentials or server address may preserve that identity under PROVIDERS-54
and PROVIDERS-55. Replacing the host requires retirement of the previous
provider and its Machines. The Req column marks exclusive choices with
`form` for a provider and `one of two` for host access.

### MachineProvider

One provider and how Bootwright reaches it. The selected arm’s `networkAttachments[]` is a list keyed
by `name`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.baremetal` | object | form | | immutable | Physical machines with a BMC. May be `{}`. |
| `spec.baremetal.defaults.bmc.credentialsRef` | string | no | | live | `Secret` of type `usernamePassword`. The default login for a BareMetalHost. |
| `spec.baremetal.defaults.bmc.tls.trustBundleRef` | string | no | | live | `Secret` of type `caBundle`. Default trust bundle for a BareMetalHost with verified BMC TLS. |
| `spec.libvirt` | object | form | | immutable | Virtual machines on one hypervisor Machine. |
| `spec.libvirt.machineRef` | string | yes | | immutable | The hypervisor `Machine`: the controller, or a Machine whose OS is `install`. Only the controller hosts guests that Bootwright installs (MACHINES-72). |
| `spec.libvirt.capacityReserve.memoryMiB` | integer | no | `0` | live | Memory that the capacity check keeps free on the hypervisor Machine. |
| `spec.libvirt.capacityReserve.diskGiB` | integer | no | `0` | live | Disk space that the capacity check keeps free. |
| `spec.libvirt.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.vsphere` | object | form | | immutable | Virtual machines in a vCenter. |
| `spec.vsphere.vcenters[].name` | string | yes | | immutable | A DNS label unique in the provider. |
| `spec.vsphere.vcenters[].server` | string | yes | | live | The vCenter address. Unique in the provider. |
| `spec.vsphere.vcenters[].port` | integer | no | `443` | live | The HTTPS port. |
| `spec.vsphere.vcenters[].credentialsRef` | string | yes | | live | `Secret` of type `usernamePassword`. |
| `spec.vsphere.vcenters[].trustBundleRef` | string | no | | live | `Secret` of type `caBundle`. Replaces the system trust for this vCenter. |
| `spec.vsphere.placements[].name` | string | yes | | immutable | Unique in the provider. |
| `spec.vsphere.placements[].vCenterRef` | string | yes | | initial | The name of a vCenter in this provider. |
| `spec.vsphere.placements[].datacenter` | string | yes | | initial | Absolute inventory path of an existing datacenter. |
| `spec.vsphere.placements[].computeCluster` | string | yes | | initial | Absolute inventory path of an existing compute cluster. |
| `spec.vsphere.placements[].resourcePool` | string | yes | | initial | Absolute inventory path of an existing resource pool. |
| `spec.vsphere.placements[].datastore` | string | yes | | initial | Absolute inventory path of an existing datastore. |
| `spec.vsphere.placements[].folder` | string | yes | | initial | Absolute inventory path of the folder for the virtual machines. |
| `spec.vsphere.placements[].isoStaging.datastore` | string | no | the placement datastore | initial | The datastore where Bootwright puts installation media. |
| `spec.vsphere.placements[].isoStaging.folder` | string | no | `bootwright-vmedia` | initial | The folder for installation media. |
| `spec.vsphere.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.kubevirt` | object | form | | immutable | Virtual machines on a host cluster. |
| `spec.kubevirt.hostClusterRef` | string | one of two | | immutable | The `OpenShiftCluster` that runs the virtual machines. |
| `spec.kubevirt.kubeconfigRef` | string | one of two | | live | `Secret` of type `opaque` with the part `kubeconfig`: a cluster that is not in the environment. |
| `spec.kubevirt.namespace` | string | yes | | immutable | A DNS label. With `hostClusterRef`, the namespace that Bootwright creates. With `kubeconfigRef`, an existing namespace that Bootwright only uses. |
| `spec.kubevirt.namespaceSource` | enum | no | managed | initial | `managed` creates the namespace. `existing` requires a namespace provided independently. Verify labels and UID before granting access. Never create it in this mode. |
| `spec.kubevirt.namespaceLabels` | map | no | `{}` | live | Labels of the namespace, for example the label that a secondary network selects. Only with `hostClusterRef`. |
| `spec.kubevirt.requires[]` | list of string | no | `[]` | live | Capabilities that add-on runs deliver on the host cluster before the first virtual machine. Only with `hostClusterRef`. |
| `spec.kubevirt.storageClassName` | string | no | | initial | The name of a Kubernetes storage class on the host cluster for the root disks. |
| `spec.kubevirt.machineProfiles[]` | list | no | `[]` | initial | Machine profiles. See the profile table. |
| `spec.{baremetal,libvirt,vsphere,kubevirt}.networkAttachments[].name` | string | yes | | immutable | Unique in the provider. A Machine NIC names it. |
| `spec.{baremetal,libvirt,vsphere,kubevirt}.networkAttachments[].untaggedNetworkRef` | string | no | | live | The `Network` that the attachment carries untagged. Required on `kubevirt` and `vsphere`. |
| `spec.{baremetal,libvirt,vsphere,kubevirt}.networkAttachments[].taggedNetworkRefs[]` | list | no | `[]` | live | `Network` objects that the attachment carries tagged. A KubeVirt attachment carries none. |
| `spec.libvirt.networkAttachments[].bridge` | string | yes | | initial | An existing bridge on the hypervisor Machine. Bootwright never creates it. |
| `spec.vsphere.networkAttachments[].portgroup` | string | yes | | initial | Inventory path of an existing portgroup. |
| `spec.kubevirt.networkAttachments[].hostNetwork.apiGroup` | string | no | by kind | initial | `k8s.ovn.org` for `ClusterUserDefinedNetwork`, `k8s.cni.cncf.io` for `NetworkAttachmentDefinition`. |
| `spec.kubevirt.networkAttachments[].hostNetwork.kind` | string | no | `ClusterUserDefinedNetwork` | initial | `ClusterUserDefinedNetwork` or `NetworkAttachmentDefinition`. |
| `spec.kubevirt.networkAttachments[].hostNetwork.name` | string | yes | | initial | The name of the network on the host cluster. |
| `spec.kubevirt.networkAttachments[].hostNetwork.namespace` | string | no | the provider namespace | initial | Only for `NetworkAttachmentDefinition`. |

A managed libvirt Network that names the provider is an attachment under the
Network's own name. [networks](networks.md) owns its fields. The MTU
capability of an attachment is the `mtu` of the Networks that it carries.

### Machine profile

The same fields in every `machineProfiles[]` list. A Machine selects a profile
by name. Every field is `initial`. Record the selected profile with
the creation intent, before allocating storage. Reuse it when a reply
is lost, when observing the existing guest and when retiring it. A change
to the profile supplies new allocations only. Report
`apply.initial-field-changed` on existing Machines. Count each guest
at its recorded size in the capacity check, including an allocation whose
outcome is still unknown.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `name` | string | yes | | initial | Unique in the provider. |
| `cpu` | integer | yes | | initial | Virtual CPUs, 1 to 1024. |
| `memoryMiB` | integer | yes | | initial | Memory in MiB, at least 1. |
| `diskGiB` | integer | yes | | initial | Size of the root disk in GiB, 1 to 65536. |
| `dataDisks[]` | list | no | `[]` | initial | `libvirt` and `vsphere` only. At most 7 disks on libvirt, 59 on vSphere. |
| `dataDisks[].name` | string | yes | | initial | A DNS label, unique in the profile. `root` is reserved. |
| `dataDisks[].sizeGiB` | integer | yes | | initial | Size in GiB, 1 to 65536. |
| `dataDisks[].media` | string | no | | initial | `libvirt` only: `ssd` or `hdd`. The guest sees that kind of disk on a SCSI bus; without it, a virtio disk (PROVIDERS-59). Only such a SCSI disk can hold a Ceph OSD (CEPH-105). |
| `tpm` | object | no | | initial | Asks for a TPM 2.0. On vSphere it needs a key provider. |
| `tpm.persistent` | boolean | no | `true` | initial | `kubevirt` only. Keeps the TPM state across restarts. |
| `placementRef` | string | no | the only placement | initial | `vsphere` only. The `name` of a placement. |
