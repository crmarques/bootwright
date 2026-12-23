# A node's network or root disk is not what the agent installer was given

How a node's network configuration and root-disk selection travel from the agent
configuration to the live image and the installed host. The rules are
[OPENSHIFT-S25](../../specs/base/openshift.md#openshift-s25-a-node-network-the-installer-cannot-carry)
and [the install inputs](../../specs/base/openshift.md#install-inputs-and-secrets);
the hosts are built in [`install_agent.go`](../../internal/providers/install_agent.go).
Facts were read in installer and assisted-service sources.

## Network configuration

- `openshift-install` runs the controller host's `nmstatectl gc` once per host, so
  the NMState schema it accepts is the controller host's nmstate, and a missing
  `nmstatectl` stops the image build. `gc` writes no `ovn` or `ovs-db` state.
- The documented `networkConfig` examples show static addresses with
  `dns-resolver` and `routes`, a `bond` with a `vlan` on top (named like `bond0.300`)
  and a bond over SR-IOV functions. No example shows `ovs-bridge`, `ovs-interface` or
  `linux-bridge`, so an `ovs-bridge` entry in `networkConfig` is unproven.
- The live image renames logical interface names to kernel names and trims VLAN
  interface names to 15 characters. Hosts with static networking install with
  `--copy-network`. `configure-ovs` builds `br-ex` from the default-route interface on
  every boot.
- A bond member reports the bond's MAC while the bond runs, so identify members by
  their permanent MAC (Redfish `PermanentMACAddress`).

## Root disk

- The agent can bind a host by MAC addresses and `rootDeviceHints`, but it has no hook
  immediately before disk erasure. `serialNumber` is an exact match, `minSizeGigabytes`
  only a lower bound, and there is no exact-byte capacity predicate. The controller
  therefore proves exact capacity from the whole Storage inventory before boot and
  hands the agent the exact serial or WWN. A second drive with the same serial refuses,
  because the agent would otherwise choose by discovery order
  (`machines.disk-ambiguous`).
- Leftover TPM keys from a previous system can leave an encrypted deployment stuck, so
  clearing the TPM in firmware precedes a re-install. A Redfish read of the system's
  `TrustedModules[]` (`InterfaceType` `TPM2_0`, `Status.State` `Enabled`) can show that
  keys exist, never that none do.
