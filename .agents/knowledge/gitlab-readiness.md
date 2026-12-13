# GitLab readiness and publication evidence

The [GitLab add-on](../../addons/gitlab/addon.yaml) checks the CRD, webhook
certificate, controller and instance. A `Running` phase proves none of
the following access checks.

1. The [managed GitServer](../../internal/providers/managed_git.go)
   must reach the declared host over authenticated TLS. The initial
   [Owner enrollment](../../examples/cloud-platform/README.md#authorize-the-first-group)
   follows installation. A missing credential blocks configuration.
2. The [REST client](../../addons/gitlab/driver/gitlab_api.go) checks the
   Owner, group, branch defaults and grant identity. A token without
   encrypted output cannot be fetched again. Inspect the exact grant
   before resolving a lost issuance reply.
3. [Publication](../../specs/gitops/git.md#the-server) and
   [engine access](../../specs/gitops/engine.md#the-project-and-the-git-credential)
   use different clients. Verify the engine's own project reader from
   the repo server and check isolation from other projects.

The [HTTPS fixtures](../../internal/providers/gitlab_api_test.go) exercise
the REST boundary. See [live qualification](../../addons/gitlab/README.md#qualification-still-required)
for remaining evidence.
