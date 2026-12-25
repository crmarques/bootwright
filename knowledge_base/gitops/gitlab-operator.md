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

## Removal

- The `GitLab` has no finalizer, so deleting it is garbage collection.
- The Gitaly PVCs and the Secrets that the shared-secrets Job created survive, and a new
  `GitLab` of the same name reuses them.
- Prometheus history, Toolbox scratch PVCs, Gateways and LoadBalancer Services are
  deleted.
- A GitOps engine recreates a deleted `GitLab` unless it leaves the repository first.
- Deleting the operator manifest removes the CRD and the SCC.
