# Extensions of this repository

The extensions that Bootwright ships, listed in `extensions/bundle.yaml`. They
follow the same rules as any other ([extensions](../core/extensions.md)). To
work on a product, read its row and then its spec files only. When the code of
an extension moves to `extensions/<name>/` ([migration](../migration.md)), its
specs move with it, to `extensions/<name>/specs/`. No file there links out of
the folder: it names a core rule by its ID and a core file as code.

An object selects one with `extension: <name>`. The kinds are the same for all
([kinds](../api/kinds.md)).

| Kind | Extensions | Specs |
| --- | --- | --- |
| `MachineProvider`, for virtual machines | `libvirt` on one KVM host | [libvirt](libvirt/libvirt.md) |
| | `kubevirt` on a Kubernetes cluster, OpenShift Virtualization included | [kubevirt](kubevirt/kubevirt.md) |
| | `vsphere` in vCenters | [vsphere](vsphere/vsphere.md), [decisions](vsphere/decisions.md) |
| `MachineProvider`, for physical machines | `redfish` | [redfish](redfish/redfish.md), [decisions](redfish/decisions.md) |
| | `emulated-baremetal`, physical hosts for a lab. It extends `redfish` and requires `libvirt` | [emulated-baremetal](emulated-baremetal/emulated-baremetal.md), [decisions](emulated-baremetal/decisions.md) |
| `MachineOS` | `rhel` | [install](rhel/install.md), [updates](rhel/updates.md), [vendor tools](rhel/vendor-tools.md), [decisions](rhel/decisions.md) |
| `Network` | None that configures a network product: such a network is only described (DEC-199). A provider with the feature `network` makes virtual ones: `libvirt` | [libvirt](libvirt/libvirt.md) |
| `ArtifactServer` | `nginx` | [nginx](nginx/nginx.md) |
| `DNSServer` | `dnsmasq` | [dnsmasq](dnsmasq/dnsmasq.md) |
| `NTPServer` | `chrony` | [chrony](chrony/chrony.md) |
| `Proxy` | `squid` | [squid](squid/squid.md) |
| `LoadBalancer` | `haproxy`, on one Machine, or with keepalived on several | [haproxy](haproxy/haproxy.md), [decisions](haproxy/decisions.md) |
| `Registry` | `distribution`, small, for a mirror | [distribution](distribution/distribution.md) |
| | `mirror-registry`, for the images of Red Hat and of IBM, set up by Red Hat's installer. Readers can go on during a fill | [mirror-registry](mirror-registry/mirror-registry.md), [decisions](mirror-registry/decisions.md) |
| `KubernetesCluster` | `openshift` | [cluster](openshift/cluster.md), [install](openshift/install.md), [vendor tools](openshift/vendor-tools.md), [releases](openshift/releases.md), [operators](openshift/operators.md), [decisions](openshift/decisions.md) |
| `StorageCluster` and the storage kinds | `ceph`, upstream | [cluster](ceph/cluster.md), [build](ceph/build.md), [access](ceph/access.md), [changes](ceph/changes.md), [resources](ceph/resources.md), [resource-changes](ceph/resource-changes.md), [decisions](ceph/decisions.md) |
| | `ibm-ceph`, IBM Storage Ceph. It extends `ceph` | [ibm-ceph](ibm-ceph/ibm-ceph.md) |
| `GitServer` | `gitlab` | [gitlab](gitlab/gitlab.md), [decisions](gitlab/decisions.md) |
| | `gitea` | [gitea](gitea/gitea.md) |
| `GitOpsEngine` | `argocd` | [argocd](argocd/argocd.md) |
| A gate of an add-on step | `openshift`: an operator upgrade is approved exactly | [operators](openshift/operators.md) |
| | `acm`: the members of a fleet hub are ready | [acm](acm/acm.md) |
| | `data-foundation`: the import of an external Ceph is prepared | [data-foundation](data-foundation/data-foundation.md), [decisions](data-foundation/decisions.md) |
| None: the service extensions require it | `host-services`: a service as containers on a machine | [host-services](host-services/host-services.md) |

`libvirt` and `emulated-baremetal` are the default sources of machines: they
need only a KVM host.

After a cut, the operator confirms that the attempt stopped only for a changing
call that did not complete and whose remote work nobody sees (SAFETY-56,
SAFETY-67).
These calls never need one: `prepare`, `act`, `undo` and `join` of `openshift`,
`prepare` and `inventoryMedium` of `rhel`, and the step of the add-on
`rhel-update`.

`examples/cloud-platform` uses `redfish`, `kubevirt`, `rhel`, `openshift`,
`ibm-ceph`, `nginx`, `gitlab`, `argocd` and the gates. Others run its names,
time, proxies and registries.

## A second product of a family

It costs one small extension, because `extends` supplies the rest:

| New product | Extension | Holds |
| --- | --- | --- |
| Physical machines of one vendor | `<vendor>`, requires `redfish` | `MachineProvider/` with only the operations that differ, for example `boot` |
| OKD | `okd`, requires `openshift` | `KubernetesCluster/` with the sources and defaults that differ |
