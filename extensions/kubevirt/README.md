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

- The change from `Manual` to `Always` while a machine runs, and a new start after its
  node failed or was shut down in order. Read in the sources of KubeVirt 1.6.
- Whether the host cluster deletes the medium volume when the instance that owns it
  ends.
- Live migration during the install and before the first stop after it.
- A machine that moves between nodes with different CPU models.
- The upload to a real host cluster. The paths, the token and the answers come from the
  sources of CDI and of `virtctl image-upload`.
- Another host cluster than OpenShift: the authority of the ingress comes from
  `openshift-config-managed/default-ingress-cert`.
- The namespace that Bootwright creates. Until now an add-on created it.
- The new root disk for a further try: that KubeVirt makes the data volume again from the
  definition of a machine that is off.
- The runbook followed by a person on a real host cluster. The tests paste it into a real
  `bash` with the real `kubectl`, `jq` and `curl`, against the stand-in for the API.
- Start and stop through `oc replace --raw`, and all of this extension on a real host
  cluster. It ran against a stand-in for the API, with the real `oc` and `kubectl`.
