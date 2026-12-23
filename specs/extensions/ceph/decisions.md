# Decisions of ceph

- **Extension:** `ceph`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-20 | A | One binding is one upgrade hop. Clusters resume from proved progress on their FSID. | Repeating hops; editing the install version. |
| DEC-37 | D | Dashboard sign-on passes `oauth2-proxy` options as written. The identity provider decides who enters. | A field per option; a group policy in the proxy. |
| DEC-57 | D | Removal is the vendor's purge. The FSID exists before bootstrap, which resumes under it or is destroyed. | Cleaning per device; partial reset. |
| DEC-60 | D | Resources are typed kinds in `blueprint`. | An add-on per feature. |
| DEC-114 | D | Installation versions form a release pair; lifecycle rules sit on the leaf fields. | One rule for all changes. |
| DEC-128 | A | The live field `spec.config.dashboard.oidc.suspended` suspends sign-on. | A command with a record outside the plan. |
| DEC-131 | A | Removing replication withdraws the peer first; its images stay. | Deleting copies; a field per pool. |
| DEC-132 | A | Hosts get packages from declared repositories only. | Registration to the Red Hat CDN. |
| DEC-206 | A | Ceph makes each key pair of an object user, also the first, and a declared Secret holds it. `secret rotate` replaces it with an overlap. | The operator's own pair: `radosgw-admin` takes it only on the command line, and the web API in a URL that the gateway logs. `metadata put` replaces the whole user. |
| DEC-168 | D | Upstream Ceph and IBM Storage Ceph are told apart by `extension`: `ceph`, and `ibm-ceph`, which `extends` it. Both build a `StorageCluster` with one implementation. † | A kind for each edition. |
