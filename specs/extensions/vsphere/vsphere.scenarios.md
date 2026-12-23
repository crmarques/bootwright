# vSphere: scenarios

Rules: [vSphere](vsphere.md).

### VSPHERE-S1 A vCenter changes address

Proves: VSPHERE-4, VSPHERE-5.

- Given a placement that references a named vCenter
- When its server address changes
- Then the placement still resolves by name, and a different instance UUID
  blocks access

### VSPHERE-S2 Full clone with no installer

Proves: VSPHERE-7, VSPHERE-8, VSPHERE-9, OS-19, OS-20, OS-45.

- Given a vSphere Machine whose `MachineOS` selects a template and requires an
  encrypted root disk
- When the operator runs `bootwright apply` without media or an artifact server
- Then the virtual machine is cloned only from the pinned template
- And a missing LUKS2 binding prevents completion
- And after the first start no guestinfo of the machine holds a host key

### VSPHERE-S3 An installed vSphere guest is destroyed

Proves: MACHINES-68, OS-50, PROVIDERS-7.

- Given a vSphere Machine installed and registered by Bootwright, by media or
  by full clone, and running
- When the operator destroys it and gives the acceptance id
- Then the plan shows one step that names the machine instance UUID as a
  `data-loss` effect
- And Bootwright gives back the recorded registration, stops the machine hard
  and deletes it with its recorded disks
- And it retires the install record and the allocation together once vCenter
  reports the machine absent

### PROVIDERS-S6 A vSphere machine with an extra disk

Proves: PROVIDERS-35.

- Given a vSphere virtual machine with a disk that Bootwright did not record
- When the operator destroys its Machine
- Then Bootwright blocks the removal with `safety.identity-mismatch` and
  removes no disk

### VSPHERE-S4 A cluster member with two disks

Proves: VSPHERE-10.

- Given a `clusterInstalled` vSphere Machine whose profile declares a data
  disk
- When Bootwright creates it and builds the boot medium of the cluster
- Then the root-device hint is the WWN of the recorded root disk
- And two disks that show the same WWN block before the medium is built
