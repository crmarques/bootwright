# secondary-networks 0.1.1

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

This add-on gives an OpenShift cluster secondary networks of the topology
`Localnet`. Pods and virtual machines in the selected namespaces attach to
them. A virtual machine on such a network is on the physical network of the
node, without OVN routing.

```
addon.yaml            the one file that Bootwright interprets
k8s/networks/         a Helm chart: the node network policies and the networks
```

It replaces the field `spec.networking.secondaryNetworks` of an OpenShift
cluster. It has no playbook.

## What it installs

For each bridge that the networks name, one `NodeNetworkConfigurationPolicy`
named `secondary-networks-<bridge>`. It applies to every node of the cluster.

- It always maps each network on that bridge to the bridge
  (`ovn.bridge-mappings`, localnet name = network name).
- When `bridgeMapping.interface` is set, it creates the OVS bridge with that
  interface as its port: no STP, multicast snooping on, extra patch ports
  allowed.
- When `bridgeMapping.hostAddresses` is `bridge`, it also moves the node's own
  addresses from the interface to an internal interface of the bridge, with
  the MAC address of the interface. NMState reads the addresses on each node
  (`capture`), so the binding gives no address. The interface then has no
  address.
- A network on `br-ex` gets only the bridge mapping. OVN-Kubernetes already
  builds `br-ex` on the install interface.

For each network, one `ClusterUserDefinedNetwork` with the network's name:
topology `Localnet`, role `Secondary`, `physicalNetworkName` = the network's
name, IPAM `Disabled`, the MTU if given, and the namespace selector.

## Inputs

| Name | Group | Type | Required | Where | Meaning |
| --- | --- | --- | --- | --- | --- |
| `networks` | values | list | yes | goes to Git | The secondary networks of the cluster. |

Each item of `networks`:

- `name`: a DNS label. The name of the network, of its localnet and of its
  bridge mapping.
- `topology`: `Localnet`.
- `bridgeMapping.bridge`: the OVS bridge, for example `br-ex` or
  `br-ceph-public`.
- `bridgeMapping.interface` (optional): the node interface that becomes the
  port of the bridge. Not allowed with `br-ex`.
- `bridgeMapping.hostAddresses` (optional, needs `interface`): `bridge`
  moves the addresses of the interface to the bridge.
- `mtu` (optional): the MTU of the network.
- `ipam.mode` (optional): `Disabled`. This is also the value when absent.
- `namespaceSelector`: a Kubernetes label selector. The namespaces that may
  use the network.

## What it delivers

The capability `secondaryNetworks`. No outputs.

The templates give every policy and every network the label
`app.kubernetes.io/part-of: secondary-networks`, and the checks select them
by it. The step is done when the engine applied the folder, every policy is
`Available` and every network is `NetworkCreated`. It fails when, for five
minutes, a policy stays `Degraded`, a policy selects no node (`Ignored`,
reason `NoMatchingNode`), or a network cannot be created (`NetworkCreated`
false, reason `SyncError`). To see them: `oc get nncp` and
`oc get clusteruserdefinednetworks`.

## What a removal leaves behind

A removal deletes the Application, and the engine deletes the policies and
the networks.

- Deleting a node network policy does not change the nodes. The OVS
  bridges, the bridge mappings and the moved addresses stay. To take them
  back, apply a policy that sets them `absent`, and gives the interface its
  addresses again.
- OVN-Kubernetes does not delete a network while a pod or a virtual machine
  uses it.

## Limits

- Only the topology `Localnet`. No `Layer2` or `Layer3`, no primary role.
- No IPAM: no subnets, no excluded subnets, no IP lifecycle. Pods and virtual
  machines on a network set their own addresses.
- No VLAN access mode on the network. Give a VLAN interface, for example
  `bond0.200`, as `bridgeMapping.interface`.
- One interface per bridge on all nodes. There is no per-node interface.
  When two networks share a bridge, the first network in the list gives the
  interface and `hostAddresses`.
- The policies apply to every node, also to nodes added later.
- `hostAddresses: bridge` moves the addresses, not the routes. A route
  through the interface is lost. Use it only on an interface without routes.
- Never change the policy of a bridge that has `hostAddresses: bridge`, and
  never add a network to such a bridge, after the policy has been applied. The
  policy reads the addresses from the interface (`capture`). If NMState reads
  them again after a change, the interface is already empty and the bridge
  gets no address. Change that bridge only by a new cluster or by a policy
  that a person writes with the addresses spelled out.
- No IP forwarding settings.
- The engine's `prune` is off by default. Then a network taken out of the
  list keeps its `ClusterUserDefinedNetwork`, and the bridge mapping stays on
  the nodes.
- The package does not check that an interface exists on the nodes. A
  missing interface makes the policy `Degraded`, and NMState rolls back
  that node.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- NodeNetworkConfigurationPolicy `spec.capture` (nmpolicy) in the NMState
  operator of OpenShift 4.22 accepts the expression
  `interfaces.name=="bond0.200"`. It substitutes whole maps (`"{{
  capture.port.interfaces.0.ipv4 }}"`, `ipv6`) into `desiredState`.
- The nmpolicy substitution of a scalar integer (`mtu: "{{
  capture.port.interfaces.0.mtu }}"`) gives an integer to nmstate. If it does
  not, remove the `mtu` line from the template of the interface; the interface
  then does not copy the MTU of the port.
- NMState accepts the restated port (`bond0.200`, ipv4 and ipv6 disabled)
  without `type`. If it does not, add the type of the port to the template:
  the captured value `capture.port.interfaces.0.type`, or a `type` field in
  `bridgeMapping`.
- The captured `ipv4` and `ipv6` maps of a static port hold `dhcp: false` and,
  for IPv6, `autoconf: false`.
- A NodeNetworkConfigurationPolicy without `nodeSelector` applies to every
  node, control plane included.
- The CRD `clusteruserdefinednetworks.k8s.ovn.org` exists and is Established
  on OpenShift 4.22 without extra setup. `ClusterUserDefinedNetwork`
  `spec.network.localnet` takes `role`, `physicalNetworkName`, `ipam.mode` and
  `mtu` as the templates render them.
- OVN-Kubernetes keeps a ClusterUserDefinedNetwork (finalizer) while a pod or
  a virtual machine uses it.
- Deleting a NodeNetworkConfigurationPolicy leaves the state of the node as it
  is (no revert).
- After a change of a policy (a new generation), NMState does not read the
  `capture` again from a port that is already empty. If it does, a bridge with
  `hostAddresses: bridge` loses its addresses. The Limits section names this
  risk.
- The policy condition `Ignored` with the reason `NoMatchingNode`, and the
  network condition `NetworkCreated` false with the reason `SyncError`, are
  the conditions that the current product reports.
