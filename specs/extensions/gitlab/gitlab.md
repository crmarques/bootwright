# GitLab

- **Extension:** `gitlab` (rules `GITLAB-n`)
- **Implements:** `GitServer`
- **Add-ons:** `gitlab`, `gitlab-services`
- **Owns:** GitLab as a managed Git server: its package, enrollment, tokens,
  grants and repair
- **Related:** `gitops/git-servers.md`,
  `gitops/bindings.md`, `gitops/engine.md`,
  `trust/rotation.md`, `trust/secrets.md`
- **Background:** `knowledge_base/gitops/gitlab-operator.md`,
  `knowledge_base/gitops/gitlab-dependencies.md`,
  `knowledge_base/operations/renew-git-reader.md`

## Model

A `GitServer` with `extension: gitlab` is a GitLab server that Bootwright
manages.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `gitlab-services` | KubernetesCluster (openshift) | `dataFoundation` | `gitlabServices` | Provide PostgreSQL, Redis and typed connection outputs. Wait for the object storage buckets. |
| `gitlab` | KubernetesCluster (openshift) | `certManager`, `dataFoundation` | `gitServer` | Install the operator and the instance (GIT-5). |

The `README.md` of the `gitlab` add-on describes its inputs, services and
directory sign-in.

| Word | Meaning |
| --- | --- |
| Owner | A dedicated non-administrator user that created the private top-level group and keeps Owner access to it. |
| Owner token | The expiring personal `api` token of the Owner: the management token in `managementTokenRef`. |
| Toolbox | The vendor's administration workload of an instance. |
| enrollment mode | The binding input `inputs.values.management.enrollment`: `automatic` or `manual`. Without it the mode is `manual`. |

### Grants

| Grant | GitLab token | Role | Scope |
| --- | --- | --- | --- |
| Controller fetch | Group access token | Reporter | `read_repository` |
| Controller push | Group access token | Maintainer | `write_repository` |
| Project creation, protected branches, engine deploy tokens | Group access token for one operation | Maintainer | `api` |
| Engine read | Project deploy token | | `read_repository` |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the operator and the instance (GIT-5) | The release manifest of the GitLab Operator and a `GitLab` resource | [GitLab Operator installation](https://docs.gitlab.com/operator/installation/) |
| Run PostgreSQL and Redis (`gitlab-services`) | `StatefulSet` objects; `/docker-entrypoint-initdb.d` scripts, `pg_hba.conf`, `redis.conf` | [PostgreSQL image](https://github.com/docker-library/docs/blob/master/postgres/README.md), [pg_hba.conf](https://www.postgresql.org/docs/current/auth-pg-hba-conf.html), [Redis configuration](https://redis.io/docs/latest/operate/oss_and_stack/management/config/) |
| Enroll the Owner, `automatic` | Own: one script with `gitlab-rails runner` in the Toolbox pod (GITLAB-11, DEC-116) | [Rails console](https://docs.gitlab.com/administration/operations/rails_console/), [Toolbox chart](https://docs.gitlab.com/charts/charts/gitlab/toolbox/) |
| Enroll the Owner, `manual` | `POST /users/:user_id/personal_access_tokens` | [User tokens API](https://docs.gitlab.com/api/user_tokens/) |
| Observe the Owner token | `GET /personal_access_tokens/self` | [Personal access tokens API](https://docs.gitlab.com/api/personal_access_tokens/) |
| Create groups and projects, protect branches | REST API: `/groups`, `/projects`, `protected_branches` | [Groups API](https://docs.gitlab.com/api/groups/), [Projects API](https://docs.gitlab.com/api/projects/), [Protected branches API](https://docs.gitlab.com/api/protected_branches/) |
| Grant and revoke access | Group access tokens and project deploy tokens | [Group access tokens API](https://docs.gitlab.com/api/group_access_tokens/), [Deploy tokens API](https://docs.gitlab.com/api/deploy_tokens/) |
| Remove the instance and the operator | Deletion of the `GitLab` resource, then of the operator manifest | [GitLab Operator installation](https://docs.gitlab.com/operator/installation/) |

## Rules

### The package

- **GIT-5** The GitLab package MUST install the pinned namespaced OpenShift
  release manifest from its local copy and not through OLM, after the
  capability `certManager`, and deploy a `GitLab` resource with a chart that
  this release supports. It MUST transfer the same resources to Git after
  bootstrap.
- **GITLAB-1** For first login, the example MUST generate a separate
  `usernamePassword` Secret with username `root`, place it before the instance,
  and point the chart at its `password` key. The value stays out of Git. A new
  Secret value cannot reset an initialized account.
- **GITLAB-2** The package MUST verify authenticated TLS access to the
  database, Redis and every required bucket before it starts the instance, and
  the served endpoint from every consumer before hand-off (PACKAGES-42). A
  failing probe blocks dependents (`apply.step-failed`).
- **GITLAB-3** During a repair, the package MUST preserve retained volumes,
  data services and existing credentials.
- **GITLAB-4** The package MUST reject mismatched LDAPS and OIDC issuers,
  callbacks and endpoints, and MUST keep automatic identity linking and
  unrestricted account creation disabled.
- **GITLAB-5** A self-contained deployment MUST take its database, Redis and
  buckets from the `gitlab-services` binding, and the bootstrap set includes
  them. Each external requirement needs a responsible supplier and a recovery
  procedure (BINDINGS-33).

A Git copy protects selected repository history. It does not protect the GitLab
database, buckets, platform secrets or CI data.

### Management login and grants

- **GIT-6** After enrollment, Bootwright MUST use the GitLab REST API over
  verified HTTPS. It MUST accept through `managementTokenRef` only the Owner
  token, and MUST reject bot and administrator accounts (`git.invalid`).
- **GITLAB-6** Bootwright MUST NOT use the initial password as an API
  credential, or expose the Owner token to a package, Git client or engine
  (GIT-68). It MUST verify the group identity, policy and membership.
- **GITLAB-7** The implementation MUST give each use only its
  [grant](#grants). It stores the group tokens that GitLab issues for
  controller fetch and push separately (GIT-69). A new version of the Owner
  token gets distinct new fetch and push tokens (SECRETS-66).
- **GITLAB-8** For project creation, protected branches and engine deploy
  tokens, the implementation MUST use a Maintainer group token with `api` scope
  for that operation only, revoke it, and verify closure on exit and before a
  retry (GIT-72). Only the Owner manages group tokens.

- **GITLAB-20** For an administrative repository (COMPATIBILITY-54), the
  implementation MUST let only the role Maintainer push to and merge into the
  branch. As `writers` it MUST give each member of the project with that role or
  a higher one, inherited members and members of invited groups included, and
  each account, group and deploy key that the protection of the project or its
  group names. It leaves out the Owner of GIT-6 and the tokens of [its
  grants](#grants).

### Enrollment

GIT-69 to GIT-73 apply to both modes. The enrolled account is the Owner. In
`manual` mode, a first unscoped apply with an empty Owner slot installs the
service and its prerequisites and reports enrollment as pending (GIT-70). After
enrollment the operator repeats apply for publication and transfer.

- **GITLAB-9** The binding MUST give only account metadata and a lifetime,
  never executable content. The initial administrator password stays separate.
- **GITLAB-10** In `automatic` mode, enrollment MUST need sensitive approval
  and run after the verified instance and before Git configuration, in the same
  apply.
- **GITLAB-11** Only this implementation MAY use the documented Toolbox user
  and token procedures, and only on a fresh installation, with a verified
  cluster, instance UID, chart, Toolbox release and workload. For this,
  `enroll` has the right `cluster`, and gets the cluster of the binding as
  `target`.
- **GITLAB-12** Automatic enrollment MUST record intent under the reserved
  Secret version of the operation, create a dedicated regular user with a
  random password, and then an expiring personal `api` token. It verifies
  account and token over HTTPS before consumers see that version.
- **GITLAB-13** After an uncertain write, automatic enrollment MUST only read
  back or wait for attended repair. It never reuses a matching username, and
  never issues a replacement for a missing, revoked or expired credential by
  itself (GIT-71).
- **GITLAB-14** The Secret of the Owner token MUST have no `generate` block. It
  is filled after the installation: the controller stores the verified token as
  a version with its expiry. Automatic enrollment reserves that version, keeps
  the pending value in the encrypted keyring until it is verified, and is a
  planned producer under SECRETS-28.
- **GITLAB-15** Toolbox access MUST end at enrollment. Recovery needs separate
  approval of a fresh installation under GIT-45. A restored instance uses its
  existing identity. An explicit service-only apply ends before enrollment.
- **GITLAB-16** For manual enrollment, the operator MUST create a dedicated
  non-administrator user that may create groups. The operator then runs
  `secret enroll` with the numeric user ID and an owner-only file with a
  temporary administrator API token, or supplies an expiring Owner token with
  `secret set`.
- **GITLAB-17** `secret enroll` MUST check the installed binding, endpoint and
  trust, need sensitive approval, record intent before issuance, and request
  only the scope `api`, for 90 days. It stores only the personal token that
  GitLab issued and its expiry, in the declared Secret.
- **GITLAB-18** `secret enroll` MUST NOT store the administrator
  authorization; the operator revokes that token after use. If issuance is
  uncertain, the operator inspects and revokes any orphan in GitLab before a
  recovery with `secret set`.

### Repair of access

- **GITLAB-19** For a repair of Git access (SECRETS-95), the implementation
  MUST use a temporary group grant, and verify that it is revoked.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The operator and the instance (`GitLab` resource) | The operator keeps it running | The TLS `Secret` that the `GitLab` resource names, unless cert-manager issues it | The operator manifest, then the chart version of the `GitLab` resource, in Git | `backup-utility` of the Toolbox, with a copy of the instance's `Secret` objects |
| PostgreSQL and Redis (`gitlab-services`) | `replicas` of their `StatefulSet` in Git | The database password, with `ALTER USER`, and its `Secret` | A new image in Git; a new major version of PostgreSQL needs `pg_dump` | `pg_dump`, then `pg_restore` |
| The Owner token | Nothing to start | `POST /personal_access_tokens/self/rotate` before it ends, if something uses it | Nothing to upgrade | A new token of the Owner (user tokens API) |
| The read login of each engine (deploy token) | Nothing to start | A new deploy token, then the engine's repository `Secret`, before its renewal deadline (ENGINE-48) | Nothing to upgrade | The same |

Vendor documents:
[Operator upgrades](https://docs.gitlab.com/operator/gitlab_upgrades/),
[Backup and restore](https://docs.gitlab.com/charts/backup-restore/),
[PostgreSQL dump](https://www.postgresql.org/docs/current/backup-dump.html).

## Kinds

- `GitServer`: one Git service
- `GitServer/implementation.yaml`: the implementation
