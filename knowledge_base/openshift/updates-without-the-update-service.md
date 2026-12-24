# An update of a disconnected cluster is refused, or its path is unknown

- **Rules:** OPENSHIFT-99, OPENSHIFT-111, OPENSHIFT-135, OPENSHIFT-136,
  VERSIONS-12
- **Source:** read on 2026-12-24 in the sources of `cluster-version-operator`,
  `library-go`, `oc` and `api` (`main`, not per release) and in the OKD 4.20
  documentation. Nothing was tried on a cluster.

## What the updater accepts

- With only a `version`, the updater looks in `status.availableUpdates`. Without
  an update service this list is empty, and the result is
  `DesiredReleaseUnavailable`. The version that already runs is accepted. So the
  first commit of a release folder, with the version of the installation, does no
  harm.
- With an `image`, it uses the image and needs no service. When `version` is set
  too, it must be the version inside the image (`release image version ... does
  not match the expected upstream version ...`).
- It takes the digest from the text after `@`. A tag gives none.
- `RetrievedUpdates` is `False` without a service. That blocks no explicit image.

## The signature

- ConfigMaps in `openshift-config-managed` with the label
  `release.openshift.io/verification-signatures`. Only `binaryData` is read. A
  key that starts with `sha256-<hex>` counts for that digest; the vendor's tools
  write `sha256-<hex>-<n>`. One ConfigMap may hold several releases.
- The updater replaces the content of `signatures-managed` in that namespace. Do
  not use this name.
- Only the digest is compared. The name of the repository in the signature may
  differ, so a mirror does no harm.
- Without a valid signature: `ImageVerificationFailed`, `The update cannot be
  verified`. `force` goes on all the same.
- After the ConfigMaps, the updater asks `spec.signatureStores`, or the vendor's
  stores on the internet. So a cluster with internet needs no ConfigMap.
- `oc-mirror` v2 writes `cluster-resources/signature-configmap.json` and a YAML
  file. `oc adm release mirror --to-dir` writes one below `config/`.
- Not read: whether the updater tries a refused release again by itself when a
  person repairs the ConfigMap. VERSIONS-10 expects it, so try it first.

## Which updates are possible

- Also for an explicit image, the updater refuses a skipped minor version
  (`MultipleMinorVersionsUpdate`), a lower one (`LowDesiredVersion`), and another
  minor version while `Upgradeable` is `False`.
- It only warns when nobody recommends the update (`UnknownUpdate`, `NoChannel`):
  `the recommended status of updating from ... is unknown`.
- A release holds the versions that it updates: `metadata.previous` of
  `oc adm release info -o json`. The updater does not read this list. It is fixed
  when the release is built. The vendor withdraws an update later in the data of
  the update service, so the list can hold one that is withdrawn.
