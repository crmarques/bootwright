# secondary-networks

Offers networks outside of the cluster to selected namespaces, through OVN-Kubernetes
(`ClusterUserDefinedNetwork` with the topology `Localnet`). A virtual machine or pod
there is a direct member of the outside network. It delivers `secondaryNetworks`.

| Step | Does |
| --- | --- |
| `networks` | One `ClusterUserDefinedNetwork` per entry of `networks` |
| `created` | The program `check-networks.py`: each network is `NetworkCreated`, and each namespace with its labels has the `NetworkAttachmentDefinition` (CLUSTER-ADDONS-23). It changes nothing. |

It changes nothing on a node: no interface, no bond, no bridge.

## What must exist before

- A bridge mapping with the name `physicalNetworkName` on each node, from
  `node-networks`. Name that binding in `dependsOn`. The cluster does not report a
  missing one: machines then start and have no network.
- Labels for the namespaces. Everybody who may label a namespace can give it the
  network, so only administrators should.

## Addresses

| Who uses the network | Fields of the entry |
| --- | --- |
| Virtual machines | Neither `subnets` nor `excludeSubnets`. The cluster gives no addresses (`ipam` is `Disabled`), and each machine brings its own. |
| Pods | `subnets`, at most one for IPv4 and one for IPv6. Each pod gets an address from there. |

The cluster knows only the addresses that it gave itself. So `excludeSubnets` must hold
every other one of the segment: the gateway, the nodes, the hosts, the DHCP range and
the pools of `metallb`. **Nothing checks this.** A pod with the address of a node or of
the gateway can cut off the whole segment. Two clusters in one segment need different
`subnets`, or each one excludes the part of the other.

One entry serves pods or virtual machines, not both. Two entries must not lead to the
same segment: this breaks the network there.

## Limits

- The nodes often have all segments on one bond. Then this network shares the bandwidth
  with the API and the storage of the cluster, and nothing here limits it.
- A pod has its default route in the network of the cluster. To reach something behind
  a router of the segment, it needs a route of its own.
- `mtu` must be the MTU of the outside network. A wrong one shows as connections that
  start and then hang.
- No VLAN tag. The machine uses the network of the bridge as it is.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The cluster keeps it. |
| Renew, upgrade | Nothing. It goes with the cluster. |
| Change | The kind does not allow a change of these fields. Add a second network with another name, move the machines, then remove the first one. |
| Restore | The same content from Git |

Vendor: [Multiple
networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/multiple_networks/index).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each network. The cluster keeps a
network until no pod or machine uses it any more, so a removal waits for them.

## Not proved yet

This package never ran on a cluster. Only a render of the chart and a fake API have
shown it. Look at these first:

- `subnets` and `excludeSubnets`, and the limits of two and 25 entries. They come from
  notes on the sources of OVN-Kubernetes.
- The routes of a pod in such a network
