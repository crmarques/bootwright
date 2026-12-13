# Managed networks on a lab hypervisor

The [blueprint](input-files) declares one stopped guest, one management
bridge and two VLANs on a shared trunk. The guest has two NICs. Configure
VLANs 31 and 32 inside the guest when installing its OS. Either VLAN can
reach the other through the hypervisor because the data network names
the replica network in `routedNetworkRefs`. No network requests NAT.

Use this example only in a disposable lab. A guest on the trunk can
send traffic on **both VLANs**. The host firewall controls routed traffic
between networks. It does not limit the tags a guest can send.

## Offline check

```sh
bin/bootwright validate --from-dir examples/libvirt-lab/input-files --effective
```

A scoped plan for `Machine/guest` resolves the controller, provider,
three managed networks and guest in that order. The
[plan test](../../internal/plan/plan_test.go) checks these dependencies.
The [network tests](../../internal/providers/libvirt_network_test.go)
check the interfaces, NetworkManager connection IDs and routing inputs.

## Before a live rehearsal

Use an isolated controller with KVM, accessible package repositories,
NetworkManager, firewalld, `gdbus` and nftables. The boot unit waits for
the firewalld bus name and checks `firewall-cmd --state` before virtual
network startup. Replace the documentation addresses and verify that the chosen routes and bridge names are free.
Review the host settings before applying. Enabling forwarding and
joining the trusted firewall zone affect the hypervisor.

Each network has a separate libvirt definition. The provider owns the
shared trunk, VLAN interfaces and routing unit. Removing one network
definition leaves these shared host settings in place until provider
retirement. Changes to the set of managed networks currently require
a fresh provider. A reboot and live tests of isolation and retirement
remain open.
