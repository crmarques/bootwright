# An agent ISO does not boot or join on a KubeVirt or vSphere machine

How the agent ISO boots on a virtual machine and what each platform asks of the
installation. The rules are [KubeVirt](../../specs/base/providers.md#kubevirt) and
[vSphere](../../specs/base/providers.md#vsphere) machines in the providers spec and
[OPENSHIFT-S20](../../specs/base/openshift.md#openshift-s20-a-cluster-of-vsphere-machines).
These are vendor facts read in assisted-service, KubeVirt and CDI sources and
documentation; the earlier live observations are marked and have not been rerun
against the current code.

## KubeVirt

- The agent installer accepts the platforms `baremetal`, `vsphere`, `nutanix`, `none`
  and `external`. It has no `kubevirt` value, so a cluster of KubeVirt machines installs
  as platform `none` or `external`.
- Masquerade (the pod network) NATs every guest into one private range, so it cannot
  carry node addresses, virtual addresses or the rendezvous address. Use a `Localnet`
  ClusterUserDefinedNetwork with `ipam.mode: Disabled`
  ([localnet networks](ovn-localnet-secondary-networks.md)) or a bridge
  NetworkAttachmentDefinition. On a localnet with IPAM disabled, port security enforces
  only the MAC, so keepalived virtual addresses work. A bridge NetworkAttachmentDefinition
  needs `macspoofchk` off for the same effect.
- `bootOrder`: the lower value wins and disks without one are not tried once any disk has
  one. A blank disk then falls through to the CD-ROM and an installed disk boots itself;
  post-install boot entries are not reliable.
- `runStrategy` is `Always`, `RerunOnFailure`, `Manual` or `Halted`. `spec.running` is
  deprecated, and setting both is an error. Under `Manual`, a guest power-off leaves the
  instance in phase `Succeeded` or `Failed` until the next start replaces it.
- The EFI default is `secureBoot: true`, which needs `features.smm.enabled`. The agent ISO
  under KubeVirt Secure Boot is unverified.
- A DataVolume on a WaitForFirstConsumer class needs the bind-immediate annotation
  (`cdi.kubevirt.io/storage.bind.immediate.requested`). The StorageProfile's
  `claimPropertySets` is empty for an unknown provisioner, and CDI applies the first set
  to a DataVolume that names no access mode.
- CD-ROM hot plug needs `declarativeHotplugVolumes` and a predefined CD-ROM. On destroy,
  template DataVolumes follow the VM and standalone ones do not, and `pvc-protection`
  holds a claim until its pod ends.
- virt-api's `start` and `stop` routes declare no `Produces`, so go-restful admits only
  an Accept header that contains `*/*`: `Accept: application/json` alone gets `406`. The
  API client sends `application/json, */*`
  ([`kubevirt_api.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/kubevirt_api.py)).
- Earlier live observations (not rerun here): a plain `spec.pvc` defaulted to Filesystem
  on a Block class so writes crawled and clones stalled at `CloneInProgress`, which the
  agent installer reports as `Writing image to disk did not sufficiently progress`; one
  slow control-plane node stalls etcd at two members and times out the bootstrap; a
  claim can outlive its DataVolume and refuse a same-name successor; an image upload is
  trusted through the ingress CA in `openshift-config-managed/default-ingress-cert`.

## vSphere

- `disk.EnableUUID=TRUE` is checked for every host whose vendor is VMware, whatever the
  cluster platform, and a host without it does not become `known`: `VSphere
  disk.EnableUUID isn't enabled for this virtual machine`. Set it before the first
  power-on ([`vsphere_hardware.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/vsphere_hardware.py)
  sets it).
- The installer writes its EFI boot entry only when `/sys/firmware/efi` exists. On BIOS
  firmware the VM's own boot order, which puts the CD-ROM before the disk by default,
  decides whether the node boots the ISO again. A manually assigned MAC lies in
  `00:50:56:00:00:00` to `00:50:56:3f:ff:ff`.
- Credentials are optional on the agent path. All four credential fields are given or
  none, and `topology.folder` is required once any is given (`must specify a folder for
  agent-based installs`). Given credentials, password included, are embedded in the
  image's install-config overrides, and with real credentials the cloud controller owns
  the `node.cloudprovider.kubernetes.io/uninitialized` taint, so wrong credentials stall
  the installation. Only the virtual addresses and, with credentials, `vcenters` and
  `failureDomains` are forwarded; `loadBalancer` and `hosts` are ignored, so an external
  load balancer means `platform: none` ([virtual addresses](openshift-agent-vips-and-platforms.md)).
- `govc vm.destroy` deletes attached disks, the installer's destroyer does not cover
  externally created VMs, and CNS volumes outlive VMs.
- A plain power-on is a no-op on a VM whose CD was swapped while it ran, so force it off
  and then on. Agent ISOs carry no VMware Tools. `vsphere_copy` re-uploads on every call.
  `Resource.AssignVMToPool` is needed even on the root pool, and leaf-name resolution of
  resource pools and datastores takes the first match (earlier observations, never run
  live).
