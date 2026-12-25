# guest-bridge

Gives the virtual machines of one namespace a network interface on a Linux bridge that
the nodes have since their install, for example on the VLAN for storage. It delivers
`guestBridge`.

| Step | Does |
| --- | --- |
| `attachment` | The Namespace with its labels, and one `NetworkAttachmentDefinition` of the type `cnv-bridge` |

The namespace is part of it, because the virtual machines need it before anything else
creates it. A machine can send only from its own MAC address (`macspoofchk`).

## What must exist before

- The add-on `openshift-virtualization`.
- The bridge on every node that runs such machines. Declare it in the network
  configuration of the members, so that the install makes it. **Nothing checks its
  name:** a wrong one shows only when a machine starts, with an error of the network
  plugin.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Nothing runs. The nodes read the object when a machine starts. |
| Renew, upgrade | Nothing |
| Change | A commit. A running machine keeps its network until it is started again or moved. |
| Restore | The same content from Git, before the virtual machines |

Vendor: [Linux bridge
networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on both objects. The namespace carries
the options `Prune=false` and `Delete=false`, so Argo CD never deletes it. But `destroy`
of this add-on deletes it with **every virtual machine and disk in it**. The command
lists them first.

## Not proved yet

This package never ran on a cluster. The type `cnv-bridge` with `macspoofchk` stops
virtual IPs, so do not use it for the network that holds the addresses of a cluster.
