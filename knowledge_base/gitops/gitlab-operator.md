# A GitLab operator install is refused, stuck or leaves objects behind

- **Source:** documents of GitLab and the sources of chart 10.x and operator 3.x. The
  add-on never ran on a cluster. Look again for a newer release.

What it needs around it: [databases, storage and routes](gitlab-dependencies.md).

## The route

- GitLab calls the operator "only suitable for specific scenarios in production use".
  The recommended routes are the release manifest and the operator's Helm chart.
  Bootwright applies the namespaced OpenShift manifest in `gitlab-system`.
- The OLM route is experimental ("GitLab does not support any issues related to
  instances deployed using OLM") and the CSV carries `maturity: alpha`.
- The OLM package `gitlab-operator-kubernetes` exists in `certified-operators` and in
  `community-operators` (same bundle), so a Subscription names `source`. Its CSV
  supports OwnNamespace only and carries `olm.maxOpenShiftVersion` 4.22, which blocks
  the next cluster minor update ([operators and
  OLM](../openshift/operators-and-olm.md)).
- Known limits: no management of an existing Helm-chart instance, no Git over SSH
  through OpenShift Routes, no workload identity, upgrades one minor at a time. A
  cluster administrator installs it, and it does not include GitLab Runner.
- Each operator release lists exactly three chart versions and rejects any other with
  `chart version <v> not supported; please use one of the following`. The charts are in
  the operator image. Chart 10.N.x matches GitLab 19.N.x. Only `apps.gitlab.com/v1beta1`
  ships.

## The `GitLab` resource

- `spec.chart.version` is a semver string. `spec.chart.values` is free-form, so the
  schema validates little. `metadata.name` is the Helm release name and prefixes every
  object.
- Without a setting, the Secret of the root password is
  `<name>-gitlab-initial-root-password`, key `password`. The add-on names its own one
  with `global.initialRootPassword.secret`. Create it before the `GitLab`: it counts
  only at the first start.
- Phases are `Preparing` and `Running`; conditions are `Initialized`, `Upgrading` and
  `Available`. A rollout "may take 5-10 minutes".
- `Available=True` means that every Webservice and Sidekiq Deployment is complete. It
  says nothing about Gitaly, the registry, KAS, the migrations Job or whether a Route
  answers.
- So `Running` proves no access. Try the HTTPS address, a login and a push ([the first
  token](gitlab-first-token.md)).
- Upgrade, for a person: back up, apply the new operator, wait for its pod, then raise
  `spec.chart.version` to one of the three allowed versions. The annotation
  `gitlab.io/disable-zero-downtime-upgrade: "true"` scales Webservice and Sidekiq to
  zero, migrates and restores.

## On another cluster, with the same volumes

Read in chart 10.6.1, operator 3.6.1 and GitLab 19.6. Never tried.

- The operator watches only its own namespace, and its webhook only `gitlab-system`. So the
  `GitLab`, and all that moves with it, is there.
- Of the Secrets that the chart makes, only `gitlab-rails-secret` must be the same: it
  encrypts what the database holds. The others join parts of one instance. With Git over
  SSH, the host keys would count too, because clients remember them.
- The job for the Secrets fills only fields that are missing in `gitlab-rails-secret`, and
  writes the document again. GitLab makes a field that is still missing in each pod by
  itself, a different one in each.
- The claims have the same names everywhere: `repo-data-gitlab-gitaly-0`, and
  `data-postgres-0` and `data-redis-0` of the add-on.
- The operator makes one part after the other: the Secrets, Gitaly, the Toolbox, the
  migrations, then the web server. It does not wait for the database.
- **A job that failed stays failed.** The operator takes `status.failed` above 0 for the end
  and never makes the job again. The one for the migrations waits 30 seconds for PostgreSQL
  and Redis and tries that seven times, in about a quarter of an hour. A database that comes
  later, for example because its volume was on a cluster that is lost, leaves GitLab down for
  good. `gitlab.migrations.backoffLimit` and `activeDeadlineSeconds` give it more time.

## Removal

- The `GitLab` has no finalizer, so deleting it is garbage collection.
- The Gitaly PVCs and the Secrets that the shared-secrets Job created survive, and a new
  `GitLab` of the same name reuses them.
- Prometheus history, Toolbox scratch PVCs, Gateways and LoadBalancer Services are
  deleted.
- A GitOps engine recreates a deleted `GitLab` unless it leaves the repository first.
- Deleting the operator manifest removes the CRD and the SCC.
