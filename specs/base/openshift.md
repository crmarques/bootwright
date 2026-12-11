# OpenShift clusters

This file covers the `OpenShiftCluster` kind and the work that Bootwright does on it. That work is the install with the vendor's agent-based installer, the checks before the first boot, and the steps right after the install. It also covers a worker that joins or leaves, and the removal of a cluster.

- **Area:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Owns:** the `OpenShiftCluster` kind; how an install is built, started, watched and resumed; the checks before the first boot; node labels, taints and roles after the install; the administrator kubeconfig as Bootwright's identity and as a produced value; the installer's work folder; adding a worker; the vendor path of a worker that leaves; the removal of a cluster.
- **Related:** [machines](machines.md), [providers](providers.md), [networks](networks.md), [services](services.md), [controller](controller.md), [versions](../gitops/versions.md), [objects](../api/objects.md), [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md), [destroy](../lifecycle/destroy.md), [secrets](../trust/secrets.md)

## Scope

- The version of a running cluster, upgrades and the rebuild way: [versions](../gitops/versions.md).
- Kubernetes content on a cluster (OLM operators, storage, load balancing): [packages](../gitops/packages.md), [bindings](../gitops/bindings.md), [engine](../gitops/engine.md).
- Secondary networks: the `secondary-networks` add-on ([packages](../gitops/packages.md)). This kind has no field for them.
- Machine identity, disks, `onRemoval`, power and media through a provider: [machines](machines.md), [providers](providers.md).
- Where the installer and `oc` of a release come from, and the controller that a FIPS cluster needs: [controller](controller.md).
- Address checks across objects, CIDR overlaps, the install address and the MTU: [networks](networks.md).
- Filling a managed Registry and selecting an endpoint of a managed service: [services](services.md).
- Change classes: [objects](../api/objects.md).
- The classes of sensitive effects, ownership, holds, the power rules and disk identity: [safety](../lifecycle/safety.md).
- Selection, order, dependents and the leave step at removal: [destroy](../lifecycle/destroy.md).
- The keyring and produced values: [secrets](../trust/secrets.md). Sessions and `cluster oc`: [access](../trust/access.md).

## Model

An `OpenShiftCluster` names its release, its nodes, its endpoints, its
networks and its install inputs. Each node is a declared `Machine` whose
operating system the cluster installer installs (`clusterInstalled`, see
[machines](machines.md)). The node entry gives the role.

The install version is `spec.release.version`, except under
`--release-rebuild direct`, where it is the version that the release folder
names at the pinned commit ([versions](../gitops/versions.md)).

| Step | What it does |
| --- | --- |
| `media` | Writes the installer inputs, builds the agent image, keeps the produced values, publishes the image privately. |
| `checks` | Proves that the DNS names and the virtual IPs are ready for this cluster. |
| `install` | Presents the image to each node, boots the nodes, waits for completion, ejects the media. |
| `placement` | Puts the declared node labels and taints on the nodes, once. |
| `join` | Adds one declared worker to a running cluster. |
| `leave` | Drains and deletes the node of a worker Machine that `destroy` removes. |

The first four steps of one cluster run in this order. Add-on runs on the
cluster need its `placement` step.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: OpenShiftCluster
metadata:
  name: ocp-east
  labels:
    role: workload
    location: east
spec:
  release:
    version: "4.22.22"
    channel: stable-4.22
  security:
    fips:
      enabled: true
    diskEncryption:
      unlock:
        tpm2: {}
  kubelet:
    autoSizingReserved: true
  install:
    endpoints:
      api:
        address: 192.0.2.74
      ingress:
        address: 192.0.2.75
    agent:
      redfishVirtualMedia:
        artifactServerEndpoint:
          serverRef: artifact-server
          endpointRef: ip-https
    pullSecretRef: openshift-pull-secret
    registries:
      credentials:
        - registry: cp.icr.io
          credentialsRef: ceph-registry-credentials
    nodeSSH:
      keyPairRef: ocp-east-cluster-admin-ssh-key
  networking:
    machineNetworkRefs:
      - machine-east
    clusterNetwork:
      - cidr: 198.18.0.0/17
        hostPrefix: 23
    serviceNetwork:
      - 198.19.0.0/20
  nodes:
    - name: master-1
      role: controlPlane
      machineRef: ocp-east-01
    - name: master-2
      role: controlPlane
      machineRef: ocp-east-02
    - name: master-3
      role: controlPlane
      machineRef: ocp-east-03
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Installer inputs | `install-config.yaml`, `agent-config.yaml` and install-time manifests in the installer's `openshift/` folder. |
| Disk encryption input | `openshift-install agent create cluster-manifests`, then `spec.diskEncryption` (`enableOn`, `mode: tpmv2`) in `agent-cluster-install.yaml`. |
| Build the boot image | `openshift-install agent create image` (`openshift-install-fips` for a FIPS cluster). It creates the installer's work folder. |
| Wait for the install | `openshift-install agent wait-for bootstrap-complete`, then `agent wait-for install-complete`, in the installer's work folder. They report a failed host validation or a failed install. |
| Present the image | The provider's media path: Redfish virtual media, `virtctl image-upload`, a vSphere datastore upload ([providers](providers.md)). |
| Release facts | `oc adm release info`. |
| Completion and identity | `ClusterVersion` (`Available`, `status.history`, `spec.clusterID`) and `Node`, read with the administrator kubeconfig. |
| Node labels and taints | A patch of the `Node` objects through the Kubernetes API. |
| Add a worker | `oc adm node-image create`, `oc adm node-image monitor`, `oc adm certificate approve`. |
| A worker leaves | `oc adm drain`, then `oc delete node`; the offline path deletes the node without a drain. |
| The vCenter login of a cluster | The `vsphere-creds` Secret in `kube-system`. |
| Time, kubelet, proxy, mirrors, trust | A chrony `MachineConfig`, a `KubeletConfig`, and the `proxy`, `imageDigestSources` and `additionalTrustBundle` fields of `install-config.yaml`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| The cluster | The owner mark that an install-time manifest puts on the cluster, and the cluster id of `ClusterVersion` that Bootwright recorded. Bootwright reads both with the administrator kubeconfig from the keyring. | Every node Machine is `absent`, or a removal of this cluster powered off every node and the provider reports each one off. Without a record: the cluster's API and endpoints do not answer, every node Machine is off, and the Machine records show that a `destroy` of this cluster removed it. Otherwise the cluster is `unknown`. A cluster whose nodes are only off is not `absent`. |
| A published boot image | The path that Bootwright recorded when it published the image. | The path holds no file. |
| A `Node` object | None of its own. It is content of an owned cluster. | The cluster does not list it. |
| The system on a node | Part of the cluster. The disk belongs to its Machine ([machines](machines.md)). | As for the cluster. |

## Rules

### Input

- **OPENSHIFT-1** Bootwright MUST install an `OpenShiftCluster` only with the
  agent-based installer of its install version.
- **OPENSHIFT-2** If the cluster has a number of `controlPlane` nodes other
  than 1, 3, 4 or 5, `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-3** If a cluster with one `controlPlane` node declares a
  `worker` or `infra` node, `validate` MUST refuse the cluster
  (`openshift.invalid`).
- **OPENSHIFT-4** If a Machine is a node of two clusters, or a node's Machine
  is not `clusterInstalled`, `validate` MUST refuse the cluster
  (`openshift.invalid`).
- **OPENSHIFT-5** If an endpoint source does not fit the platform, as the
  table below lists, `validate` MUST refuse the cluster (`openshift.invalid`).

| Platform | Nodes | Endpoint sources accepted |
| --- | --- | --- |
| `baremetal`, `vsphere` | more than one | `installer` only, and `api-int` has the address of `api`. |
| `none` | more than one | `external` or `loadBalancer`. |
| `none` | one | `node` or `external`. |

- **OPENSHIFT-6** If a virtual IP of the `installer` source is outside every
  machine network of the cluster, or `api` and `ingress` share an address,
  `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-7** If the machine networks, the cluster network, the service
  network and the endpoint addresses are not of one address family,
  `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-8** Where `spec.security.diskEncryption` is declared, Bootwright
  MUST refuse a node whose Machine has no TPM 2.0 that keeps its state, before
  any change (`openshift.invalid`).

An overlap of the cluster or service network with a declared Network is
refused as [networks](networks.md) states. The platform defaults from the
nodes and endpoints: `none` for one node, or when the endpoints use
`external` or `loadBalancer`; `vsphere` when every node is a vSphere machine;
and `baremetal` otherwise.

### Install inputs and secrets

- **OPENSHIFT-9** Bootwright MUST derive the installer inputs only from the
  pinned `foundation` commit, the install version and the versions of the
  Secrets that the cluster names.
- **OPENSHIFT-10** If the installer for the cluster reports another version
  than the install version, Bootwright MUST refuse before any change
  (`openshift.installer-version-mismatch`).
- **OPENSHIFT-11** Where `spec.security.fips.enabled` is `true`, Bootwright
  MUST set FIPS mode in the installer inputs.
- **OPENSHIFT-12** Bootwright MUST give the pull secret, the SSH key, the
  trust bundles and the registry logins to the installer only in its input
  files, and MUST NOT put them in a process argument or a process environment.
- **OPENSHIFT-13** Where `spec.install.registries.mirror` is declared,
  Bootwright MUST add to the installer's `imageDigestSources`, before the
  declared entries, the release and payload repositories mapped to that
  Registry endpoint with `NeverContactSource`, and MUST add the Registry's CA
  to the cluster's additional trust bundle.
- **OPENSHIFT-14** Bootwright MUST publish the boot image of an install or of
  a `join` step only at a random, private path of the artifact server, over
  HTTPS.
- **OPENSHIFT-15** When the `install` or `join` step ends, or when the cluster
  is removed, Bootwright MUST delete the published boot image.

The boot image holds the pull secret and the SSH public key, so it is private
on every provider. [SECRETS-1](../trust/secrets.md) covers the rest.

### Identity and produced values

- **OPENSHIFT-16** Bootwright MUST store the administrator kubeconfig and the
  `kubeadmin` password in the keyring, as produced values of the cluster,
  before the first node boots.
- **OPENSHIFT-17** Bootwright MUST store the installer's work folder (its
  state file and its `auth` folder) in the keyring, as the produced value
  `installer-state` of the cluster, when the installer creates it and before
  the `install` step ends.
- **OPENSHIFT-18** When a step needs the installer's work folder, Bootwright
  MUST restore it into a private temporary folder and MUST remove that folder
  when the step ends.
- **OPENSHIFT-19** Bootwright MUST use the administrator kubeconfig from the
  keyring as its identity on the cluster.
- **OPENSHIFT-20** When a cluster answers with another cluster id than the
  recorded one, or its owner mark does not hold, Bootwright MUST report the
  cluster as `foreign` (`safety.foreign`).
- **OPENSHIFT-21** Once a node may have booted the image of an install,
  Bootwright MUST NOT build that image or its installer inputs again for that
  install.

Waiting for an install and resuming one need the work folder. A new image
would carry a new identity, so the first image's nodes could not be reached.

### Before the first boot

- **OPENSHIFT-22** If `api`, `api-int` and one name under `*.apps` of the
  cluster do not resolve only to the declared addresses, Bootwright MUST block
  the cluster before its first node boots (`openshift.dns-not-ready`).
- **OPENSHIFT-23** If a host answers on a virtual IP of the `installer`
  source, Bootwright MUST block the cluster before its first node boots
  (`safety.foreign`).

The names are `<name>.<cluster>.<clusters domain>` of
[environment](../api/environment.md), for example
`api.ocp-east.clusters.example.test`.

### The install

- **OPENSHIFT-24** Bootwright MUST boot the nodes of one cluster in parallel.
- **OPENSHIFT-25** Bootwright MUST keep the image presented to each node
  until the install is complete.
- **OPENSHIFT-26** When the install is complete, Bootwright MUST eject the
  media and set each node to boot from its disk.
- **OPENSHIFT-27** Bootwright MUST record the `install` step `done` only when
  `ClusterVersion` is `Available`, its newest history entry is `Completed` at
  the install version, and every declared node is `Ready`.
- **OPENSHIFT-28** If the installer reports a failed host validation or a
  failed install, Bootwright MUST record the `install` step `failed` with the
  installer's message and the node that it names (`apply.step-failed`).
- **OPENSHIFT-29** When Bootwright observes an install whose record is
  `done`, it MUST answer `present` when the ownership proof holds and
  `ClusterVersion` is `Available`, whatever version the cluster runs.

After a failure, the operator fixes what the message names. When a node
already booted the image, the way out is
`destroy --kind OpenShiftCluster --name <cluster>`, then `apply`.

Two nodes that share a BMC or a media slot wait for each other
([plan](../lifecycle/plan.md)). The install writes the disk of each node: a
`data-loss` effect. On a physical node it is the disk that the Machine names
by serial number or WWN, after the check of [SAFETY-6](../lifecycle/safety.md).

### An install with an unknown outcome

- **OPENSHIFT-30** When an `install` step is `unknown` and the cluster
  answers with the recorded identity, Bootwright MUST wait again for
  completion with the installer and MUST NOT boot a node that runs.
- **OPENSHIFT-31** When an `install` step is `unknown`, no endpoint answers,
  and every node that runs shows only this install's image, Bootwright MUST
  boot each declared node that is off from that same image before it waits
  again for completion.
- **OPENSHIFT-32** When an `install` step is `unknown`, and Bootwright proves
  that no node ever booted the image and that no media is presented,
  Bootwright MUST treat the install as `absent`.
- **OPENSHIFT-33** In every other case of an `unknown` install, Bootwright
  MUST block only that cluster with a diagnostic that names two ways out:
  repair the access and apply again, or
  `destroy --kind OpenShiftCluster --name <cluster>` and then `apply`
  (`safety.unknown-state`).

### After the install

- **OPENSHIFT-34** When the install is complete, Bootwright MUST put the
  declared `labels` and `taints` on each node, once.
- **OPENSHIFT-35** Bootwright MUST give each `infra` node the label
  `node-role.kubernetes.io/infra`, and MUST NOT add a taint for that role.
- **OPENSHIFT-36** If a node already has another value for a declared label
  or taint key, Bootwright MUST NOT overwrite it and MUST block the
  `placement` step (`safety.foreign`).
- **OPENSHIFT-37** After the install, Bootwright MUST NOT change the
  cluster's settings through its API, except in the steps of this file, the
  replay of a release folder ([versions](../gitops/versions.md)), the add-on
  runs on the cluster and the hand-off ([engine](../gitops/engine.md)).

After the install, Git and the cluster's operators own node labels, time
sources, the kubelet and trust, so those fields are `initial`.

### A change after the install

- **OPENSHIFT-38** When a `controlPlane` entry is added to the `spec.nodes` of
  an installed cluster, `apply` MUST block the cluster
  (`apply.immutable-field-changed`).

A change of an `immutable` field blocks the cluster
([objects](../api/objects.md)). The way out is
`destroy --kind OpenShiftCluster --name <cluster>`, then `apply`.
`spec.release.version` and `spec.release.channel` are `initial`: a change is
a note and never upgrades the cluster ([versions](../gitops/versions.md)).

### Adding a worker

- **OPENSHIFT-39** When a declared `worker` or `infra` node of an installed
  cluster has no `Node`, `apply` MUST add it with the vendor's node-image
  flow, in a `join` step.
  Rests on DEC-77.
- **OPENSHIFT-40** In a `join` step, Bootwright MUST approve only the
  certificate requests whose node name is the name of that declared node.
  Rests on DEC-77.
- **OPENSHIFT-41** When a certificate request from another node is pending,
  Bootwright MUST leave it unapproved and report it
  (`openshift.request-not-approved`).
  Rests on DEC-77.
- **OPENSHIFT-42** When a `join` step is done, Bootwright MUST put the node's
  declared labels and taints on it, under the rules of the `placement` step.
  Rests on DEC-77.

### A node that leaves

- **OPENSHIFT-43** If the drain of a leave step fails, Bootwright MUST NOT
  delete the node and MUST NOT remove the Machine (`apply.step-failed`).
- **OPENSHIFT-44** If a node entry leaves `spec.nodes` while its Machine stays
  declared, `validate` MUST refuse the cluster (`openshift.invalid`).
  Rests on DEC-98.

An OpenShift node leaves only when `destroy` removes its Machine. The leave
step and the offline path are in [destroy](../lifecycle/destroy.md). The
message of OPENSHIFT-44 says to remove the Machine from `foundation` in the
same commit, and names `destroy --undeclared --kind Machine --name <m>`. A
`controlPlane` Machine cannot leave alone (`destroy.in-use`).

### Removing a cluster

- **OPENSHIFT-45** When `destroy` removes a cluster, Bootwright MUST power off
  every node Machine, eject its media and delete the published image.
- **OPENSHIFT-46** Bootwright MUST NOT erase the disk of a node when it
  removes a cluster.

The disk follows the `onRemoval` of its Machine ([machines](machines.md)).
The produced values go with the cluster's record
([secrets](../trust/secrets.md)). The removal changes nothing in Git, so the
next `apply` installs the cluster again and finds the same content.

### Sensitive effects

| Effect | Class |
| --- | --- |
| The install on the disk of a node | `data-loss` |
| A `join` step on the disk of a node | `data-loss` |
| The removal of a cluster | `data-loss` |

[safety](../lifecycle/safety.md) defines the classes.

## Scenarios

### OPENSHIFT-S1 The install of a bare-metal cluster

Proves: OPENSHIFT-1, OPENSHIFT-11, OPENSHIFT-16, OPENSHIFT-22, OPENSHIFT-23, OPENSHIFT-27, OPENSHIFT-34.

- Given `ocp-east` with three physical nodes, declared as in the example
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright builds the image with the installer of 4.22.22, in FIPS mode
- And it stores the administrator kubeconfig before the first boot
- And it proves the DNS names and the free virtual IPs before the boot
- And it records the install `done` only when `ClusterVersion` is `Completed` at 4.22.22
- And it then puts the node labels and taints on the nodes

### OPENSHIFT-S2 The controller stops in the middle of an install

Proves: OPENSHIFT-21, OPENSHIFT-30, OPENSHIFT-18.

- Given an install of `hub-east` whose step is `unknown` after a controller restart
- When the operator runs `bootwright apply` again
- Then Bootwright reads the cluster with the stored kubeconfig, and the cluster id matches
- And it restores the installer's work folder from the keyring into a temporary folder
- And it waits for completion again, without a new image and without a boot

### OPENSHIFT-S3 A virtual IP is already in use

Proves: OPENSHIFT-23.

- Given another host answers on `192.0.2.74`
- When the operator runs `bootwright apply`
- Then `ocp-east` is blocked with `safety.foreign` before any node boots
- And `ocp-west` and `ceph-stretch` continue

### OPENSHIFT-S4 A worker joins a running cluster

Proves: OPENSHIFT-39, OPENSHIFT-40, OPENSHIFT-42.

- Given a running `hub-east`, and a new node `worker-04` with a declared Machine
- When the operator runs `bootwright apply`
- Then Bootwright adds the node with `oc adm node-image create`
- And it approves only the certificate requests of `worker-04`
- And it puts the declared labels on `worker-04`

### OPENSHIFT-S5 A control-plane node is added

Proves: OPENSHIFT-38.

- Given an installed `ocp-west`, and a commit that adds a `controlPlane` entry to `spec.nodes`
- When the operator runs `bootwright apply`
- Then `ocp-west` is blocked with `apply.immutable-field-changed`
- And the other objects continue

### OPENSHIFT-S6 Another cluster answers

Proves: OPENSHIFT-20.

- Given `ocp-east` is recorded, and its API answers with another cluster id
- When the operator runs `bootwright apply`
- Then Bootwright reports `ocp-east` as `foreign` and changes nothing on it

### OPENSHIFT-S7 The removal of a cluster

Proves: OPENSHIFT-45, OPENSHIFT-46.

- Given an installed `hub-west`
- When the operator runs `bootwright destroy --kind OpenShiftCluster --name hub-west` and types the acceptance id
- Then Bootwright removes the add-on runs of `hub-west` first
- And it powers off the six node Machines and ejects their media
- And it erases no disk

### OPENSHIFT-S8 The drain of a leaving worker fails

Proves: OPENSHIFT-43.

- Given a running `hub-east`, and a pod on `worker-03` that blocks its eviction
- When the operator runs `bootwright destroy --kind Machine --name hub-east-worker-03`
- Then the drain of `worker-03` with `oc adm drain` fails
- And Bootwright reports `apply.step-failed` with the drain's message
- And it deletes no node and does not remove the Machine

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `openshift.invalid` | refused | An `OpenShiftCluster` breaks a rule of this file: topology, nodes, endpoints, networks, a TPM for disk encryption, or a node entry removed without its Machine (OPENSHIFT-2 to OPENSHIFT-8, OPENSHIFT-44). | Correct the field that the message names, then run `bootwright validate`. |
| `openshift.installer-version-mismatch` | refused | OPENSHIFT-10 | Add the installer of the install version to the catalog, or repair its declared source. Then run the command again. |
| `openshift.dns-not-ready` | blocked | OPENSHIFT-22 | Make the DNS names answer with the declared addresses only. Then run `bootwright apply`. |
| `openshift.request-not-approved` | note | OPENSHIFT-41 | Find the source of the request before a person approves it with `oc adm certificate approve`. |

## Fields

### OpenShiftCluster

One OpenShift cluster: its release, nodes, endpoints, networks and install inputs. A field is `immutable` unless the table says otherwise.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.release.version` | string | yes | | initial | The release of an install (`major.minor.patch`), unless `--release-rebuild direct` takes the version from Git ([versions](../gitops/versions.md)). |
| `spec.release.channel` | string | no | `stable-<major>.<minor>` | initial | The update channel that the install sets. |
| `spec.install.platform.baremetal.provisioningNetwork` | string | no | `disabled` | | `disabled`, `managed` or `unmanaged`. The `baremetal` block selects the platform `baremetal`. |
| `spec.install.platform.vsphere.vcenterCredentials[].server` | string | yes | | | A vCenter of the nodes' provider. The `vsphere` block selects the platform `vsphere`. |
| `spec.install.platform.vsphere.vcenterCredentials[].credentialsRef` | string | yes | | live | A `usernamePassword` Secret that the cluster uses for that vCenter. A new version is written to the cluster's vSphere credentials Secret the vendor's way. |
| `spec.install.platform.none` | object | no | | | Empty. Selects the platform `none`. At most one platform block is set. Without one, the platform defaults from the nodes and endpoints. |
| `spec.install.endpoints.<slot>.address` | string | for `installer`, `external` | `api-int`: the address of `api` | | The IP address of the slot `api`, `api-int` or `ingress`. |
| `spec.install.endpoints.<slot>.source.type` | string | no | `installer`; `node` for one node; `api-int`: the source of `api` | | `installer`, `external`, `loadBalancer` or `node`. |
| `spec.install.endpoints.<slot>.source.loadBalancerRef` | string | with `loadBalancer` | | | The `LoadBalancer` that gives the address. |
| `spec.install.endpoints.<slot>.source.bindAddressRef` | string | with a `LoadBalancer` that has several addresses | the only address | | The `name` of one `bindAddresses` entry of that `LoadBalancer`. |
| `spec.install.agent.redfishVirtualMedia.artifactServerEndpoint.serverRef` | string | when a BMC fetches media | | initial | The `ArtifactServer` that serves the boot image. |
| `spec.install.agent.redfishVirtualMedia.artifactServerEndpoint.endpointRef` | string | no | the only endpoint | initial | The HTTPS endpoint of that server. |
| `spec.install.pullSecretRef` | string | yes | | initial | A `dockerConfigJson` Secret. |
| `spec.install.nodeSSH.keyPairRef` | string | yes | | initial | An `sshKeyPair` Secret. Its public part goes to every node. |
| `spec.install.additionalTrustBundleRefs` | string[] | no | `[]` | initial | `caBundle` Secrets that the cluster trusts. |
| `spec.install.additionalTrustBundlePolicy` | string | no | the installer's | initial | `Always` or `Proxyonly`. Needs a trust bundle. |
| `spec.install.proxy.proxyRef` | string | no | none | initial | The `Proxy` that the cluster uses. |
| `spec.install.proxy.endpointRef` | string | with a managed Proxy that has several endpoints | | initial | One endpoint of that `Proxy` ([services](services.md)). |
| `spec.install.proxy.noProxy` | list of strings | no | `[]` | initial | Names, domains and CIDRs that the cluster reaches without the proxy; written to `proxy.noProxy` of `install-config.yaml`. |
| `spec.install.ntp[].serverRef` | string | yes, in the entry | | initial | An `NTPServer` that the nodes use. When `spec.install.ntp` is absent, the OS default stays. |
| `spec.install.ntp[].endpointRef` | string | with a managed NTPServer that has several endpoints | | initial | One endpoint of that `NTPServer` ([services](services.md)). |
| `spec.install.registries.mirror.registryRef` | string | no | | initial | The `Registry` that mirrors the release (OPENSHIFT-13). |
| `spec.install.registries.mirror.endpointRef` | string | no | the only endpoint | initial | The endpoint of that `Registry`. |
| `spec.install.registries.imageDigestSources[].source` | string | yes | | initial | A source repository. |
| `spec.install.registries.imageDigestSources[].mirrors` | string[] | yes | | initial | Its mirrors, in order. |
| `spec.install.registries.imageDigestSources[].sourcePolicy` | string | no | | initial | `NeverContactSource` or `AllowContactingSource`. |
| `spec.install.registries.credentials[].registry` | string | yes | | initial | A registry host, with an optional port. |
| `spec.install.registries.credentials[].credentialsRef` | string | yes | | initial | A `usernamePassword` or `dockerConfigJson` Secret, added to the pull secret. |
| `spec.networking.machineNetworkRefs` | string[] | no | the Networks of the nodes' install addresses | | The `Network` objects of the machine network. |
| `spec.networking.clusterNetwork[].cidr` | string | no | `10.128.0.0/14` (IPv6 `fd01::/48`) | | The pod network. |
| `spec.networking.clusterNetwork[].hostPrefix` | integer | no | `23` (IPv6 `64`) | | The prefix of each node's part. |
| `spec.networking.serviceNetwork` | string[] | no | `172.30.0.0/16` (IPv6 `fd02::/112`) | | The service network. |
| `spec.networking.ovnKubernetesConfig.mtu` | integer | no | the installer's | | The MTU of the pod network. |
| `spec.networking.ovnKubernetesConfig.gatewayConfig.routingViaHost` | boolean | no | `false` | | Route egress through the host. |
| `spec.networking.ovnKubernetesConfig.gatewayConfig.ipForwarding` | string | no | `Restricted` | | `Restricted` or `Global`. |
| `spec.security.fips.enabled` | boolean | no | `false` | | Install in FIPS mode. |
| `spec.security.diskEncryption.unlock.tpm2` | object | with encryption | | | Empty. TPM 2.0 unlocks the disk. |
| `spec.security.diskEncryption.roles` | string[] | no | every role | | `controlPlane`, `worker`, `infra`. |
| `spec.kubelet.autoSizingReserved` | boolean | no | `false` | initial | Size each node's system reservation from its capacity. |
| `spec.nodes[].name` | string | yes | | | A DNS label, unique in the cluster. |
| `spec.nodes[].fqdn` | string | no | `<name>.<cluster>.<clusters domain>` | | The node's host name. |
| `spec.nodes[].role` | string | yes | | | `controlPlane`, `worker` or `infra`. |
| `spec.nodes[].machineRef` | string | yes | | | The `Machine` of the node. |
| `spec.nodes[].labels` | map | no | | initial | Kubernetes labels for the node. |
| `spec.nodes[].taints[]` | object | no | | initial | `key`, `effect` (`NoSchedule`, `PreferNoSchedule`, `NoExecute`), optional `value`. |

Adding a `worker` or `infra` entry to `spec.nodes` is `live` (OPENSHIFT-39). Adding a `controlPlane` entry is `immutable` (OPENSHIFT-38). An entry leaves only in the commit that removes its Machine (OPENSHIFT-44).
