# vSphere

- **Extension:** `vsphere` (rules `VSPHERE-n`)
- **Implements:** `MachineProvider`, with `machines: created`,
  `mediaBy: file`, and the feature `clone`
- **Owns:** Virtual machines in one or more vCenters: placement, creation,
  template clones and uploaded media
- **Related:** `infra/providers.md`,
  `infra/machines.md`, `infra/os.md`,
  `infra/downloads.md`

## Model

The host of the provider is each vCenter of `config.vcenters[]`. A
**placement** (`config.placements[]`) names one vCenter and the existing
datacenter, compute cluster, resource pool, datastore and folder there, each
by its absolute inventory path. A machine profile selects a placement
with `config.placementRef`.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Create a virtual machine | `CreateVM_Task` of the vCenter API through the pyVmomi SDK (VSPHERE-1). Before it starts a task, Bootwright verifies the vCenter instance UUID and records the creation intent. | [Folder](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.Folder.html), [pyVmomi](https://github.com/vmware/pyvmomi) |
| Upload installation media | `PUT` on the datastore `/folder/` path of vCenter, `MakeDirectory`, `MoveDatastoreFile_Task` | [HTTP access to datastores](https://vdc-download.vmware.com/vmwb-repository/dcr-public/dcde9f41-d477-4b57-8252-d7df7ffaa189/69d96707-3de4-4901-b5ad-30fdb6397d9a/doc/PG_Appx_Http_Access.22.3.html), [FileManager](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.FileManager.html) |
| Install by a template clone | `CloneVM_Task`, a full clone of the template; cloud-init with `guestinfo.metadata` and `guestinfo.userdata` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html), [cloud-init VMware datasource](https://docs.cloud-init.io/en/latest/reference/datasources/vmware.html) |
| Insert and eject media | `ReconfigVM_Task` on a CD-ROM device with a datastore file; eject disconnects the CD-ROM | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| `machine power start` | `PowerOnVM` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| `machine power stop`, with `--hard` | `ShutdownGuest`, `PowerOffVM` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| `machine power restart`, with `--hard` | `RebootGuest`, `ResetVM` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| Hard stop of a removal (PROVIDERS-7) | `PowerOffVM` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| Observe machines | `FindByInventoryPath`, property reads, tasks and events | [SearchIndex](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.SearchIndex.html), [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| Remove a virtual machine | `ReconfigVM_Task` destroys the recorded disks, then `UnregisterVM` | [VirtualMachine](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.VirtualMachine.html) |
| Remove the uploaded medium (PROVIDERS-36) | `DeleteDatastoreFile_Task` | [FileManager](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.FileManager.html) |

There is no hardware controller, so `machine bmc restart` is refused
(MACHINES-41).

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Virtual machine | The owner mark in the machine's configuration, written in the task that creates or clones it. The recorded vCenter instance UUID, machine instance UUID and disk set. | The vCenter answers that no such machine exists. An unread inventory is `unknown`. |
| Installation media file | Its path under `isoStaging.folder` of the placement, recorded at upload, with the owner mark and the SHA-256 of the medium (PROVIDERS-63) in its name. | The vCenter answers that no such file exists. An unread datastore is `unknown`. |
| Template, datastore, folder, portgroup | None: Bootwright never owns them. | Not asked. |

The plan names a virtual machine to be removed by its machine instance UUID
(PROVIDERS-9).

## Rules

### Client tools

- **VSPHERE-1** The implementation MUST use pyVmomi, the vendor's SDK, at the
  one version that this extension pins with its hashes.

### Declaration and access

- **VSPHERE-3** An attachment MUST name an existing portgroup in
  `config.portgroup` and an untagged Network (`input.invalid`).
- **VSPHERE-4** Bootwright MUST resolve each placement by its `vCenterRef`
  within its provider. It refuses duplicate names or servers, and a selection
  that is unresolved or ambiguous (`input.invalid`).
- **VSPHERE-5** The host identity of PROVIDERS-54 and PROVIDERS-55 MUST be the
  vCenter instance UUID, recorded for each vCenter. A changed server address or
  login that leads to a different instance blocks with
  `safety.identity-mismatch`.
- **VSPHERE-6** `config.vcenters[].credentialsRef` MUST be an access login
  (SECRETS-71). A new version stored after a change at the vCenter follows
  APPLY-26.

`hardware.nics[].macAddress` of a Machine is optional: the vCenter assigns one
when it is omitted. A profile has at most 59 data disks, `root` is a reserved
name, and a data disk has no `config.media`. A profile with `tpm` needs a key
provider in the vCenter.

### Creation

- **PROVIDERS-32** Bootwright MUST create each Machine in the folder of its
  placement. A `MachineOS` that selects a `template` requires a full clone of
  that template (VSPHERE-7). Every other request creates an empty virtual
  machine.
- **PROVIDERS-33** If the template of a clone has a snapshot, or has not
  exactly one root disk, Bootwright MUST block the Machine with
  `providers.host-not-ready`.
- **PROVIDERS-34** While a vCenter task runs on a virtual machine or on its
  folder, Bootwright MUST block the Machine with `providers.host-not-ready`
  and MUST NOT cancel the task.

### Template clone

- **VSPHERE-7** `template.name` of a `MachineOS` is an absolute inventory
  path. Bootwright MUST resolve it in the vCenter of the Machine's placement
  and install the Machine as a full clone (OS-19). A clone needs no medium and
  no artifact server.
- **VSPHERE-8** The preview MUST pin the vCenter, the template object, its
  instance UUID and the backing revision of its root disk. Bootwright checks
  them again right before the clone, and blocks when one changed (OS-57). It
  passes only the disk and instance receipts of the owned clone to the first
  boot.
- **VSPHERE-9** A clone MUST get its generated host keys, the lifecycle login,
  the network and the owner mark (OS-20) as cloud-init guestinfo. vSphere guest
  customization MUST NOT be used.
- **VSPHERE-10** Bootwright MUST create a virtual machine that a cluster
  installs with `disk.EnableUUID` on, and record the UUID of each virtual
  disk. The guest then shows it as the WWN of the disk.

### Removal

- **PROVIDERS-35** If a virtual machine to be removed has a disk that
  Bootwright did not record, Bootwright MUST block the removal with
  `safety.identity-mismatch` and MUST NOT remove that disk.
- **PROVIDERS-36** When the install that used it is done, or when `destroy`
  removes the Machine, Bootwright MUST remove the media file that it uploaded
  for the Machine and MUST NOT remove another file of the folder.

An installed virtual machine, made from a medium or by a clone, is removed as
MACHINES-68 states.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| Each virtual machine | `PowerOnVM`, `ShutdownGuest`, `PowerOffVM`, or the vSphere Client. After a host failure, vSphere HA of the compute cluster starts it again; its administrator turns HA on (PRODUCT-21). | Nothing to renew | VMware Tools and the hardware version, through vCenter | vCenter snapshots (`CreateSnapshot_Task`), or the site's backup |

## Kinds

- `MachineProvider`
- `MachineProvider/implementation.yaml`: the implementation, with its `config`
  schemas
