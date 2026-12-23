# vsphere

`vsphere` teaches Bootwright virtual machines in one or more vCenters.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`), with the feature `clone`. |
| Limits | Portgroups must exist and carry untagged Networks (VSPHERE-3). A template needs exactly one root disk and no snapshot (PROVIDERS-33). A clone is set up with cloud-init, not guest customization (VSPHERE-9). A disk that Bootwright did not record blocks removal (PROVIDERS-35). |
| Rights | `network`: it talks to the vCenter API (VSPHERE-1). |
| On the controller | Nothing more. The extension pins its pyVmomi SDK (VSPHERE-1). |
| From the operator | A vCenter login (VSPHERE-6). Existing datacenter, compute cluster, resource pool, datastore, folder and portgroup, and a template for clones (VSPHERE-7). |
| After an interruption | A running vCenter task blocks the Machine and is not cancelled (PROVIDERS-34). Creation intent is recorded before the task starts. |
| A removal leaves | The template, datastore, folder and portgroup. Of the files, only the media that Bootwright uploaded is removed (PROVIDERS-36). |

The rules are in `vsphere.md`.
