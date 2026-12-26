# With OAuth2 sign-on the dashboard accepts an unsigned token

- **Rules:** CEPH-50, CEPH-51, CEPH-170, CEPH-173, CEPH-183, CEPH-191
- **Source:** read in the dashboard code of the image
  `cp.icr.io/cp/ibm-ceph/ceph-9-rhel9:v9.9.1-25074`, run offline, 2026-11-25; gateway
  behaviour seen with the code on main-v3; the upstream branches `main` and `tentacle` read
  on 2026-12-23
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_monitoring_template.py`

## The token

While the sign-on protocol is OAuth2, `JwtManager.decode` in
`/usr/share/ceph/mgr/dashboard/services/auth/auth.py` skips the algorithm and the HMAC
check and maps the token's `sub` onto a local user. A token with the header
`{"alg": "none", "typ": "JWT"}` and the claim `sub: admin` signs in as the
administrator. With the local protocol the same call raises `InvalidAlgorithmError`.

The dashboard reads the client's `token` cookie **before** the gateway's
`X-Access-Token` header. Two ways in follow:

- Through `mgmt-gateway`: its stock location forwards client cookies, so any signed-in
  user can become administrator. CEPH-170 clears the `Cookie` header with a template
  override, as the code on main-v3 did.
- Directly to port 8443 of a manager: only a firewall closes this (CEPH-173).

Upstream has the same code on `main` and `tentacle`: `services/auth/auth.py` and
`services/auth/oauth2.py`. On `squid` the dashboard has no OAuth2 sign-on and always
checks the signature. The token must still name a local user, hold `jti` and not be
expired.

An identity provider such as Keycloak does not close this. Only `oauth2-proxy` asks it
to sign a user in; the dashboard loads none of its keys and contacts it only for the
logout. The open call `/auth/check` (`secure=False` in `controllers/auth.py`) also takes
a user and its roles from the unchecked token. With SAML2 or a local login the dashboard
makes and checks its own signed token, so the hole belongs to OAuth2 alone. SAML2 users
and their roles must already exist in the dashboard, and SAML2 signs nobody in to
Grafana.

Read on `main` and `tentacle` on 2026-12-23. No comment gives a reason for the skipped
check. No CVE, advisory or document of Ceph was found that names it; the bug tracker was
not searched. The owner reported the unchecked token to `security@ceph.io` on
2026-12-24; an answer is not here yet. The same kind of fault in the object gateway, a token with the algorithm
`none`, is CVE-2024-48916.

No test repeats the reading. The gateway template is byte-identical in
`ceph-9-rhel10:v9.9.2-26947`. The token code of later images, such as
`ceph-9-rhel9:v9.9.1-27200`, was not read. Treat the behaviour as present until the same
reading shows otherwise. To repeat the reading: run Python
in the image with no network, set `UNITTEST=true`, put `/usr/share/ceph/mgr` first on
`sys.path`, stub the modules `tests` and `ceph_module`, set the protocol to
`AuthType.OAUTH2` and call `JwtManager.decode`.

## Override of the gateway template

The [vendor
documents](https://docs.ceph.com/en/latest/cephadm/services/monitoring/#using-custom-configuration-files)
the keys `mgr/cephadm/services/mgmt-gateway/nginx.conf`, `external_server.conf` and
`internal_server.conf`, then `ceph orch reconfig <service>`. It also says that a custom
template must be adapted by hand after an upgrade: the stored text stays and hides the
new stock template. The stock one is in the image, in
`/usr/share/ceph/mgr/cephadm/templates/services/mgmt-gateway/`.

- The manager fills the template, with `StrictUndefined`: a variable that the manager
  does not pass stops the rendering.
- The lines for `X-Access-Token` and `X-WEBAUTH-ROLE` stand inside
  `{% if enable_oauth2_proxy %}`, those of Grafana also inside
  `{% if grafana_endpoints %}`. The local sign-in needs its cookie, so an empty `Cookie`
  header belongs inside the first one.

## Other faults of the management gateway

| Symptom | Cause | What helped |
| --- | --- | --- |
| The browser lands on a manager's address | The dashboard's standby options (`error`, status 503) are set by a daemon check after the deploy. Until then standbys redirect. | Read both options before calling it ready. |
| The gateway serves a generated certificate after one was bound | cephadm stores the first pair and keeps it until the gateway is removed. | Send the certificate in the first apply. Check the served leaf's SHA-256. It must name the virtual IP or every placement host. |
| `Error parsing Prometheus Alertmanager response` | The dashboard uses its own certificate as client identity, and the gateway's internal listener trusts only the cephadm CA. | A dashboard certificate signed by cephadm. |
| Grafana: `Login failed - origin not allowed` | Without oauth2-proxy the stock location sends `Host: grafana_servers`, and the upstream has no `ip_hash`. | Add `Host` only when oauth2-proxy is off (a second `Host` header is refused), and `ip_hash`. |
| A user picks their own Grafana role | The stock location forwards the client's `X-Auth-Request-Role` as `X-WEBAUTH-ROLE`. | Send a fixed role, `Viewer`. |
| `dashboard sso enable oauth2` answers `EPERM` | It needs oauth2-proxy in the cached daemon list. | Wait for `ceph orch ps --daemon_type oauth2-proxy`, enable, then read `sso_oauth2`. Never read `sso status`. |
| The gateway is configured again every 30 seconds, for ever | A fault with own certificates in 20.2.1-324 (tracker 77242). | A build from 20.2.1-405 on. On 324 only `ssl: false` helped. |
| The gateway does not start, or answers 502 | The dashboard holds 8443 on each host with a manager. `server_port` 8080 can collide with an object gateway. | Another port for the gateway, then `ceph orch reconfig mgmt-gateway`. |
| A new port of the dashboard does not count | `ceph mgr fail` and `ceph orch restart mgr` do not move it. | `systemctl restart` of the manager units, one after the other. |
| The document of the gateway is refused | Pages of the vendor say `ssl_certificate`. | `ssl_cert` and `ssl_key` |
| After the sign-in the browser is at port 443 | The template passes `$host` on, which has no port. | `$http_host` in its place |
| oauth2-proxy exits at start | It discovers its issuer at start-up. A restart during an outage of the provider does not run. | Prove the issuer before it starts. |

- Sign-on is on exactly while oauth2-proxy daemons exist. cephadm reads the gateway
  spec's `enable_auth` nowhere.
- The gateway exists from release 20 (Tentacle) on. While it runs, Prometheus and
  Alertmanager ask for a login ([monitoring](monitoring.md)).
- The dashboard gets a certificate of cephadm with
  `ceph orch certmgr generate-certificates dashboard`, then
  `ceph dashboard set-ssl-certificate -i <file>` and
  `set-ssl-certificate-key -i <file>`.
- No sign-on through a real identity provider was ever proved.
- A `cookie_secret` must be 16, 24 or 32 bytes, counted after URL-safe base64 decoding
  when it decodes.
- In some builds the oauth2-proxy template writes `ssl_insecure_skip_verify=true` only
  when the spec says so; in others it skips verification always. Check the rendered
  configuration of the daemon, not the spec.
