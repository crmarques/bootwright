# node-networks

Gives an Open vSwitch bridge of the nodes a name, with an OVN bridge mapping. Secondary
networks of the cluster (`secondary-networks`) use that name as `physicalNetworkName`.
It creates no interface and changes no address. It delivers `nodeNetworks`.

| Step | Does |
| --- | --- |
| `bridges` | One `NodeNetworkConfigurationPolicy` per entry of `bridges`, one node after the other |
| `enacted` | The program `check-nodes.py`: each policy is `Available`, and each node has an enactment that is `Available` (CLUSTER-ADDONS-22). It changes nothing. |

## What must exist before

- The add-on `nmstate`.
- The bridge on every node. `br-ex` is there since the install and carries the machine
  network. Give each bridge one entry only.

What uses the name shares the bond below the bridge with the API of the cluster, and
often with its storage. Nothing here limits its traffic.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | NMState applies the policies, also after a restart of a node. |
| Renew, upgrade | Nothing. It goes with the operator of `nmstate`. |
| Change | A commit. Then look at `oc get nnce`: the policy itself also reports success when it reached no node. |
| Restore | The same content from Git |

Turn off `selfHeal` for the repository with this content. Else the engine applies a node
network again while a person repairs a node.

When a node cannot reach its gateway, its DNS server or the API after a change, NMState
takes the change back by itself. The enactment of that node then is `Failing` and has
the reason.

Vendor: [Node network
configuration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each policy. A removal deletes the
policies, but the mapping stays on the nodes: NMState never takes back what a deleted
policy did. To remove it, set `state: absent` in the policy first and wait for the
nodes.

## Not proved yet

This package never ran on a cluster. Only a render of the chart and a fake API have
shown it. Look first at the mapping on `br-ex`, and at what a node does when its test
after the change fails.
