# gitlab-operator

Installs the GitLab Operator with its CRD, in the namespace `gitlab-system`. It delivers
`gitlabOperator`. Bind it to each cluster on which GitLab can run: to one, or to every
member of a group. The add-on [gitlab](../gitlab/README.md) then runs GitLab on one of
them.

| Step | Does |
| --- | --- |
| `operator` | The release manifest of the vendor in `k8s/operator/release.yaml`, until the operator runs |

The operator works only in its own namespace. So GitLab, its database and its cache are in
`gitlab-system` too.

The manifest is from the [release
3.6.1](https://gitlab.com/gitlab-org/cloud-native/gitlab-operator/-/releases) of the
operator. The original file has the SHA-256
`10128135eba46ee382df697aa979f71472969d3ddfd1c734844967aef8c2070f`. Only its layout was
changed here. The licence is beside it.

## What must exist before

The add-on `cert-manager`: the manifest holds a `Certificate` for the webhook of the
operator.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Kubernetes keeps the operator running. GitLab works on while it is away. |
| Upgrade | First a new manifest here, on every member of the group. Then the chart version of `gitlab`, in the order of the vendor's upgrade path. |
| Restore | The content again. The operator keeps nothing of its own. |

Vendor: [GitLab Operator](https://docs.gitlab.com/operator/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The namespace has the options
`Prune=false` and `Delete=false`, so Argo CD never deletes it. `destroy` deletes the
namespace **with the volumes of GitLab** that are in it, and the CRD. It lists the volumes
before it asks.

## Not proved yet

This manifest never ran on a cluster of ours.
