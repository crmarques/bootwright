# What a GitLab instance needs around its operator

- **Rules:** GIT-5, GITLAB-2, GITLAB-5
- **Source:** GitLab documentation and sources of chart 10.x and operator 3.x,
  read for the code of main; check newer releases again

The install itself: [the operator](gitlab-operator.md).

## Data services

- External PostgreSQL (17 to 18 for GitLab 19.x, with `amcheck`, `btree_gist`,
  `pg_trgm` and `plpgsql`, and an empty `gitlabhq_production`), external Redis
  (7.0 at least, standalone or Sentinel, not Cluster) and object storage. Chart
  10 removed the bundled PostgreSQL, Redis and MinIO.
- The `gitlab-services` add-on runs one PostgreSQL and one Redis, each on one
  volume: no redundancy.
- Object storage needs a separate bucket for each type, plus the registry,
  backups with a temporary bucket, and Pages, "otherwise performing a restore
  from backup doesn't function properly".
- The consolidated connection is one Secret whose `connection` key holds a Fog
  document. The registry takes a separate Secret, and backups a third one in
  `.s3cfg` form.
- GitLab tests only Amazon S3, Google Cloud Storage and Azure Blob. A Ceph RGW
  works through `provider: AWS`, `endpoint` and `path_style: true`, with
  server-side encryption only over HTTPS. Compatibility is not guaranteed.

## Certificates

- cert-manager must be installed before the operator: it makes the webhook
  certificate. The operator forces the chart's own cert-manager off.
- The webhook `gitlab-validating-webhook-configuration` has
  `failurePolicy: Fail` on `gitlabs`. An operator pod or certificate that is not
  ready refuses the apply of the `GitLab`
  (`MountVolume.SetUp failed for volume "cert": secret "webhook-server-cert"
  not found`).
- The operator sets `global.ingress.configureCertmanager` to true, the opposite
  of the chart default, and the chart's Issuer is Let's Encrypt HTTP01, which
  needs public reachability. Without public ACME the issuer Job fails. With your
  own certificates, set `global.ingress.configureCertmanager` and
  `global.gatewayApi.configureCertmanager` to false.

## Routing and pods

- Gateway API with Envoy Gateway is recommended (the only mode with Git over
  SSH), and bundled NGINX is deprecated.
- OpenShift Routes need `nginx-ingress.enabled: false`, `global.hosts.domain`
  set to the apps domain, `global.ingress.class: none` and the annotation
  `route.openshift.io/termination: "edge"`.
- Chart 10 flipped the defaults (`global.gatewayApi.enabled: true`,
  `installEnvoy: true`, `prometheus.install: true`), so set
  `prometheus.install=false` on OpenShift.
- Host names come from `global.hosts` (`gitlab`, `registry`, `kas`, `pages`,
  `smartcard`).
- Application pods use the SCC `nonroot-v2` through `gitlab-app-nonroot`.
  Bundled NGINX needs a custom SCC that only the release manifest ships.
- Gitaly's PVC defaults to 50Gi `ReadWriteOnce` on the default StorageClass.

## Disconnected sites

- The charts are inside the operator image, but the CSV's `relatedImages` lists
  only the operator image, so a catalog-driven mirror misses the operand images
  (under `registry.gitlab.com/gitlab-org/build/cng/`, tagged
  `$GITLAB_VERSION-ubi`).
- There is no global registry override: mirror per subchart `image.repository`,
  or by tag at the cluster level.
