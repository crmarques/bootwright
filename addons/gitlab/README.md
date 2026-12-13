# Managed GitLab on OpenShift

The `gitlab` add-on installs the [GitLab Operator](https://docs.gitlab.com/operator/installation/)
from its namespaced OpenShift manifest in `gitlab-system`. The operator
reconciles the GitLab resource after bootstrap. Bootwright uses GitLab's
HTTPS API for [group and project access](../../specs/gitops/git.md#the-server).

## Pinned release

- [Operator 3.6.1](https://gitlab.com/gitlab-org/cloud-native/gitlab-operator/-/releases/3.6.1)
  supports charts `10.6.1`, `10.5.9` and `10.4.11`. The example selects
  [10.6.1 for GitLab 19.6.1](https://docs.gitlab.com/charts/installation/version_mappings/).
- The [release artifact](https://gitlab.com/api/v4/projects/18899486/packages/generic/gitlab-operator/3.6.1/gitlab-operator-openshift-namespaced-3.6.1.yaml)
  has SHA-256 `10128135eba46ee382df697aa979f71472969d3ddfd1c734844967aef8c2070f`.
  The [local copy](k8s/operator/release.yaml) contains all 23 resources,
  reformatted with the server-owned CRD status omitted. See the
  [Apache 2.0 license](k8s/operator/LICENSE.txt). No remote manifest
  fetch or catalog subscription is required during installation.
- Install cert-manager first. Review cluster-scoped RBAC, SCCs, the CRD
  and admission webhook even though the controller watches one namespace.
  Wait for the CRD, serving certificate and controller. The instance
  uses OpenShift Ingress and its existing metrics provider.
- For an upgrade, review the new vendor release and chart mapping. Compare
  the normalized resources with the upstream artifact, update the schema,
  package version and example together, then promote through the active
  Git layer after compatibility checks. Keep the operator and CR under
  their existing owners.

## Dependencies and inputs

The operator supplies the external services, access and DNS independently
of this GitLab instance. Restore those dependencies before attempting to
bring Git back. The binding supplies the following values.

| Input | What must be ready |
| --- | --- |
| `chartVersion` | The installed operator must support the chosen chart. |
| `host` | DNS points to the OpenShift router. The certificate, GitServer URL, engine trust configuration and Application URLs use this same host. |
| `storageClass` | Gitaly uses the `dataFoundation` block storage class. |
| `databaseHost` | The [external PostgreSQL service](https://docs.gitlab.com/charts/advanced/external-db/) accepts `gitlab` on port 5432 for `gitlabhq_production` with the required extensions, certificate chain and hostname verification. |
| `redisHost` | The [external Redis service](https://docs.gitlab.com/charts/advanced/external-redis/) accepts authenticated TLS connections on port 6379. |
| `bucketPrefix` | The [S3 service](https://docs.gitlab.com/charts/advanced/external-object-storage/) provides a separate bucket per enabled object type and separate backup and restore buckets. Render the instance chart to obtain the exact names under `global.appConfig`. |

Value inputs seed the instance folder. Git owns subsequent values.
Secret inputs stay in the keyring. The `secrets` step places the following inputs in `gitlab-system`.

| Secret input | Type and use |
| --- | --- |
| `rootPassword` | `usernamePassword` for the initial root password. Changing the Secret cannot reset an initialized account. |
| `tls` | `tlsCertificate` for the [router](https://docs.gitlab.com/operator/openshift_ingress/). |
| `databasePassword` | `opaque`, parts `password`, `client.crt`, `client.key` and `ca.crt` for [PostgreSQL mutual TLS](https://docs.gitlab.com/charts/charts/globals/#postgresql-ssl). |
| `redisPassword` | `opaque`, part `password` for Redis. |
| `objectStorageConnection` | `opaque`, part `connection` with the GitLab consolidated object storage connection, including endpoint and credentials. |
| `backupStorageConfig` | `opaque`, part `config` with the separate Toolbox S3 configuration. |
| `trustBundle` | `caBundle` trusted by Git clients. |

The template assumes the GitLab components trust the external services'
certificate authorities. Check their actual connections, credentials and
bucket permissions. The controller must verify the served endpoint, TLS and
authenticated Git operations before publication. The engine must prove read
access from its own network. A GitLab phase of `Running` alone cannot prove
any of these.

## Access and renewal

Use the [first installation procedure](../../examples/cloud-platform/README.md#authorize-the-first-group).
The owner supplies a dedicated expiring personal access token with `api`
scope. Use an account with permission to create the group and no unrelated
memberships. Keep it separate from the initial root account. GitLab
[removed the OAuth password grant](https://docs.gitlab.com/update/deprecations/#resource-owner-password-credentials-grant-is-deprecated)
in 19.0. The initial password is for first login only.

The controller verifies the current account, personal token, direct Owner
membership, group ID, marker, visibility and default branch protections.
It uses [group access tokens](https://docs.gitlab.com/api/group_access_tokens/)
for three distinct purposes.

| Purpose | Role | Scope | Requested expiry |
| --- | --- | --- | --- |
| Controller fetch | Reporter | `read_repository` | 90 days |
| Controller push | Maintainer | `write_repository` | 90 days |
| One administrative operation | Maintainer | `api` | Next UTC date, revoked immediately after use |

Each engine receives a separate [project deploy token](https://docs.gitlab.com/api/deploy_tokens/)
with only `read_repository`. No API token is sent to an engine. Restrict
membership and repository creation to authorized operators. Require
independent review of protected branches and watched paths.

Use a new Owner credential version to request fresh controller credentials
before expiry. Keep the existing grants until every consumer and backup
has been verified. Review and retire superseded IDs through GitLab.
A live group or token without its corresponding encrypted receipt requires
investigation. Restore the receipt or resolve the exact unused grant in
GitLab before retrying. Never recover by silently adopting a matching name.

## Retirement and recovery

Block removal while another cluster or repository relies on the server.
Retire outstanding grants and protect backups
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

Qualify the server with the intended OpenShift release, cert-manager,
security policy, chart images, router, storage, external services and TLS.
Test first publication, independent engine access, revocation after
interruption, renewal, [handover](../../HANDOVER.md) and restore in a live
rehearsal. Offline rendering and simulated API responses cannot prove
those outcomes.
