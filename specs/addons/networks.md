# Networks of a cluster

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`, `PACKAGES-48`)
- **Owns:** The add-ons `nmstate`, `node-networks`, `secondary-networks`, `guest-bridge`,
  `metallb`, `ingress-controller` and `ingress-certificate`: what they change on a running
  cluster, and what proves it
- **Related:** [add-ons](../gitops/addons.md),
  [operators](../extensions/openshift/operators.md), [networks of the
  input](../infra/networks.md), [OpenShift install](../extensions/openshift/install.md)
- **Background:** `knowledge_base/openshift/secondary-networks.md`,
  `knowledge_base/openshift/metallb.md`

## Model

A cluster is installed with the network of its nodes. These add-ons give virtual
machines, pods and services a way to networks outside of the cluster.

```
 physical network                    node                          cluster
 machine VLAN ───── bond ── br-ex ──(node-networks: name)──► secondary-networks ─► VMs, pods
 other VLAN ─────── bond.N ── Linux bridge of the install ──► guest-bridge ───────► VMs
 a VLAN ◄────────── ARP ─── speaker on each node ◄────────── metallb: LoadBalancer
                                                              ▲ address
                                                             ingress-controller ◄─ routes
```

| Add-on | Object | What it does on the nodes |
| --- | --- | --- |
| `nmstate` | `NMState` | Starts one pod per node that can change its network |
| `node-networks` | `NodeNetworkConfigurationPolicy` | Gives an Open vSwitch bridge a name (bridge mapping). Creates no interface. |
| `secondary-networks` | `ClusterUserDefinedNetwork`, `Localnet` | Nothing. OVN-Kubernetes uses the name. |
| `guest-bridge` | `NetworkAttachmentDefinition` | Nothing. The bridge is there since the install. |
| `metallb` | `IPAddressPool`, `L2Advertisement` | One node answers for each address of a service |
| `ingress-controller` | `IngressController`, one Secret | Nothing. Its pods are on the pod network. |
| `ingress-certificate` | One field of the controller `default`, one Secret | Nothing. The pods of the ingress start again, one after the other. |

A segment is a VLAN with a Linux bridge, part of the network configuration of the
members. So it exists since the install, and no add-on has to change a live interface.
A new segment for a running cluster is a change of its nodes, which a person makes with
the tools of the vendor.

Everything but the certificates and the controller `default` goes to Git at the hand-over.
`guest-bridge` and `ingress-controller` are `repeatable`: one binding for each namespace,
and one for each controller.

### What can go wrong

- **One bond for everything.** Often all segments are VLANs of the bond that also
  carries the API, etcd and the storage. No add-on here limits any traffic. A busy
  service or virtual machine can slow down the storage and the API of the whole
  cluster. Only the switch, or ports of its own for a segment, prevent that.
- **No way back.** The answer of a service leaves its node by the default route, also
  when the request came in by another segment. In a segment where the nodes have no
  address, a pool needs a route back, for example one by the source address. No add-on
  here makes one.
- **Two answers for one address.** Nothing on the clusters notices when two of them
  announce the same address. Name the `Network` of each pool, so that `validate` does.

### What "Not proved yet" means

None of these add-ons ever ran on a cluster. The part "Not proved yet" of each
`README.md` names what rests only on documents, on a render, or on a fake API. The
programs find some of it at the first `apply`: a missing bridge, a pool that gives no
address, or another certificate than the declared one. For the rest, try the add-on on a cluster that nobody
needs.

## Rules

- **CLUSTER-ADDONS-25** None of these add-ons MUST create, change or take over an
  interface, a bond or a bridge of a node. The install makes them from the
  `MachineNetworkConfig`: for each segment a VLAN on the bond, and a Linux bridge on it
  when guests need the segment.

### Node networks

- **PACKAGES-48** `node-networks` MUST change one node after the other. It MUST NOT
  create, change or take over an interface, an address or a route of a node.
- **CLUSTER-ADDONS-2** The default route of a node MUST stay on the machine network. A
  network for storage uses a bridge that the install made.
- **CLUSTER-ADDONS-21** Two mappings of one binding MUST NOT name the same bridge. The
  chart fails, and nothing is applied.
- **CLUSTER-ADDONS-22** The step `enacted` MUST be done only when each policy is
  `Available` and has, for each node of the cluster, one enactment that is `Available`.
  A policy reports success also when it reached no node. A node that takes a change back
  ends the step with its name and the reason of the enactment.
- **CLUSTER-ADDONS-30** With `probeDNSName`, the `NMState` object MUST name it as the
  host that a changed node asks its DNS server for. Without it, the field stays absent,
  and the default of the product holds.

### Networks for virtual machines

- **CLUSTER-ADDONS-1** A secondary network MUST reach only the namespaces that have all
  its labels.
- **CLUSTER-ADDONS-29** A secondary network MUST give no addresses. The machines bring
  their own.
- **CLUSTER-ADDONS-23** The step `created` MUST be done only when each network reports
  `NetworkCreated`, and each namespace with its labels has the
  `NetworkAttachmentDefinition` of that network.
- **CLUSTER-ADDONS-28** The step `offered` of `guest-bridge` MUST be done only when each
  node that takes ordinary pods offers each bridge of `attachments`. The proof is the
  resource in its `status.allocatable` for which a machine with this attachment asks.
- **CLUSTER-ADDONS-24** The namespace that `guest-bridge` creates holds virtual
  machines. So it MUST carry the options `Prune=false` and `Delete=false` of the engine.

### Addresses for services

- **CLUSTER-ADDONS-26** `metallb` MUST announce a pool only on its `interfaces`, and
  without them on every one. A pool with `serviceAllocation` gives an address by itself
  only to the services that fit it.

### More ingress controllers

- **CLUSTER-ADDONS-31** `ingress-controller` MUST add an `IngressController` that serves
  only routes with all `routeLabels`, and with `namespaceLabels` only those in namespaces
  with all of these. It MUST NOT change the one with the name `default`.
- **CLUSTER-ADDONS-32** The step `answers` MUST be done only when the controller is
  `Available`, its Service has an address of `addressPool`, and exactly `address` when
  that is given, and port 443 there shows the certificate of `tls` for a name of
  `domain`. An address of another pool ends the step at once. When this computer gets no
  connection for 5 minutes, the step gives a note and is done, because a segment can be
  closed for it.

### The certificate of the applications

- **CLUSTER-ADDONS-65** Before `ingress-certificate` writes anything, it MUST prove that the
  certificate is for the domain of the applications, fits its key, and leads to a root that
  the cluster trusts (`trust.tls-verification-failed`). Its Secret MUST hold the certificate,
  every authority between and this root at the end, in this order: OpenShift gives them to
  every pod as the trust for the ingress. What the input lacks comes from the trust of the
  cluster. Beside the Secret, it changes nothing but `spec.defaultCertificate` of the
  controller `default`, and only while this names no certificate of others
  (`safety.foreign`). It is done when every pod of the controller has the certificate and a
  name of this domain shows it. The removal takes the field away and leaves the controller.

## Kinds

- `Addon`: `addons/<name>/addon.yaml`, with the inputs of each one
