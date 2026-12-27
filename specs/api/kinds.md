# Kinds

- **Area:** none
- **Owns:** The list of the kinds, and a layout for the input files
- **Related:** [objects](objects.md), [definitions](definitions.md),
  [environment](environment.md)

## Model

These are all kinds. Each one describes a type of thing in generic words. What only one
product has is in its field `config`. The fields are in the
[definitions](../../apis/README.md), one file per kind, and
`bootwright explain --kind <Kind>` shows them.

### Input files

**Extension** says which object names it: the object itself, or the one that it belongs
to. **Built** says whether Bootwright makes something for the object
([units](../lifecycle/build.md#what-gets-built)). Every other object only describes.

| Kind | Describes | Extension | Built | Rules |
| --- | --- | --- | --- | --- |
| **Shared** | | | | |
| `Environment` | DNS zones, sites, defaults | none | no | [environment](environment.md) |
| `Secret` | A secret by type and parts, never its value | none | no | [secrets](../trust/secrets.md) |
| **Machines** | | | | |
| `MachineProvider` | Where machines come from | itself | no | [providers](../infra/providers.md) |
| `BareMetalHost` | A physical host: hardware controller and ports | its provider | no | [machines](../infra/machines.md) |
| `Machine` | A machine: hardware, disks, addresses, who installs it | its provider, and its `MachineOS` | yes | [machines](../infra/machines.md), [disks](../infra/disks.md) |
| `MachineOS` | An operating system and its settings | itself | no | [os](../infra/os.md) |
| **Networks** | | | | |
| `Network` | A layer-2 network that exists | none | no | [networks](../infra/networks.md) |
| `MachineNetworkConfig` | Interfaces, routes and DNS servers of machines | none | no | [networks](../infra/networks.md) |
| `EgressProfile` | A proxy, and what is reached without it | none | no | [networks](../infra/networks.md) |
| **Services** | | | | |
| `ArtifactServer` | The file server for installs, on the controller | itself | yes | [services](../infra/services.md) |
| `DNSServer`, `NTPServer`, `Proxy`, `Registry`, `LDAPServer`, `OIDCProvider` | A service that others run | none | no | [services](../infra/services.md) |
| **Clusters** | | | | |
| `KubernetesCluster` | A Kubernetes cluster, built here or by others | itself | with `managed: true` | [clusters](../infra/clusters.md) |
| `StorageCluster` | A storage cluster | itself | yes | [clusters](../infra/clusters.md) |
| `ClusterGroup` | Clusters that can stand in for each other | none | no | [groups](../gitops/groups.md) |
| `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket` | A thing inside a storage cluster | its cluster | yes | [clusters](../infra/clusters.md) |
| **Content** | | | | |
| `AddonBinding` | An add-on on a set of targets, with its inputs | none | once per target | [bindings](../gitops/bindings.md) |
| `GitServer` | The Git server for the hand-over | itself | yes | [git](../gitops/git.md) |
| `GitRepository` | A repository with content for clusters | its server | yes | [git](../gitops/git.md) |
| `GitOpsEngine` | The engines that take the content over | itself | once per cluster | [engine](../gitops/engine.md) |

### Other files

| Kind | File | Rules |
| --- | --- | --- |
| `KindDefinition`, `InterfaceDefinition` | `apis/core/` | [definitions](definitions.md) |
| `Extension`, `Implementation` | `extensions/<name>/` | [extensions](../core/extensions.md) |
| `Addon` | `addons/<name>/addon.yaml` | [add-ons](../gitops/addons.md) |

### A layout for the input files

The path of a file has no meaning (INPUT-4), so the layout is free. The example
`examples/cloud-platform` uses this one.

```
input-files/
  environment.yaml
  secrets/<topic>.yaml
  infra/providers/<name>.yaml
  infra/hosts/<provider>/<name>.yaml
  infra/networks/<name>.yaml
  infra/network-configs/<name>.yaml
  infra/os/<name>.yaml
  infra/services/<kind>-<name>.yaml
  infra/machines/<cluster>/machine-NN.yaml
  clusters/<cluster>/cluster.yaml
  clusters/<cluster>/<kind>/<name>.yaml     objects inside a storage cluster
  cluster-groups/<name>.yaml
  addon-bindings/<name>.yaml
  git/servers/<name>.yaml
  git/repositories/<name>.yaml
  gitops/engines/<name>.yaml
```
