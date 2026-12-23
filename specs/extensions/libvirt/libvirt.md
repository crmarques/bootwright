# Libvirt

- **Extension:** `libvirt` (rules `LIBVIRT-n`, codes `libvirt.*`)
- **Implements:** `MachineProvider`, with `machines: created`,
  `mediaBy: file`, and the features `network` and `leftovers`
- **Owns:** Virtual machines, managed Networks and the media pool on one
  hypervisor Machine
- **Related:** `infra/providers.md`,
  `infra/machines.md`, `infra/networks.md`,
  `infra/controller.md`,
  interrupted installs (`infra/os-interrupted.md`)
- **Background:** `knowledge_base/machines/nftables-stdin-under-selinux.md`

## Model

The **hypervisor Machine** is the host of the provider: the Machine that
`config.machineRef` names. The **media pool** is the one storage pool of the
provider for virtual media. The `config` of a Network is
`Network.spec.config`.

A **trunk** is the `config.bridge` of a tagged managed Network. A **leg** is
the VLAN interface `<bridge>.<vlan>` on it. The tagged managed Networks of one
provider may share one trunk.

A trunk does not filter VLAN tags: a guest attached to it can reach every
tagged Network of that trunk, and a virtual machine can send any VLAN tag on
the bridge of a managed Network. Use managed Networks for labs only.

A libvirt Machine with `install` or `clusterInstalled` is installed through
the hypervisor with `virsh`, never through an emulated hardware controller.
Such an install proves the guest path only (PROVIDERS-11).

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the hypervisor packages | `dnf` on the hypervisor Machine | [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html) |
| Create networks, pools and domains | `virsh` with libvirt XML, `qemu-img create -f qcow2`, `swtpm` | [virsh](https://libvirt.org/manpages/virsh.html), [domain XML](https://libvirt.org/formatdomain.html), [network XML](https://libvirt.org/formatnetwork.html), [storage](https://libvirt.org/storage.html), [qemu-img](https://www.qemu.org/docs/master/tools/qemu-img.html) |
| Create a trunk and a leg | NetworkManager keyfile profiles, loaded and activated with `nmcli` | [NetworkManager keyfile](https://networkmanager.dev/docs/api/latest/nm-settings-keyfile.html), [nmcli](https://networkmanager.dev/docs/api/latest/nmcli.html) |
| Separate and route the legs of managed Networks | nftables (`nft`) | [nft manual](https://www.netfilter.org/projects/nftables/manpage.html) |
| Turn on forwarding, open the zone (LIBVIRT-13) | `sysctl -w`, `firewall-cmd --zone=trusted --change-interface` | [IP sysctl](https://docs.kernel.org/networking/ip-sysctl.html), [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |
| Start a network or a domain with its host (LIBVIRT-12) | `virsh net-autostart`, `virsh autostart` | [virsh](https://libvirt.org/manpages/virsh.html) |
| Copy an image into the media pool (MACHINES-70) | `virsh vol-create-as` and `vol-upload` | [virsh](https://libvirt.org/manpages/virsh.html), [libvirt storage](https://libvirt.org/storage.html) |
| Insert and eject media | `virsh change-media` | [virsh](https://libvirt.org/manpages/virsh.html) |
| `machine power start` | `virsh start` | [virsh](https://libvirt.org/manpages/virsh.html) |
| `machine power stop`, with `--hard` | `virsh shutdown`, `virsh destroy` | [virsh](https://libvirt.org/manpages/virsh.html) |
| `machine power restart`, with `--hard` | `virsh reboot`, `virsh reset` | [virsh](https://libvirt.org/manpages/virsh.html) |
| Hard stop of a removal (PROVIDERS-7) | `virsh destroy` | [virsh](https://libvirt.org/manpages/virsh.html) |
| Observe domains, networks and pools | `virsh dumpxml`, `domstate`, `list`, `net-dumpxml`, `pool-dumpxml` | [virsh](https://libvirt.org/manpages/virsh.html) |
| Remove a domain, network or pool | `virsh undefine --tpm`, `net-destroy`, `net-undefine`, `pool-destroy`, `pool-undefine` | [virsh](https://libvirt.org/manpages/virsh.html) |
| Delete guest disks and media files (LIBVIRT-7) | `virsh pool-refresh`, then `virsh vol-delete` | [virsh](https://libvirt.org/manpages/virsh.html), [libvirt storage](https://libvirt.org/storage.html) |
| Remove a trunk, a leg and their rules | `nmcli connection delete`, `nft delete table` | [nmcli](https://networkmanager.dev/docs/api/latest/nmcli.html), [nft manual](https://www.netfilter.org/projects/nftables/manpage.html) |

There is no hardware controller, so `machine bmc restart` is refused
(MACHINES-41).

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Network | The owner mark in the network's metadata, and the network UUID in the record. | Libvirt answers that no such network exists. No answer is `unknown`. |
| Media pool | The pool UUID in the record, and a marked directory. | Libvirt answers that no such pool exists. |
| Trunk and leg | The owner mark in the NetworkManager connection, and the connection UUID in the record. | NetworkManager answers that no connection has the recorded UUID. |
| Isolation and routing between legs | One nftables table per context, with the owner mark in the table and the table name in the record. | nftables answers that no such table exists. |
| Domain, its disks and its TPM state | The owner mark in the domain's metadata, and the domain UUID in the record. The disks and the TPM state are parts of the domain, at their recorded paths. | Libvirt answers that no such domain exists. A silent hypervisor is `unknown`, never `absent`. |

The libvirt daemon starts a domain, so a domain never belongs to the process
namespace of a call. Only the observation of the step shows whether it still
runs (`lifecycle/evidence.md`).

## Rules

### Declaration

- **PROVIDERS-12** If `config.machineRef` names a Machine that is neither the
  controller nor a Machine whose OS is `install`, `validate` MUST refuse the
  provider (`input.invalid`).
- **MACHINES-72** Every operation of a libvirt provider MUST work on its
  hypervisor Machine through the right `host`, whether that is the controller
  or not. For a medium it copies the file there over the same connection and
  compares its SHA-256 before it inserts it (MACHINES-70).
- **LIBVIRT-1** An attachment MUST name an existing bridge in `config.bridge`
  (`input.invalid`). Bootwright never creates that bridge.

For an install, the controller must reach the address of the guest: with a
hypervisor that is not the controller, attach the guest to a routed network or
a bridge.

A Machine NIC has no `macAddress` (MACHINES-10, PROVIDERS-25). A profile has at
most 7 data disks, and `root` is a reserved name.

### Hypervisor

- **PROVIDERS-14** Bootwright MUST install the hypervisor packages (libvirt,
  QEMU and KVM, `qemu-img`, `swtpm`) with `dnf` on the hypervisor Machine; on
  the controller it does so as `infra/controller.md` states
  for a package that a step needs. A package that the repositories cannot
  supply fails the step (`apply.step-failed`).
- **PROVIDERS-22** Bootwright MUST create one storage pool for virtual media
  per libvirt provider, with the owner mark.
- **PROVIDERS-26** While an operation creates a Machine of a libvirt provider,
  Bootwright MUST hold that provider.

### Capacity

- **PROVIDERS-27** If the memory or the disk of all declared guests of a
  libvirt provider, plus `config.capacityReserve`, exceeds what the hypervisor
  Machine has, Bootwright MUST block each of its Machines that the plan would
  create, with `libvirt.capacity-exceeded`.
- **PROVIDERS-28** If a fact of the capacity check cannot be read, Bootwright
  MUST block each Machine that the plan would create on that provider, with
  `safety.unknown-state`.
- **LIBVIRT-2** The capacity check MUST count each existing guest at its
  recorded size, not at that of a changed profile, and include an allocation
  whose outcome is still unknown.

### Virtual machines

- **PROVIDERS-24** Bootwright MUST create each libvirt Machine as one libvirt
  domain with qcow2 disks and one empty CD-ROM (MACHINES-69), and with a
  TPM 2.0 only when the profile declares `tpm`.
- **PROVIDERS-25** Bootwright MUST derive the MAC address of each NIC of a
  libvirt Machine from the context id, the Machine name and the NIC name.
- **MACHINES-69** Bootwright MUST create every domain with one empty SATA
  CD-ROM, and with the boot order disk first, CD-ROM second. A blank root disk
  then falls through to inserted media, and an installed root boots itself, so
  no boot runs through a one-time override. A domain without that CD-ROM
  differs from its request. That difference says nothing about its owner.
- **MACHINES-73** Bootwright MUST give the root disk of an `install` Machine a
  SCSI bus and a WWN derived from the context id and the Machine name, so that
  the installer proves it as OS-17 requires. The root of any other libvirt
  Machine is the virtio disk `vda`, the name that a cluster that boots its
  members uses to select the root disk.
- **PROVIDERS-59** Bootwright MUST give each data disk the serial `bw` and 18
  hex digits derived from the context id, the Machine name and the disk name.

  | Data disk | Device |
  | --- | --- |
  | With `config.media` | A SCSI disk whose rotation rate reports that media. On an `install` Machine the root takes `sda` (MACHINES-73), and these disks follow from `sdb` in profile order. |
  | Without `config.media` | A virtio disk. |

- **LIBVIRT-3** The domain request MUST record each data disk with its serial
  and target. The receipt of the domain is the provider's own declaration of
  those disks. A storage cluster proves the disks that it takes against it.

### Install media

- **MACHINES-70** To insert media, Bootwright MUST prove the owner mark, the
  UUID and the disks of the domain and that the domain is shut off, copy the
  image into the media pool under a name derived from the domain and the media
  identity, insert it with `virsh change-media --insert --config`, and read
  the persistent definition back. A running domain is refused
  (`safety.machine-on`).
- **MACHINES-71** To eject media, Bootwright MUST eject it with
  `virsh change-media --eject`, read the CD-ROM back empty, and then remove
  the file from the pool. Media other than the file that MACHINES-70 names is
  foreign: Bootwright refuses it and removes nothing (`apply.step-failed`).
- **LIBVIRT-4** `observe` MUST take the `id` of the inserted medium (OS-79)
  only from a volume of the media pool with a name of MACHINES-70. Any other
  medium gets the SHA-256 of its path, which is the `id` of no install.

### Declaration of a managed Network

A rule of this section refuses with `networks.invalid`.

- **NETWORKS-31** If `config.hostAddress` lies outside the `cidr` of its
  family, breaks NETWORKS-3, or is missing where the Network declares no
  `gateway`, `validate` MUST refuse the Network, unless
  `config.hostAddressing` is `none` (NETWORKS-36).
- **NETWORKS-32** If two managed Networks on one hypervisor Machine name the
  same `config.bridge` or a bridge of a provider, or have overlapping prefixes
  there, `validate` MUST refuse both.
- **NETWORKS-33** If a tagged managed Network declares `ipv6`, an `mtu` other
  than 1500, a `config.bridge` with a dot, a leg name longer than 15
  characters, or the `vlan` of another Network on its trunk, `validate` MUST
  refuse it.
- **NETWORKS-34** If `config.taggedNetworkRefs` names the Network itself or a
  Network without `vlan`, or `config.routedNetworkRefs` names anything but
  another tagged managed Network of the same provider, `validate` MUST refuse
  the Network.
- **NETWORKS-36** Where `config.hostAddressing` is `none`, the Network is
  carried to guests without an address, a route or a service of the
  hypervisor Machine. `validate` MUST refuse the Network unless it declares
  `vlan`, `config.forward: none`, no `config.hostAddress` and no
  `config.routedNetworkRefs`. A gateway of the Network describes an external
  router and never becomes a host address. A guest may still declare addresses
  in the Network.
- **LIBVIRT-5** For a Network with `config.hostAddressing: none`, `validate`
  MUST also refuse:
  - another managed Network that names it in `config.routedNetworkRefs`;
  - the hypervisor Machine of its provider, when that Machine declares an
    address in its `cidr`;
  - a managed service on that Machine whose `bindAddress` or endpoint address
    lies in its `cidr`.

### Realizing a managed Network

- **PROVIDERS-15** For each managed Network that names the provider,
  Bootwright MUST create on the hypervisor Machine one persistent libvirt
  network that carries the owner mark.
- **LIBVIRT-12** Each managed Network MUST start with its hypervisor Machine
  (`virsh net-autostart`). A domain that is turned on gets `virsh autostart`,
  and one that is turned off loses it (PROVIDERS-64).
- **PROVIDERS-16** Where a managed Network is tagged, Bootwright MUST create
  its `config.bridge` as a trunk without an address, with a leg
  `<bridge>.<vlan>`, with NetworkManager.
- **PROVIDERS-17** Bootwright MUST give the bridge of a managed Network, or the
  leg of a tagged one, the address `config.hostAddress` with the prefix length
  of the `cidr` of its family, unless `config.hostAddressing` is `none`
  (PROVIDERS-58).
- **PROVIDERS-18** Where a managed Network declares both families, Bootwright
  MUST realize on the hypervisor Machine only the family of
  `config.hostAddress`.
- **PROVIDERS-19** Bootwright MUST drop traffic between two managed Networks on
  the hypervisor Machine unless one of them names the other in
  `config.routedNetworkRefs`.
- **PROVIDERS-20** Bootwright MUST make the isolation of PROVIDERS-19 start at
  boot of the hypervisor Machine before the legs and the libvirt networks.
- **LIBVIRT-13** Where a managed Network forwards or names another in
  `config.routedNetworkRefs`, Bootwright MUST turn on IP forwarding on the
  hypervisor Machine (`net.ipv4.ip_forward`) and put the bridges and legs of
  the managed Networks into the firewalld zone `trusted`. It records the value
  that it found, shows both in the plan, and takes both back with the last
  such Network.
- **PROVIDERS-56** Where the hypervisor Machine already carried a route through
  a gateway that covers the `cidr` of a managed Network, Bootwright MUST keep
  that route and report it as a `libvirt.network-shadowed` note of the step.
  The network's connected route wins by longest prefix, so only the hosts of
  that prefix stop being reached through the broader route.
- **PROVIDERS-58** Where `config.hostAddressing` is `none`, Bootwright MUST:
  - create the leg with IPv4 and IPv6 disabled and no address;
  - drop the traffic that the hypervisor Machine would receive from it, and
    reject forwarding to or from it;
  - treat the step as unobserved while the leg holds a live address or route,
    or the read does not answer.
- **LIBVIRT-6** PROVIDERS-21, PROVIDERS-29 and PROVIDERS-30 MUST cover an owned
  trunk like the libvirt network itself: no restart and no removal while a
  domain is attached to either.

### Removal

- **MACHINES-75** When `destroy` removes a domain, Bootwright MUST, before it
  undefines the domain, prove that no other domain reads a file of the media
  pool whose name MACHINES-70 derives from this domain. A file that another
  domain reads blocks the removal before any effect and stays. After the
  domain and its disks are gone, Bootwright MUST delete each such file,
  inserted or left behind by an install that did not eject it, and read the
  pool back without them. A registration that still exists blocks the removal
  (OS-54).
- **LIBVIRT-7** When an interrupted removal undefined the domain but left its
  disks or such a file, the next `destroy` MUST read them under the domain's
  frozen name, UUID and this context's pool, and plan the removal again for
  the record that proves the domain. It finishes with the same refusals: no
  other domain reads a file, no file is a link, the pool is this context's. It
  MUST NOT retire the record while one of them remains.
- **PROVIDERS-23** Bootwright MUST remove the media pool only when it holds no
  file.
- **LIBVIRT-11** A removal MUST leave the hypervisor packages installed.
- **PROVIDERS-31** When Bootwright removes a libvirt provider, it MUST remove
  the domains first, then the isolation, the legs, the trunks and the
  networks, and last the pool.

### What stays on a controller host

- **LIBVIRT-8** The operation `leftovers` MUST list the libvirt domains,
  networks and pools on `qemu:///system` that are named `bootwright-*`, or
  whose inactive XML carries the namespace
  `https://bootwright.io/substrate/v1`, and each pool whose target is the
  image prefix or beneath it. A missing `virsh` counts as no libvirt only when
  no socket exists under `/run/libvirt`.
- **LIBVIRT-9** The **image prefix** `/var/lib/libvirt/images/bootwright` holds
  the guest disks of a libvirt provider on the controller. An entry under it
  is a guest disk that no removal took back and may hold data: `leftovers`
  MUST list each entry, so that the uninstall refuses and names it
  (CONTROLLER-43).
- **LIBVIRT-10** `leftovers` MUST list the image prefix as an empty folder when
  nothing is in it, so that `controller uninstall` removes it after the proof of
  CONTROLLER-29.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `libvirt.capacity-exceeded` | blocked | PROVIDERS-27 | Declare fewer or smaller guests, lower `config.capacityReserve`, or use a larger hypervisor Machine. |
| `libvirt.network-shadowed` | note | PROVIDERS-56: a route the hypervisor Machine carried covers the `cidr` of a managed Network. | Nothing, if the hosts of that prefix need not be reached through the broader route. Otherwise give the managed Network another `cidr`. |

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| Each guest: its domain, disks and TPM state | `virsh start`, `shutdown`, `destroy`. One that is on starts with its host (LIBVIRT-12); `virsh autostart --disable` ends that. | Nothing to renew | `dnf upgrade` of QEMU and libvirt. A guest uses it after a restart. | `virsh dumpxml` and copies of its disks and TPM state; `virsh define` |
| Each managed network | `virsh net-start`, `net-destroy`, `net-autostart` | Nothing to renew | Nothing to upgrade | `virsh net-dumpxml` before; `virsh net-define` |
| Each trunk and leg | `nmcli connection up` and `down` | Nothing to renew | Nothing to upgrade | A copy of its keyfile, then `nmcli connection load` |
| The isolation table | Loads at boot (PROVIDERS-20); `nft delete table` removes it | Nothing to renew | Nothing to upgrade | `nft list table` before; `nft -f` |

## Kinds

- `MachineProvider`, `Network`
- `MachineProvider/implementation.yaml`: the implementation, with the `config`
  of both kinds
