# gitlab

Installs GitLab with the GitLab Operator as the Git server of the platform. It delivers
`gitServer`. The unit `GitServer` then makes the projects and logins, with the extension
`gitlab`.

| Step | Does |
| --- | --- |
| `check` | The program `check-endpoint.py`, before anything is created |
| `operator` | The release manifest of the operator in `k8s/operator/release.yaml`, with its CRD |
| `credentials` | Seven Secrets in `gitlab-system` |
| `instance` | `GitLab` `gitlab`, until it is `Running`: up to an hour for the first database |

The program checks in seconds what GitLab would show only after an hour. `host` resolves
to the ingress address of the cluster, the certificate fits its key, covers `host` and
is signed by `trustBundle`.

The manifest is from the [release
3.6.1](https://gitlab.com/gitlab-org/cloud-native/gitlab-operator/-/releases) of the
operator. The original file has the SHA-256
`10128135eba46ee382df697aa979f71472969d3ddfd1c734844967aef8c2070f`. Only its layout was
changed here. The licence is beside it.

## What must exist before

- The add-ons `cert-manager` and `gitlab-services`.
- A DNS record for `host` that leads to the ingress address of the cluster.
- A chart version that this operator accepts: 10.6.1, 10.5.9 or 10.4.11.

## Limits

- Git over HTTPS only. SSH, the container registry, runners, the agent server and
  Prometheus are off.
- Accounts are local. Add a directory or single sign-on in Git (`global.appConfig` in
  the chart).
- One Gitaly with one volume for all repositories.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator and Kubernetes keep it running. |
| Log in | `https://<host>` as `root`. The Secret `gitlab-initial-root-password` counts only at the first start. Change the password in GitLab after that. |
| Renew the certificate | Replace the Secret `gitlab-tls` in `gitlab-system`. When the authority changes, also `gitlab-trust` and the trust of each engine (`argocd-tls-certs-cm`). |
| Upgrade | First a new manifest of the operator, then the chart version, in the order of the vendor's upgrade path. Never skip a required stop. Make a backup before. |
| Backup | `oc exec -n gitlab-system deploy/gitlab-toolbox -- backup-utility`. It writes to the bucket `<bucketPrefix>-backups`. No schedule exists: add one in Git. Also save the Secret `gitlab-rails-secret`. **Without it, the backup cannot be read.** |
| Restore | Install the same version, put back `gitlab-rails-secret`, then `backup-utility --restore -t <time>` |

This server holds the repositories that also manage itself. Turn off `selfHeal` for its
content. When GitLab does not start, repair it with `oc`, not through Git: the engines
keep the last state that they know.

Vendor: [GitLab Operator](https://docs.gitlab.com/operator/), [backup and
restore](https://docs.gitlab.com/charts/backup-restore/), [upgrade
path](https://docs.gitlab.com/update/upgrade_paths/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. `destroy` deletes the
repositories with their volume. It first lists each repository that differs from
`gitops-repos/`. The CRD goes too. Buckets and database stay with their own units.

## Not proved yet

This package never ran on a cluster. `Running` proves no login and no push. The unit
`GitServer` proves both.
