# Add-ons of the build

What an add-on is and how it is written is in [add-ons](../gitops/addons.md). Each one
is a folder `addons/<name>/` with its own `README.md`. An operator can put more into
`addons/` of the input repository.

| Add-on | Gives | Target | Specs |
| --- | --- | --- | --- |
| `nmstate` | Node networks as Kubernetes objects | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `node-networks` | A name for a bridge of the nodes | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `secondary-networks` | Outside networks for selected namespaces | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `guest-bridge` | A bridge of the nodes for virtual machines of one namespace | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `metallb` | Addresses for services of the type `LoadBalancer` | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `ingress-controller` | One more ingress controller, with its own domain, address and certificate | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `ingress-certificate` | A certificate for the applications that other clusters trust | `KubernetesCluster` (`openshift`) | [networks](networks.md) |
| `global-load-balancer` | One address for the applications of several clusters | `KubernetesCluster` (`openshift`) | [load-balancer](load-balancer.md) |
| `cert-manager` | Certificates | `KubernetesCluster` (`openshift`) | None of its own |
| `openshift-virtualization` | Virtual machines on the cluster | `KubernetesCluster` (`openshift`) | [kubevirt](../extensions/kubevirt/kubevirt.md) |
| `fdf-external-ceph` | Storage classes from a Ceph cluster of the same input | `KubernetesCluster` (`openshift`) | [data-foundation](data-foundation.md) |
| `gitlab-operator` | The operator that GitLab needs on each cluster where it can run | `KubernetesCluster` (`openshift`) | [gitlab](../extensions/gitlab/gitlab.md) |
| `gitlab` | GitLab with its database and cache | `KubernetesCluster` (`openshift`) | [gitlab](../extensions/gitlab/gitlab.md) |
| `openshift-gitops` | The engine for the hand-over | `KubernetesCluster` (`openshift`) | [argocd](../extensions/argocd/argocd.md) |
| `acm` | The hub that shows and manages several clusters | `KubernetesCluster` (`openshift`) | [hub-pair](hub-pair.md) |
| `acm-backup-storage`, `acm-backup-schedule` | The backups of a hub, for the other hub of its pair | `KubernetesCluster` (`openshift`) | [hub-pair](hub-pair.md) |
| `acm-member` | A cluster joins a hub | `KubernetesCluster` (`openshift`) | [hub-pair](hub-pair.md) |
| `metro-dr-operator` | The operators that move workloads between two clusters | `KubernetesCluster` (`openshift`) | [metro-dr](metro-dr.md) |
| `metro-dr-pair` | Two clusters stand in for each other, with their volumes | `KubernetesCluster` (`openshift`) | [metro-dr](metro-dr.md) |
| `metro-dr-placement` | The hub places the workloads of a group on one of the two, and moves them with their volumes | `KubernetesCluster` (`openshift`) | [metro-dr](metro-dr.md) |
| `acs` | The operator that watches and protects clusters | `KubernetesCluster` (`openshift`) | [security](security.md) |
| `acs-central` | The central part of it, for several clusters | `KubernetesCluster` (`openshift`) | [security](security.md) |
| `acs-member` | A cluster sends its findings to the central part | `KubernetesCluster` (`openshift`) | [security](security.md) |
| `service-mesh` | Connections between workloads that prove who asks | `KubernetesCluster` (`openshift`) | [mesh](mesh.md) |
| `service-mesh-peers` | One mesh over several clusters | `KubernetesCluster` (`openshift`) | [mesh](mesh.md) |
| `git-content` | A folder of the operator from a platform repository | `KubernetesCluster` | [git](../gitops/git.md) |
| `tuned-profile` | The performance profile of a machine | `Machine` | None of its own |

The name in brackets is the extension that the target must have.
