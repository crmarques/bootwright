# Fusion Data Foundation

- **Extension:** `data-foundation` (rules `DATA-FOUNDATION-n`)
- **Implements:** `Gate`
- **Add-ons:** `fdf-external-ceph`, `fdf-external-import`, `fdf-dr-hub`,
  `fdf-metro-dr`, `fdf-dr-protection`
- **Owns:** External Ceph storage for OpenShift: the export script, the Ceph
  users of an export, object storage details and Metro-DR content
- **Related:** `gitops/packages.md`,
  `gitops/playbooks.md`,
  `lifecycle/retirement.md`,
  `lifecycle/safety.md`, `gitops/fleet.md`
- **Background:** `knowledge_base/ceph/data-foundation-external.md`,
  `knowledge_base/ceph/cephx-key-types.md`

## Model

IBM Fusion Data Foundation gives an OpenShift cluster storage from an external
Ceph cluster.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `fdf-external-ceph` | KubernetesCluster (openshift) | | `dataFoundation` | Connect external Ceph and export block and file storage classes. |
| `fdf-external-import` | KubernetesCluster (openshift) | | `dataFoundation`, `drStorage` | Connect external Ceph from a vendor export with the Multicloud Object Gateway enabled. |
| `fdf-dr-hub` | KubernetesCluster (openshift) | `fleetHub`, `gitOpsEngine` | `drHub` | Install Fusion Data Foundation Multicluster Orchestrator and its DR Hub dependency. |
| `fdf-metro-dr` | Fleet | `drHub` on the active hub, `drStorage` and `gitOpsEngine` on each member | `drPolicy` | Pair two Fleet members through one synchronous external Ceph DR policy. |
| `fdf-dr-protection` | Fleet, repeatable | `drPolicy`, `fleetGitOps` | | Enroll an existing pull-model application of the hub in a DR policy. |

### The script and its gate

The operator release ships a script that creates the Ceph users of one cluster
and its connection details. A ConfigMap in the cluster holds a copy. A gate
with `extension: data-foundation` guards the `ansible` step `ceph-details` of
`fdf-external-ceph`. Its `config.configMap` names the ConfigMap that
identifies one script of the operator release, for example
`rook-ceph-external-cluster-script-config`. The playbook reads the verified
script at `bw.gates.<name>.script`.

### Ownership of external Ceph users

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Ceph user that `fdf-external-ceph` created | The mark that its playbook sets from `bw.addonRun.id`. | The read-only observer of the package proves it (PACKAGES-19). Without that proof the answer is `unknown`. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the operator | `CatalogSource`, `Subscription` of `odf-operator`, `InstallPlan` approval | [External mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index), [IBM external mode](https://www.ibm.com/docs/en/fusion-software/2.8.x?topic=415-deploying-data-foundation-in-external-mode) |
| Create the Ceph users and connection details | `ceph-external-cluster-details-exporter.py` of the operator release, in `cephadm shell` | [External mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index), [Export script](https://rook.io/docs/rook/latest-release/CRDs/Cluster/external-cluster/provider-export/) |
| Mark and observe the users | `ceph config-key set`, `ceph auth` reads, `ceph mon dump` | [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/), [User management](https://docs.ceph.com/en/latest/rados/operations/user-management/) |
| Connect the storage | `Secret` `rook-ceph-external-cluster-details` and the operator's resource `StorageCluster` (`ocs.openshift.io`) in external mode | [External mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index) |
| Remove the users | `ceph auth rm` and `ceph config-key rm` | [User management](https://docs.ceph.com/en/latest/rados/operations/user-management/), [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/) |
| Remove the storage connection and the operators (DATA-FOUNDATION-16) | The vendor's uninstall, run by a person: no cascade deletes these kinds | [External mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index) |
| Install the DR hub | `Subscription` of `odf-multicluster-orchestrator` | [Data Foundation disaster recovery](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.18/html-single/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/index) |
| Pair two members | `MirrorPeer` and `DRPolicy` | [Data Foundation disaster recovery](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.18/html-single/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/index) |
| Protect an application | `DRPlacementControl` | [Data Foundation disaster recovery](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.18/html-single/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/index) |

## Rules

### The export script

- **PACKAGES-23** For the gate of `data-foundation`, Bootwright MUST resolve
  the operator release and script identity from the admitted vendor source,
  compare the script of the live ConfigMap to those bytes, and pass only the
  verified file. Missing proof or different bytes block the step before any
  privileged execution (`apply.step-failed`). A script from the cluster alone
  is insufficient. The operator supplies no checksum.
- **DATA-FOUNDATION-1** The gate MUST be used only for an OpenShift target with
  `target.access`. It MUST match the exact namespace, key and release of the
  ConfigMap, or stop the step before any privileged execution.

### The export of external Ceph

- **DATA-FOUNDATION-2** The add-on `fdf-external-ceph` MUST state the role
  `clusterExport` (PACKAGES-71). So its first use in a context names the
  administration login of the source Ceph cluster (TRUST-46).
- **PACKAGES-46** For `fdf-external-ceph`, Bootwright MUST hold the verified
  Ceph FSID under SAFETY-38 across observation,
  export or undo, read-back and publication of the result.
- **DATA-FOUNDATION-3** The gate MUST verify the script (PACKAGES-23) through
  the controller's declared egress route: it reads the catalog and images only
  through the proxy and the registries of its input `services`. It honors
  explicit bypasses and stops on an unsupported route.
- **DATA-FOUNDATION-4** The playbook MUST mark only the users that its run
  created, and MUST stop on an unexpected key rotation. The `undo` removes only
  verified, unshared users that this run created and marked.
- **DATA-FOUNDATION-5** Before it places credentials, Bootwright MUST verify
  that the export is complete, with the parameters of both storage classes.

The connection details reach the Secret that the step `details-secret` places,
and never Git.

### CephX key type

- **PACKAGES-52** `fdf-external-ceph` MUST take an optional CephX key type
  input `cephxKeyType`, `aes` or `aes256k`, and MUST give the vendor script
  that type. An absent input takes the type that the Ceph cluster declares
  (`StorageCluster.spec.config.cephx.keyType`), else the key type of the
  Ceph cluster.
- **DATA-FOUNDATION-6** Before it reserves or creates a user, the playbook MUST
  refuse a key type that differs from the declared one of the cluster, or that
  the `auth_allowed_ciphers` of the monitors does not list. A cluster whose
  monitors list no cipher policy gets no refusal for that list. The package
  never changes the cipher policy of the monitors.

### Object storage

- **PACKAGES-54** `fdf-external-ceph` MUST take an optional object input of
  kind `ObjectGateway` (`objectGateway`) and an optional `caBundle` Secret
  input for its certificate authority (`gatewayTrust`). With the gateway, the
  playbook gives the script its endpoint name and port, realm, zone group and
  zone, and the zone as the pool prefix. With a TLS gateway it MUST also give
  the authority bundle, as a private file that is removed with the work folder.
  Without the gateway the details have no object storage entry.
- **DATA-FOUNDATION-7** Before it reserves or creates a user, the playbook MUST
  refuse:

  - a gateway of another Ceph cluster;
  - a TLS gateway without the bundle;
  - a bundle for a gateway without TLS, or without a gateway;
  - an endpoint name that the Ceph host does not resolve.

- **DATA-FOUNDATION-8** After the script, the playbook MUST refuse a result of
  this table, because the script can end with exit code 0 and still drop
  entries.

  | Gateway | Refused result |
  | --- | --- |
  | Any | No `ceph-rgw` entry for exactly the endpoint and port. |
  | With TLS | No `ceph-rgw-tls-cert` entry. |
  | Without TLS | A `ceph-rgw-tls-cert` entry. |
  | Any | A `rgw-admin-ops-user` entry without a non-empty access key or secret key. |

- **DATA-FOUNDATION-9** Bootwright MUST give the RGW user
  `rgw-admin-ops-user`, which the script creates or reuses for the realm, no
  key of an `ObjectUser`. The `undo` MUST leave that user, because the
  clusters that share the gateway share it.

### Metro-DR

- **DATA-FOUNDATION-10** For the multi-site example, GitOps MUST manage the
  Metro-DR custom resources of Fusion Data Foundation and of the hub, and
  changes are reviewed in Git. Replication, fencing, failover and failback stay
  with the vendor controllers and the operator (FLEET-16).
- **DATA-FOUNDATION-11** Synchronous peering MUST be limited to two distinct
  managed members of one Fleet and one policy. An obsolete peer list is
  rejected when a member was replaced.
- **DATA-FOUNDATION-12** Generated `DRCluster` objects, S3 credentials and
  placement decisions that a controller owns MUST stay with their native
  owners.
- **DATA-FOUNDATION-13** A package MUST NOT request activation, fencing,
  failover or relocation as a side effect of an installation.

The Metro-DR packages state their own contract, and their package tests check
it. Site recovery is qualified apart (DEC-84).

### Removal

- **DATA-FOUNDATION-14** For the export of `fdf-external-ceph`, the consumers
  of DESTROY-53 are the external storage connection and its Secret. Bootwright
  MUST run its `undo` only after both are gone, with `revokeAccess`, and MUST
  observe the vendor state again after it.
- **DATA-FOUNDATION-15** `destroy --all` MUST refuse with
  `destroy.disposition-required` while the Ceph cluster of a run of
  `fdf-external-ceph` stays, and name the step `ceph-details` and the Ceph
  cluster (DESTROY-60, DESTROY-65). After the accepted `--disposition remove`,
  the `undo` of `ceph-details` removes the marked users. When the same plan
  removes the Ceph cluster, no `undo` runs: the users go with it.
- **DATA-FOUNDATION-16** The extension MUST list the kinds of this table in
  `protectedResources`, so that no cascade deletes storage or disaster recovery
  resources (DESTROY-64).

  | Group | Kinds |
  | --- | --- |
  | `ocs.openshift.io` | `StorageCluster` |
  | `odf.openshift.io` | `StorageSystem` |
  | `ceph.rook.io` | `CephCluster`, `CephBlockPool`, `CephFilesystem`, `CephObjectStore` |
  | `objectbucket.io` | `ObjectBucket`, `ObjectBucketClaim` |
  | `multicluster.odf.openshift.io` | `MirrorPeer` |
  | `ramendr.openshift.io` | `DRPolicy`, `DRCluster`, `DRPlacementControl` |

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| `odf-operator` and its `StorageCluster` (`ocs.openshift.io`) in external mode | The operator keeps them running | Nothing to renew | The channel in Git, then `InstallPlan.spec.approved: true`, by the vendor's update | The same content from Git, and the details `Secret` |
| The Ceph users and the details `Secret` | Nothing to start | Nothing ends. The export script with `--upgrade` gives a new `Secret`. | The export script of the new release, with `--upgrade` | Run the export script again and fill the `Secret` |
| The DR hub operator, `MirrorPeer`, `DRPolicy` and `DRPlacementControl` | The vendor controllers keep them; failover by the vendor's procedure | Nothing to renew | The channel in Git, then `InstallPlan.spec.approved: true` | From Git (DATA-FOUNDATION-10) |

Vendor documents: [Updating Data
Foundation](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/updating_openshift_data_foundation/index),
[Administrator tasks for
Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators).

## Kinds

- `Gate/implementation.yaml`: the gate implementation and its `config`.
