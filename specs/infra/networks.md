# Networks

- **Area:** `networks` (rules `NETWORKS-n`, codes `networks.*`)
- **Owns:** `Network`, `MachineNetworkConfig` and `EgressProfile`: addresses, VLANs,
  MTU, what an installer needs to reach the network, which proxy applies
- **Related:** [machines](machines.md), [providers](providers.md),
  [clusters](clusters.md), [os](os.md)
- **Background:** `knowledge_base/operations/network-design.md`

## Model

Bootwright builds no network. It describes the ones that exist and checks everything
else against them.

| Object | Says |
| --- | --- |
| `Network` | One layer-2 network: VLAN, one subnet per address family, gateway, largest frame (`mtu`), and the sites that reach it |
| `MachineProvider`: `networkAttachments[]` | Which Networks arrive at a port, untagged or tagged |
| `Machine`: `network.addresses[]` | Each static address, and the interface that gets it |
| `Machine`: `network.contacts[]` | Other ways to reach the machine. They configure nothing. |
| `MachineNetworkConfig` | How the interfaces are built: bond, VLAN, bridge, MTU and routes in the open format NMState, and the DNS servers. Machines with the same ports share one. |

For each Machine that is not `provided`, Bootwright **composes** one NMState document:
the shared configuration, the addresses with their prefix length, and the DNS servers.
The installer gets the part that it needs for the first address, and the installed
system or the installer of the cluster gets the whole.

```
 port ens1f0 ─┐
              ├─ bond0 ─┬─ bond0.101 ── 192.0.2.85   Network machine-east, vlan 101
 port ens1f1 ─┘         └─ bond0.200 ── 198.51.100.31  Network storage, vlan 200
```

An interface of type `ethernet` is the NIC with the same name. Its MAC address finds
the port. An operating system can demand the name that its kernel gives to the port.

## Rules

A check between objects refuses with `networks.invalid`, and its message names both
objects.

### A Network

- **NETWORKS-1** A Network MUST declare `ipv4` or `ipv6`.
- **NETWORKS-2** The address in a `cidr` MUST be the first one of the range.
- **NETWORKS-3** A `gateway` MUST be a host address inside the `cidr` of its family.
- **NETWORKS-6** Two Networks that share a site MUST NOT have the same `vlan` or ranges
  that overlap. A Network without `siteRefs` shares a site with every other.

### Addresses

- **NETWORKS-7** Each static address MUST be a host address of exactly one Network that
  the site of the Machine reaches. A Machine without `siteRef` only sees Networks
  without `siteRefs`.
- **NETWORKS-9** The interface MUST get the prefix length of that Network.
- **NETWORKS-35** No address MUST stand twice in the whole input: machines, gateways,
  addresses that a cluster holds, and services of others count together. Two objects
  that name the same thing, such as a contact of a machine for its own address, count
  once.
- **NETWORKS-22** `nmstate` MUST NOT hold a static address. It belongs to the Machine.
- **NETWORKS-23** An interface that gets a static address MUST NOT use DHCP or
  autoconfiguration for this family.

### Interfaces

- **NETWORKS-24** Each interface of type `ethernet` MUST have the name of a NIC of the
  Machine, and Bootwright MUST bind it by the permanent MAC address of this NIC.
- **NETWORKS-11** The VLAN id of an addressed interface, or of the VLAN interface below
  it, MUST be the `vlan` of the Network of its address.
- **NETWORKS-12** The attachment of each port below an addressed interface MUST carry
  the Network of the address: tagged when a VLAN interface lies between them, else
  untagged.
- **NETWORKS-13** All ports of one bond MUST have attachments that carry the same
  Networks. Otherwise a failover moves the machine to another network.
- **NETWORKS-15** The MTU of an interface MUST NOT be larger than the `mtu` of the
  Network of its address. An interface without `mtu` takes that of the interface below
  it, else 1500.
- **NETWORKS-14** The `mtu` of a Network MUST NOT set the MTU of an interface.
- **NETWORKS-20** Bootwright MUST pass on every key of `nmstate` that it does not know,
  unchanged.

### Routes and names

- **NETWORKS-40** In the main routing table, a Machine MUST have at most one default
  route per address family.
- **NETWORKS-19** The next hop of a default route MUST be the `gateway` of a Network in
  which the Machine has an address on that interface.
- **NETWORKS-26** The addresses of `dns` MUST become the DNS servers of the composed
  document, in this order. `dns` together with DNS servers in `nmstate` is refused.

### The first address

An installer runs before the full configuration is there. It must reach the artifact
server and its sources with one address.

- **NETWORKS-16** The install address MUST be the one that `installAddressRef` names,
  else the only one, else the one on the interface of the default route. When this
  gives none or several, the input is refused.
- **NETWORKS-18** The install address MUST be a static IPv4 address.
- **NETWORKS-41** An installer MUST get everything that this address needs: the address
  with its prefix length, each NIC below its interface by MAC address, the mode and
  options of the bond, the VLAN id, the default route and the DNS servers. When it
  cannot use one of them, `validate` refuses the Machine. The MTU, other interfaces and
  other addresses can follow with the whole document.

### Networks of a cluster

- **NETWORKS-29** A range of a cluster for pods or services MUST NOT overlap the `cidr`
  of any Network or another range of this cluster. A range that comes from a default
  counts too.

### Ranges that an add-on gives out

An add-on can give addresses to services of a cluster. It marks this input with
`x-address-range`, and a binding can name the `Network` in which the addresses lie
([keywords](../api/definitions.md#keywords-of-bootwright)).

- **NETWORKS-45** Such a range MUST be a CIDR that begins at its first address, or
  `first-last`. When a Network is named, each address MUST be a host address of it, and it
  MUST arrive at a port of each member of the cluster, untagged or tagged: any of them can
  be the one that answers. `validate` does not see whether each node also has an interface
  with this network. It also skips a member when the input does not say what arrives at
  each of its ports, as for a cluster of others.
- **NETWORKS-46** When a Network is named, the range MUST NOT hold an address that a
  field of another object holds, alone, with a prefix length or in a URL. An `AddonBinding`, a `Secret` and an `EgressProfile` do
  not count: they can name an address that the range gives.
- **NETWORKS-47** Two ranges for one target MUST NOT overlap. Two that name the same
  Network, for different targets, MUST NOT overlap either.

### Which proxy applies

| Traffic | `EgressProfile` of |
| --- | --- |
| Bootwright and the tools that it starts on the controller | The Machine with `access.local` |
| A `provided` Machine | This Machine |
| The installer of an operating system, and the installed system | Its `MachineOS` |
| The installer of a cluster, its nodes and its add-ons | Its `KubernetesCluster` |

- **NETWORKS-42** Traffic MUST use the profile of this table and no other. Without a
  profile it goes directly. When the proxy does not answer, Bootwright MUST NOT try
  the direct way.
- **NETWORKS-43** An entry of `noProxy` MUST be a host name, a domain with a leading
  dot, an IP address or a CIDR. A CIDR also covers a destination that is given as an IP
  address, for each client that Bootwright writes itself.
- **NETWORKS-44** What belongs to the platform MUST be reached without a proxy: the
  artifact server, hardware controllers, the machines and the addresses of clusters.
  Bootwright adds their names and addresses to the exceptions of each profile, and also
  the host that each kubeconfig names.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `networks.invalid` | NETWORKS-1 to NETWORKS-29, NETWORKS-35, NETWORKS-40, NETWORKS-41, NETWORKS-43, NETWORKS-45, NETWORKS-46, NETWORKS-47 | Compare the two named objects, correct the wrong one, then run `bootwright validate`. |

## Kinds

- [Network](../../apis/core/Network.yaml),
  [MachineNetworkConfig](../../apis/core/MachineNetworkConfig.yaml),
  [EgressProfile](../../apis/core/EgressProfile.yaml)
