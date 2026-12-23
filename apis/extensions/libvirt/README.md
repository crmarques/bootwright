# libvirt

`libvirt` teaches Bootwright virtual machines and networks on one KVM
hypervisor, for labs and for the controller itself.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`), with Networks for labs only (a trunk does not filter VLAN tags), and the feature `leftovers`. |
| Limits | Attached bridges must exist; they are never created (LIBVIRT-1). The controller must reach the address of a guest that it installs. All declared guests plus the reserve must fit in memory and disk (PROVIDERS-27). |
| Rights | `host`: network and root on the hypervisor Machine, to install packages and to manage domains, pools and networks (PROVIDERS-14, PROVIDERS-15, PROVIDERS-24). |
| On the controller | Nothing more. If the controller is the hypervisor, libvirt, QEMU and KVM, `qemu-img` and `swtpm` are installed on it (PROVIDERS-14). |
| From the operator | A hypervisor Machine: the controller or one with OS `install` (PROVIDERS-12). Existing bridges for attachments (LIBVIRT-1). |
| After an interruption | The next `destroy` finishes a removal that undefined a domain but left disks (LIBVIRT-7). Only the install's own media volume proves its inserted medium (LIBVIRT-4). |
| A removal leaves | Your own bridges (LIBVIRT-1), a pool that still holds a file (PROVIDERS-23), and the installed packages (LIBVIRT-11). `controller uninstall` is refused while guest disks remain (LIBVIRT-9). |

The rules are in `libvirt.md`.
