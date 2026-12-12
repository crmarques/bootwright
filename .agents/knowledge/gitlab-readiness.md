# Readiness and publication evidence

In the [GitLab package](../../addons/gitlab/addon.yaml), a `Running` phase
is a resource check. The `tokens` step separately inspects the toolbox and
reads the web service Ingress. Its [credential tasks](../../addons/gitlab/ansible/credentials.yaml)
return the observed HTTPS address and token identities. They do not test
access to a repository from the engine's network.

When investigating a failed fetch, distinguish three observations.

1. The [instance chart](../../addons/gitlab/k8s/instance/templates/gitlab.yaml)
   requests a host, TLS certificate and external services.
2. The address obtained by the token playbook can be compared with the
   [declared endpoint](../../examples/cloud-platform/input-files/git/servers/gitlab.yaml).
3. [Publication](../../specs/gitops/git.md#the-server) and
   [engine access](../../specs/gitops/engine.md#the-project-and-the-git-credential)
   exercise different clients and credentials.

A successful chart render establishes only what was requested. See the
[qualification limits](../../addons/gitlab/README.md#qualification-still-required)
before relying on this integration.
