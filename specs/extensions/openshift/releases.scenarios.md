# OpenShift releases: scenarios

Rules: [OpenShift releases](releases.md).

### OPENSHIFT-S75 An install from the release that the installer names

Proves: TRUST-16, TRUST-30.

- Given `ocp-east` declares release `4.22.22` and no image mirror
- When the operator runs `bootwright apply`
- Then Bootwright installs from the release that the vendor's installer for
  `4.22.22` names
- And the operation records each image with its source and its digest

### OPENSHIFT-S12 An outdated update channel

Proves: OPENSHIFT-50.

- Given a cluster at `4.22.22` with channel `stable-4.18`
- When the operator validates the blueprint
- Then Bootwright refuses the channel of the earlier minor release before the
  installation

### VERSIONS-S2 A reverted target

Proves: VERSIONS-5, VERSIONS-7, VERSIONS-8, VERSIONS-9.

- Given a Git history A, B, C, B and a route that ends at C
- When the operator chooses `replay`
- Then Bootwright refuses before it installs A
- When the operator chooses `direct`
- Then Bootwright checks the installer for B
- And no action tries to downgrade a running C

### OPENSHIFT-S73 An interrupted replay

Proves: OPENSHIFT-99, OPENSHIFT-100, VERSIONS-10, VERSIONS-11, VERSIONS-13,
VERSIONS-14.

- Given a crash during the transition from A to B, and a next transition from B
  to C that the vendor has withdrawn
- When the operator resumes the operation
- Then Bootwright waits for the matching update to B until it is complete
- And the operation stops at B with `versions.release-not-accepted` and the
  reason
- And it neither starts the engine nor changes to `direct`

### OPENSHIFT-S84 A replay without the update service

Proves: OPENSHIFT-99, OPENSHIFT-111, OPENSHIFT-135, OPENSHIFT-136, VERSIONS-10,
VERSIONS-12, VERSIONS-29.

- Given `ocp-east` reaches no update service, and a route from `4.22.22` through
  `4.22.25` to `4.22.27` whose steps name the `image` by digest
- And `signatures/4.22.25/` and `release/` each hold the ConfigMap of the vendor
  for their release
- When the operator previews `bootwright apply --release-rebuild replay`
- Then the plan asks for the confirmation `release-supported` for each of the two
  hops, with its releases and the digest of the target
- When the operator confirms them and runs the command
- Then Bootwright applies the signature of `4.22.25` before it sets this version
  and its image, and does the same for `4.22.27` after `4.22.25` is completed
- And it never sets `force`

### OPENSHIFT-S85 A release without its signature, or from another line

Proves: OPENSHIFT-135, OPENSHIFT-136, VERSIONS-10, VERSIONS-24.

- Given the route of OPENSHIFT-S84
- When `signatures/4.22.25/` has a ConfigMap for another digest
- Then Bootwright refuses with `compatibility.not-compatible` before it installs
  `4.22.22`, and names the folder and the digest that it expects
- When the release `4.22.25` does not name `4.22.22` among those that it updates
- Then Bootwright blocks with `versions.release-not-accepted` before it installs
  `4.22.22`, and asks for no confirmation
- When the updater refuses the signature of `4.22.25` during the replay
- Then the replay stops at `4.22.22` with the reason of the updater
- And after the operator repaired the signature in Git, the next `apply` applies
  it and goes on when the updater accepts the release

### OPENSHIFT-S14 An isolated mirror and an installer without the source policy

Proves: OPENSHIFT-13, OPENSHIFT-56, SERVICES-62.

- Given a cluster whose image source names `NeverContactSource` and one mirror
- When the pinned installer lists `sourcePolicy` under
  `installconfig.imageDigestSources`
- Then the install inputs carry `sourcePolicy: NeverContactSource` for that
  source
- When the pinned installer does not list the field
- Then Bootwright refuses with `openshift.source-policy-unsupported` before any
  change
- When the pinned installer cannot describe the field at all
- Then Bootwright refuses before any change
- And a cluster whose sources all allow the origin installs without the field

### OPENSHIFT-S19 A mirror of the release repository without its components

Proves: OPENSHIFT-59.

- Given a cluster whose only image source routes
  `quay.io/openshift-release-dev/ocp-release` to a mirror
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.release-components-unmapped`
- And a source for `quay.io/openshift-release-dev`, or a second source for
  `ocp-v4.0-art-dev`, passes

### OPENSHIFT-S71 A connected install through vendor registries

Proves: OPENSHIFT-13, SERVICES-69.

- Given an external Registry `openshift-vendor` at `https://quay.io` with the
  pull secret, a second external Registry with a login of its own, no managed
  Registry, and an OpenShift cluster whose `registries` name both with no
  mirror
- When the operator runs `bootwright apply`
- Then the plan has no step for either Registry, the controller needs no
  `oc-mirror`, and no fill or mirror read runs
- And the install inputs of the cluster carry no `imageDigestSources`, the pull
  secret stays the login of `quay.io`, and the other login is added for the
  second Registry alone

### OPENSHIFT-S74 The releases before a cluster install

Proves: OPENSHIFT-106, OPENSHIFT-107, OPENSHIFT-108, SERVICES-65.

- Given a managed Registry as the release mirror of `ocp-east`, input
  `4.22.22`, a Git target of `4.22.27` and a verified route through `4.22.25`
- When the operator runs `bootwright apply --release-rebuild replay`
- Then Bootwright copies only those three releases and their signatures with
  `oc-mirror` before it starts the install of `ocp-east`
- And the Registry accepts only the writer while the copy runs, and only the
  pull login afterwards
- And the install starts only after each release and each of its components is
  present in the Registry at its digest
- And a second `apply --release-rebuild replay` copies nothing

### OPENSHIFT-S76 The FIPS installer of the declared version

Proves: CONTROLLER-24, OPENSHIFT-115.

- Given `ocp-east` declares FIPS and the controller is in FIPS mode
- When the operator runs `bootwright apply`
- Then the install uses `openshift-install-fips` of the declared version

### OPENSHIFT-S77 OpenShift tools without internet access

Proves: CONTROLLER-15.

- Given the catalog holds `openshift-install-4.22.22` and
  `openshift-clients-4.22.22`, and the controller has no route to the vendor
- When the operator runs `bootwright apply` for `ocp-east`
- Then Bootwright uses the catalog files for the install
- And without them Bootwright blocks `ocp-east` with `trust.content-unavailable`

### CONTROLLER-S28 A FIPS installer from the signed release.txt

Proves: CONTROLLER-40, CONTROLLER-53, OPENSHIFT-103, OPENSHIFT-104,
OPENSHIFT-105, TRUST-48, TRUST-49.

- Given `tools.json` declares the signer `redhat` for `openshift-clients` and
  `openshift-install` with a `signedList` layout of `sha256sum.txt.gpg`, and
  `downloads` has no `openshift-release-image-4.22.22`
- And `ocp-east` declares FIPS and release 4.22.22, which the catalog lacks
- When the operator runs `bootwright controller check`
- Then `openshift-install-fips/4.22.22` is `[NEED]`, and its remedy names the
  release image digest from the `release.txt` that signer `redhat` signs
- When the operator runs `bootwright controller prepare`
- Then Bootwright verifies the signed list of 4.22.22, which names
  `openshift-client-linux-4.22.22.tar.gz` and `release.txt`, fetches
  `release.txt`, finds its SHA-256 on its line, and reads the one `Pull From:`
  digest
- And it extracts the installer from
  `quay.io/openshift-release-dev/ocp-release@sha256:<that digest>` with the
  verified `oc`, and records the signer, the signed message, the list,
  `release.txt` and the release image digest as its provenance
- And `bootwright catalog verify` checks that record again
- Given instead `downloads` names another digest for
  `openshift-release-image-4.22.22`
- Then that digest is extracted and no `release.txt` is fetched

### CONTROLLER-S29 A release.txt that does not bind its release image

Proves: CONTROLLER-20, CONTROLLER-40, CONTROLLER-53, OPENSHIFT-104,
OPENSHIFT-105, TRUST-49.

- Given the signer `redhat` covers `openshift-install` with a `signedList`
  layout
- When the served `release.txt` differs from its line in the signed list, the
  list does not name `release.txt` or names no file of 4.22.22, `release.txt`
  has two `Pull From:` lines, a tag in place of a digest, another repository or
  a `Digest:` line that disagrees, or a fetch is redirected outside the
  signer's origins
- Then `bootwright controller prepare` blocks the extraction with
  `trust.signature-failed` naming `openshift-install-fips-4.22.22`, the signer
  and the check, pulls no image and admits nothing
- And when `revoked` holds the digest that `release.txt` names, it blocks with
  `trust.content-unavailable` instead
- Given the catalog already holds `openshift-install-fips-4.22.22` extracted
  from that image, and the operator then revokes the image digest
- Then every use of the installer blocks with `trust.content-unavailable`, and
  `catalog verify` reports the entry
- Given instead the recorded provenance of `openshift-install-fips-4.21.0`
  under an entry named `openshift-install-fips-4.22.22`, or a recorded source
  at another digest
- Then `catalog verify` reports `trust.provenance-changed`
- Given no signer covers `openshift-install` and no `downloads` entry names
  `openshift-release-image-4.22.22`
- Then the block names
  `controller trust approve --artifact openshift-release-image-4.22.22`,
  `controller trust signer add` for a signer that covers `openshift-install`,
  and `catalog artifact add`

### OPENSHIFT-S82 The boot image is built from a private mirror

Proves: OPENSHIFT-130, OPENSHIFT-134, CLUSTERS-5, SERVICES-66, TRUST-10.

- Given an OpenShift cluster whose release comes from a private registry that
  others run, with a declared CA. Each of its routes for `quay.io` has
  `NeverContactSource`, and `quay.io` does not answer. Its pull secret holds
  logins of the private registry, of `quay.io` and of `registry.redhat.io`, for
  which it has no route
- When the operator runs `bootwright apply`
- Then Bootwright reads the images from the private registry, with its
  certificate checked, before the installer starts
- And the installer inputs hold the logins of the private registry and of
  `registry.redhat.io`, and none of `quay.io`, and the plan says so
- And the image is published only after each file that the installer took equals
  the one of the release
- Given instead that the private registry presents a certificate of another CA
- Then the cluster is blocked with `clusters.not-ready`, and the installer does
  not start
- Given instead that the installer took its base image from the internet, and it
  differs from the one of the release
- Then the step fails with `apply.step-failed` and names the file, nothing is
  published, and no node boots
- Given instead that `quay.io` answers, and one more route for it allows the
  origin, or a route names it as a mirror
- Then the installer inputs keep the login of `quay.io`
- Given instead that the pull secret holds only the login of `quay.io`
- Then the installer inputs keep it, and the plan says so
- Given instead a cluster without `registries`, and a `quay.io` whose certificate
  does not verify
- Then the step fails with `apply.step-failed` before the installer starts
