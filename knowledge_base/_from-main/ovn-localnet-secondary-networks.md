# A localnet secondary network does not reach the outside

How an OVN-Kubernetes localnet `ClusterUserDefinedNetwork` (CUDN) reaches an
external network, and what fails when it does not. The packages are
[`user-defined-networks`](../../addons/user-defined-networks/README.md),
[`node-networks`](../../addons/node-networks/README.md),
[`nmstate`](../../addons/nmstate/README.md) and
[`secondary-networks`](../../addons/secondary-networks/README.md). The
install-time settings are in [the OpenShift spec](../../specs/base/openshift.md#install-inputs-and-secrets).
These are vendor facts read in documentation and upstream sources.

## The objects

- A CUDN with topology `Localnet` sets `spec.network.localnet`: `role: Secondary`,
  `physicalNetworkName` (1 to 253 characters, no `,` or `:`, equal to the NNCP bridge
  mapping's `localnet`), optional `subnets`, `excludeSubnets`, `ipam` (`mode`
  `Enabled` or `Disabled`), `mtu` and `vlan` (`Access` with an id of 1 to 4094).
  `subnets` is required when `ipam.mode` is `Enabled` or unset and forbidden
  otherwise. Its network definition is immutable, so a change is a delete and a
  re-create.
- Omitting `ipam` defaults to `Enabled` and then needs `subnets`, and enabled IPAM
  overrides addresses Bootwright owns, so set `ipam.mode: Disabled` and no subnets. A
  virtual machine on a localnet needs `Disabled`.
- For each namespace the `namespaceSelector` matches, the controller renders a
  NetworkAttachmentDefinition (NAD) named as the CUDN. A hand-made NAD with that name
  blocks it (`SyncError`, "foreign NetworkAttachmentDefinition"). The namespace must
  carry the label the selector names. A virtual machine attaches by
  `<namespace>/<name>`.
- Two NADs on one physical network that name the same VLAN break the networking, so
  each needs a unique VLAN.

## The node policy

- `NodeNetworkConfigurationPolicy` readiness reads its conditions:
  `SuccessfullyConfigured` is `Available`, `FailedToConfigure` is `Degraded`, and
  `NoMatchingNode` is `Ignored` with `Available` false when `nodeSelector` (a plain
  map) matches nothing. Per-node results are enactment objects.
- The policy applies asynchronously: the CUDN and NAD can exist while the bridge is
  not live, so readiness runs NNCP, then CUDN, then the derived NADs. A policy applied
  before the NMState operator's CRDs and webhook exist fails.
- NMState's connectivity probe resolves `root-servers.net` by default. On a
  disconnected cluster set the `NMState` resource's `spec.probeConfiguration.dns.host`
  to a name the cluster resolves, or the enactment can fail and roll back.
- A single-NIC node maps `br-ex`, which no policy may change after installation, so a
  secondary network on the primary interface reuses the mapping. Other bridge mappings
  survive when a policy adds its own.
- A dedicated OVS bridge for a localnet mapping needs
  `bridge.allow-extra-patch-ports: true`, or NMState can reject or remove the patch
  ports OVN owns. An interface enslaved as a localnet uplink carries no host address.
  A localnet whose VLAN also carries the nodes needs the addresses on the bridge's
  internal interface.
- MTU is a property of each layer: a 9000-byte client path needs the CUDN, VLAN
  interface, bridge, guest NIC and physical parent to carry it, and a routed client
  network needs a return path through the site gateway.
- Egress IPs on a secondary NIC need forwarding on it, and the egress interface is
  chosen by the longest-prefix match of the egress IP over host interface addresses.
  Whether one leaves through an OVS bridge's internal interface was not verified.
