# guest-bridge

Gives the virtual machines of one namespace network interfaces on Linux bridges that the
nodes have since their install, for example one on the VLAN for storage and one on the
VLAN of an application. It delivers `guestBridge`.

| Step | Does |
| --- | --- |
| `offered` | The program `check-bridges.py`: each node that takes ordinary pods offers each bridge (CLUSTER-ADDONS-28). It changes nothing. |
| `attachment` | The Namespace with its labels, and one `NetworkAttachmentDefinition` of the type `cnv-bridge` for each entry of `attachments` |

It changes nothing on a node: no interface, no bond, no bridge. The namespace is part of
it, because the virtual machines need it before anything else creates it. The add-on is
`repeatable`: one binding for each namespace. A second binding with the same namespace
stops with `safety.foreign`.

A machine can send only from its own MAC address, unless `macSpoofCheck` is `false`. The
[check](https://github.com/containernetworking/plugins/blob/main/pkg/link/spoofcheck.go)
looks at nothing else. So a virtual IP address works with it when each machine announces it
with its own MAC address, as `keepalived` does by default. One with a MAC address of its
own (VRRP) needs `false`. Turn the check off only for such machines: they can then take
over the MAC address of any other host of the segment.

## What must exist before

- The add-on `openshift-virtualization`.
- Each bridge, on each node that takes ordinary pods. Declare the VLAN and the bridge in
  the `MachineNetworkConfig` of the members, so that the install makes them. A node with
  a taint of your own for other pods does not need them.

A node shows its bridges as resources, and a machine with the attachment asks for one of
them. To see what a node offers:

```
oc get node <name> -o jsonpath='{.status.allocatable}'
```

A bridge there has the name `bridge.network.kubevirt.io/<bridge>`.

## Limits

- The nodes often have all VLANs on one bond. Then machines on such a bridge share the
  bandwidth with the API, with the storage and with etcd. Nothing here limits them: a
  copy job in one machine can slow down the whole cluster. A limit belongs into the
  switch, or the segment gets ports of its own.
- The check finds a bridge by its name. It cannot see to which VLAN the bridge belongs,
  or whether the switch lets this VLAN through.
- The cluster gives no addresses. Each machine brings its own.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Nothing runs. The nodes read the object when a machine starts. |
| Renew, upgrade | Nothing |
| Change | A commit. A running machine keeps its network until it is started again or moved. A new bridge first needs a change of the network of each node, with the tools of the vendor. |
| Restore | The same content from Git, before the virtual machines |

Vendor: [Linux bridge
networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The namespace carries the
options `Prune=false` and `Delete=false`, so Argo CD never deletes it. But `destroy` of
this add-on deletes it with **every virtual machine and disk in it**. The command lists
them first.

## Not proved yet

No OpenShift has seen this package. Its content was applied by hand to Kubernetes 1.35
with KubeVirt 1.8.4 and the network add-ons 0.102.0, the versions of OpenShift
Virtualization 4.22. There the program `check-bridges.py` found the bridge of each node
and named one that was missing. Machines on two nodes reached each other through
`cnv-bridge`, and a machine on a bridge that no node has stayed `Pending` with the name of
this bridge. With the check, a second IP address of a machine worked, and nothing passed
from another MAC address. With `macSpoofCheck: false`, another MAC address passed.

Open: the steps with the engine of a real OpenShift, and bridges that its install made.
