# An update of a disconnected cluster is refused, or its path is unknown

**For a person, and for later.** The first version of Bootwright updates no cluster.

- **Source:** read on 2026-12-24 in the sources of `cluster-version-operator`,
  `library-go`, `oc` and `api` (`main`) and in the documents of OKD 4.20. Nothing was
  tried on a cluster.

## What the updater accepts

- With only a `version`, it looks in `status.availableUpdates`. Without an update
  service this list is empty: `DesiredReleaseUnavailable`. The version that runs is
  always accepted.
- With an `image`, it needs no service. A `version` beside it must be the one inside the
  image, else
  `release image version ... does not match the expected upstream version ...`. It takes
  the digest after `@`. A tag gives none.
- `RetrievedUpdates` is `False` without a service. That stops no image that you name.

## The signature

- It reads `binaryData` of ConfigMaps in `openshift-config-managed` with the label
  `release.openshift.io/verification-signatures`. The key is `sha256-<hex>` or
  `sha256-<hex>-<n>`.
- Do not use the name `signatures-managed`: the updater replaces its content.
- Only the digest counts, not the name of the repository. So a mirror does no harm.
- Without a valid one: `ImageVerificationFailed`, `The update cannot be verified`.
  `force` goes on all the same.
- Then it asks the stores of the vendor on the internet. So a cluster with internet
  needs no ConfigMap.
- `oc-mirror` v2 writes `cluster-resources/signature-configmap.json`;
  `oc adm release mirror --to-dir` writes one below `config/`.
- Not read: whether it tries a refused release again after the ConfigMap was repaired.

## Which updates are possible

- Always refused: a skipped minor version (`MultipleMinorVersionsUpdate`), a lower
  version (`LowDesiredVersion`), and another minor version while `Upgradeable` is
  `False`.
- Only a warning: nobody recommends the update (`UnknownUpdate`, `NoChannel`).
- `metadata.previous` of `oc adm release info -o json` lists the versions that a release
  updates. The vendor can withdraw one later, and this list does not show it.
