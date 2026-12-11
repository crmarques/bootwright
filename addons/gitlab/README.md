# gitlab

This add-on installs GitLab on one OpenShift cluster. It is the managed Git
server of a context: Bootwright pushes the GitOps repositories to it, and the
GitOps engines read them from it.

## What it installs

- The GitLab Operator, from OLM, in the namespace `gitlab-system`. The first
  install plan is approved only when it matches the declared catalog source,
  channel and version.
- Two Secrets that Bootwright places: `gitlab-initial-root-password` (the
  first password of the `root` account) and `gitlab-tls` (the certificate of
  the server).
- One `GitLab` resource named `gitlab`. The operator deploys the GitLab chart
  with in-cluster PostgreSQL, Redis, MinIO and Gitaly. The web service is
  reached through an OpenShift route for the declared host, with TLS ending
  at the router and the declared certificate.
- Inside GitLab, the `tokens` step creates:
  - the group that `group` names, for example `platform`;
  - the account `gitops-automation`, a Maintainer of that group. Its password
    is random and kept nowhere, so it can only use tokens;
  - the token `gitops-write` (scope `write_repository`) with the value of
    `writeToken`, and the token `gitops-read` (scope `read_repository`) with
    the value of `readToken`. Both expire 365 days after they are registered.
    The step reports both expiry dates to Bootwright, as midnight UTC of the
    day on which GitLab lets the token expire.

### Roles on the server

The group gets a default branch protection that applies to every project
created in it:

- Maintainers may push to the main branch. The automation account is a
  Maintainer, so Bootwright pushes to `main` directly.
- Developers may not push to the main branch. They may merge a merge request
  into it.
- Only Maintainers may force-push to the main branch; Bootwright needs it for
  `git repo publish --force`.

People get the Developer role on the group, so each of their changes needs a
merge request. The package adds no people. A GitLab administrator adds them,
with the `root` account or with your own login source.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | goes to Git | The catalog source of the operator, for example `certified-operators`. |
| `channel` | values | string | yes | goes to Git | The channel of the Subscription. |
| `startingCSV` | values | string | yes | goes to Git | The operator version of the first install. |
| `chartVersion` | values | string | yes | goes to Git | The GitLab chart version. The operator version must support it. |
| `host` | values | string | yes | goes to Git | The DNS name of the server, for example `git.example.test`. It equals the host of `GitServer` `spec.managed.url`. |
| `storageClass` | values | string | yes | goes to Git | The storage class of all volumes. Usually the `blockStorageClass` output of `fdf-external-ceph`. |
| `group` | values | string | yes | reaches Bootwright | The top-level group that holds the projects, for example `platform`. The `spec.project` of every `GitRepository` on this server starts with it. |
| `rootPassword` | secrets | usernamePassword | yes | reaches Bootwright | The first password of `root`. GitLab uses only the password; the account is always `root`. |
| `tls` | secrets | tlsCertificate | yes | reaches Bootwright | The certificate of the server. It must cover `host`. Bootwright generates it and signs it with the declared authority. |
| `writeToken` | secrets | token | yes | reaches Bootwright | The token that may push. Bootwright uses it. |
| `readToken` | secrets | token | yes | reaches Bootwright | The token that may only read. The engines and the sync back use it. |
| `trustBundle` | secrets | caBundle | yes | reaches Bootwright | The authorities that clients trust for the server. Give a bundle, never the authority. |

## What it delivers

The capability `gitServer`, ready when the `GitLab` resource is `Available`,
with four outputs:

| Output | Value |
| --- | --- |
| `url` | `https://<host>`, read from the route of the running server. A publish fails when it differs from `GitServer` `spec.managed.url`. |
| `writeCredentials` | The `writeToken` Secret. |
| `readCredentials` | The `readToken` Secret. |
| `trustBundle` | The `trustBundle` Secret. |

## What a removal leaves behind

A removal deletes the Applications of the steps `operator` and `instance`, so
the engine deletes the `GitLab` resource and the namespace `gitlab-system`
with everything in it. It also deletes the two placed Secrets.

- All data of the server is lost: repositories, merge requests, users and
  tokens. The copies of the repositories on the controller stay.
- The custom resource definitions of the operator stay on the cluster.
- Whether the volumes are kept depends on the reclaim policy of the storage
  class.
- The `tokens` step has no `undo`. Its effects live inside the server, so they
  go with it.

## Limits

- This package is cut down. A production GitLab needs an external PostgreSQL,
  an external Redis and external object storage. This package runs all three
  inside the cluster, with one replica, and has no backup.
- Only HTTPS is served. Git over SSH (`gitlab-shell`), the container registry,
  the agent server and GitLab Runner are off.
- One top-level group holds all projects. The projects of the declared
  repositories must lie under the group that `group` names, and nothing
  checks it: a push to a project outside it fails.
- The automation account is a normal user, because GitLab service accounts
  need a paid tier.
- Both tokens expire after 365 days. Renew a value with
  `secret generate --renew`, then run `apply`: the step registers the new
  value and revokes the old token of the same name.
- A token value that GitLab revoked cannot be registered again. Give a new
  value.
- The package does not check that `tls` is signed by an authority of
  `trustBundle`, nor that your DNS points `host` to the cluster's router.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The OLM package and Subscription name `gitlab-operator-kubernetes` in the
  `certified-operators` catalog, its channel `stable`, and the CSV name form
  `gitlab-operator-kubernetes.v<x.y.z>` are not confirmed. The version in the
  example binding is a placeholder and must be replaced by one that the
  catalog offers.
- The GitLab chart versions that the chosen operator version supports are not
  known. `chartVersion` "10.6.1" in the example binding is a placeholder.
  Replace it with a version from that list.
- The install modes of the operator are not checked. The OperatorGroup targets
  only `gitlab-system`. Check that the bundle supports OwnNamespace.
- The OLM bundle supplies the operator's webhook certificate, so the package
  creates no cert-manager Issuer and Certificate. Check this. The operator
  documentation still lists cert-manager as a prerequisite.
- The CRD `gitlabs.apps.gitlab.com`, the version `apps.gitlab.com/v1beta1` and
  the `Available` condition on the `GitLab` resource are not confirmed on a
  cluster.
- The chart keys that the template sets must exist in the chart version:
  `global.hosts.gitlab.name`, `global.ingress.class: openshift-default`,
  `global.ingress.configureCertmanager`, `global.ingress.tls.secretName`,
  `installCertmanager`, `nginx-ingress.enabled`, `global.kas.enabled`,
  `registry.enabled`, `minio.ingress.enabled`,
  `postgresql.primary.persistence.storageClass`,
  `redis.master.persistence.storageClass`, `minio.persistence.storageClass`,
  `gitlab.gitaly.persistence.storageClass`. The operator must also let you
  turn off its NGINX on OpenShift.
- OpenShift's ingress-to-route controller makes an edge route from the chart's
  Ingress, using the `kubernetes.io/tls` Secret `gitlab-tls` and the
  `route.openshift.io/termination` annotation.
- A `GitLab` named `gitlab` creates the deployment `gitlab-toolbox` and the
  Ingress `gitlab-webservice-default`.
- `gitlab-rails runner '<code>'` in the toolbox container passes the standard
  input of `oc exec --stdin` to the Ruby code.
- The Ruby calls in the runner script must work in the shipped GitLab version:
  `User.new` with
  `assign_personal_namespace(Organizations::Organization.default_organization)`
  and `skip_confirmation!` (from the GitLab documentation on creating a user
  in the Rails console); `Groups::CreateService.new(admin, params).execute`
  with `organization_id`; `group.add_member`;
  `namespace_settings.default_branch_protection_defaults` and its keys;
  `PersonalAccessToken.find_by_token`; `personal_access_tokens.new` plus
  `set_token` (from the GitLab documentation on creating a token
  programmatically); `revoke!`. Check also whether a token now needs
  `organization_id`.
- A token may expire 365 days from today under GitLab's default maximum token
  lifetime.
- A Maintainer can create a project in the group by pushing to it (the group's
  default project creation level). The group's default branch protection
  applies to projects created that way.
- `allow_force_push: true` in the group's default branch protection lets only
  the roles of `allowed_to_push` (Maintainers) force-push.
- The operator and the chart version accept `gitlab.gitlab-shell.enabled:
  false`.
- `expires_at.in_time_zone('UTC').beginning_of_day.iso8601` gives an RFC 3339
  date-time for the expiry date of a token.
