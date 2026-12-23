# A localnet secondary network does not reach the outside

- **Source:** read in vendor documentation and upstream sources

## The objects

- A `ClusterUserDefinedNetwork` (CUDN) with topology `Localnet` sets
  `spec.network.localnet`: `role: Secondary`, `physicalNetworkName` (1 to 253
  characters, no `,` or `:`, equal to the `localnet` of the node's bridge
  mapping), and optional `subnets`, `excludeSubnets`, `ipam.mode` (`Enabled` or
  `Disabled`), `mtu` and `vlan` (`Access`, id 1 to 4094).
- `ipam.mode` defaults to `Enabled`, which requires `subnets`; `Disabled`
  forbids them. Enabled IPAM overrides addresses that another tool gives. A
  virtual machine on a localnet needs `Disabled`.
- The network definition is immutable: a change is delete and create.
- For each namespace that `namespaceSelector` matches, the controller makes a
  `NetworkAttachmentDefinition` (NAD) with the name of the CUDN. A hand-made
  NAD with that name blocks it (`SyncError`, "foreign
  NetworkAttachmentDefinition"). The namespace needs the label that the
  selector names. A virtual machine attaches by `<namespace>/<name>`.
- Two NADs on one physical network with the same VLAN break the networking.
- With IPAM disabled, port security enforces only the MAC, so floating
  addresses such as keepalived virtual IPs work.

## The node policy

- `NodeNetworkConfigurationPolicy` conditions: `SuccessfullyConfigured` is
  `Available`, `FailedToConfigure` is `Degraded`, and `NoMatchingNode` is
  `Ignored` with `Available` false when `nodeSelector` (a plain map) matches no
  node. Enactment objects hold the result per node.
- The policy applies asynchronously: the CUDN and NAD can exist while the bridge
  is not live. Check the policy, then the CUDN, then the NADs.
- A policy applied before the CRDs and webhook of the NMState operator exist
  fails.
- NMState's connectivity probe resolves `root-servers.net`. On a disconnected
  cluster set `spec.probeConfiguration.dns.host` of the `NMState` resource to a
  name that resolves, or the enactment can fail and roll back.
- A single-NIC node maps `br-ex`, which no policy may change after the install.
  A secondary network on the primary interface uses that mapping. Other bridge
  mappings stay when a policy adds its own.
- A dedicated OVS bridge for a mapping needs
  `bridge.allow-extra-patch-ports: true`, or NMState can reject or remove the
  patch ports that OVN owns.
- An interface taken as a localnet uplink has no host address. When the VLAN of
  the localnet also carries the nodes, the addresses go on the internal
  interface of the bridge.

## Beyond the node

- MTU is set per layer. A 9000-byte path needs the CUDN, VLAN interface,
  bridge, guest NIC and parent interface to carry it.
- A routed client network needs a return path through the site gateway.
- Egress IPs on a secondary NIC need forwarding on it. The longest prefix match
  of the egress IP over the host's interface addresses chooses the interface.
  Whether egress leaves through the internal interface of an OVS bridge was not
  verified.
