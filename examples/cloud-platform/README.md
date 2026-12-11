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

## Layout

```
examples/cloud-platform/
  input-files/          what the operator writes: the repository `foundation`
    environment.yaml
    entitlements/
    secrets/            declarations only
    infra/              providers, networks, network-configs, os, services, machines
    clusters/           four OpenShift clusters, the Ceph cluster and its resources
    addon-bindings/     fifteen bindings of add-ons
    git/                the Git server and six repositories
    gitops/             the engine and five GitOps bindings
    fleets/             the fleet
  gitops-repos/         what the five GitOps repositories hold after the first apply
    cluster-base/  infra-basic/  management/  platform/  governance/
```

`input-files/` follows the recommended layout of
[kinds](../../specs/api/kinds.md). The sixth repository, `foundation`, is
`input-files/` itself.

## The platform

| Thing | Name | Notes |
| --- | --- | --- |
| Environment | `cloud-platform` | Sites `dc1`, `dc2`, `dc3`. |
| Controller | Machine `controller` | It also runs the artifact server. |
| Ceph cluster | `ceph-stretch` | Stretch mode over `dc1` and `dc2`. Six data machines that Bootwright installs, and an arbiter in `dc3` that someone else installed. |
| Bare-metal OpenShift | `ocp-east`, `ocp-west` | Three machines each. |
| Hub OpenShift | `hub-east`, `hub-west` | Six virtual machines each, on `ocp-east` and `ocp-west`. |
| Git server | `gitlab` | Installed on `hub-east` by the binding `git-server`. |
| Fleet | `cloud-platform` | Active hub `hub-east`, passive hub `hub-west`, members `ocp-east` and `ocp-west`. |

## The GitOps repositories

| Repository | Clusters | Content |
| --- | --- | --- |
| `cluster-base` | all four | `openshift-release`: the version of each cluster. |
| `infra-basic` | all four | `nmstate`, `secondary-networks`, `fdf-external-ceph`, `openshift-virtualization`, `metallb`, `cert-manager`. |
| `management` | the hubs | `gitlab`, `acm`. |
| `platform` | the workload clusters | `apps`: content that people write. |
| `governance` | all four | `quotas` and `policies`: content that people write. |

Three add-ons have nothing in Git: Bootwright itself applies the engine
(`openshift-gitops`), and `tuned-profile` and `ceph-upgrade` hold only
playbooks.

### What Bootwright writes, and what people write

Bootwright writes each file once, at the first `apply`, and only when it is
missing. After that, Git owns it.

- An add-on folder, such as `infra-basic/fdf-external-ceph/`: `metadata.yaml`,
  `common/<step>/` with the templates of the package, and
  `clusters/<cluster>/<step>/` with the first values of that cluster.
- `argocd/clusters/<cluster>/`: one Application file per step.
- For the generic add-on `git-content`, only an empty frame. The content of
  `platform/apps/`, `governance/policies/` and of the two `content` folders
  under `governance/quotas/` stands for commits of people.

## The order of the first apply

1. The six Ceph data machines and the six bare-metal OpenShift machines are
   installed. The arbiter is only reached.
2. `ocp-east` and `ocp-west` are installed. `ceph-tuning` runs on the seven
   Ceph machines.
3. `ceph-stretch` is built, then its hop `ceph-upgrade-01`, then its pools
   and its file system.
4. On `ocp-east` and `ocp-west`, Bootwright itself applies what the virtual
   machines need: `nmstate`, `secondary-networks`, `virtualization` and
   `data-foundation`. It installs the engine (`gitops-engine`) on both
   clusters at the same time.
5. The twelve virtual machines, then `hub-east` and `hub-west`.
6. On `hub-east`, Bootwright itself applies what the Git server needs:
   `cert-manager`, `data-foundation`, then `git-server`. It installs the
   engine on both hubs at the same time.
7. Bootwright publishes the six repositories and hands each cluster over to
   its engine.
8. The engines apply the rest from Git: `load-balancer`,
   `cluster-management`, `cluster-release`, `platform-apps`,
   `governance-quotas`, and `data-foundation` on `hub-west`. Last comes
   `fleet-policies`, after `cluster-management` on `hub-east`.

## Files worth reading

| File | Shows |
| --- | --- |
| `input-files/environment.yaml` | Domains, sites and shared defaults. |
| `input-files/infra/os/rhel-ceph-node.yaml` | An install profile; `proxy: null` switches a default off; SSH only from named sources. |
| `input-files/infra/machines/ceph-stretch/machine-07.yaml` | A machine that Bootwright only reaches. |
| `input-files/clusters/ceph-stretch/cluster.yaml` | Stretch mode, services in the vendor's format, sign-on. |
| `input-files/addon-bindings/data-foundation.yaml` | One binding for four clusters, selected by label, with bound objects and one override per cluster. |
| `input-files/addon-bindings/git-server.yaml` | An input that comes from the output of another binding. |
| `input-files/addon-bindings/ceph-upgrade-01.yaml` | An upgrade hop. |
| `input-files/addon-bindings/governance-quotas.yaml` | The generic add-on with a path and the per-cluster layout. |
| `gitops-repos/infra-basic/fdf-external-ceph/` | The layout of an add-on folder. |
| `gitops-repos/cluster-base/openshift-release/` | The release folder of each cluster. |
| `gitops-repos/governance/quotas/` | Shared content of people, and the change of one cluster. |

## What was checked

Nothing in this example has run on a machine or on a cluster.

A set of tools checked it:

- every object uses only fields that the specs declare;
- every reference names an object that exists;
- every step folder builds, with kustomize 5.8.1 or Helm 4.2.2;
- the files under `gitops-repos/` that Bootwright writes are what a tool
  generates from the packages and the bindings;
- the YAML excerpts in the specs equal these files.

The product names, channels and versions of the vendors' operators and
images are placeholders. Check them against the vendors' catalogs before a
real use.
