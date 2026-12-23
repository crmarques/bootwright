# Fusion Data Foundation: scenarios

Rules: [Fusion Data Foundation](data-foundation.md).

### PACKAGES-S5 A changed export script

Proves: PACKAGES-23.

- Given the admitted release contains the vendor export script
- When the live ConfigMap differs from the release
- Then Bootwright blocks the step and runs no script on a Ceph host

### PACKAGES-S15 Object storage with the Data Foundation hand-off

Proves: PACKAGES-54, DATA-FOUNDATION-7, DATA-FOUNDATION-8.

- Given the binding `data-foundation` names the gateway `rgw-default` as
  `objectGateway` and the bundle `internal-ca-bundle` as `gatewayTrust`, and
  the gateway ends TLS
- When the `ceph-details` step of `hub-east` runs
- Then the vendor script gets the endpoint, port, realm, zone group, zone and
  the bundle, and the details Secret holds `ceph-rgw`, `rgw-admin-ops-user` and
  `ceph-rgw-tls-cert`
- And a binding without `gatewayTrust` is refused before any Ceph user exists
- And a result whose `rgw-admin-ops-user` has no secret key is refused before
  Bootwright places the Secret
- And a binding that gives neither input runs the export with no object storage
  flag and no object storage entry in the details

### DATA-FOUNDATION-S1 Two external exports against one Ceph cluster

Proves: PACKAGES-46, SAFETY-38.

- Given two binding targets that use the same recorded Ceph FSID
- When the first export loses its worker connection
- Then the second cannot change credentials while the first may still run
- And a repeated command observes the first intent before it attempts another
  export
