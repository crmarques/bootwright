# metallb

Installs the MetalLB Operator, one instance and layer-2 address pools. Then a Service of
the type `LoadBalancer` gets an address of a network outside of the cluster. It delivers
`loadBalancer`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `metallb-system`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD |
| `instance` | `MetalLB` `metallb`. Its webhook checks the pools. |
| `pool` | One `IPAddressPool` and one `L2Advertisement` per entry of `pools` |

It changes no interface of a node. One node at a time answers ARP or NDP for an address,
on an interface that it has since the install.

## What must exist before

- The catalog of `catalogSource` offers the package `metallb-operator` in `channel`,
  with `startingCSV`.
- Free addresses in a `Network` of the input that arrives at a port of each node. MetalLB
  chooses the node that answers among all of them, and does not look whether it has an
  interface there. A node without one answers nobody. `validate` proves that a pool lies in
  the Network, that this arrives at each node, that the pool holds no address that the
  input names, and that it overlaps no pool of another cluster there.
- On each node, an interface with this network. For a VLAN that arrives tagged, this is a
  VLAN interface. `validate` does not see whether it exists. It also knows no DHCP range
  and nothing else that the input does not name.
- After the hand-over a commit changes a pool, and nothing compares it any more.

## Pools

| Wanted | Fields of the pool |
| --- | --- |
| Services of the machine network | No `interfaces`: this network is on `br-ex`, and the name of the network card fits nothing. |
| Services of another segment | `interfaces` with the interface that has the address of the node there, for example a VLAN interface or a Linux bridge |
| Only services that ask for it | `autoAssign: false`. The Service then has the annotation `metallb.io/address-pool`. |
| Only some services, by themselves | `serviceAllocation` with labels of the services, or names or labels of their namespaces |

A second subnet on the VLAN of the machines has no form now: a `Network` has one `cidr` per
IP version, and two at one site cannot have the same `vlan` or both arrive untagged at a
port.

A second segment needs more than the pool:

- **The way back.** When a client of another network calls the address, the answer
  leaves the node by its default route, in another segment. A firewall in between sees
  only half of the connection and drops it. In a segment where the nodes have no address,
  this also holds for the clients of the segment itself. Such a pool needs a route back,
  for example one by the source address. This add-on makes neither an address nor a
  route: both belong into the network of the members, at the install.
- **Forwarding.** The cluster needs `gatewayConfig.routingViaHost: true`, and forwarding
  on that interface: `ipForwarding: Global` allows it for all.
- An interface that an Open vSwitch bridge took, other than `br-ex`, has no address of
  the node and announces nothing.

## Limits

- One node answers for each address. When it fails, another one takes over in some
  seconds.
- When the segments are VLANs of one bond, all of them share its bandwidth with the API
  and the storage of the cluster. MetalLB limits no traffic: a busy service can slow
  down both.
- Layer 2 only, no BGP.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | Nothing |
| Upgrade | Change `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the new plan: `oc patch installplan <name> -n metallb-system --type merge -p '{"spec":{"approved":true}}'`. `UpgradePending` is normal until then. |
| Change a pool | A commit. A Service keeps its address as long as a pool holds it. |
| Restore | The same content from Git. Services can get other addresses, unless they name one with `metallb.io/loadBalancerIPs`. |

Vendor: [Load balancing with
MetalLB](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/ingress_and_load_balancing/load-balancing-with-metallb).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. After a removal, every
Service of the type `LoadBalancer` has no address any more. The CRDs stay.

## Not proved yet

It ran with `metallb-operator.v4.22.0-202611031655` on OpenShift 4.22.22 with one node,
in a virtual machine (December 2026): a Service got an address and answered there, also
one from a range that was added through Git. The rest was only read in documents of the
vendor and rendered:

- Another version of the operator, and an upgrade
- `interfaces` and `serviceAllocation`, and how the fields of `serviceAllocation` work
  together
- What MetalLB does with `namespaceSelectors` that fit no namespace yet. Perhaps the pool
  is then open for all of them.
- That a pool on a VLAN interface or a Linux bridge answers there, and the way back of
  its answers
