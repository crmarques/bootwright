# Add-ons of this repository

The [add-ons](../gitops/packages.md) of this repository, one folder each in
`addons/<name>/`. An add-on is content for a target. It belongs to no
[extension](../extensions/README.md), also when it installs a product that has
one.

An add-on with a target in brackets fits only objects of that extension
([PACKAGES-3](../gitops/packages.md)).

| Add-ons | Target | Specs |
| --- | --- | --- |
| `nmstate`, `node-networks`, `secondary-networks`, `guest-bridge`, `user-defined-networks`, `metallb`, `cert-manager`, `openshift-virtualization` | `KubernetesCluster` (`openshift`) | [networks](networks.md), [decisions](decisions.md) |
| `network-policies`, `git-content` | `KubernetesCluster` | [networks](networks.md) |
| `global-load-balancer` | `KubernetesCluster` (`openshift`) | [load-balancer](load-balancer.md) |
| `rhel-hostname`, `rhel-ssh-sources`, `rhel-time-sync`, `rhel-update`, `tuned-profile` | `Machine` | [updates](../extensions/rhel/updates.md) |
| `openshift-release` | `KubernetesCluster` (`openshift`) | [releases](../extensions/openshift/releases.md) |
| `ceph-upgrade` | `StorageCluster` (`ceph`) | [changes](../extensions/ceph/changes.md) |
| `gitlab`, `gitlab-services` | `KubernetesCluster` (`openshift`) | [gitlab](../extensions/gitlab/gitlab.md) |
| `gitea` | `KubernetesCluster` (`openshift`) | [gitea](../extensions/gitea/gitea.md) |
| `openshift-gitops` | `KubernetesCluster` (`openshift`) | [argocd](../extensions/argocd/argocd.md) |
| `acm`, `acm-backup-schedule`, `acm-backup-storage`, `acm-ceph-backup-storage`, `acm-passive-sync` | `KubernetesCluster` (`openshift`) | [acm](../extensions/acm/acm.md) |
| `acm-gitops-registration` | `Fleet` | [acm](../extensions/acm/acm.md) |
| `fdf-external-ceph`, `fdf-external-import`, `fdf-dr-hub` | `KubernetesCluster` (`openshift`) | [data-foundation](../extensions/data-foundation/data-foundation.md) |
| `fdf-dr-protection`, `fdf-metro-dr` | `Fleet` | [data-foundation](../extensions/data-foundation/data-foundation.md) |
