# A localnet secondary network does not reach the outside

- **Rules:** CLUSTER-ADDONS-1, CLUSTER-ADDONS-2, CLUSTER-ADDONS-22, CLUSTER-ADDONS-23,
  CLUSTER-ADDONS-28, CLUSTER-ADDONS-29, CLUSTER-ADDONS-30, PACKAGES-48
- **Source:** read in documents of the vendor and upstream sources; "seen" was seen on
  physical clusters

## The network

- `physicalNetworkName` of the `ClusterUserDefinedNetwork` must be the `localnet` of the
  bridge mapping. **Nobody reports a wrong name:** the machine starts and has no
  network.
- `ipam.mode` is `Enabled` unless you say so, and then needs `subnets`. A virtual
  machine with its own address needs `Disabled`. Then only the MAC is checked, so
  virtual IPs work.
- `subnets` takes at most one CIDR for IPv4 and one for IPv6, and `excludeSubnets` at
  most 25, only beside `subnets`. The cluster never looks whether an address is used
  outside of it.
- The object cannot be changed. A change is a new network with another name.
- For each namespace with the labels, the controller makes a
  `NetworkAttachmentDefinition` with the same name. One made by hand blocks it:
  `SyncError`, "foreign NetworkAttachmentDefinition".
- Two of them on one physical network with the same VLAN break the network.
- A `cnv-bridge` attachment has no controller. A wrong bridge name shows only when a
  machine starts. With the annotation `k8s.v1.cni.cncf.io/resourceName:
  bridge.network.kubevirt.io/<bridge>`, the machine asks for this resource, and only a
  node with the bridge offers it. `status.allocatable` of a node lists its bridges
  (seen with the network add-ons 0.102.0 on plain Kubernetes). Without the bridge, the
  machine stays `Pending`: `Insufficient bridge.network.kubevirt.io/<bridge>`.
- **A machine that waits for its network without a reason:** its instance says only
  `GuestNotRunning`. Look at the events of its pod. `namespace isolation enabled,
  annotation violates permission` means that the attachment is in another namespace.
  OpenShift [sets Multus so](https://github.com/openshift/cluster-network-operator/blob/release-4.22/bindata/network/multus/multus.yaml).
  Only the own namespace, `default` and some of OpenShift itself are allowed (seen with
  these settings on plain Kubernetes).

## The policy of the nodes

- `NodeNetworkConfigurationPolicy` can say success when no node fits (`NoMatchingNode`).
  The result per node is in the enactments: `oc get nnce`.
- NMState tests the gateway and DNS after a change, and takes the change back when the
  test fails. The test asks for `root-servers.net`. Without a way to the internet, set
  `spec.probeConfiguration.dns.host` of the `NMState` object to a name that resolves
  (seen).
- Never change the interface with the default route. A machine network of guests uses a
  mapping on `br-ex`; other mappings stay when you add one. One node at a time:
  `maxUnavailable: 1`.
- An own OVS bridge needs `bridge.allow-extra-patch-ports: true`, else NMState removes
  the ports of OVN.
- An interface that such a bridge took has no host address any more.
- A policy before the CRD and the webhook of the operator fails.
- Deleting a policy leaves the network of the nodes as it is.

## MTU

Each layer has its own: network, VLAN, bridge, guest and the interface below. A wrong
one shows as connections that start and then hang.
