# cloud-platform

A whole platform, written in the new API: a stretched Ceph cluster, two
bare-metal OpenShift clusters, two hub OpenShift clusters on virtual
machines, a managed Git server and the GitOps flow.

Every value is a documentation value (`example.test`, `192.0.2.0/24`,
`198.51.100.0/24`, `203.0.113.0/24`). No file holds a secret value: the files
under `input-files/secrets/` only declare the Secrets, and Bootwright
generates their values or the operator sets them in the keyring.

The specs that this example follows are in [specs](../../specs/README.md).
The packages of the add-ons that it binds are in [addons](../../addons).

## Select inventory

Every input has a `component` label. Machines and their physical host records
share `cluster`, `site`, `role`, `node-role`, `platform` and `provider` where
applicable. A virtual machine also names its `host-cluster`. These inventory
labels do not set Kubernetes node labels or assign Ceph services.

```sh
bootwright get --kind Machine --selector component=ceph
bootwright get --kind Machine --selector component=ceph,node-role=osd
bootwright get --kind Machine --selector cluster=ocp-east,platform=bare-metal
bootwright get --kind Machine --selector role=hub,node-role=worker
```

Select the cluster kind to plan a cluster installation. A Machine selector
identifies individual machines. Preview the resulting plan with `--dry-run`.

## Layout

```
examples/cloud-platform/
  input-files/          what the operator writes: the repository `blueprint`
    environment.yaml
    entitlements/
    secrets/            declarations only
    infra/              providers, hosts, networks, network-configs, os, services, machines
    clusters/           four OpenShift clusters, the Ceph cluster and its resources
    addon-bindings/     fifteen bindings of add-ons
    git/                the Git server and six repositories
    gitops/             the engine and five GitOps bindings
    fleets/             the fleet
  gitops-repos/         five GitOps repositories after seeding and operator edits
    cluster-base/  infra-basic/  management/  platform/  governance/
```

`input-files/` follows the recommended layout of
[kinds](../../specs/api/kinds.md). The sixth repository, `blueprint`, is
`input-files/` itself.

## The platform

This is the production reference for [release qualification](../../QUALIFICATION.md).
The [dependency test](../../internal/plan/reference_test.go) checks both
virtualization chains, Ceph storage, the GitLab bootstrap sequence and
GitOps adoption. Run `make check` after changing the example. Verify
[placement](../../tests/test_contracts.py) and the selected versions together.
The reference stops before Metro-DR policy deployment and independent
management-plane recovery. ACM membership import remains attended.

| Thing | Name | Notes |
| --- | --- | --- |
| Environment | `cloud-platform` | Sites `dc1`, `dc2`, `dc3`. |
| Controller | Machine `controller` | It also runs the artifact server. |
| Ceph cluster | `ceph-stretch` | Stretch mode over `dc1` and `dc2`. Six data machines that Bootwright installs, and an arbiter in `dc3` that someone else installed. |
| Bare-metal OpenShift | `ocp-east`, `ocp-west` | Three machines each. |
| Hub OpenShift | `hub-east`, `hub-west` | Six virtual machines each, on `ocp-east` and `ocp-west`. |
| Git server | `platform-git` | Installed on `hub-east` by the binding `git-server`. |
| Fleet | `cloud-platform` | Active hub `hub-east`, passive hub `hub-west`, members `ocp-east` and `ocp-west`. |

## The GitOps repositories

| Repository | Clusters | Content |
| --- | --- | --- |
| `cluster-base` | all four | `openshift-release`: the version of each cluster. |
| `infra-basic` | all four | `nmstate`, `node-networks`, `guest-bridge`, `secondary-networks`, `fdf-external-ceph`, `openshift-virtualization`, `metallb`, `cert-manager`. |
| `management` | the hubs | `gitlab-services`, `gitlab`, `acm`. |
| `platform` | the workload clusters | `apps`: content that people write. |
| `governance` | both workload clusters and the active hub | Quotas and the `shop` namespace on the workloads, policies on the hub. The passive hub is eligible but has no child here. |

Three add-ons have nothing in Git: Bootwright itself applies the engine
(`openshift-gitops`), and `tuned-profile` and `ceph-upgrade` hold only
playbooks.

### What Bootwright writes, and what people write

Bootwright seeds each new step once. It stages each Application outside
the watched directory while prerequisites are being verified. After the
[hand-off](../../specs/gitops/engine.md#the-hand-off) Git owns the content.
A missing file from a previously seeded step requires a decision.

- An add-on folder, such as `infra-basic/fdf-external-ceph/`: `metadata.yaml`,
  `common/<step>/` with the templates of the package, and
  `clusters/<cluster>/<step>/` with the first values of that cluster.
- `argocd/clusters/<cluster>/`: one Application file per step.
- For the generic add-on `git-content`, only an empty frame. The content of
  `platform/apps/`, `governance/policies/` and of the two `content` folders
  under `governance/quotas/` stands for commits of people.

## Before the first apply

Provide DNS routing for `git.example.test` and the Ceph object gateway.
The [data services binding](input-files/addon-bindings/gitlab-services.yaml)
deploys PostgreSQL and Redis on retained Data Foundation volumes. Ceph
provides the dedicated S3 user and 13 buckets. Bootwright generates the
[credentials](input-files/secrets/git.yaml) locally and passes connection
outputs to the [GitLab binding](input-files/addon-bindings/git-server.yaml).
This example uses manual enrollment after GitLab starts. To enroll during
the first full apply, add the [automatic management block](../../addons/gitlab/README.md#access-and-renewal)
to the binding before initialization. Review the privileged action and
skip the manual account and token steps below. Verify DNS,
trust and access from the controller and the hub. Back up service data
and keys independently of the controller repository copies.
The [package](../../addons/gitlab/README.md) gives the exact parts and
qualification limits. It includes the namespaced GitLab Operator release
manifest for OpenShift.

Keep an independent copy of the initial inputs, package catalog, keys,
credentials and installation material. Verify the FDF operator release
provides the export script independently of the cluster ConfigMap. Check
both KubeVirt hosts for capacity, networking and shared volume support.

## Choose the first deployment

Start from `input-files` for empty generic content folders. This verifies
the GitOps routes and leaves the first workload change to their owners.
The shop namespace and its limits require a separate content commit.

For the workload rehearsal, initialize the context and preload only the
reviewed human content before pinning the plan. The following planned CLI
workflow starts in this directory. Use fresh staging directories because
each update replaces the complete local tree.

```sh
bootwright context init --name cloud-platform --from-dir input-files
bootwright context use --name cloud-platform
stage=$(mktemp -d)
mkdir -p "$stage/governance/quotas/common" "$stage/platform/apps"
cp -R gitops-repos/governance/quotas/common/content "$stage/governance/quotas/common/"
cp gitops-repos/platform/apps/*.yaml "$stage/platform/apps/"
bootwright git update --name governance --from-dir "$stage/governance" --local
bootwright git update --name platform --from-dir "$stage/platform" --local
bootwright apply --dry-run
```

Review both commits, the generated overlays and the complete plan before
approval. Keep the watched Application directories under administrator
control. The first apply must preserve the content, detect conflicts before
publishing and prove that the namespace is ready before activating its
consumers. The checked-in repositories illustrate the resulting layers.

## Authorize the first group

This example selects GitLab. For a fresh Gitea installation, use the
[alternate binding and enrollment instructions](../git-servers/README.md)
before initializing the context.

With an empty Owner slot, the first full apply selects the GitLab service
and its prerequisites. `secret list` shows the token as `waiting`. Review
the installation scope and sensitive effects before execution.

```sh
bootwright apply --dry-run
bootwright apply
```

Restrict public access during enrollment. Once GitLab is reachable at the
verified URL, disable public sign-up, require two-factor authentication,
check the administrator recovery method and verify the private project
defaults through the [instance settings](https://docs.gitlab.com/api/settings/).
Create a dedicated non-admin account allowed to create top-level groups.
Leave the `platform` group for Bootwright. Set `OWNER_USER_ID` to the account's
numeric ID. Place a temporary administrator API token in an owner-only
file outside Git. Review the URL, user ID, expiry and acceptance ID.

```sh
bootwright secret enroll --name gitlab-owner-token --user "$OWNER_USER_ID" --from-file "$ADMIN_TOKEN_FILE" --dry-run
bootwright secret enroll --name gitlab-owner-token --user "$OWNER_USER_ID" --from-file "$ADMIN_TOKEN_FILE"
```

Revoke the temporary administrator token immediately. If issuance was
interrupted, inspect GitLab and revoke any orphaned token before manual
recovery. For manual enrollment, sign in as the dedicated account, issue
an expiring personal token with only `api` scope and use
`bootwright secret set --name gitlab-owner-token --from-file "$OWNER_TOKEN_FILE"`.
Keep both token values out of Git, arguments and logs.

```sh
bootwright secret describe --name gitlab-owner-token
bootwright apply --dry-run
```

The [GitServer](input-files/git/servers/platform-git.yaml) step configures the
group and encrypted controller grants. Review the publication inputs and
approve the full `bootwright apply` for publication and transfer. After
enrollment the ordinary apply needs no separate installation command.
External Git uses its existing credentials and service policy.

## One valid order for the first apply

1. Install the six Ceph data machines and six bare-metal OpenShift machines.
   Reach the provided arbiter. Apply the TuneD profile to the Ceph machines.
2. Build `ceph-stretch`, verify the transition `ceph-upgrade-01` and prepare
   the block pools and file system. Install `ocp-east` and `ocp-west`.
   Bootwright installs the GitOps engine on each available cluster.
3. On `ocp-east`, Bootwright directly applies the hosting prerequisites for
   the Git server. Prepare NMState, the secondary networks, virtualization
   and FDF. For FDF prove the operator, export Ceph details and place the
   Secret before starting the storage connection.
4. Create the six eastern virtual machines and install `hub-east`. Apply
   cert-manager, FDF and GitLab directly on that hub. Verify external
   dependencies, routing, TLS and Git access at the declared stable URL.
5. Publish the six repositories with protected branches. Verify the
   controller's push and fetch, and read access from each engine. Start
   pinned children in dependency order. Check that the engines can adopt
   the resources applied directly without changing their identities.
6. On `ocp-west`, let GitOps install the hosting prerequisites for the
   passive hub. Create the six western virtual machines, install `hub-west`
   and its engine, then deploy FDF there.
7. Complete the remaining steps. On each workload cluster `governance-quotas`
   supplies the `shop` namespace before `platform-apps`. On the active hub
   `fleet-policies` follows `cluster-management`. Validate and publish each
   pair's prepared children, then prove root adoption, child revisions,
   native readiness and ownership transfer.

The [fleet](../../specs/gitops/fleet.md) describes intended membership and
hub roles. Verify native member registration, placement, data availability,
hub restoration and fencing before relying on failover.

## Example hand-off on ocp-east

The controller creates the following projects and root outside the GitOps
repositories. It adds the private owner marks at runtime. Platform
administrators control the root's watched directory. The
[child](gitops-repos/platform/argocd/clusters/ocp-east/git-content-platform-apps-content.yaml)
uses the separate `layer-platform` project. It can manage only two namespaced
kinds in `shop`. The [governance layer](gitops-repos/governance/quotas/common/content/namespace.yaml)
owns the namespace.

```yaml
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: root-platform
  namespace: openshift-gitops

spec:
  clusterResourceWhitelist: []

  sourceRepos:
    - https://git.example.test/platform/platform.git

  destinations:
    - server: https://kubernetes.default.svc
      namespace: openshift-gitops

  namespaceResourceWhitelist:
    - group: argoproj.io
      kind: Application

---
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: layer-platform
  namespace: openshift-gitops

spec:
  clusterResourceWhitelist: []

  sourceRepos:
    - https://git.example.test/platform/platform.git

  destinations:
    - server: https://kubernetes.default.svc
      namespace: shop

  namespaceResourceWhitelist:
    - group: ""
      kind: LimitRange

    - group: ""
      kind: ConfigMap

---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: root-platform
  namespace: openshift-gitops

spec:
  project: root-platform

  source:
    repoURL: https://git.example.test/platform/platform.git
    path: argocd/clusters/ocp-east
    targetRevision: main

  destination:
    server: https://kubernetes.default.svc
    namespace: openshift-gitops

  syncPolicy:
    automated:
      selfHeal: true
      prune: false
```

## Day-2 change and recovery rehearsal

Change a default request in [limits.yaml](gitops-repos/platform/apps/limits.yaml).
Check both workload targets and their exact candidate revisions before
promotion. With Bootwright offline, verify that each child reconciles the
new commit and that the live `shop/defaults` LimitRange reflects it. A
namespace or role added through that folder must fail review. Order future
cross-layer changes through separate promotions and readiness checks.
The binding order controls Bootwright operations only.

For a maintenance rehearsal, record the installed cluster IDs, release
digests and member identities before the change. Complete the declared
Ceph upgrade. Verify that repeating the plan observes the final release
without replaying the first hop. Prepare a separate RHEL machine at the
monitor-only site. Change the host entry and the tiebreaker reference
together, then follow the [attended replacement procedure](../../specs/lifecycle/maintenance.md).
Keep the original provided OS intact. Verify the monitor map, client
access, GitOps health and the next recovery point. A proposed later release
must remain pending throughout the repair.

Qualify [site recovery](../../specs/gitops/fleet.md#site-recovery) separately.
The [Metro-DR rehearsal](../metro-dr/README.md) uses IBM Fusion Data Foundation and ACM.
Manage the vendor custom resources through GitOps and place credentials
separately from the controller keyring. The example does not supply a
qualified DR policy. Verify storage support, fencing, workload recovery,
hub restore and Git availability before relying on failover.

Refresh the [independent recovery point](../../specs/lifecycle/state.md#disaster-recovery)
after promotion or credential rotation. Include GitLab state, storage and
workload backups separately. A lost controller and GitLab require that
independent copy and its decryption keys. Fence old writers, recover the
selected revisions and hold reconciliation there. Verify a known data
sample, engine access and the changed LimitRange. Review pending `blueprint`
commits and newer layer changes before allowing both roots and children
to resume branch tracking. Finish with a fresh Git-only change.

## Files worth reading

| File | Shows |
| --- | --- |
| `input-files/environment.yaml` | Domains, sites and shared defaults. |
| `input-files/infra/os/rhel-ceph-node.yaml` | An install profile uses `egressProfileRef: null` to suppress the default and restricts SSH to named sources. |
| `input-files/infra/machines/ceph-stretch/machine-07.yaml` | A machine that Bootwright only reaches. |
| `input-files/clusters/ceph-stretch/cluster.yaml` | Stretch mode, services in the vendor's format, sign-on. |
| `input-files/addon-bindings/data-foundation.yaml` | One binding for four clusters, selected by label, with bound objects and one override per cluster. |
| `input-files/addon-bindings/git-server.yaml` | An input that comes from the output of another binding. |
| `input-files/addon-bindings/ceph-upgrade-01.yaml` | An upgrade hop. |
| `input-files/addon-bindings/governance-quotas.yaml` | The generic add-on with a path and the per-cluster layout. |
| `gitops-repos/infra-basic/fdf-external-ceph/` | The layout of an add-on folder. |
| `gitops-repos/cluster-base/openshift-release/` | The release folder of each cluster. |
| `gitops-repos/governance/quotas/` | Shared content of people, and the change of one cluster. |

## Qualification

These files illustrate the target contracts. The vendor product names,
channels, versions and image references need verification against the
selected catalogs. Rendering the examples offline does not exercise an
installation, a GitOps transfer, a backup or a restore. The
[acceptance plan](../../PLAN.md) lists those checks.
