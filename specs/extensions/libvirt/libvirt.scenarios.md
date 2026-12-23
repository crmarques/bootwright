# Libvirt: scenarios

Rules: [Libvirt](libvirt.md).

### MACHINES-S26 A system is installed on a libvirt guest

Proves: MACHINES-69, MACHINES-70, MACHINES-71, MACHINES-73, MACHINES-74.

- Given an `install` Machine of a libvirt provider on the controller
- When the operator runs `bootwright apply`
- Then the allocation step creates the domain off, with its root disk on
  SCSI with a derived WWN and one empty CD-ROM
- And the install step copies the install image into the media pool,
  inserts it with `virsh change-media` while the domain is off and starts
  the domain
- And after the installer powers the guest off, Bootwright ejects the
  media, removes the file from the pool and boots the installed disk

### MACHINES-S27 A guest on another hypervisor is installed

Proves: MACHINES-70, MACHINES-72, PROVIDERS-12.

- Given a libvirt provider whose hypervisor Machine is `kvm-01`, an `install`
  Machine, and a guest on it with a bridge that the controller can reach
- When the operator runs `bootwright apply`
- Then `kvm-01` is installed first, and Bootwright creates the guest there,
  copies the install medium into the media pool of `kvm-01`, compares it and
  boots the guest from it
- And nothing of the guest is on the controller when the install is `done`

### MACHINES-S28 An installed libvirt guest is destroyed

Proves: MACHINES-68, MACHINES-75, LIBVIRT-7, LIBVIRT-11, OS-50, PROVIDERS-7.

- Given `guest-01`, an `install` Machine of a libvirt provider on the
  controller, installed and registered by Bootwright, and running
- When the operator runs `bootwright destroy --kind Machine --name guest-01`
  and gives the acceptance id
- Then the plan shows one step for `Machine/guest-01` that names the domain
  UUID as a `data-loss` effect
- And Bootwright gives back the recorded registration, stops the domain and
  undefines it, then deletes its disks and the install image the pool still
  holds for it
- And it retires the install record and the allocation together once the
  hypervisor reads the domain back absent
- And the hypervisor packages stay installed
- And a domain whose owner mark names another apply or context blocks the
  step with `safety.identity-mismatch` and stays
- And when the run is interrupted after the domain is undefined, the next
  `destroy` plans the same step again, deletes the disks and the install
  image it left, and only then retires both records

### NETWORKS-S11 A tagged Network without a host address

Proves: NETWORKS-31, NETWORKS-36, LIBVIRT-5.

- Given a tagged managed Network `staging` with `config.hostAddressing: none`
  and `config.forward: none`
- When a guest declares an address inside its `cidr`
- Then validation accepts the guest
- And it refuses `hostAddressing: none` on an untagged Network, with a
  `hostAddress`, with `forward: nat`, or named by a `routedNetworkRefs`
- And it refuses an address of the hypervisor Machine in the `cidr`

### PROVIDERS-S4 A libvirt provider that does not fit

Proves: PROVIDERS-27, PROVIDERS-28.

- Given declared guests that need more memory than the hypervisor Machine has
- When the operator runs `bootwright apply`
- Then Bootwright blocks the Machines that it would create with
  `libvirt.capacity-exceeded`
- And when the memory of the hypervisor Machine cannot be read, it blocks them
  with `safety.unknown-state`

### LIBVIRT-S1 Uninstall with a guest left behind

Proves: LIBVIRT-8, LIBVIRT-9, LIBVIRT-10, CONTROLLER-43.

- Given no context exists, but the libvirt domain `bootwright-lab-node-1` and a
  disk under the image prefix remain after a `forget`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `controller.uninstall-blocked`, names each of
  them and changes nothing
- And after the operator removes them the same command removes the image prefix
  and reads back that it is gone
