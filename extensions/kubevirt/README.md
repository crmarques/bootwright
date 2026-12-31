# kubevirt

Virtual machines on a Kubernetes cluster with KubeVirt. It serves `MachineProvider` with
`extension: kubevirt`. The rules are in `specs/extensions/kubevirt/kubevirt.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Machines | One `VirtualMachine` per Machine, with one empty root disk and one or more NICs |
| Networks | A `ClusterUserDefinedNetwork` with the topology `Localnet`, or a `NetworkAttachmentDefinition`. One untagged Network per NIC. |
| Start | From a CD-ROM that Bootwright uploads into a volume of this machine |
| Moves | The definition allows live migration between nodes |
| Capture | Profile, attachments and declared MAC addresses |
| Not | Data disks, Secure Boot, a TPM, snapshots, changes of size, several VLANs on one NIC |

## What it needs

- A host cluster with KubeVirt, CDI and a storage class that offers `ReadWriteMany`. It
  is a `KubernetesCluster` of the input. When Bootwright builds it, name the
  capabilities of its add-ons in `config.requires`. When others run it, give its login
  in `kubeconfigRef`.
- A login that may create a namespace, virtual machines, data volumes and upload tokens,
  and may read nodes, storage classes, networks and the ingress authority.
- A route from the controller to the API and to the ingress of the host cluster.
- Storage for each root disk and, during the install, for one copy of the medium per
  machine.
- No `virtctl`: Bootwright sends the medium itself, and the runbook does it with `curl`.

## Owner mark

The annotation `bootwright.io/owner` on each `VirtualMachine`, `DataVolume` and on a
namespace that Bootwright created. The record also holds the UID of the machine. The
annotation `bootwright.io/started` says that a machine started from a medium before.

## After a failure

A machine that started from a medium before gets a new, empty root disk before the next
start. Else its firmware would start what the earlier try wrote. This happens only while
the machine or its cluster is built, never to a finished one.

## Without Bootwright

Nothing on the host cluster depends on Bootwright. Use the console, or:

| Task | Command |
| --- | --- |
| See the machines | `oc get vm,vmi,dv,pvc -n <namespace>` |
| Start, stop, console | `virtctl start <machine>`, `virtctl stop <machine>`, `virtctl console <machine>`. After a shutdown from inside, the host cluster starts the machine again. |
| Move to another node | `virtctl migrate <machine>` |
| Restore | Bootwright makes no backup of a machine. The cluster on these machines has [its own restore](../openshift/README.md). |
| More CPU or memory | Edit `spec.template.spec.domain`, then restart the machine. Change the profile in the input too. |

Keep the annotation. Without it, Bootwright takes the machine for one of others and
refuses `destroy`.

## What the host cluster does to the machines

| When | What happens | What you need for it |
| --- | --- | --- |
| A node is drained, as each update of the host cluster does with one node after the other | Its machines move to other nodes while they run. Their network is gone for some seconds. | Room on another node. With the spread `required` also one node more than machines of this role: else the drain waits for ever, and the update with it. With `preferred` it goes on, but afterwards two of these machines can be on one node. Nothing moves them back: do it with `virtctl migrate`. |
| A node fails or restarts, and comes back | Its machines start again, there or on another node, one to three minutes after it is back. | Nothing |
| A node fails and stays away | Its machines stay off. For the host cluster they still run, so `read` says `on`: it cannot know whether the node still writes to their disks. | Something that proves that the node is off: the Node Health Check operator with a way to turn a node off, or you (below). With `required`, also a free node. |
| The whole host cluster loses its power | Each machine that was on starts again when the storage and KubeVirt are back. | Nothing |
| You turn the whole host cluster off | A shutdown from inside is not enough: the host cluster starts the machine again. | First turn off the cluster in the machines with `virtctl stop`, and start it with `virtctl start` afterwards. |

When a node is gone for good or for long, first make sure that it is off, for example
through its BMC. Then tell the host cluster:

```
oc adm taint node <node> node.kubernetes.io/out-of-service=nodeshutdown:NoExecute
```

The machines then start on other nodes
([Kubernetes](https://kubernetes.io/docs/concepts/cluster-administration/node-shutdown/#non-graceful-node-shutdown)).
Take the taint away, with a `-` at the end, before the node comes back. Never set it for a
node that can still run: two processes would write to one disk.

## What `destroy` leaves

The namespace, also when Bootwright created it, with its labels. Everything on the host
cluster that the provider only names: networks, storage classes, add-ons. The machine,
its root disk and its medium are gone, with all data on them.

## Vendor tools and APIs

| Used for | Tool or resource | Document |
| --- | --- | --- |
| The machine and its life | `VirtualMachine`, `runStrategy`, `start` and `stop` | [Run strategies](https://kubevirt.io/user-guide/compute/run_strategies/), [API](https://kubevirt.io/api-reference/) |
| Disks | `DataVolume` with `spec.storage` | [CDI data volumes](https://github.com/kubevirt/containerized-data-importer/blob/main/doc/datavolumes.md) |
| Medium | `UploadTokenRequest`, the upload service of CDI | [CDI upload](https://github.com/kubevirt/containerized-data-importer/blob/main/doc/upload.md) |
| Networks | Multus, `Localnet` | [Interfaces and networks](https://kubevirt.io/user-guide/network/interfaces_and_networks/) |

All objects are written with server-side apply, except the namespace: it is only created,
because several machines can need it at the same time.

## Not proved yet

No OpenShift has run this extension. A lab had the versions of OpenShift Virtualization
4.22 instead: KubeVirt 1.8.4 and CDI 1.65.0 on Kubernetes 1.35 with two nodes, disks on
Ceph with the driver of Data Foundation, networks on a Linux bridge, and the router of
OpenShift 4.22. Every operation worked there, with a small install that turns itself off
or restarts, and so did a further try, live migration, the loss of a node and of all
nodes, and the runbook. By hand came only the authority of the ingress. Open:

- All of it on a real OpenShift, also with the rights of a login that is no administrator
- A `ClusterUserDefinedNetwork` as the network
- A cluster that installs itself on these machines
- A machine that moves between nodes with different CPU models
- A fencing operator that reports a dead node. The taint by hand worked.
- Another host cluster than OpenShift: the authority of the ingress comes from
  `openshift-config-managed/default-ingress-cert`.
