# The management gateway misroutes, redirects or trusts the wrong caller

The management gateway is cephadm's nginx in front of the dashboard, Grafana,
Prometheus and Alertmanager. Its stock templates and its interaction with the
dashboard's OAuth2 mode produce several failures that look unrelated. The
corrections live in
[`ceph_monitoring_template.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_monitoring_template.py);
the rules are [CEPH-50 and CEPH-51](../../specs/base/ceph.md#logins-and-sign-on).

| Symptom | Cause | What Bootwright does |
| --- | --- | --- |
| The browser lands on a manager's address instead of the gateway | The dashboard standby options (`error`, status 503) are set later, from a daemon check after the deploy. Until then standbys redirect. | Readiness reads both options and stays unready (`standby@mgmt-gateway`) until they read `error` and `503`. It writes no dashboard option. |
| Reading one config key fails with `native-output` | `ceph config get <who> <key>` prints bare text and ignores `--format json`. JSON parsing works by accident for `true` and numbers. | Read a single key as text. |
| The gateway serves a generated certificate after a certificate was bound | cephadm stores the first pair it obtains and keeps it until the gateway is removed. | Send the binding in the first apply, and make the served leaf's SHA-256 the postcondition. The bound leaf must name the virtual IP or every placement host. |
| Dashboard shows `Error parsing Prometheus Alertmanager response` | The dashboard uses its own certificate as the client identity toward Prometheus. The gateway's internal listener requires a client certificate the cephadm CA trusts. | A cephadm-signed dashboard certificate is generated. Its private output stays out of diagnostics. |
| Grafana sign-in answers `Login failed - origin not allowed` | Without an oauth2-proxy the stock location sends `Host: grafana_servers`, and the Grafana upstream has no `ip_hash`, so a session lands on a Grafana that never issued it. | Overrides add the `Host` line only `if not enable_oauth2_proxy` (a second `Host` header is refused) and `ip_hash`. An absent or repeated anchor keeps the native template. |
| Any signed-in user becomes dashboard `admin` | In OAuth2 mode the dashboard skips the algorithm and HMAC check, and reads the `token` cookie before `X-Access-Token`. The stock location forwards client cookies. | The location clears `Cookie`, so only the gateway's header reaches the dashboard. |
| A signed-in user picks their own Grafana role | The stock location forwards the client's `X-Auth-Request-Role` as `X-WEBAUTH-ROLE`. | The gateway sends the fixed role `Viewer`. |
| `dashboard sso enable oauth2` answers `EPERM` | It needs a running oauth2-proxy in the orchestrator's cached daemon list. | Wait for `ceph orch ps --daemon_type oauth2-proxy`, then enable, then read `sso_oauth2`. Never read `sso status`. |
| oauth2-proxy exits at start | It discovers its issuer at start-up and exits when it is unreachable. A restart during an IdP outage does not run. | The sign-on block proves the issuer before the proxy starts. |

Sign-on is on exactly while oauth2-proxy daemons exist. The gateway spec's
`enable_auth` is stored but read by no cephadm code, so the corrections key on
the declared proxy. An oauth2-proxy `cookie_secret` must be 16, 24 or 32
bytes (counted after URL-safe base64 decoding when it decodes), so any
placeholder for a bound secret must pass that validation.

Direct ports. Cookie clearing closes the route through the gateway only. In
OAuth2 mode a manager's own dashboard port still accepts an unsigned token for
anyone who can reach it ([the forged token](ceph-forged-dashboard-token.md)).
`spec.access.allowedSources` narrows it ([CEPH-100 to
CEPH-103](../../specs/base/ceph.md#listener-sources)): firewalld rejects the
dashboard and monitoring ports from every source outside the declared set, and
with a `mgmt-gateway` only its front port takes the client set. It is opt-in.
Without it Bootwright writes no listener rule, so the direct ports stay reachable
from whatever the host firewall and cephadm's own openings admit. The rules only
narrow, and the backlog's sign-on check (B8) still owes the live proof of direct
backend access.

A sign-on can be added to a built cluster in place (CEPH-95) and turned off while
the identity provider is down with `spec.access.dashboard.oidc.suspended` (CEPH-97
to CEPH-99), which also turns the local logins back on. A suspended cluster is
not signed in through OAuth2, so the dashboard's local login is the only gate.
