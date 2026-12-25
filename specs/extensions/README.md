# Extensions of the build

One row for each product that Bootwright can handle. What an extension is and holds is
in [extensions](../core/extensions.md). To work on a product, read its row, the
`README.md` in `extensions/<name>/`, and then its spec.

An object selects a product with `extension: <name>`.

| Kind | Extension | Product | Specs |
| --- | --- | --- | --- |
| `MachineProvider` | `redfish` | Physical machines behind a hardware controller that speaks Redfish | [redfish](redfish/redfish.md) |
| | `kubevirt` | Virtual machines on a Kubernetes cluster | [kubevirt](kubevirt/kubevirt.md) |
| `MachineOS` | `rhel` | Red Hat Enterprise Linux | [rhel](rhel/rhel.md) |
| `ArtifactServer` | `nginx` | A file server in a container on the controller | [nginx](nginx/nginx.md) |
| `KubernetesCluster` | `openshift` | OpenShift, and its operators for add-ons | [install](openshift/install.md), [operators](openshift/operators.md) |
| `StorageCluster`, and `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket` in it | `ceph` | Ceph, upstream | [cluster](ceph/cluster.md), [resources](ceph/resources.md) |
| | `ibm-ceph` | IBM Storage Ceph. It extends `ceph`. | [ibm-ceph](ibm-ceph/ibm-ceph.md) |
| `GitServer`, `GitRepository` | `gitlab` | GitLab | [gitlab](gitlab/gitlab.md) |
| `GitOpsEngine` | `argocd` | Argo CD | [argocd](argocd/argocd.md) |

An extension without a kind only has programs that steps of
[add-ons](../addons/README.md) name.
