# Decisions of openshift

- **Extension:** `openshift`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-22 | A | Install the declared OLM version. Upgrades follow Git and an authorized InstallPlan approver. | Replaying old Subscriptions. |
| DEC-63 | D | Approve the exact first InstallPlan of an operator in Git. | Approving upgrades. |
| DEC-77 | D | Add workers with the node-image flow. The control plane is fixed; each CSR needs independent evidence. | Fixed membership. |
| DEC-89 | A | The Subscription selects its catalog; a package pins its CatalogSource by digest in the same folder. | A catalog package per cluster. |
| DEC-90 | P | Declare release digests and signatures in Git when there is no update service. | Making them in Bootwright; requiring the service. |
| DEC-93 | D | Mirrors keep release and digest: oc-mirror for OpenShift, a separate check for Ceph. | A new registry as an upgrade. |
| DEC-106 | D | Replay follows a `ReleasePath` in Git, checked against native evidence. | A route from commit order. |
| DEC-129 | A | Removing an install that recorded no cluster needs only the acceptance and an admitted stop. | One more confirmation; an extra flag. |
| DEC-130 | A | Two clusters never share a node SSH key, compared by bytes. | Sharing, also by an explicit field. |
| DEC-139 | A | A signer of `openshift-install` also approves the FIPS release image through `release.txt` in its signed list. | A typed entry per release; a digest trusted over TLS alone. |
| DEC-175 | D | New nodes join one cluster one after the other, as the code does today. | In parallel, or one image for several nodes: not yet tried on a real cluster. |
