# A MetalLB address does not answer on OpenShift

How the MetalLB Operator installs, what makes its address pools answer and what
it can never serve. The package is
[`addons/metallb`](../../addons/metallb/README.md); the cluster endpoints are owned
by [the OpenShift spec](../../specs/base/openshift.md#openshiftcluster). Facts are
vendor observations read in documentation and operator sources, not per-release
requirements. The README of the package lists what no run has verified.

## Installation

- The package is `metallb-operator`, channel `stable` downstream (the community bundle
  says `alpha`), so read the channel from the cluster's package manifest. The CLI
  install uses `metallb-system`, the console install `openshift-operators`.
- The OperatorGroup has no `spec`: the operator supports all namespaces only, so
  `targetNamespaces` is unsupported. A Subscription with no `installPlanApproval`
  approves automatically, whereas the add-on declares `Manual` and a `startingCSV`
  ([exact approval](olm-exact-install-approval.md)).
- The operator supports one `MetalLB` resource named `metallb`. Any other name sets
  `Degraded` with reason `IncorrectMetalLBResourceName` and deploys nothing.
- The speaker is a host-network DaemonSet on every Linux node and tolerates the
  control-plane taint, so single-node and compact clusters get a speaker per node.
  The operator checks no platform, so it installs on platform `none`.

## Readiness

`MetalLB` reports `Available`, `Upgradeable`, `Progressing` and `Degraded`. Healthy
is `Available` and `Upgradeable` true; `Progressing` holds until the speaker and the
controller are ready. `Degraded` also reports transient sync failures, so report it
and never fail fast on it. The add-on's `loadBalancer` capability holds on `Available`.
The controller serves the validating webhooks of the pool resources, so a pool
created before the controller serves may be refused.

## Advertisement

- `L2Advertisement.interfaces` restricts the interfaces an address is announced
  from. It does not steer which node announces: a node without the interface does
  not announce. An `L2Advertisement` without `ipAddressPools` applies to every pool;
  a pool that no advertisement selects allocates addresses nobody announces.
- OVN-Kubernetes moves the install interface into `br-ex`, so an advertisement that
  names the install interface does not match. A pool on the machine network omits
  `interfaces`.
- A pool on a secondary interface needs forwarding between interfaces, which is off by
  default: `gatewayConfig.routingViaHost: true` plus forwarding on the interface
  (an NMState policy with `ipv4.forwarding: true`, a sysctl through a `MachineConfig`,
  or `ipForwarding: Global`). Per-interface forwarding exists for IPv4 only, so an
  IPv6 pool needs `Global`. The package states this contract and enables no forwarding
  itself ([`node-networks`](../../addons/node-networks/README.md) or the estate's Git
  owns that). The cluster fields are
  [`routingViaHost` and `ipForwarding`](../../api/v1alpha1/openshift.go).
- A MetalLB address must not share a subnet or VLAN with an additional network on a
  source pod on the same node. An interface enslaved to an OVS bridge as a localnet
  uplink carries no host address and never announces.
- On a localnet with `ipam.mode: Disabled`, OVN port security enforces only the MAC,
  so a speaker's ARP reply from its own MAC passes. Anti-ARP-spoofing must be off
  where speakers run.

## What MetalLB never serves

- It cannot be the endpoint for `api`, `api-int` or the default ingress: it is
  deployed after the cluster, and those endpoints are needed first. The default
  IngressController publishes through the host network on bare-metal and `none`
  platforms, and its strategy cannot change after installation. A custom
  IngressController's Service takes a pool when a `serviceSelectors` entry matches its
  `ingresscontroller.operator.openshift.io/owning-ingresscontroller` label.
- The installer's keepalived holds the API and ingress virtual addresses, so a pool
  must not include them (two owners for one address). The add-on's pool addresses hold
  no machine address or virtual IP.
- Bare-metal clusters only name this path as supported: vSphere, IBM Z and Power are
  also listed, and `none` and KubeVirt are not.
