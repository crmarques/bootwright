# A GitLab operator install is refused, stuck or leaves objects behind

How GitLab installs through its operator on OpenShift, what it needs around it,
when it is ready and what removing it keeps. The package is
[`addons/gitlab`](../../addons/gitlab/README.md), and its access evidence is in
[GitLab readiness](gitlab-readiness.md). The figures are GitLab's statements about
chart 10.x and operator 3.x, read in its documentation and sources; they are not
Bootwright rules.

## The route

- GitLab calls the operator "only suitable for specific scenarios in production use". The
  OLM route is documented as experimental ("GitLab does not support any issues related to
  instances deployed using OLM") and the CSV carries `maturity: alpha`. The recommended
  routes are the release manifest or the operator's Helm chart, and the package applies the
  namespaced OpenShift manifest in `gitlab-system`.
- Known limits: no management of an existing Helm-chart instance, no Git over SSH through
  OpenShift Routes, no workload identity, upgrades one minor at a time. The operator is
  installed by a cluster administrator and does not include GitLab Runner.
- The OLM package `gitlab-operator-kubernetes` exists in both `certified-operators` and
  `community-operators` (same bundle), so a Subscription names `source`. Its CSV supports
  OwnNamespace only and carries `olm.maxOpenShiftVersion` 4.22, which blocks the next cluster
  minor update ([OLM lesson](olm-exact-install-approval.md)).
- Each operator release lists exactly three chart versions and rejects any other with
  `chart version <v> not supported; please use one of the following`. The charts are in the
  operator image. Chart 10.N.x matches GitLab 19.N.x. Only `apps.gitlab.com/v1beta1` ships.

## What it needs around it

- External PostgreSQL (17 to 18 for 19.x, with `amcheck`, `btree_gist`, `pg_trgm` and
  `plpgsql`, an empty `gitlabhq_production`), external Redis (7.0 minimum, standalone or
  Sentinel, not Cluster) and object storage. Chart 10 removed the bundled PostgreSQL, Redis
  and MinIO.
- Object storage needs a separate bucket for each type, plus the registry, backups with a
  temporary bucket and Pages, "otherwise performing a restore from backup doesn't function
  properly". The consolidated connection is one Secret whose `connection` key holds a Fog
  document; the registry takes a separate Secret and backups a third in `.s3cfg` form. GitLab
  tests only Amazon S3, Google Cloud Storage and Azure Blob; a Ceph RGW works through
  `provider: AWS`, `endpoint`, `path_style: true`, with server-side encryption only over
  HTTPS, and compatibility is not guaranteed.
- cert-manager must be installed before the operator: it makes the webhook certificate. The
  operator forces the chart's own cert-manager off. The webhook
  `gitlab-validating-webhook-configuration` has `failurePolicy: Fail` on `gitlabs`, so an
  operator pod or certificate that is not ready refuses the apply of the `GitLab`
  (`MountVolume.SetUp failed for volume "cert": secret "webhook-server-cert" not found`).
- The operator sets `global.ingress.configureCertmanager` true, the opposite of the chart
  default, and the chart's Issuer is Let's Encrypt HTTP01, which needs public reachability.
  Without public ACME the issuer Job fails, so set `global.ingress.configureCertmanager` and
  `global.gatewayApi.configureCertmanager` false when you supply certificates.
- Routing: Gateway API with Envoy Gateway is recommended (the only mode with Git over SSH),
  bundled NGINX is deprecated, and OpenShift Routes need `nginx-ingress.enabled: false`,
  `global.hosts.domain` set to the apps domain, `global.ingress.class: none` and the
  annotation `route.openshift.io/termination: "edge"`. Chart 10 flipped the defaults
  (`global.gatewayApi.enabled: true`, `installEnvoy: true`, `prometheus.install: true`), so
  set `prometheus.install=false` on OpenShift.
- Host names come from `global.hosts` (`gitlab`, `registry`, `kas`, `pages`, `smartcard`).
  Application pods use `nonroot-v2` through `gitlab-app-nonroot`, and bundled NGINX needs the
  custom SCC that only the release manifest ships. Gitaly's PVC defaults to 50Gi `ReadWriteOnce`
  on the default StorageClass.

## The GitLab resource

- `spec.chart.version` is a semver string and `spec.chart.values` is free-form, so the schema
  validates little. `metadata.name` is the Helm release name and prefixes every object.
- The root password Secret is `<name>-gitlab-initial-root-password` key `password`; create it
  before the `GitLab`, and it applies only on first initialization.
- Phases are `Preparing` and `Running`, conditions `Initialized`, `Upgrading` and `Available`.
  `Available=True` holds when every Webservice and Sidekiq Deployment is complete. It says
  nothing about Gitaly, the registry, KAS, the migrations Job or Route reachability. A rollout
  "may take 5-10 minutes".
- Upgrade: back up, apply the new operator, wait for its pod, then raise `spec.chart.version` to
  one of the three allowed versions. The annotation `gitlab.io/disable-zero-downtime-upgrade:
  "true"` scales Webservice and Sidekiq to zero, migrates and restores.

## Removal and disconnected

- The `GitLab` has no finalizer, so deleting it is garbage collection. The Gitaly PVCs and the
  Secrets the shared-secrets Job created survive, and a new `GitLab` of the same name reuses
  them. Prometheus history, Toolbox scratch PVCs, Gateways and LoadBalancer Services are
  deleted. A GitOps tool recreates a deleted `GitLab` unless it leaves the repository first.
  Deleting the operator manifest removes the CRD and SCC.
- The charts are inside the operator image, but the CSV's `relatedImages` lists only the
  operator image, so a catalog-driven mirror misses the operand images (under
  `registry.gitlab.com/gitlab-org/build/cng/`, tagged `$GITLAB_VERSION-ubi`). There is no
  global registry override: mirror per subchart `image.repository` or by tag at the cluster
  level.
