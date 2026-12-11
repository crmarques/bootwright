# openshift-release

This add-on keeps the version of an OpenShift cluster in Git.

## What it installs

It installs nothing new. It writes two fields of the cluster's existing
`ClusterVersion` object `version` to Git:

- `spec.channel`: the update channel, for example `stable-4.22`.
- `spec.desiredUpdate.version`: the version, for example `4.22.22`.

The first values come from the cluster's input file (`spec.release.channel`
and `spec.release.version`). After the first write, Git owns them. To
upgrade, a person changes the version in Git. The cluster version operator
then does the upgrade.

To upgrade a cluster, change `releaseVersion` (and for a new minor,
`releaseChannel`) in `openshift-release/clusters/<cluster>/release/inputs.yaml`.
Do not edit `common/release/`.

The engine syncs the step with server-side apply, so Git holds only these
two fields. `selfHeal: false` only stops Argo CD from reverting drift by
itself. The next commit to the repository syncs the folder again and sets
Git's version back. Change the version only in Git; never run `oc adm
upgrade` on a cluster that this add-on manages.

The step is done when the newest entry of the update history has the
version in Git and the state `Completed`. It fails when the condition
`ReleaseAccepted` is `False` for 5 minutes. Its time limit is 4 hours.

## Inputs

The add-on has no inputs. It reads two facts of the target cluster.

| Name | Group | Type | Required | Where | Meaning |
| --- | --- | --- | --- | --- | --- |
| `releaseChannel` | target fact | string | yes | goes to Git | The update channel of the cluster. |
| `releaseVersion` | target fact | string | yes | goes to Git | The version of the cluster. |

## What it delivers

No capability and no output.

## What a removal leaves behind

The engine deletes the step's Application. The `ClusterVersion` object is
marked so that the engine does not delete it. The cluster keeps its version
and its channel. Bootwright no longer writes or checks them.

## Limits

- No release image and no `force`. A cluster without an update service
  needs the release image and the release signatures. A person adds both to
  the release folder, in the commit that changes the version.
- An upgrade that needs an administrator acknowledgement needs the
  `admin-acks` entry in the release folder, in the commit that changes the
  version.
- Put the annotation `argocd.argoproj.io/sync-options: Delete=false` on each
  object that you add to the release folder (the `admin-acks` entry, the
  release signatures), as `cluster-version.yaml` does, so that a removal
  leaves it in place.
- The add-on does not prevent a downgrade: an older version in Git is
  applied, the cluster version operator refuses it, and the step fails with
  `ReleaseAccepted=False`.
- A rebuild of a lost cluster needs `--release-rebuild replay` or
  `--release-rebuild direct` when Git names another version than the input
  file.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- ClusterVersion `status.history[0]` is the newest entry, because the cluster
  version operator puts the newest entry first.
- Argo CD server-side apply of a partial ClusterVersion (no `spec.clusterID`)
  passes validation against the existing object.
- The annotation `argocd.argoproj.io/sync-options: Delete=false` keeps the
  resource when the Application is deleted with the resources finalizer.
- With automated sync and `selfHeal: false`, Argo CD applies the version in
  Git again at the next commit to the repository, also after an upgrade that
  started outside Git.
- The cluster version operator refuses an older version with
  `ReleaseAccepted=False`.
