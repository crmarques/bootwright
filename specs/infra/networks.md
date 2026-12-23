# Networks

- **Area:** `networks` (rules `NETWORKS-n`, codes `networks.*`)
- **Owns:** `Network` and `MachineNetworkConfig`: addresses, VLANs, MTU, the
  install address, interface configuration, overlaps, managed networks
- **Related:** [machines](machines.md), [providers](providers.md),
  [clusters](clusters.md), [os](os.md)

## Model

A **Network** is a fact about one layer-2 network: a VLAN, up to one subnet
per address family, a gateway and an MTU.

| Network | Exists | Step |
| --- | --- | --- |
| without `providerRef` and `extension` | Outside Bootwright, for example on a switch. Bootwright only checks other objects against it. | one, which changes nothing: it records the facts that others use |
| with `providerRef` or `extension` | Bootwright creates it: the [provider](providers.md) that `providerRef` names, which has the feature `network`, or the network product that `extension` names. `config` holds what only that one has. | one; each Machine on the network needs it first |

A Network that a provider makes is an attachment of that provider under its own
name.

A **MachineNetworkConfig** is a reusable interface configuration in the open
format NMState, with optional DNS servers. A Machine selects at
most one with `spec.network.configRef`. It is used at the install; a later
change of the reference blocks the Machine, and no interface changes.

The static addresses of a Machine are in `Machine.spec.network.addresses`,
never in `nmstate`. Each lies in one Network, which gives its prefix length.
An entry in `contacts` configures nothing and reserves no address; a Machine
with only contacts needs no Network.

The `mtu` of a Network is a **capability**: the largest frame that the network
carries. It limits an interface. It never sets one.

Advice for a design:

- Bind every physical port by its MAC address, and tag a VLAN at one point of
  each path.
- Keep storage traffic off the default route of the machine.
- Prove forward and return routing before a cluster gets a member on another
  subnet.

An add-on brings [additional networks to a cluster](../gitops/packages.md).

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Network
metadata:
  name: machine-east

spec:
  vlan: 101
  mtu: 1500

  siteRefs:
    - dc1

  ipv4:
    cidr: 192.0.2.64/26
    gateway: 192.0.2.65
```

## Rules

`validate` refuses with `networks.invalid`, unless a rule names another code.

### A Network

- **NETWORKS-1** If a Network declares neither `ipv4` nor `ipv6`, `validate`
  MUST refuse it.
- **NETWORKS-2** If a `cidr` is not in its canonical spelling, has host bits
  set, is wider than /8 (IPv4) or /16 (IPv6), or overlaps loopback or
  multicast addresses, `validate` MUST refuse the Network.
- **NETWORKS-3** If a `gateway` lies outside the `cidr` of its family, or is
  the network or broadcast address of an IPv4 prefix shorter than /31,
  `validate` MUST refuse the Network.
- **NETWORKS-4** If a Network declares `ipv6` and an `mtu` below 1280,
  `validate` MUST refuse it.
- **NETWORKS-6** If two Networks share a site and declare the same `vlan`, or
  have overlapping CIDRs of one family, `validate` MUST refuse both and name
  both. A Network without `siteRefs` shares a site with every Network.

### Addresses and VLANs of a Machine

- **NETWORKS-7** For each static address, `validate` MUST take the Networks
  that the site of the Machine reaches, and require exactly one whose prefix
  holds the address. Isolated sites may use one prefix on separate Networks.
- **NETWORKS-8** If a Machine declares no `siteRef`, Bootwright MUST match its
  static addresses only against Networks without `siteRefs`.
- **NETWORKS-9** Bootwright MUST give the interface of a static address the
  prefix length of the Network that holds the address.
- **NETWORKS-35** Before any effect, Bootwright MUST check the whole
  environment for conflicting addresses, also outside the scope of the
  command, and refuse a collision. Each address is used once in its Network
  across Machines, managed addresses, virtual addresses of clusters and
  advertised service pools. A reference to an existing address, or the
  internal API alias of a cluster, counts once. Bootwright repeats the check
  on rendered address pools before publication.
- **NETWORKS-10** If a static IPv4 address in a prefix shorter than /31 is the
  network or broadcast address, `validate` MUST refuse the Machine.
- **NETWORKS-11** If a VLAN interface in the stack of an addressed interface
  has an id other than the `vlan` of the Network of the address, or that
  Network declares no `vlan`, `validate` MUST refuse the Machine. The stack is
  the interface and every interface below it through VLAN parents, bond ports
  and bridge ports.
- **NETWORKS-12** If the attachment of a NIC (`nics[].attachmentRef`) does not
  carry the Network of a static address in the needed mode, `validate` MUST
  refuse the Machine. A VLAN interface needs the network tagged. Without one,
  the machine must get it untagged, also when its provider uses a VLAN.
- **NETWORKS-13** If two ports of one bond are NICs whose attachments carry
  different Networks, `validate` MUST refuse the Machine: a failover would
  move it to another network.

### MTU

- **NETWORKS-14** Bootwright MUST NOT set the MTU of an interface of a Machine
  from the `mtu` of a Network.
- **NETWORKS-15** If the effective MTU of an interface is larger than the
  `mtu` of a Network that holds a static address of that interface,
  `validate` MUST refuse the Machine. The effective MTU is the `mtu` of the
  interface in `nmstate`, else that of its VLAN parent or bond, else 1500.

### Install address

These rules hold where Bootwright installs the operating system.
[os](os.md) says why the installer needs one static IPv4 address.

- **NETWORKS-16** Bootwright MUST use as install address the address that
  `spec.network.installAddressRef` names, else the one address on an
  interface with a default route, else the only address of the Machine.
- **NETWORKS-17** If this selection finds no address or several, `validate`
  MUST refuse the Machine and MUST NOT fall back to the first interface.
- **NETWORKS-18** If the install address is not a static IPv4 address,
  `validate` MUST refuse the Machine.
- **NETWORKS-19** If the default route of the family of the install address
  has a next hop that is not link-local and that differs from the `gateway` of
  its Network or lies outside its prefix, `validate` MUST refuse the Machine.

### Interface configuration

- **NETWORKS-20** Bootwright MUST pass every key of the composed `nmstate`
  document on unchanged. Validation reads only these paths:

  | Path | What validation reads |
  | --- | --- |
  | `interfaces[].name`, `.type` | A unique name of 1 to 15 characters and the type. Only `ethernet` binds to a NIC. |
  | `interfaces[].state` | `absent` and `ignore` take the interface out of address and NIC binding. |
  | `interfaces[].mtu` | The own MTU of the interface. |
  | `interfaces[].vlan.base-iface`, `.vlan.id` | The VLAN parent and the VLAN id. |
  | `interfaces[].controller`, `.link-aggregation.port`, `.bridge.port[].name` | The ports of a bond or bridge. |
  | `interfaces[].ipv4`, `.ipv6` | `enabled`, `dhcp`, `autoconf` and `address`. |
  | `routes.config[]` | `destination`, `next-hop-address`, `next-hop-interface` and `state`. A zero-prefix destination is a default route. |
  | `dns-resolver.config.server` | The name servers. |

- **NETWORKS-21** If `nmstate` breaks the shape of this table, for example
  with a duplicate interface name or an interface without `type`, `validate`
  MUST refuse the MachineNetworkConfig.
- **NETWORKS-22** If `nmstate` holds a static address in `ipv4.address` or
  `ipv6.address`, `validate` MUST refuse the MachineNetworkConfig.
- **NETWORKS-23** If a static address is assigned to an interface whose
  family is disabled or uses DHCP or autoconfiguration, `validate` MUST refuse
  the Machine.
- **NETWORKS-24** If two interfaces bind to one NIC, or an `interfaceMatches`
  entry names no available ethernet interface, `validate` MUST refuse the
  Machine. An ethernet interface binds to the NIC of its `interfaceMatches`
  entry, else to the NIC of its own name.
- **NETWORKS-25** Where Bootwright installs the operating system, if an
  available ethernet interface binds to no NIC, `validate` MUST refuse the
  Machine.
- **NETWORKS-26** Where a MachineNetworkConfig declares `dns`, Bootwright MUST
  put the addresses of the listed servers, in that order, into
  `dns-resolver.config.server` of the composed document. Without `dns`, the
  resolver stays as `nmstate` says.
- **NETWORKS-27** If a MachineNetworkConfig declares `dns` and its `nmstate`
  holds `dns-resolver.config.server`, `validate` MUST refuse it.

### Networks and clusters

- **NETWORKS-29** If a pod or service range of a `KubernetesCluster` overlaps
  the `cidr` of any Network, or another range of that cluster, `validate` MUST
  refuse the cluster. A range that the cluster gets by default counts like a
  declared one.

### Managed Networks

- **NETWORKS-5** Bootwright MUST NOT create, change or remove anything for a
  Network without `providerRef` and `extension`. The presence of one of them
  sets the ownership, is immutable and is shown in the plan.
- **NETWORKS-37** Where a Network is managed, `providerRef`, `extension`,
  `config`, `vlan`, `mtu`, `ipv4` and `ipv6` MUST be immutable. A changed VLAN
  of an external Network is only checked again.
- **NETWORKS-39** A managed Network MUST name exactly one of `providerRef` and
  `extension`: a provider makes it, or a network product whose implementation
  serves the interface `Network` ([interfaces](../core/interfaces.md)). A
  Machine that attaches to a Network of a product waits for it. No extension of
  this repository serves that interface: for now such networks are only
  described (DEC-199).
- **NETWORKS-30** If `providerRef` names a provider without the feature
  `network`, `validate` MUST refuse the Network (`interfaces.unsupported`).
- **NETWORKS-38** A Machine that its provider creates MUST wait for each
  managed Network of that provider, also one that it does not name: those
  networks can route to each other.
- **PROVIDERS-21** If a change of a managed Network needs a restart of it
  while a machine is attached, Bootwright MUST block the Network
  (`safety.machine-on`) and MUST NOT restart it.
- **PROVIDERS-29** When `destroy` would remove a managed Network that a
  machine of another owner uses, Bootwright MUST refuse with
  `destroy.in-use`.
- **PROVIDERS-30** If the check right before the removal of a managed Network
  finds a machine attached to it, Bootwright MUST block the removal
  (`safety.machine-on`).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `networks.invalid` | refused | NETWORKS-1, NETWORKS-2, NETWORKS-3, NETWORKS-4, NETWORKS-6, NETWORKS-7, NETWORKS-10, NETWORKS-11, NETWORKS-12, NETWORKS-13, NETWORKS-15, NETWORKS-17, NETWORKS-18, NETWORKS-19, NETWORKS-21, NETWORKS-22, NETWORKS-23, NETWORKS-24, NETWORKS-25, NETWORKS-27, NETWORKS-29, NETWORKS-35, or a rule of the implementation: a Network, a MachineNetworkConfig, a cluster range or an interface of a Machine breaks a rule; the message names the rule and both objects. | Correct the field that the message names in `blueprint`, run `bootwright git update`, then run `bootwright validate`. |

## Kinds

- [Network](../../apis/core/Network.yaml)
- [MachineNetworkConfig](../../apis/core/MachineNetworkConfig.yaml)
