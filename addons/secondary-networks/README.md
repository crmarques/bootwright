# secondary-networks

Publish Localnet secondary networks through OVN-Kubernetes.

Use one networkRef per physical segment and a positive namespaceSelector.
The physicalNetworkName must match an existing OVN mapping. Use an explicit
same-target dependency on node-networks when Bootwright provides it.
For a tagged uplink choose Access. For a pre-tagged VLAN interface use Untagged.
Guest interfaces require Disabled IPAM. For pods with Enabled IPAM reserve
a dedicated subnet per cluster and exclude other DHCP and static allocations.

## Limits

Restrict namespace labels to platform administrators. Never target default
or system projects. Confirm actual NAD membership, node mapping, MTU and
reachability. Before withdrawal drain consumers and verify generated NAD
removal. OVN owns those NADs. Rehearse live migration and reboot before use.
