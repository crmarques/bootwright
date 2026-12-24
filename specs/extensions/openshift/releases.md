# OpenShift releases

- **Extension:** `openshift` (rules `OPENSHIFT-n`, `VERSIONS-n`,
  `CONTROLLER-n`, `TRUST-n`; codes `openshift.*`)
- **Implements:** the operations `route` and `mirror` of `KubernetesCluster`
- **Add-ons:** `openshift-release`
- **Owns:** The release in Git, replay, registries and mirrors, Red Hat client
  tools and the FIPS installer
- **Related:** [cluster](cluster.md), [operators](operators.md),
  core releases (`gitops/versions.md`),
  `infra/downloads.md`, `infra/services.md`
- **Background:** `knowledge_base/openshift/proxy-mirrors-and-trust.md`,
  `knowledge_base/openshift/install-inputs.md`

## Model

| Target | Release at installation | Change after installation |
| --- | --- | --- |
| Cluster without `openshift-release` | `spec.version` and `spec.config.channel` of the cluster | Bootwright leaves the running release alone. |
| Cluster with `openshift-release` | The same, unless the operator chooses `direct` | A reviewed change of the release folder in Git asks the Cluster Version Operator, the cluster's updater, for an update. |

This file describes this add-on:

| Add-on | Target | Role | Purpose |
| --- | --- | --- | --- |
| `openshift-release` | KubernetesCluster (openshift) | `clusterRelease` | Request and verify the OpenShift release. |

### The route

`replay.yaml` is beside the `release/` folder of the cluster, outside the
source path of its Application. The operator supplies it. A change of the
route asks for no upgrade and affects only a newly planned replay. The numbers
are samples and say nothing about the vendor's current recommendations.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: ReleasePath
metadata:
  name: ocp-east

spec:
  steps:
    - from: 4.22.22
      to: 4.22.25
      channel: stable-4.22

    - from: 4.22.25
      to: 4.22.27
      channel: stable-4.22
```

`metadata.name` is the target cluster. A step can name the `image` of its
target release.

### Without the update service

The update service tells a cluster to which releases it may go. Red Hat runs
one on the internet, and a site can run its own. For a cluster that reaches
none, Git holds what the updater needs instead: the version and the image by
digest, and the vendor's signature of that digest. An `image` in Git says that
the cluster has no update service.

| Upgrade | Version and image | Signature |
| --- | --- | --- |
| Running cluster | `ClusterVersion.spec.desiredUpdate` in `release/` | A resource of `release/` |
| Hop of a replay | `to` and `image` of the step in `replay.yaml`. The last step names the same image as `release/`. | `signatures/<to>/` beside `replay.yaml`, and for the last hop `release/` |

`oc-mirror` writes the signature as a ConfigMap. `oc adm release mirror
--to-dir` does so too, without a registry. The updater checks it with the keys
of the running release. A signature counts only for its digest, so older ones may
stay in Git and in the cluster.

A new installation needs none of this, also with `direct`: nothing is updated.

Nobody then warns of an update that the vendor withdrew after the release was
built. Before the merge or the replay, a person looks at the vendor's
[graph](https://access.redhat.com/labs/ocpupgradegraph/update_path).

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Request and observe an update | `ClusterVersion.spec.channel`, `ClusterVersion.spec.desiredUpdate`, and `status.history` | [Updating clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index) |
| Keep the channel and version in Git (`openshift-release`) | `ClusterVersion.spec`, applied by Argo CD with server-side apply and `Delete=false` | [Updating clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index), [Argo CD sync options](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-options/) |
| Update without the update service | The signature as a ConfigMap, and `ClusterVersion.spec.desiredUpdate.image` by digest | [Updating a cluster in a disconnected environment](https://docs.redhat.com/en/documentation/openshift_container_platform/4.17/html/disconnected_environments/updating-a-cluster-in-a-disconnected-environment) |
| Release facts, and the releases that it updates (`metadata.previous`) | `oc adm release info` | [Updating clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index) |
| Extract the FIPS installer (OPENSHIFT-103) | `oc adm release extract --command=openshift-install-fips` | [Support for FIPS cryptography](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/installation_overview/installing-fips) |
| Copy a release into a Registry | `oc-mirror --v2` of that release | [oc-mirror plugin v2](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/about-installing-oc-mirror-v2) |

| Tool (family) | Executables | Fixed vendor location | Comes from |
| --- | --- | --- | --- |
| `openshift-clients` | `oc` and `kubectl`, in one archive | `https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/<version>/openshift-client-linux-<version>.tar.gz` | Download or catalog |
| `openshift-install` | `openshift-install` | `.../<version>/openshift-install-linux-<version>.tar.gz` | Download or catalog |
| `oc-mirror` | `oc-mirror` | `.../<version>/oc-mirror.tar.gz` | Download or catalog |
| `openshift-install-fips` | `openshift-install-fips` | none | Extraction from the release image, or catalog |

Red Hat publishes one signed OpenPGP message per release directory, whose
content is the checksum list: the signature layout `signedList` with the file
`sha256sum.txt.gpg`. `openshift-install-fips` is the installer that Red Hat
publishes for FIPS mode, for one version.

## Rules

### Release content

- **TRUST-16** Bootwright MUST install an OpenShift cluster only from the
  release that the vendor's installer of the installed version names.
- **OPENSHIFT-110** The installer of that version MUST check the digest of the
  release at every install, and the cluster's own updater the release
  signatures at every upgrade.
- **OPENSHIFT-10** If the installer for the cluster reports another version
  than the install version, Bootwright MUST refuse before any change
  (`openshift.installer-version-mismatch`).
- **OPENSHIFT-50** Bootwright MUST refuse a standard `stable`, `fast`,
  `candidate` or `eus` channel of an earlier minor release than the selected
  version (`openshift.invalid`), for an installation, a rendered target and a
  hop. A matching or later channel still needs VERSIONS-9. A custom channel
  needs the same vendor review.
- **OPENSHIFT-111** Bootwright MUST NOT set
  `ClusterVersion.spec.desiredUpdate.force` (TRUST-10), and MUST refuse a
  release folder that sets it (COMPATIBILITY-11).

### The release in Git

- **OPENSHIFT-96** For a cluster that `openshift-release` selects, Bootwright
  MUST seed the release folder once from `spec.config.channel` and
  `spec.version` of the cluster (VERSIONS-1). After that it reads the target
  release from the rendered `ClusterVersion/version` at the selected commit.
- **OPENSHIFT-97** The release Application MUST use server-side apply and
  `selfHeal: false`, because the updater owns the status, and mark kept
  resources with `Delete=false`.
- **OPENSHIFT-98** For VERSIONS-18 and COMPATIBILITY-35, the installed versions
  MUST be the completed release in the `ClusterVersion` status and
  `status.installedCSV` of each Subscription. The report names each pending
  InstallPlan approval.
- **OPENSHIFT-113** `openshift-release` MUST state the role `clusterRelease`
  (PACKAGES-71). Its first use in a context names the administration of the
  cluster (TRUST-46).

A Git revert cannot undo an installed upgrade.

### Replay

- **VERSIONS-7** For `replay`, Bootwright MUST require one explicit route at
  `openshift-release/clusters/<cluster>/replay.yaml` in the selected tree. A
  direct installation needs none. VERSIONS-27 forbids to infer one.
- **VERSIONS-8** Before the installation, Bootwright MUST check every row of
  this table.

  | The route |
  | --- |
  | Starts at the input version. |
  | Connects consecutive steps. |
  | Goes strictly up by numeric release, and visits each release once. |
  | Ends at the version and the channel that Git names. |
  | Has target images that each match their declared release. |
  | Names in its last step the same image as the release folder, or both name none. |

- **VERSIONS-9** Before the installation, the compatibility check
  (`gitops/compatibility.md`) MUST verify the installers, the payloads, the
  signatures and the evidence of a supported path. Of a signature for the
  updater it checks only the form (OPENSHIFT-135). A missing prerequisite, an
  invalid route or an update edge that the vendor withdrew blocks the replay. The
  report names the failing transition and never selects another method.
- **OPENSHIFT-114** Level 3 of that check MUST find each release of the
  selected method with `oc adm release info` against the declared registry or
  mirror, and verify the operator catalogs (COMPATIBILITY-14). A release that
  the mirror lacks fails the route and is named. `route` gives the digest that
  it found for each hop. One that differs from `image` of the route or of the
  release folder fails too, also with `direct`.
- **VERSIONS-10** Bootwright MUST install the input release, then request each
  transition through the cluster's updater before it installs the engine and
  other add-ons. For that the core calls `act` with the releases `from` and
  `to` and a copy of the folder of the cluster in the selected tree, which
  holds the built `release/`, `replay.yaml` and `signatures/`. `act` MUST
  apply only the signatures of `to`, where Git has them, and then set only the
  channel and the desired update that the route declares for this transition:
  the version, and the image where the step names one. When the updater refused
  the signature of that same target, a new `apply` applies the repaired one and
  waits for the updater, without a second request. Old manifests from history
  MUST NOT run.
- **OPENSHIFT-99** For VERSIONS-11, Bootwright MUST read the vendor's current
  recommendation for this cluster and this transition from the live updater,
  right before each request and for the channel of the hop. Without an answer
  the hop is blocked, and the message names the other way: an `image` and its
  signature in Git. For a target with an `image`, OPENSHIFT-136 takes the place
  of that answer. An updater that answers all the same and does not recommend
  the hop still blocks it. An administrator acknowledgement stays out of the
  replay inputs, and only the operator gives one.
- **OPENSHIFT-100** For VERSIONS-13, a transition MUST count as complete only
  when the newest `status.history` entry of `ClusterVersion` is `Completed` at
  the expected version and resolved image.
- **VERSIONS-12** For an upgrade without the update service, the operator MUST
  supply in Git, at the [places](#without-the-update-service) above, the version
  and the image of the release by digest, and the vendor's signature of this
  digest. Bootwright MUST NOT write a signature there, and lets the updater
  verify it. See DEC-90.
- **OPENSHIFT-135** For each hop of a replay, and each change of the release of a
  running cluster, to a target with an `image`, Bootwright MUST find in the place
  of its signature at least one ConfigMap of this form, and MUST refuse any other
  object in `signatures/<to>/`. What is missing or different is
  `compatibility.not-compatible`, before the first effect.

  | Part | Must be |
  | --- | --- |
  | Namespace | `openshift-config-managed` |
  | Label | `release.openshift.io/verification-signatures`, with any value |
  | Name | Not `signatures-managed`: the updater writes that one itself. |
  | Content | Only `binaryData`. Each key starts with `sha256-` and 64 lower-case hex digits, and one of them has the digest of `image`. |

- **OPENSHIFT-136** For each hop of OPENSHIFT-135, the evidence of each row MUST
  be there. The check before a rebuild (VERSIONS-24) and the one before a release
  change is published (COMPATIBILITY-43) use the same rows.

  | The vendor | Proof |
  | --- | --- |
  | made this release | The signature. Only the updater verifies it, right before the hop. |
  | built it as an update of the release before | `metadata.previous` of `oc adm release info`, read by the digest of `image`, holds `from`. If not, the hop is blocked (`versions.release-not-accepted`), and no confirmation changes that. |
  | did not withdraw that update since | A person: the confirmation `release-supported` (VERSIONS-29), or the merge (VERSIONS-31). `route` answers `notAsked` with the page of the vendor's graph. |

- **OPENSHIFT-101** For the proof of a rebuild (VERSIONS-24), `build.image`
  MUST be the full payload reference pinned by SHA-256. `build.artifacts` MUST
  hold the initial `openshift-install-<version>` or
  `openshift-install-fips-<version>`, and `openshift-clients-<version>` of
  every release visited. Each hop to a target with an `image` also needs the
  evidence of OPENSHIFT-136.

### Registries and image sources

- **OPENSHIFT-13** Bootwright MUST resolve `spec.registries`
  through `Registry` objects, and write ordered mirrors and their source
  policy into `imageDigestSources` of the installer. A source without mirrors
  is a direct route and adds no entry (SERVICES-69). When all are direct, the
  cluster gets no `imageDigestSources`, no image mirror set and no
  `oc-mirror`. Credentials and CA bundles are limited to their declared
  endpoints. The release pull secret stays apart.
- **OPENSHIFT-56** Where a route needs `NeverContactSource`, Bootwright MUST
  ask the pinned installer offline whether `imageDigestSources` has the field
  `sourcePolicy`, and keep the answer in memory for the digest of that
  artifact. No release version decides this. A cluster whose routes all allow
  the origin asks nothing and gets no `sourcePolicy`.

  | Answer | Result |
  | --- | --- |
  | It lists the field | Bootwright writes it. |
  | It does not list the field, gives no answer, or one that cannot be read | Refused before any change (`openshift.source-policy-unsupported`). |

- **OPENSHIFT-59** If a source routes the release repository
  `quay.io/openshift-release-dev/ocp-release`, a route MUST also cover the
  component repository `quay.io/openshift-release-dev/ocp-v4.0-art-dev`, or
  one route covers both through their common prefix. Otherwise `validate` MUST
  refuse the cluster (`openshift.release-components-unmapped`). It uses this
  documented pair, because the release metadata needs the network.

- **OPENSHIFT-130** While it builds the image of an install, the installer reads
  the release with `oc`. It makes `oc` check no certificate, and no setting
  changes that. Bootwright MUST run both unmodified, and prove these reads
  itself (TRUST-10). See DEC-236.

  | When | Proof |
  | --- | --- |
  | Before the build | The row Registries of CLUSTERS-5, and then SERVICES-66, passed before `prepare` starts, for each mirror and for each origin that a route allows. An origin of the release without a route is checked in the same way, with the system trust and the pull secret (`apply.step-failed`). So a certificate that does not verify, or a mirror that lacks an image, stops the install. An operation that builds the image again checks again. |
  | After the build | For each file that the installer should take from the release, the file that it used equals the one of the release, wherever it came from. Bootwright reads that file, or its checksum, itself. If one differs or cannot be compared, the step fails (`apply.step-failed`) and names it. |

  For its own read, Bootwright uses the `oc` of the release (CONTROLLER-15). The
  call names the registry itself, not a mirror file, and checks its certificate:
  a mirror of the route, or the origin where there is no mirror. `prepare` gives
  the image and the produced values only after this proof, so nothing is
  published before. After a cut, the build and the proof start again.
- **OPENSHIFT-134** Bootwright MUST leave the login of a registry host out of
  the installer inputs when at least one route of the cluster has this host as
  its origin, each of these is `NeverContactSource`, and no route names the host
  as a mirror. This holds for the pull secret and for the login of the
  `Registry`. A host without a route keeps its login. The plan MUST name each
  host that is left out, and say that the cluster then has no login for its other
  repositories. If the cluster needs them, the operator declares a direct route
  for them before the install, or adds the login to the running cluster. When no
  login would remain, Bootwright leaves out none, and the plan says so: the
  installer refuses a pull secret without an entry.

These effects of the installer stay:

| Effect | What limits it |
| --- | --- |
| A server that takes the place of a registry during the build gets the login for it. | Use logins that can only pull. OPENSHIFT-134 leaves out those of the origins that the routes exclude. |
| Also with `NeverContactSource`, it asks the origin for the architecture of the release, and for an image that no mirror gave. | It goes on without the first answer. |
| When it cannot take the base image from the release, it downloads one from the internet. | OPENSHIFT-130 compares it. |

The image of a `join` is made inside the cluster, by `oc adm node-image create`.
These two rules do not cover it.

### Mirroring with oc-mirror

- **OPENSHIFT-106** Where a route of a cluster maps the release repository to a
  managed `Registry`, Bootwright MUST copy the release into it with
  `oc-mirror`, together with the release signatures, before the install starts
  (SERVICES-50). Nothing else makes Bootwright copy a release.
- **OPENSHIFT-107** Bootwright MUST mirror only these releases (SERVICES-51):

  | Case | Releases |
  | --- | --- |
  | Installation | The input release, or with `direct` the Git target |
  | `replay` | Also each target of the verified `ReleasePath` |
  | Running cluster with `openshift-release` | The pinned Git target |

- **CONTROLLER-18** A release copy MUST use `oc-mirror-<version>` of that
  release. When the catalog lacks it, Bootwright MUST prepare it under
  CONTROLLER-39 or block the copy (`trust.content-unavailable`).
- **OPENSHIFT-108** The check of SERVICES-66 MUST read the manifest of the
  release and of every component that the release names by digest.
- **OPENSHIFT-109** The destination of the copy (SERVICES-67) MUST be the
  location of the `Registry` without the path of the origin. Where a declared
  route for the release repositories is not among the sources that `oc-mirror`
  reports, the install is refused (`services.mirror-uncovered`).

### Client tools

- **CONTROLLER-15** Installation and replay MUST use the installer, its FIPS
  variant included, and the client archive of the exact release.
- **OPENSHIFT-102** A `clients` entry of `tools.json` for a running cluster
  (CONTROLLER-16) MUST name another patch of the same minor release.
  Bootwright requires that the vendor supports it, and checks the skew against
  every API server.
- **OPENSHIFT-112** For the Red Hat client archive only, `catalog artifact add`
  MUST accept a `kubectl` hard link at the root that names the preceding
  verified regular member `oc`. It writes two independent files from the same
  bytes (TRUST-52). Renamed files need `--member oc=<path>` and
  `--member kubectl=<path>`.

### FIPS

- **CONTROLLER-24** Where the plan installs a cluster that declares FIPS,
  Bootwright MUST use the vendor's FIPS installer of the version that the step
  installs.
- **OPENSHIFT-115** The implementation MUST state that a cluster with FIPS
  needs FIPS mode on the controller for its install. Without it the core
  refuses (`controller.fips-required`, CONTROLLER-25).
- **OPENSHIFT-103** Bootwright MUST extract `openshift-install-fips` with the
  verified `oc` of the same version, from the amd64 release image that is
  approved for exactly that version (CONTROLLER-40). The artifact name of the
  image in `downloads` is `openshift-release-image-<version>`. A disconnected
  or custom source uses a local import into the catalog.
- **OPENSHIFT-104** A signer MUST approve the release image only when its
  `tools` include `openshift-install`, its `origins` hold the host of that
  family's fixed location, and its layout is `signedList` or `checksumList`.
  Without an approval, the message names
  `controller trust approve --artifact openshift-release-image-<version>`,
  `controller trust signer add` for such a signer, and `catalog artifact add`.
- **OPENSHIFT-105** The pointer file of CONTROLLER-53 MUST be `release.txt` in
  the directory of the fixed location of `openshift-install` of that version.
  See DEC-139.

  | Line of `release.txt` | Must hold |
  | --- | --- |
  | Starts with `Pull From:`, exactly one | White space and `quay.io/openshift-release-dev/ocp-release@sha256:` with 64 lower-case hex digits. A tag, another algorithm or another repository fails. |
  | Starts with `Name:`, exactly one | The version |
  | Starts with `Digest:`, at most one | `sha256:` and the same digest as `Pull From:` |

The signed list of a release names its `release.txt`, which names the release
image by digest. So the key that approves the client archives of a release
also approves its release image.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `openshift.installer-version-mismatch` | refused | OPENSHIFT-10 | Add the installer of the install version to the catalog, or repair its declared source. Then run the command again. |
| `openshift.source-policy-unsupported` | refused | OPENSHIFT-56 | Pin an installer that lists `sourcePolicy` for `imageDigestSources`, or allow the origin in the image source. Then run the command again. |
| `openshift.release-components-unmapped` | refused | OPENSHIFT-59 | Add a source for `ocp-v4.0-art-dev` with the same mirrors, or route the common prefix `openshift-release-dev`. Then run `bootwright validate`. |

## Kinds

- `ReleasePath`
- `KubernetesCluster/implementation.yaml`: the implementation, with its
  `tools`, its `release` and its `controllerFIPS`
