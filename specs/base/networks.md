# Networks

- **Area:** `networks` (rules `NETWORKS-n`, codes `networks.*`)
- **Owns:** `Network` and `MachineNetworkConfig` addressing, NMState, VLANs, MTU and
  cross-cluster overlap checks
- **Related:** [machines](machines.md), [providers](providers.md),
  [openshift](openshift.md), [ceph](ceph.md)

## Model

A `Network` is a fact about the fabric: a VLAN, up to one subnet per address
family, a gateway and an MTU capability. A Network without a `libvirt` arm
exists outside Bootwright, for example on a switch. Bootwright only reads the
declaration and checks other objects against it. A Network with a `libvirt`
arm is managed: Bootwright defines it for virtual Machines on the hypervisor
Machine. The hypervisor Machine is the Machine that the provider's
`spec.libvirt.machineRef` names ([providers](providers.md)). A managed Network
is an attachment of its provider under its own name.

A `MachineNetworkConfig` supplies reusable NMState and optional DNS servers.
A Machine selects at most one template through `spec.network.configRef`.
This [immutable field](machines.md#machine) affects installation. Editing
the reference blocks the Machine, and no installed interface changes.
The static addresses of a Machine are declared on the Machine, never in
NMState. Each one lies in one Network, and that Network gives its prefix
length.

The `mtu` of a Network is a capability: the largest frame that the network
carries. It limits the MTU that an interface may use. Bootwright never
derives the MTU of an interface from it. A Machine that declares only
contacts and no static address needs no Network.

Use NMState to describe individual ports, bonded trunks or separate
machine, storage and workload uplinks. Bind every physical port by its
inventory MAC. A VLAN has one tagging point along each path. Keep storage
off the machine default route. Declare a separate routed subnet for a
remote Ceph monitor. Prove forward and return routing before membership
changes. A change to the monitor address does not move quorum automatically.

Use [network delivery](../gitops/packages.md#physical-and-virtual-network-delivery)
for additional cluster networks. Select namespaces administratively.
Validate node policy enactments, endpoint isolation, VM migration and
storage reachability before expanding a rollout.

A managed Network is one step. A Machine of its provider needs that step
first, and `destroy` follows `DESTROY-1` for it. A Network without a `libvirt`
arm has no step.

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

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Interface configuration of a Machine (merged, handed to the installer) | NMState desired state |

## Rules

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
- **NETWORKS-5** Bootwright MUST NOT create, change or remove anything on
  behalf of a Network without a `libvirt` arm. The presence of this block
  sets ownership and is immutable. Show it explicitly in the plan. A
  VLAN edit can update an external declaration after revalidation, but
  cannot retag a managed bridge in place.
- **NETWORKS-6** If two Networks share a site and declare the same `vlan`, or
  have overlapping CIDRs of one family, `validate` MUST refuse both and name
  both. A Network without `siteRefs` shares a site with every Network.

### Addresses and VLANs of a Machine

An entry in `Machine.spec.network.addresses` assigns an IP to an interface.
An entry in `contacts` configures nothing and reserves no address.

- **NETWORKS-7** For each static address, `validate` MUST filter Networks by
  reachability from the Machine's site, then require exactly one matching
  prefix. Isolated sites may reuse a prefix on separate Networks.
- **NETWORKS-35** Before effects Bootwright MUST check the entire selected
  deployment for conflicting assignments, including declarations outside
  a scoped operation. Reserve each canonical IP in its reachable Network
  once across Machines, managed addresses, cluster VIPs and advertised
  service pools. Count a reference to an existing address or the internal
  API alias of a cluster only once. Refuse collisions (`networks.invalid`).
  Repeat the check on rendered address pools before publication.
- **NETWORKS-8** If a Machine declares no `siteRef`, Bootwright MUST match its
  static addresses only against Networks that declare no `siteRefs`.
- **NETWORKS-9** Bootwright MUST give the interface of a static address the
  prefix length of the Network that holds the address.
- **NETWORKS-10** If a static IPv4 address in a prefix shorter than /31 is the
  network or broadcast address, `validate` MUST refuse the Machine.
- **NETWORKS-11** If a VLAN interface in the stack of an addressed interface
  has an id other than the `vlan` of the Network of the address, or that
  Network declares no `vlan`, `validate` MUST refuse the Machine.

The stack is the interface itself and every interface below it through VLAN
parents, bond ports and bridge ports.

- **NETWORKS-12** If a static address of a Machine lies in a Network that the
  attachment of its NIC (`nics[].attachmentRef`) does not carry in the
  required mode, `validate` MUST refuse the Machine. A VLAN interface
  requires a tagged network. Without a VLAN interface the guest must
  receive the network untagged, even when its provider uses a VLAN.
- **NETWORKS-13** If two ports of one bond are NICs that name attachments that
  carry different Networks, `validate` MUST refuse the Machine.

A failover of such a bond would move the Machine to another network.

### MTU

- **NETWORKS-14** Bootwright MUST NOT set the MTU of an interface of a Machine
  from the `mtu` of a Network.
- **NETWORKS-15** If the effective MTU of an interface is larger than the
  `mtu` of a Network that holds a static address of that interface,
  `validate` MUST refuse the Machine.

The effective MTU is the `mtu` of the interface in NMState, else that of its
VLAN parent or bond, else 1500.

### Install address

- **NETWORKS-16** Where Bootwright installs the operating system of a
  Machine, Bootwright MUST use as install address the address that
  `spec.network.installAddressRef` names, else the one address on an
  interface with a default route, else the only address of the Machine.
- **NETWORKS-17** If the selection of the install address finds no candidate
  or several, `validate` MUST refuse the Machine and MUST NOT fall back to the
  first interface.
- **NETWORKS-18** If the install address of such a Machine is not a static
  IPv4 address, `validate` MUST refuse the Machine.
- **NETWORKS-19** If the default route of the family of the install address
  has a next hop that is not link-local and that differs from the `gateway` of
  its Network or lies outside its prefix, `validate` MUST refuse the Machine.

[os](os.md) says why the installer needs one static IPv4 address.

### Interface configuration

- **NETWORKS-20** Bootwright MUST pass every key of the composed NMState to
  NMState unchanged.

Validation reads only these paths:

| Path | What validation reads |
| --- | --- |
| `interfaces[].name`, `interfaces[].type` | A unique name of 1 to 15 characters and the type. Only `ethernet` binds to a NIC. |
| `interfaces[].state` | `absent` and `ignore` take the interface out of address and NIC binding. |
| `interfaces[].mtu` | The own MTU of the interface. |
| `interfaces[].vlan.base-iface`, `interfaces[].vlan.id` | The VLAN parent and the VLAN id. |
| `interfaces[].controller`, `interfaces[].link-aggregation.port`, `interfaces[].bridge.port[].name` | The ports of a bond or bridge. |
| `interfaces[].ipv4`, `interfaces[].ipv6` | `enabled`, `dhcp`, `autoconf` and `address`. |
| `routes.config[]` | `destination`, `next-hop-address`, `next-hop-interface` and `state`. A zero-prefix destination is a default route. |
| `dns-resolver.config.server` | The name servers. |

- **NETWORKS-21** If the NMState of a `MachineNetworkConfig` breaks the shape of the
  table, for example with a duplicate interface name or an interface without
  `type`, `validate` MUST refuse it.
- **NETWORKS-22** If the NMState of a `MachineNetworkConfig` holds a static address
  in `ipv4.address` or `ipv6.address`, `validate` MUST refuse it.
- **NETWORKS-23** If a static address is assigned to an interface whose
  family is disabled or uses DHCP or autoconfiguration, `validate` MUST refuse
  the Machine.
- **NETWORKS-24** If two interfaces bind to one NIC, or an `interfaceMatches`
  entry names no available ethernet interface, `validate` MUST refuse the
  Machine.
- **NETWORKS-25** Where Bootwright installs the operating system of a
  Machine, if an available ethernet interface binds to no NIC, `validate` MUST
  refuse the Machine.

An ethernet interface binds to the NIC of its `interfaceMatches` entry, else
to the NIC of its own name.

- **NETWORKS-26** Where a `MachineNetworkConfig` declares `dns`, Bootwright MUST put
  the addresses of the listed servers, in the order listed, into
  `dns-resolver.config.server` of the composed NMState.
- **NETWORKS-27** If a `MachineNetworkConfig` declares `dns` and its NMState holds
  `dns-resolver.config.server`, `validate` MUST refuse it.

Without `dns`, the resolver stays as the NMState says.

### Networks and clusters

- **NETWORKS-28** If a Network of `clusterNetworkRefs` of a `CephCluster`
  overlaps a Network of its `publicNetworkRefs`, `validate` MUST refuse the
  cluster.
- **NETWORKS-29** If a pod network or a service network of an
  `OpenShiftCluster` overlaps the `cidr` of any Network, `validate` MUST
  refuse the cluster. Include omitted pod and service ranges using the
  install address family. Reject overlapping cluster ranges and host prefixes
  outside the pod prefix and address width.

### Managed libvirt Networks

- **NETWORKS-30** If `libvirt.providerRef` names a `MachineProvider` without a
  libvirt arm, `validate` MUST refuse the Network.
- **NETWORKS-31** If `libvirt.hostAddress` lies outside the `cidr` of its
  family, breaks NETWORKS-3, or is missing where the Network declares no
  `gateway`, `validate` MUST refuse the Network, unless `libvirt.hostAddressing`
  is `none` (NETWORKS-36).
- **NETWORKS-32** If two managed Networks on one hypervisor Machine name the
  same `bridge` or a bridge of a provider, or have overlapping prefixes there,
  `validate` MUST refuse both.

The tagged managed Networks of one provider may share one trunk.

- **NETWORKS-33** If a tagged managed Network declares `ipv6`, an `mtu` other
  than 1500, a `bridge` with a dot, a leg name longer than 15 characters, or
  the `vlan` of another Network on its trunk, `validate` MUST refuse it.
- **NETWORKS-34** If `libvirt.taggedNetworkRefs` names the Network itself or
  a Network without `vlan`, or `libvirt.routedNetworkRefs` names anything but
  another tagged managed Network of the same provider, `validate` MUST refuse
  the Network.

- **NETWORKS-36** Where `libvirt.hostAddressing` is `none`, the Network is
  carried to guests without an address, a route or a service of the
  hypervisor Machine. `validate` MUST refuse the Network unless it declares
  `vlan`, `libvirt.forward: none`, no `libvirt.hostAddress` and no
  `libvirt.routedNetworkRefs`; MUST refuse another managed Network that names
  it in `libvirt.routedNetworkRefs`; and MUST refuse the hypervisor Machine
  of its provider that declares an address in its `cidr`, or a managed service
  on that Machine whose `bindAddress` or endpoint address lies in it. A gateway
  of the Network describes an external router and never becomes a host
  address. A guest may still declare addresses in the Network.

A virtual machine can send any VLAN tag on the bridge of a managed Network.
Use managed Networks for labs only.

## Scenarios

### NETWORKS-S1 A valid address

Proves: NETWORKS-7, NETWORKS-9, NETWORKS-11, NETWORKS-16, NETWORKS-19.

- Given the Network `machine-east` (VLAN 101, `192.0.2.64/26`, gateway
  `192.0.2.65`, site `dc1`)
- And a Machine of site `dc1` with the MachineNetworkConfig `machine-east` and the
  one address `192.0.2.70` on `bond0.101`
- When the operator runs `bootwright validate`
- Then Bootwright accepts the Machine
- And the interface gets the prefix length 26
- And `192.0.2.70` is the install address

### NETWORKS-S2 An address of another site

Proves: NETWORKS-7.

- Given the Network `machine-west` (site `dc2`, `192.0.2.192/26`)
- And a Machine of site `dc1` with the address `192.0.2.200`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `networks.invalid`
- And the message names NETWORKS-7, the Machine and `machine-west`

### NETWORKS-S3 A wrong VLAN id

Proves: NETWORKS-11.

- Given a Machine with the address `192.0.2.70` on an interface `bond0.200`
  whose `vlan.id` is 200
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `networks.invalid`
- And the message names the interface, id 200 and `machine-east` with
  `vlan: 101`

### NETWORKS-S4 The MTU is a capability

Proves: NETWORKS-14, NETWORKS-15.

- Given the Network `ceph-public` with `mtu: 9000`
- And a Ceph Machine with the MachineNetworkConfig `ceph-network`, whose `bond0.200`
  has `mtu: 9000` and an address in `ceph-public`
- When the operator runs `bootwright validate`
- Then Bootwright accepts the Machine
- And an interface with `mtu: 9000` and an address in `machine-east`
  (`mtu: 1500`) is refused with `networks.invalid`
- And an interface without `mtu` keeps 1500: Bootwright never copies 9000 to
  it

### NETWORKS-S5 Two Networks on one VLAN

Proves: NETWORKS-6.

- Given the Network `ceph-cluster` (sites `dc1`, `dc2`) changed to `vlan: 101`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `networks.invalid`
- And the message names `ceph-cluster` and `machine-east`

### NETWORKS-S6 The install address of a Ceph Machine

Proves: NETWORKS-16, NETWORKS-17.

- Given a Ceph Machine with one address in `ceph-public` on `bond0.200`, one
  in `ceph-cluster` on `bond0.201`, and a default route only on `bond0.200`
- When the operator runs `bootwright validate`
- Then the address on `bond0.200` is the install address
- And without that default route and without
  `spec.network.installAddressRef`, Bootwright refuses with
  `networks.invalid`

### NETWORKS-S7 A Ceph cluster network that overlaps its public network

Proves: NETWORKS-28.

- Given the `CephCluster` `ceph-stretch` with `publicNetworkRefs` that name
  `ceph-public` (`198.51.100.0/24`) and `clusterNetworkRefs` that name
  `ceph-cluster`
- And `ceph-cluster` changed to `198.51.100.128/25`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `networks.invalid`
- And the message names `ceph-stretch`, `ceph-cluster` and `ceph-public`

### NETWORKS-S8 Duplicate assignments before first boot

Proves: NETWORKS-7, NETWORKS-35.

- Given two Machines assigning the same IP on one Network
- When the operator selects either Machine
- Then validation refuses both assignments before a write
- And the same IP on disjoint Networks at isolated sites is legal

### NETWORKS-S9 One template, different NICs

Proves: NETWORKS-21, NETWORKS-24, NETWORKS-25.

- Given two Machines that use one MachineNetworkConfig
- When the second Machine lacks an ethernet NIC required by the template
- Then validation identifies the Machine and refuses the unmatched interface

### NETWORKS-S10 A VLAN changes

Proves: NETWORKS-5.

- Given a managed bridge and an external Network
- When the operator changes the VLAN of each
- Then the plan blocks the immutable bridge change
- And revalidates the external declaration without configuring its switch

### NETWORKS-S11 A tagged Network without a host address

Proves: NETWORKS-31, NETWORKS-36.

- Given a tagged managed Network `staging` with `libvirt.hostAddressing: none`
  and `forward: none`
- When a guest declares an address inside its `cidr`
- Then validation accepts the guest
- And it refuses `hostAddressing: none` on an untagged Network, with a
  `hostAddress`, with `forward: nat`, or named by a `routedNetworkRefs`
- And it refuses an address of the hypervisor Machine in the `cidr`

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `networks.invalid` | refused | NETWORKS-1, NETWORKS-2, NETWORKS-3, NETWORKS-4, NETWORKS-6, NETWORKS-10, NETWORKS-11, NETWORKS-12, NETWORKS-13, NETWORKS-15, NETWORKS-17, NETWORKS-18, NETWORKS-19, NETWORKS-21, NETWORKS-22, NETWORKS-23, NETWORKS-24, NETWORKS-25, NETWORKS-27, NETWORKS-28, NETWORKS-29, NETWORKS-30, NETWORKS-31, NETWORKS-32, NETWORKS-33, NETWORKS-35, NETWORKS-36: a Network, MachineNetworkConfig or a Machine's interfaces break a rule of this file; the message names the rule and both objects | Correct the field that the message names in `blueprint`, run `bootwright git update`, then run `bootwright validate`. |

## Fields

### Network

A Network represents one layer-2 network. Adding or removing `libvirt`
changes ownership and is immutable. For a managed Network, `vlan`, `mtu`,
`ipv4` and `ipv6` are also immutable. Treat `siteRefs` as a set.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.vlan` | integer, 1 to 4094 | no | none | live | The 802.1Q VLAN id. Absent: the network is untagged. |
| `spec.mtu` | integer, 576 to 65536 | no | 1500 | live | The MTU capability of the network. |
| `spec.siteRefs` | list of strings | no | every site | live | The sites that reach the network. |
| `spec.ipv4` | object | no | none | live | The IPv4 subnet. |
| `spec.ipv4.cidr` | string | yes with `ipv4` | | live | The IPv4 prefix. |
| `spec.ipv4.gateway` | string | no | none | live | The IPv4 gateway. |
| `spec.ipv6` | object | no | none | live | The IPv6 subnet. |
| `spec.ipv6.cidr` | string | yes with `ipv6` | | live | The IPv6 prefix. |
| `spec.ipv6.gateway` | string | no | none | live | The IPv6 gateway. |
| `spec.libvirt` | object | no | none | immutable | Present: Bootwright manages the network ([providers](providers.md)). Absent: the network exists outside Bootwright. |
| `spec.libvirt.providerRef` | string | yes with the arm | | immutable | The `MachineProvider` with a libvirt arm. |
| `spec.libvirt.bridge` | string | yes with the arm | | immutable | The bridge name. With `vlan`, the trunk bridge. |
| `spec.libvirt.forward` | string | no | `nat` | immutable | `nat` or `none`. With `vlan`, whether traffic of the leg is masqueraded. |
| `spec.libvirt.hostAddressing` | string | no | `static` | immutable | `static` or `none`. `none` gives the leg of a tagged Network no host address, route or NAT, for layer-2 carriage to guests (NETWORKS-36). |
| `spec.libvirt.hostAddress` | string | no | the IPv4 `gateway`, else the IPv6 `gateway` | immutable | The address of the hypervisor Machine on the bridge, or on the leg. Forbidden with `hostAddressing: none`. |
| `spec.libvirt.taggedNetworkRefs` | list of strings | no | none | immutable | Networks with `vlan` that virtual Machines may stack on this bridge. |
| `spec.libvirt.routedNetworkRefs` | list of strings | no | none | immutable | With `vlan`, the tagged managed Networks of the same provider that the hypervisor Machine routes to and from this one. |

### MachineNetworkConfig

The NMState template and the DNS servers of a Machine. Every field is
`initial`: Bootwright uses it when it installs the Machine.

```yaml
# excerpt of examples/cloud-platform/input-files/infra/network-configs/machine-east.yaml
apiVersion: bootwright.io/v1alpha1
kind: MachineNetworkConfig
metadata:
  name: machine-east

spec:
  dns:
    - serverRef: default-01
    - serverRef: default-02

  nmstate:
    interfaces:
      - name: eno1
        type: ethernet
        state: up
        controller: bond0
        ipv4:
          enabled: false

      - name: eno2
        type: ethernet
        state: up
        controller: bond0
        ipv4:
          enabled: false

      - name: bond0
        type: bond
        state: up
        link-aggregation:
          mode: active-backup

          port:
            - eno1
            - eno2
        ipv4:
          enabled: false

      - name: bond0.101
        type: vlan
        state: up
        mtu: 1500
        vlan:
          base-iface: bond0
          id: 101
        ipv4:
          enabled: true
          dhcp: false

    routes:
      config:
        - destination: 0.0.0.0/0
          next-hop-address: 192.0.2.65
          next-hop-interface: bond0.101
```

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.dns` | list | no | none | initial | The DNS servers, in order. |
| `spec.dns[].serverRef` | string | yes | | initial | The `DNSServer`. |
| `spec.dns[].endpointRef` | string | no | | initial | One endpoint of a managed DNSServer. Required when it has several ([services](services.md)); refused for an external one. |
| `spec.nmstate` | map | yes | | initial | The native NMState desired state. NETWORKS-20 says what Bootwright reads. |
