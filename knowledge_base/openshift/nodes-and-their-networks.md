# A node does not get the network or the root disk that it was given

- **Rules:** OPENSHIFT-63, OPENSHIFT-71, OPENSHIFT-86, SAFETY-89
- **Source:** read in the sources of the installer and assisted-service; "seen" was seen
  on physical nodes
- **Code on main-v3:** `internal/providers/install_agent.go`

## Network

- The examples of the vendor have static addresses with `dns-resolver` and `routes`, a
  `bond` with a `vlan` on top (`bond0.300`) and a bond over SR-IOV functions. A
  `linux-bridge` is in none of them.
- The live image cuts names of VLAN interfaces to 15 characters.
- `configure-ovs` builds `br-ex` from the interface with the default route, at each
  start. So there is exactly one default route.
- While a bond runs, each member shows the MAC of the bond. The installer compares the
  permanent one (Redfish: `PermanentMACAddress`).
- The address of the first control plane member (`rendezvousIP`) must be static.

## Root disk

- `serialNumber` is compared exactly. `minSizeGigabytes` is only a lower limit, and
  `deviceName` changes on physical hosts.
- **A logical disk of a RAID controller** can have another serial in Linux than in the
  hardware controller. Use its WWN alone (seen).
- Two disks with one serial: the installer takes the first that it finds.
- **The installer also formats other disks that can start a system** (seen, and read in
  the source). So a physical member counts as lost with all its disks. Pull out a disk
  that must stay.

## A node restarts again and again

`oc debug node/<node> -- chroot /host systemctl reboot` restarts the node before the
container of the debug pod ends. The kubelet then starts this container again, and it
restarts the node again. Seen: twelve starts in 43 minutes, until the pod was
`ContainerStatusUnknown`. `journalctl --list-boots` shows it.

Use `oc debug node/<node> -- chroot /host shutdown -r +1`: the pod ends before the
restart. After such a loop, delete the pod.
