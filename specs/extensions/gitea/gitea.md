# Gitea

- **Extension:** `gitea` (rules `GITEA-n`)
- **Implements:** `GitServer`
- **Add-ons:** `gitea`
- **Owns:** Gitea as a managed Git server: its package, management account,
  grants and repair
- **Related:** `gitops/git-servers.md`,
  `gitops/git.md`, `trust/rotation.md`
- **Background:** `knowledge_base/operations/renew-git-reader.md`

## Model

A `GitServer` with `extension: gitea` is a Gitea server that Bootwright
manages.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `gitea` | KubernetesCluster (openshift) | | `gitServer` | Run a rootless instance with persistent storage and HTTPS. |

The management login in `managementTokenRef` belongs to a site administrator.
The grants of Bootwright belong to restricted service accounts. The
`README.md` of the `gitea` add-on describes installation and renewal.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the instance | The rootless image in a `Deployment` with a `PersistentVolumeClaim`, a `Service` and a `Route` | [Rootless installation](https://docs.gitea.com/installation/install-with-docker-rootless) |
| Configure the instance | `GITEA__section__KEY` environment variables | [Rootless installation](https://docs.gitea.com/installation/install-with-docker-rootless) |
| Create the management account (by the operator) | `gitea admin user create` | [Command line](https://docs.gitea.com/administration/command-line) |
| Verify that account | `GET /api/v1/user` | [API usage](https://docs.gitea.com/development/api-usage), [API reference](https://docs.gitea.com/api/) |
| Create service accounts, organizations, teams and repositories | REST API: `/admin/users`, `/orgs`, `/orgs/{org}/teams`, `/orgs/{org}/repos` | [API reference](https://docs.gitea.com/api/) |
| Grant access and protect branches | REST API: team members, collaborators, `branch_protections` | [API reference](https://docs.gitea.com/api/) |
| Issue and revoke the tokens of the grants (GIT-73) | REST API: `/users/{username}/tokens` | [API reference](https://docs.gitea.com/api/) |
| Retire an account | `PATCH /api/v1/admin/users/{name}` with `prohibit_login` | [API reference](https://docs.gitea.com/api/) |
| Observe accounts, repositories and grants | `GET` requests of the REST API | [API reference](https://docs.gitea.com/api/) |
| Remove the instance | Deletion of the package's Kubernetes objects | [Kubernetes API reference](https://kubernetes.io/docs/reference/kubernetes-api/) |

## Rules

- **GIT-62** For Gitea, Bootwright MUST verify through the Gitea API that the
  account of `managementTokenRef` is a site administrator, and MUST refuse
  another account (`git.invalid`). It MUST use that account only to create
  restricted service accounts, and the organization and repository APIs for the
  rest. It MUST grant read and write separately and limit protected branch
  pushes to the writer team. Account retirement MUST disable login and verify
  the exact identity.
- **GITEA-1** The operator MUST enroll a dedicated site administrator on a
  dedicated Gitea instance.
- **GITEA-2** For a repair of Git access (SECRETS-95), the implementation MUST
  use a restricted collaborator as the read-only grant.
- **GITEA-3** For an administrative repository (COMPATIBILITY-54), the
  implementation MUST let only the writer team and named accounts push to and
  merge into the branch, and make administrators follow its protection. As
  `writers` it MUST give each of them, each deploy key that may push, each
  account and team that administers the repository, and the owners of the
  organization, but none of the accounts of GIT-62.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The instance: its `Deployment` and volume | `replicas` of the `Deployment` in its Git layer; `oc rollout restart` | Nothing to renew | A new image of the `Deployment` in its Git layer. Gitea migrates its database at start. | `gitea dump`, then the vendor's restore |
| The read login of each engine | Nothing to start | `gitea admin user generate-access-token`, then the engine's repository `Secret`, before its renewal deadline (ENGINE-48) | Nothing to upgrade | The same commands |

Vendor documents:
[Backup and restore](https://docs.gitea.com/administration/backup-and-restore),
[Upgrade](https://docs.gitea.com/installation/upgrade-from-gitea).

## Kinds

- `GitServer`: one Git service
- `GitServer/implementation.yaml`: the implementation
