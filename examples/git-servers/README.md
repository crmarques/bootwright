# Choose a Git service

Choose one variant before the first publication. Replacing a running Git
service requires a migration with independent backups and verified project
identities. Changing a binding cannot authorize that migration.

## Managed service

[Cloud platform](../cloud-platform/README.md) uses [GitLab](../../addons/gitlab/README.md).
The repositories all reference `platform-git`. Its `managed.addonBindingRef`
selects `git-server` and the binding selects the package and version.

To try [Gitea](../../addons/gitea/README.md) in a fresh copy of that example,
replace these three files under `input-files`. Keep the repository,
GitOps and engine declarations unchanged.

| Replace | Use |
| --- | --- |
| `addon-bindings/git-server.yaml` | [Gitea binding](gitea/git-server.yaml) |
| `git/servers/platform-git.yaml` | [Managed server](gitea/platform-git.yaml) |
| `secrets/git.yaml` | [Gitea Secrets](gitea/secrets.yaml) |

Start from the input files only. Generate fresh GitOps layers so they
contain the selected package. The checked-in example layers use GitLab.
The [planner test](../../internal/plan/plan_test.go) exercises both
variants, including the initial service before management enrollment.

Remove `addon-bindings/gitlab-services.yaml` and the GitLab-only
`clusters/ceph-stretch/gitlab-buckets/` directory when choosing Gitea or
supplying your own data services. For GitLab with independent services,
use the [binding](gitlab-external-services/git-server.yaml) and its
[Secret declarations](gitlab-external-services/git.yaml). Supply
their values privately before bootstrap.

### Optional GitLab identity providers

In a fresh cloud example replace `addon-bindings/git-server.yaml` with
[the identity binding](gitlab-identity/git-server.yaml). Add
[the token declarations](gitlab-identity/gitlab-auth.yaml) under `secrets/`.
This example shares the declared directory and issuer with Ceph. Register
a separate GitLab client, provision the two values through the keyring and
verify the [callback and CA trust](../../addons/gitlab/README.md#dependencies-and-inputs).
Regenerate the management layer before bootstrap.

## Existing service

For an existing [GitHub](github-external.yaml) or [GitLab](gitlab-external.yaml)
service, replace `shared.yaml` in the [transfer example](../delivery/README.md)
with the matching file. Set `external.url` to the HTTPS service base.
Use `trustBundleRef` for a private CA. Set `GitRepository.spec.project`
to the existing owner or group path plus repository name. The example
uses `platform/infra-basic` on `main`.

Prepare the private projects, protected branches, access reviews and
independent credentials before publication. Grant the controller one
reader and one publisher. Issue a different read-only credential for
each engine and repository. Keep credential values in the keyring.
For an account-specific login use a `usernamePassword` Secret with
the account name and its HTTPS access token as the password.
Follow the provider's [GitHub](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)
or [GitLab](https://docs.gitlab.com/user/profile/personal_access_tokens/)
access policy. Bootwright uses the Git transport and does not administer
those accounts or projects.
