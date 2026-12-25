# nmstate

Installs the Kubernetes NMState Operator and its one instance. Then the network of nodes
can be declared as `NodeNetworkConfigurationPolicy`. It changes no node by itself. It
delivers `nmstate`, which `node-networks` needs.

| Step | Does |
| --- | --- |
| `operator` | Namespace `openshift-nmstate`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD |
| `instance` | `NMState` `nmstate`, and waits for its webhook: without it the next policy is refused |

## What must exist before

The catalog of `catalogSource` offers the package `kubernetes-nmstate-operator` in
`channel`, with `startingCSV`.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | Nothing. |
| Upgrade | Change `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the new plan: `oc patch installplan <name> -n openshift-nmstate --type merge -p '{"spec":{"approved":true}}'`. `UpgradePending` is normal until then. |
| Restore | The same content from Git |

Vendor: [Kubernetes
NMState](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. A removal deletes the
instance and the operator with its namespace. The CRDs stay, and each node keeps the
network that it has.

## Not proved yet

Channel and CSV come from vendor documents. This package never ran on a cluster.
