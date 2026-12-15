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

Use [gitlab-services](../gitlab-services/README.md) and the declared Ceph
buckets for a simple deployment, or supply independent services. The
add-ons own sizing, replication and availability. Restore dependencies
before starting GitLab. Supply DNS independently in either mode.

| Input | What must be ready |
| --- | --- |
| `chartVersion` | The installed operator must support the chosen chart. |
| `host` | DNS points to the OpenShift router. The certificate, GitServer URL, engine trust configuration and Application URLs use this same host. |
| `storageClass` | Gitaly uses the `dataFoundation` block storage class. |
| `storageHost` | DNS name of the HTTPS S3 endpoint. Both the application and Toolbox credentials must identify this endpoint. |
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

The `dependencies` step needs PyYAML in the qualified Ansible runtime and
`psql`, `redis-cli` with TLS, `openssl` and `curl` with AWS SigV4 under
`/usr/bin` on the controller. For the packaged services it also needs
permission to forward their ports through `oc`. It checks DNS, the server
certificate and key, PostgreSQL mutual TLS and extensions, Redis authentication
and the 13 S3 buckets. Apply writes, reads and deletes a random probe object.
Observation only reads. If a probe is interrupted, review orphan objects
with the `bootwright-probe-` prefix before cleanup.

For directory sign-in, bind `inputs.objects.directory` to an `LDAPServer`,
`inputs.secrets.ldapPassword` to a token and `inputs.values.ldap` to the
host, port, uid, bindDN, baseDN and filter. The LDAPS URL must match the
declared server. For OpenID Connect bind `inputs.objects.identity` to an
`OIDCProvider`, `inputs.secrets.oidcSecret` to a token and `inputs.values.oidc`
to issuerURL and clientID. Register the callback at
`https://<host>/users/auth/openid_connect/callback`. The package uses
discovery and PKCE. Keep local administrator access during enrollment.
Check that new identities await approval and cannot link existing accounts.

The template assumes the GitLab components trust the external services'
certificate authorities. Check their actual connections, credentials and
bucket permissions. The controller must verify the served endpoint, TLS and
authenticated Git operations before publication. The engine must prove read
access from its own network. A GitLab phase of `Running` alone cannot prove
any of these.

## Access and renewal

The chart creates the administrator named `root`. In the
[example](../../examples/cloud-platform/README.md#authorize-the-first-group),
Bootwright generates the password and places it before GitLab starts.
Use the Secret named by `inputs.secrets.rootPassword` for the initial
login. Retrieve the password into a new private file only when needed.

```sh
bootwright secret reveal --name "$ROOT_SECRET" --part password --output-file "$PASSWORD_FILE"
```

Protect and remove the file after use. Change the password in GitLab
after first login. Replacing the initial Secret does not rotate the login.

For automatic first enrollment on chart `10.6.1`, set this block under
`spec.inputs.values` in the GitLab binding. Reserve a new username and
a monitored mailbox. The controller keeps this input out of Helm values.

```yaml
management:
  enrollment: automatic

  account:
    username: gitops-manager
    email: bootwright@example.test
    displayName: GitOps Manager

  token:
    lifetimeDays: 90
```

Review the privileged action in a full apply. The controller checks the
installation and the Toolbox pod, then runs a fixed
[runner](https://docs.gitlab.com/administration/operations/rails_console/)
procedure once to create the [user](https://docs.gitlab.com/user/profile/account/create_accounts/)
and [token](https://docs.gitlab.com/user/profile/personal_access_tokens/#create-a-personal-access-token-programmatically).
This requires pod exec access in the GitLab namespace. The controller
verifies both identities through HTTPS before releasing the token to the
Git adapter. Its lifetime is 1–90 days. All subsequent management uses REST.
A service-only apply stops before enrollment.

If verification fails after issuance, keep the controller keyring and
operation records for read-only verification on resume. If the response
was lost, inspect the account and revoke any orphaned credential before
attended repair. Never clear the reservation to repeat issuance.

Omit `management` for manual enrollment. After installation,
`bootwright secret enroll` requests a 90-day
personal `api` token through the [user tokens API](https://docs.gitlab.com/api/user_tokens/).
Supply temporary administrator authorization for that command only and
revoke it immediately afterward. You can also supply an expiring personal
`api` token directly with `bootwright secret set`. Use an account with
permission to create the group and no unrelated memberships. Keep it separate from the initial root account. GitLab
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

### Recovering repository history

1. Schedule `bootwright git sync`, monitor its last success and keep an
   independently verified encrypted recovery archive off the controller.
   Confirm the selected commits and backup date meet the recovery objective.
2. After confirmed loss, fence the former service and hold reconciliation.
   With a surviving controller, run `bootwright recovery export-git --name blueprint --output-file blueprint.bundle`
   and repeat for each published layer. For newer upstream edits, export
   a separate `--synced` bundle before restoring any archive. Compare
   the two commits and verify the recovery selection independently.
   Protect the unencrypted bundles as private Git history. Verify the single branch and commit with `git bundle list-heads`
   and clone each into an isolated directory before using it.
3. If the controller was lost too, authenticate and restore the independent
   archive first. Export only the selected publication receipts. Keep newer
   changes separate and avoid pulling current release tags during restore.
4. Restore the original application and grants with matching vendor
   backups when available. A fresh add-on installation requires isolated
   storage, DNS, credentials and new Owner enrollment. Import the reviewed
   history into empty repositories using native Git. Verify project IDs,
   branch protections, reader isolation and every commit before cutover.
   A replacement project needs a new trust decision. The existing history
   repair path refuses a substituted identity. Keep writers held until the
   cluster and data checks pass.

## Qualification still required

Qualify the server with the intended OpenShift release, cert-manager,
security policy, chart images, router, storage, external services and TLS.
Test first publication, independent engine access, revocation after
interruption, renewal, [handover](../../HANDOVER.md) and restore in a live
rehearsal. Offline rendering and simulated API responses cannot prove
those outcomes.
