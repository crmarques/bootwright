# Networks: scenarios

Rules: [networks](networks.md).

The scenarios use these Networks:

| Network | VLAN | CIDR | Gateway | Sites | MTU |
| --- | --- | --- | --- | --- | --- |
| `machine-east` | 101 | `192.0.2.64/26` | `192.0.2.65` | `dc1` | 1500 |
| `machine-west` | | `192.0.2.192/26` | | `dc2` | 1500 |
| `store-public` | 200 | `198.51.100.0/24` | | `dc1`, `dc2` | 9000 |
| `store-cluster` | 201 | `203.0.113.0/24` | | `dc1`, `dc2` | 9000 |

### NETWORKS-S1 A valid address

Proves: NETWORKS-7, NETWORKS-9, NETWORKS-11, NETWORKS-16, NETWORKS-19.

- Given a Machine of site `dc1` with the MachineNetworkConfig `machine-east`
  and the one address `192.0.2.70` on `bond0.101`
- When the operator runs `bootwright validate`
- Then Bootwright accepts the Machine
- And the interface gets the prefix length 26
- And `192.0.2.70` is the install address

### NETWORKS-S2 An address of another site

Proves: NETWORKS-7.

- Given a Machine of site `dc1` with the address `192.0.2.200`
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

- Given `store-01`, whose `bond0.200` has `mtu: 9000` and an address in
  `store-public`
- When the operator runs `bootwright validate`
- Then Bootwright accepts the Machine
- And an interface with `mtu: 9000` and an address in `machine-east` is
  refused with `networks.invalid`
- And an interface without `mtu` keeps 1500: Bootwright never copies 9000 to
  it

### NETWORKS-S5 Two Networks on one VLAN

Proves: NETWORKS-6.

- Given `store-cluster` changed to `vlan: 101`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `networks.invalid`
- And the message names `store-cluster` and `machine-east`

### NETWORKS-S6 The install address of a machine with two networks

Proves: NETWORKS-16, NETWORKS-17.

- Given `store-01` with one address in `store-public` on `bond0.200`, one in
  `store-cluster` on `bond0.201`, and a default route only on `bond0.200`
- When the operator runs `bootwright validate`
- Then the address on `bond0.200` is the install address
- And without that default route and without
  `spec.network.installAddressRef`, Bootwright refuses with
  `networks.invalid`

### NETWORKS-S8 Duplicate assignments before the first boot

Proves: NETWORKS-7, NETWORKS-35.

- Given two Machines that assign the same IP on one Network
- When the operator selects either Machine
- Then validation refuses both assignments before a write
- And the same IP on separate Networks at isolated sites is legal

### NETWORKS-S9 One template, different NICs

Proves: NETWORKS-21, NETWORKS-24, NETWORKS-25.

- Given two Machines that use one MachineNetworkConfig
- When the second Machine lacks an ethernet NIC that the template needs
- Then validation names the Machine and refuses the unmatched interface

### NETWORKS-S10 A VLAN changes

Proves: NETWORKS-5, NETWORKS-37.

- Given a managed Network and an external one
- When the operator changes the VLAN of each
- Then the plan blocks the immutable change of the managed Network
- And Bootwright checks the external declaration again and configures no
  switch

### NETWORKS-S12 A managed Network in use

Proves: PROVIDERS-21, PROVIDERS-29, PROVIDERS-30.

- Given a managed Network with an attached machine
- When a change of the Network needs a restart, or a removal finds the machine
  attached right before it acts
- Then Bootwright blocks the Network with `safety.machine-on` and changes
  nothing
- And a `destroy` while a machine of another owner uses the Network is refused
  with `destroy.in-use`

### NETWORKS-S13 A cluster range that overlaps a Network

Proves: NETWORKS-29.

- Given `east` without a declared pod range, and a Network whose `cidr` lies in
  the default pod range
- When the operator runs `bootwright validate`
- Then Bootwright refuses `east` with `networks.invalid` and names both

### NETWORKS-S14 A network that no provider makes

Proves: NETWORKS-39, NETWORKS-5.

- Given an extension `demo-net` with an implementation of the interface
  `Network`, and a Network `storage` with `extension: demo-net`
- When a physical Machine attaches to `storage`
- Then Bootwright creates `storage` before the install of that Machine
- And a Network with both `providerRef` and `extension` is refused
