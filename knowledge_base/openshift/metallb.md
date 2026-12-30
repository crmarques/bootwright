# A MetalLB address does not answer on OpenShift

- **Source:** read in documents of the vendor and the sources of the operator; nothing
  was run

## Installation

- Package `metallb-operator`, channel `stable`. The OperatorGroup has no `spec`: the
  operator only works for all namespaces.
- One `MetalLB` object with the name `metallb`. Another name gives
  `IncorrectMetalLBResourceName`, and nothing runs.
- `Degraded` can also show an error that passes. Report it, but do not end with it.
- The controller also checks the pools. A pool that comes before it runs is refused.

## Why nobody reaches the address

- A pool that no `L2Advertisement` selects gives addresses that nobody announces. An
  advertisement without `ipAddressPools` counts for all pools.
- `L2Advertisement.interfaces` only limits the interfaces. On OpenShift the machine
  network is on `br-ex`, so the name of the network card fits nothing. Leave
  `interfaces` out for a pool of the machine network.
- A pool on a second interface needs `gatewayConfig.routingViaHost: true` and forwarding
  there. For IPv6 only `ipForwarding: Global` works.
- An interface that an OVS bridge took has no host address and announces nothing.
- The node that answers is chosen among all nodes that the `L2Advertisement` selects, also
  one without an interface in this network. Then nobody answers. Without `nodeSelectors`
  that is every node, so each of them needs the interface.
- A pod with a second network in the same subnet as the address cannot reach it from the
  same node.
- The address must be no node, no virtual IP of the cluster and not in a DHCP range.
  `validate` compares a pool with what the input names (NETWORKS-45 to NETWORKS-47).
  Nothing knows a DHCP range.
- The answer to a client in another network leaves by the default route of the node. A
  firewall between the segments sees half of the connection and drops it.
- With `serviceAllocation`, a pool gives an address by itself only to a service that
  fits one entry of `serviceSelectors`, in a namespace that `namespaces` or
  `namespaceSelectors` name. A list that is absent excludes nothing.
- Two clusters with the same address both answer, and nothing reports it.

## What it is not for

Not for `api`, `api-int` and the default ingress: they are needed before MetalLB exists.
An `IngressController` of your own gets an address when `serviceSelectors` fits the
label `ingresscontroller.operator.openshift.io/owning-ingresscontroller` of its Service.
The add-on `ingress-controller` makes such a controller. It cannot name a pool itself.

Red Hat names bare metal, vSphere, IBM Z and Power as supported, not KubeVirt guests.
