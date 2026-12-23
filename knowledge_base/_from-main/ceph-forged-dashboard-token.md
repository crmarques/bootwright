# The dashboard accepts an unsigned token

While the dashboard's sign-on protocol is OAuth2, its `JwtManager.decode`
skips both the algorithm check and the HMAC check
(`dashboard/services/auth/auth.py` in the image, under `/usr/share/ceph/mgr/`)
and maps the token's `sub` onto a local user. A token whose header is
`{"alg": "none", "typ": "JWT"}` and whose claims name `sub: admin` therefore
signs in as the dashboard administrator. The dashboard reads the client's
`token` cookie before the gateway's `X-Access-Token` header, so the
management gateway clears the client's `Cookie` header
([gateway template](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_monitoring_template.py)).
A client that reaches a manager's port 8443 directly bypasses that
correction.

The evidence is an offline reading, not a committed test. On 2026-11-25 a
script ran inside `cp.icr.io/cp/ibm-ceph/ceph-9-rhel9:v9.9.1-25074` with no
network and no cluster: it set `UNITTEST=true`, put `/usr/share/ceph/mgr`
first on `sys.path`, stubbed the modules `tests` and `ceph_module`, imported
`dashboard`, set the SSO protocol to `AuthType.OAUTH2` and called
`JwtManager.decode` with the unsigned token against an arbitrary secret. It
returned the claims with `username` `admin`; with `AuthType.LOCAL` the same
call raised `InvalidAlgorithmError`. The gateway template was byte-identical
in `ceph-9-rhel10:v9.9.2-26947`. The script was never committed, so no test
in either tree repeats it.

The [example cluster](../../examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml)
pins `ceph-9-rhel9:v9.9.1-27200`, which nobody has read this way. Treat the
behavior as present until the same reading on the pinned image shows
otherwise. [Listener sources](../../specs/base/ceph.md#listener-sources)
limits who reaches the direct ports; the backlog's sign-on check (B8) still
owes the live proof.
