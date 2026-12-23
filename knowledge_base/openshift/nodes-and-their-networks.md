# A node does not get the network or the root disk that it was given

- **Rules:** OPENSHIFT-63, OPENSHIFT-86, OPENSHIFT-87, OPENSHIFT-129
- **Source:** read in the installer and assisted-service sources; the reboot
  loop was seen in one run
- **Code on main:** `internal/providers/install_agent.go`

## Network configuration

- `openshift-install` runs `nmstatectl gc` of the controller host, once per
  host. So the NMState schema that it accepts is the one of that host, and a
  missing `nmstatectl` stops the image build (`install nmstate package`). The
  vendor's procedure installs it first. Without `networkConfig` it is not run.
  `gc` writes no `ovn` or `ovs-db` state.
- The documented `networkConfig` examples show static addresses with
  `dns-resolver` and `routes`, a `bond` with a `vlan` on top (`bond0.300`) and
  a bond over SR-IOV functions. No example has `ovs-bridge`, `ovs-interface` or
  `linux-bridge`, so such an entry is not proven to work.
- The live image renames logical interface names to kernel names and cuts VLAN
  interface names to 15 characters.
- Hosts with static networking install with `--copy-network`.
- `configure-ovs` builds `br-ex` from the interface of the default route, on
  every boot.
- A bond member reports the MAC of the bond while the bond runs. Identify
  members by their permanent MAC (Redfish `PermanentMACAddress`).

## Root disk

- The agent can bind a host by its MACs and `rootDeviceHints`. It has no hook
  right before it erases the disk.
- `serialNumber` is an exact match. `minSizeGigabytes` is only a lower bound.
  No predicate asks for an exact size in bytes. To prove the exact size, read
  the whole hardware inventory before the boot, then give the agent the exact
  serial or WWN.
- With two drives of the same serial the agent chooses by discovery order.
- Leftover TPM keys of an earlier system can leave an encrypted install stuck.
  Clear the TPM in firmware before a new install. A Redfish read of
  `TrustedModules[]` of the system (`InterfaceType` `TPM2_0`, `Status.State`
  `Enabled`) can show that keys exist, never that none do.

## A node reboots again and again after a debug-pod reboot

`oc debug node/<node> -- chroot /host systemctl reboot` reboots the node before
the container of the debug pod exits. So the kubelet never records its end.
After the reboot the kubelet finds the pod still bound to the node with no
terminated container, starts it again, and the node reboots again.

In one run a node booted twelve times in 43 minutes. It stopped only when the
pod reached `ContainerStatusUnknown`. A wait on the node's `bootID` looks hung
through the loop. `journalctl --list-boots` on the node shows it.

Use `oc debug node/<node> -- chroot /host shutdown -r +1`. The command returns
at once, the pod completes and the node reboots one minute later. After a loop,
delete the leftover debug pod. This holds for any runbook or playbook that
reboots a node through `oc debug`.
