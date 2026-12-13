# Gitea on OpenShift

The [package](addon.yaml) installs a dedicated, single-replica instance
using the [rootless image](https://docs.gitea.com/installation/install-with-docker-rootless/)
for Gitea 28.4.0. Use this profile for a single-site service. SQLite,
repository data and configuration share a 50 GiB persistent volume.
The Deployment uses Recreate. Updates can interrupt access. Use another
profile when you require an HA service.

## Bootstrap

1. Follow the [server selection example](../../examples/git-servers/README.md).
   Supply an HTTPS hostname routed to the cluster and a certificate for
   that host. The route passes TLS through to Gitea. Review the namespace
   RoleBinding for the rootless image's UID 1000 and the storage class.
   Allow only trusted administrators to modify the namespace. Back up
   the encryption key independently and keep it stable.
2. Review and apply `AddonBinding/git-server`. The first step creates the
   namespace. Bootwright places the encryption key and TLS Secret privately.
   The instance starts locked with public registration and SSH disabled.
3. Once ready, use the [Gitea administration CLI](https://docs.gitea.com/administration/command-line/)
   in a private terminal in the pod. Use `gitea admin user create` with
   `--admin` and `--random-password` for a dedicated management account.
   Use the running instance's configuration and protect the first login.
   Establish separate human recovery access. Create a management token
   with `write:admin`, `write:organization`, `write:repository` and
   `read:user`. These privileges reach the entire instance. Never use a
   shared instance for this profile. Supply the token through
   `bootwright secret set --name gitea-management --from-file "$TOKEN_FILE"`.
4. Review and apply `GitServer/platform-git` and then the full blueprint.
   Verify the private organization, repository IDs, protected branches,
   authentication through each engine and the [handover](../../HANDOVER.md).

## Access and recovery

The [adapter](driver) uses [REST v1](https://docs.gitea.com/development/api-usage/).
It creates restricted local users. Controller teams receive code access
on each managed project. Protected branches allow pushes by the writer
team and forbid force pushes. Each engine reader is a separate read-only
collaborator. Bootwright verifies its accessible repository list.

Passwords have no native time limit. Bootwright requires renewal within
90 days of account creation. Schedule renewal independently. For each
engine, create a replacement restricted reader, verify its single project,
update the Argo CD Secret and verify a fresh fetch. Disable the old
account and confirm that Git access fails. Controller rotation follows
[the shared approval procedure](../../specs/trust/secrets.md#rotation).
If a creation response is lost, inspect the account by exact name and
ID before intervening. An unrecorded account blocks automatic reuse.

Back up the database, repositories, application configuration, encryption
key and certificate material together. Follow the [vendor restore guide](https://docs.gitea.com/administration/backup-and-restore/).
Restore in isolation and verify the original organization, teams, users,
project IDs, policies and Git heads before releasing writes.

## Qualification

The [local test](driver/integration_test.go) starts a temporary Gitea
binary and exercises REST administration and Git over loopback TLS. Run
it with `BOOTWRIGHT_TEST_GITEA` set to the absolute path of a verified
28.4.0 binary and `./scripts/go test -count=1 ./addons/gitea/driver`.
OpenShift admission, volume permissions, certificate renewal, live Argo CD
transfer and restoration still require an isolated cluster rehearsal.
