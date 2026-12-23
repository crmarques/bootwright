# A MetalLB address does not answer on OpenShift

- **Rules:** CLUSTER-ADDONS-9, OPENSHIFT-73
- **Source:** read in vendor documentation and the operator's sources; not per
  release

## Installation

- The package is `metallb-operator`, channel `stable` downstream. The community
  bundle says `alpha`, so read the channel from the package manifest of the
  cluster.
- The CLI install uses `metallb-system`, the console `openshift-operators`.
- The OperatorGroup has no `spec`: the operator supports all namespaces only,
  so `targetNamespaces` is not supported.
- A Subscription without `installPlanApproval` approves by itself.
- The operator supports one `MetalLB` resource, named `metallb`. Another name
  sets `Degraded` with `IncorrectMetalLBResourceName` and deploys nothing.
- The speaker is a host-network DaemonSet on every Linux node. It tolerates the
  control-plane taint, so single-node and compact clusters get one per node.
  The operator checks no platform, so it also installs on `none`.
- Red Hat names bare metal, vSphere, IBM Z and Power as supported. `none` and
  KubeVirt are not on that list.

## Readiness

- Healthy is `Available` and `Upgradeable` true on `MetalLB`. `Progressing`
  lasts until speaker and controller are ready.
- `Degraded` also shows transient sync errors. Report it, do not fail on it.
- The controller serves the validating webhooks of the pool resources. A pool
  made before the controller serves can be refused.

## Advertisement

- `L2Advertisement.interfaces` limits the interfaces that announce. It does not
  choose the node: a node without the interface announces nothing.
- An `L2Advertisement` without `ipAddressPools` applies to every pool. A pool
  that no advertisement selects hands out addresses that nobody announces.
- OVN-Kubernetes moves the install interface into `br-ex`, so an advertisement
  that names the install interface matches nothing. A pool of the machine
  network omits `interfaces`.
- A pool on a secondary interface needs forwarding between interfaces, which is
  off by default: `gatewayConfig.routingViaHost: true`, plus forwarding on the
  interface (an NMState policy with `ipv4.forwarding: true`, a sysctl through a
  `MachineConfig`, or `ipForwarding: Global`). Per-interface forwarding exists
  for IPv4 only, so an IPv6 pool needs `Global`.
- A MetalLB address must not share a subnet or VLAN with an additional network
  of a source pod on the same node.
- An interface that an OVS bridge took as a localnet uplink has no host address
  and never announces.
- On a localnet with `ipam.mode: Disabled`, OVN port security enforces only the
  MAC, so the speaker's ARP reply passes. Anti-ARP-spoofing must be off where
  speakers run.

## What MetalLB never serves

- Not `api`, `api-int` or the default ingress: it is deployed after the cluster,
  and these are needed first. The default IngressController publishes through
  the host network on `baremetal` and `none`, and its strategy cannot change
  after the install.
- A custom IngressController gets a pool address when a `serviceSelectors` entry
  matches the label
  `ingresscontroller.operator.openshift.io/owning-ingresscontroller` of its
  Service.
- The installer's keepalived holds the API and ingress virtual IPs. A pool that
  includes them, or a machine address, gives one address two owners.
