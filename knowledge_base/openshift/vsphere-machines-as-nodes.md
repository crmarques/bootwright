# The agent ISO does not boot or join on a vSphere machine

**For later.** The first version has no provider for vSphere.

- **Source:** read in the sources of assisted-service, the installer and `govc`; the
  last point is from earlier notes, and nothing was run
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/vsphere_hardware.py`

- Every host whose vendor is VMware needs `disk.EnableUUID=TRUE`, whatever the platform
  of the cluster is. Without it the host never becomes `known`:
  `VSphere disk.EnableUUID isn't enabled for this virtual machine`. Set it before the
  first start.
- The installer writes its EFI entry only when `/sys/firmware/efi` exists. On BIOS the
  boot order of the machine decides, and by default the CD-ROM comes before the disk.
- A MAC set by hand lies in `00:50:56:00:00:00` to `00:50:56:3f:ff:ff`.
- The login of vCenter is optional: all four fields or none. With one of them
  `topology.folder` is required (`must specify a folder for agent-based installs`).
- A given login stands with its password in the image. The cloud controller then owns
  the taint `node.cloudprovider.kubernetes.io/uninitialized`, so a wrong login stops the
  install.
- `loadBalancer` and `hosts` are ignored ([platforms](platforms-and-virtual-ips.md)).
- `govc vm.destroy` deletes attached disks. CNS volumes outlive the machines.
- A start does nothing on a running machine whose CD was changed. Turn it off first.
- `Resource.AssignVMToPool` is needed also on the root pool. A pool or datastore that is
  searched by its last name gives the first match.
