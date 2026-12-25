# openshift-virtualization

Installs OpenShift Virtualization (KubeVirt) with its standard settings. It delivers
`virtualization`. The extension `kubevirt` then creates Machines on this cluster.

| Step | Does |
| --- | --- |
| `operator` | Namespace `openshift-cnv`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD. The operator is large: up to 45 minutes. |
| `instance` | `HyperConverged` `kubevirt-hyperconverged` with an empty `spec`, until it is `Available` and not `Degraded` |

## What must exist before

- Nodes with hardware virtualization. On nodes that are virtual machines themselves it
  installs, but starts no machine.
- The catalog of `catalogSource` offers the package `kubevirt-hyperconverged` in
  `channel`, with `startingCSV`.
- For machines that move between nodes: a storage class with `ReadWriteMany` volumes of
  the mode `Block`, for example that of `fdf-external-ceph`.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | It renews its own certificates. |
| Upgrade | First the cluster, then this operator to the same minor release: change `channel` and `startingCSV` in Git, then approve the plan: `oc patch installplan <name> -n openshift-cnv --type merge -p '{"spec":{"approved":true}}'`. Running machines move to other nodes for it. |
| Settings | Fields of `HyperConverged`, in Git |
| Restore | The same content from Git. Machines and their disks need a backup of their own. |

Vendor: [Installing
virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/virtualization/installing).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The product refuses to
go while a virtual machine exists. Remove the machines first.

## Not proved yet

- Channel and CSV come from vendor documents. This package never ran on a cluster.
- The operator writes defaults into the empty `spec`. The engine should show no
  difference, because the content does not name these fields.
- The operator also makes the namespace `openshift-virtualization-os-images`.
  Nobody has seen yet whether it goes when the step `instance` is removed.
