# Managed GitLab

This package installs the GitLab Operator and its GitLab instance on one
OpenShift cluster. It registers the credentials that the controller and the
engines use. The controller owns publication, access checks, hand-off and
rotation under [the Git contract](../../specs/gitops/git.md).

**This is an unqualified example.** GitLab describes the [OLM installation
method](https://docs.gitlab.com/operator/installation/) as experimental.
Check the catalog, install mode, supported OpenShift release, CSV and the
operator's chart version list before choosing an installation method. The
example names and versions are placeholders.

[Chart 10.6.1 maps to GitLab 19.6.1](https://docs.gitlab.com/charts/installation/version_mappings/).
The [chart 10 release](https://docs.gitlab.com/charts/releases/10_0/) removed
the bundled database, Redis and MinIO and changed the default to Gateway
API. This package selects Ingress explicitly for the OpenShift router.

## Dependencies and inputs

The operator supplies the external services, access and DNS independently
of this GitLab instance. Restore those dependencies before attempting to
bring Git back. The binding supplies the following values.

| Input | What must be ready |
| --- | --- |
| `catalogSource`, `channel`, `startingCSV` | OLM must offer this first installation. The add-on requires the `certManager` capability. |
| `chartVersion` | The installed operator must support the chosen chart. |
| `host` | DNS points to the OpenShift router. The certificate, GitServer URL, engine trust configuration and Application URLs use this same host. |
| `storageClass` | Gitaly uses the `dataFoundation` block storage class. |
| `databaseHost` | The [external PostgreSQL service](https://docs.gitlab.com/charts/advanced/external-db/) accepts `gitlab` on port 5432 for `gitlabhq_production` with the required extensions, certificate chain and hostname verification. |
| `redisHost` | The [external Redis service](https://docs.gitlab.com/charts/advanced/external-redis/) accepts authenticated TLS connections on port 6379. |
| `bucketPrefix` | The [S3 service](https://docs.gitlab.com/charts/advanced/external-object-storage/) provides a separate bucket per enabled object type and separate backup and restore buckets. Render the instance chart to obtain the exact names under `global.appConfig`. |
| `group` | Dedicated private top-level group. Every managed project must belong to it. Only the controller reads this value directly. |

Every value except `group` seeds a Git folder. Git owns subsequent values.
Secret inputs stay in the keyring. The `secrets` step places the first six
below in `gitlab-system`.

| Secret input | Type and use |
| --- | --- |
| `rootPassword` | `usernamePassword` for the initial root password. Changing the Secret cannot reset an initialized account. |
| `tls` | `tlsCertificate` for the [router](https://docs.gitlab.com/operator/openshift_ingress/). |
| `databasePassword` | `opaque`, parts `password`, `client.crt`, `client.key` and `ca.crt` for [PostgreSQL mutual TLS](https://docs.gitlab.com/charts/charts/globals/#postgresql-ssl). |
| `redisPassword` | `opaque`, part `password` for Redis. |
| `objectStorageConnection` | `opaque`, part `connection` with the GitLab consolidated object storage connection, including endpoint and credentials. |
| `backupStorageConfig` | `opaque`, part `config` with the separate Toolbox S3 configuration. |
| `writeToken` | `token` scoped to `write_repository`, used by Bootwright. |
| `readToken` | `token` scoped to `read_repository`, used by the engines and sync back. |
| `trustBundle` | `caBundle` trusted by Git clients. |

The template assumes the GitLab components trust the external services'
certificate authorities. Check their actual connections, credentials and
bucket permissions. The controller must verify the served endpoint, TLS and
authenticated Git operations before publication. The engine must prove read
access from its own network. A GitLab phase of `Running` alone cannot prove
any of these.

## Access and renewal

The `tokens` step creates the group and a dedicated nonadministrator
`gitops-automation` account as Maintainer. It records a mark derived from the
add-on run on both. The controller must keep both the account and group
exclusive to managed projects. The branch defaults permit Maintainer pushes
and merges with force pushes disabled. Give people proposal rights only.
Enforce review and pre-publication checks on each project, including
administrator control of every `argocd/` path. A separate, short-lived
administrative grant handles project setup and protection. It never goes to
an engine. A force publish needs an approved temporary exception and
verified restoration of branch protection.

The observer verifies the group, membership, policy, token identities,
scopes and expiry using read-only Rails access. It rejects unexpected
ownership or policy and blocks on ambiguous evidence. A missing pair or an
incomplete registration can be retried with the same request. Existing
matching tokens are reused. The result includes `url`, `writeTokenId`,
`readTokenId`, `writeTokenExpiry` and `readTokenExpiry`. The `gitServer`
capability exposes the URL, `writeCredentials`, `readCredentials` and
`trustBundle`.

The step requests a 365-day lifetime. During
[rotation](../../specs/trust/secrets.md) it registers the new generation and
leaves the previous grants active. Only after the controller verifies the new
grants and every surviving reader does it retire the previous ids. An
interrupted rotation needs both generations preserved until that check.

## Retirement and recovery

Block removal while another cluster or repository relies on the server.
The token step has no undo. Retire outstanding grants and protect backups
before removing the service. Instance and namespace removal can destroy
repositories and Gitaly volumes depending on storage policy. External
services, their data, buckets and operator CRDs can survive. Never connect a
fresh GitLab to a partially restored database or stale buckets.

An independent repository copy can rebuild Git history through the chosen
recovery point. To restore GitLab identities and application state, preserve
the [GitLab backups and Rails secrets](https://docs.gitlab.com/charts/backup-restore/backup/)
separately. The Toolbox credentials configure storage only. The package
schedules no backups.

## Qualification still required

Verify OLM bundle and chart compatibility, the router and client trust,
the chart's external-service TLS options and storage keys, the deployment
and Ingress names, and the `status.phase` value against the selected release.
Test the Toolbox Rails calls against that version, including membership and
policy queries, token lifetime limits, interrupted registration and renewal.
No cluster, GitLab server, backup or restore was exercised.
