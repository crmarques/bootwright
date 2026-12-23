# The agent ISO does not boot or join on a KubeVirt or vSphere machine

- **Rules:** OPENSHIFT-60, OPENSHIFT-65, OPENSHIFT-66, OPENSHIFT-89, VSPHERE-10
- **Source:** read in assisted-service, KubeVirt and CDI sources and
  documentation; "seen" marks earlier live observations that were not run again
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/kubevirt_api.py`,
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/vsphere_hardware.py`

## KubeVirt

- The agent installer accepts the platforms `baremetal`, `vsphere`, `nutanix`,
  `none` and `external`. It has no `kubevirt` value. The notes of main expected
  `none` or `external` for a cluster of KubeVirt machines. Compare this with
  the default platform of OPENSHIFT-70 before such a cluster is installed.
- Masquerade (the pod network) NATs every guest into one private range. It
  cannot carry node addresses, virtual IPs or the rendezvous address. Use a
  `Localnet` `ClusterUserDefinedNetwork` with `ipam.mode: Disabled` or a bridge
  `NetworkAttachmentDefinition` ([secondary networks](secondary-networks.md)).
  On such a localnet, port security enforces only the MAC, so keepalived
  virtual IPs work. A bridge definition needs `macspoofchk` off for this.
- `bootOrder`: the lower value wins, and disks without one are not tried once
  any disk has one. So a blank disk falls through to the CD-ROM and an
  installed disk boots itself. Boot entries made after the install are not
  reliable.
- `runStrategy` is `Always`, `RerunOnFailure`, `Manual` or `Halted`.
  `spec.running` is deprecated; to set both is an error. Under `Manual`, a
  guest power-off leaves the instance in `Succeeded` or `Failed` until the next
  start replaces it.
- EFI defaults to `secureBoot: true`, which needs `features.smm.enabled`. The
  agent ISO under KubeVirt Secure Boot was never tried.
- A DataVolume on a `WaitForFirstConsumer` class needs the annotation
  `cdi.kubevirt.io/storage.bind.immediate.requested`.
- `claimPropertySets` of a StorageProfile is empty for an unknown provisioner.
  CDI applies the first set to a DataVolume that names no access mode.
- CD-ROM hot plug needs `declarativeHotplugVolumes` and a CD-ROM that is
  declared before.
- On destroy, template DataVolumes follow the VM and standalone ones do not.
  `pvc-protection` holds a claim until its pod ends.
- The `start` and `stop` routes of virt-api declare no `Produces`, so
  `Accept: application/json` alone gets `406`. Send `application/json, */*`.
- Seen: a plain `spec.pvc` got `Filesystem` on a Block class. Writes crawled
  and clones stalled at `CloneInProgress`. The agent installer reports this as
  `Writing image to disk did not sufficiently progress`.
- Seen: one slow control-plane node holds etcd at two members, and the
  bootstrap times out.
- Seen: a claim can outlive its DataVolume and refuse a successor of the same
  name.
- Seen: an image upload is trusted through the ingress CA in
  `openshift-config-managed/default-ingress-cert`.

## vSphere

- Every host whose vendor is VMware needs `disk.EnableUUID=TRUE`, whatever the
  cluster platform. Without it the host never becomes `known`: `VSphere
  disk.EnableUUID isn't enabled for this virtual machine`. Set it before the
  first power-on.
- The installer writes its EFI boot entry only when `/sys/firmware/efi` exists.
  On BIOS the boot order of the VM decides whether the ISO boots again, and by
  default it puts the CD-ROM before the disk.
- A MAC set by hand lies in `00:50:56:00:00:00` to `00:50:56:3f:ff:ff`.
- vCenter credentials are optional on the agent path: all four fields or none.
  With any of them `topology.folder` is required (`must specify a folder for
  agent-based installs`).
- Given credentials, password included, are written into the install-config
  overrides of the image. With real credentials the cloud controller owns the
  `node.cloudprovider.kubernetes.io/uninitialized` taint, so wrong credentials
  stall the installation.
- Only the virtual IPs and, with credentials, `vcenters` and `failureDomains`
  are forwarded. `loadBalancer` and `hosts` are ignored, so an external load
  balancer means `platform: none`
  ([platforms](platforms-and-virtual-ips.md)).
- `govc vm.destroy` deletes attached disks. The installer's destroyer does not
  cover VMs that others made, and CNS volumes outlive VMs.
- A plain power-on does nothing on a running VM whose CD was swapped. Force it
  off, then on.
- Agent ISOs carry no VMware Tools.
- Noted earlier, never run live: `vsphere_copy` uploads again on every call;
  `Resource.AssignVMToPool` is needed even on the root pool; a resource pool or
  datastore found by its leaf name takes the first match.
