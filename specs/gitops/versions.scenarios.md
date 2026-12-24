# Releases and upgrades: scenarios

Rules: [versions](versions.md).

### VERSIONS-S1 Different input and Git releases

Proves: VERSIONS-1, VERSIONS-2, VERSIONS-3, VERSIONS-4.

- Given a new installation of `east` with input release 1.2.0 and Git release
  1.4.0
- When the operator runs `bootwright apply`
- Then it exits 3 before any effect
- And it offers `bootwright apply --release-rebuild direct` and
  `bootwright apply --release-rebuild replay`
- And when `east` already runs, no choice is needed

### VERSIONS-S3 An interrupted replay

Proves: VERSIONS-6, VERSIONS-11, VERSIONS-13, VERSIONS-14, VERSIONS-28.

- Given a replay with the hops A to B and B to C, and a crash during the first
- When the operator runs `bootwright apply` again
- Then Bootwright waits for the matching upgrade to B and starts no second one
- And when the vendor has withdrawn B to C, the operation stops at B with
  `versions.release-not-accepted`
- And it neither installs the engine nor changes to `direct`

### VERSIONS-S5 A completed chain

Proves: VERSIONS-19, VERSIONS-20, VERSIONS-22, VERSIONS-23.

- Given the verified hops A to B and B to C on `store`
- When the operator runs `bootwright apply` on C
- Then no hop runs
- And a replacement of `store`, installed at A, needs both hops before its
  `DemoVolume` objects start
- And a change of the native identity during a hop stops all writes

### VERSIONS-S8 A route that does not hold

Proves: VERSIONS-5, VERSIONS-27.

- Given Git moved from A to B to C and back to B, and the route ends at C
- When the operator runs `bootwright apply --release-rebuild replay`
- Then it refuses before it installs A, and names the route
- And with `direct`, Bootwright checks the installer for B
- And no action downgrades a running C

### VERSIONS-S10 A merged upgrade that no source of the vendor confirmed

Proves: VERSIONS-29, VERSIONS-31.

- Given the release of the running cluster `east` is in Git, which names `A`, and
  a candidate commit names `B` in the form for a cluster without a source to ask
- When the operator runs `bootwright git check --candidate` with that commit
- Then the check passes with the note `versions.support-not-asked`, which names
  `A`, `B`, the digest and the page of the vendor
- And after the merge the engine applies `B`, and Bootwright asks nobody
- When the operator changes the copy instead and runs `bootwright git publish`
- Then Bootwright asks for `release-supported` before it pushes

### VERSIONS-S9 A new installation at the release of Git

Proves: VERSIONS-24, VERSIONS-29, VERSIONS-30.

- Given a new installation of `east` whose Git and input releases differ, and
  the operator chose `direct`
- When the operator previews the plan
- Then Bootwright shows the images and the content that it verified, and asks
  for the confirmation `release-supported` with the exact release and commit
- When a source of the release is missing
- Then the installation blocks with `compatibility.source-unknown`, and no
  confirmation changes that
