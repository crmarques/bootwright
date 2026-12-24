# Choose a Git service

Choose before the first publication. To replace a running Git service you need
a migration with independent backups and verified project identities. A changed
binding cannot do that. No Bootwright build reads these files yet. They use the
[definitions](../../README.md).

## The managed Gitea service

`input-files/` is complete: the `cloud-platform` example with Gitea in the
place of GitLab. It differs in these files.

| File | Holds |
| --- | --- |
| `addon-bindings/git-server.yaml` | The Gitea binding. |
| `git/servers/platform-git.yaml` | The managed server, with `extension: gitea`. |
| `secrets/git.yaml` | The Gitea Secret declarations. |

Also removed: `addon-bindings/gitlab-services.yaml` and
`clusters/ceph-stretch/gitlab-buckets/`. `plan.golden` is derived from the
definitions for this folder.

Gitea needs an HTTPS name that leads to it, and an owner of its DNS record.
Start with the input files only and new layer repositories, so that they hold
the chosen package.

```sh
bootwright validate --from-dir input-files
```

## GitLab with services that others run

In your copy of `cloud-platform`, remove
`addon-bindings/gitlab-services.yaml` and
`clusters/ceph-stretch/gitlab-buckets/`. Then replace these files.

| Replace | With |
| --- | --- |
| `addon-bindings/git-server.yaml` | [gitlab-external-services/git-server.yaml](gitlab-external-services/git-server.yaml) |
| `secrets/git.yaml` | [gitlab-external-services/git.yaml](gitlab-external-services/git.yaml) |

Set the values of these Secrets before the first apply.

## GitLab sign-in with a directory and an identity provider

In your copy of `cloud-platform`, replace `addon-bindings/git-server.yaml`
with [gitlab-identity/git-server.yaml](gitlab-identity/git-server.yaml). Add
[gitlab-identity/gitlab-auth.yaml](gitlab-identity/gitlab-auth.yaml) below
`secrets/`. It shares the directory and the issuer that Ceph uses. Register a
separate GitLab client there, set the two values and check the callback address
and the trust of the authorities.

## An existing GitHub or GitLab service

In a copy of [delivery-transfer](../delivery-transfer/README.md), replace
`transfer/shared.yaml` with [github-external.yaml](github-external.yaml) or
[gitlab-external.yaml](gitlab-external.yaml). Set `spec.url`, and
`trustBundleRef` for a private authority. Set `GitRepository.spec.project` to
the owner or group path and the repository name.

Prepare the private projects, protected branches and access reviews first. Give
the controller one reader and one publisher, and each engine its own read-only
login. Prepare one more private project for the engine files, which only
administrators change, and a read-only login for it. Bootwright uses only Git there. It does not manage the accounts or
projects.

Only the Gitea folder is checked by the standing checks. The other choices are
files that you put into a copy.
