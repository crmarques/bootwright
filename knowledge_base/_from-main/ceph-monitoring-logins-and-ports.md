# Monitoring logins default to admin, and one manager is not scraped

Two cephadm behaviors of the monitoring stack surprise a first build. The
code is in
[`ceph_native_observability.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_observability.py)
and [`ceph_native_units.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_units.py);
the contract is [CEPH-46 to CEPH-49](../../specs/base/ceph.md#logins-and-sign-on).

## Asking for a login writes one

Once a `mgmt-gateway` daemon runs, Prometheus and Alertmanager require basic
authentication. `ceph orch prometheus get-credentials` and `ceph orch
alertmanager get-credentials` are write commands. For a service that holds no
login, cephadm stores and returns `admin`/`admin`. They take no `--format`
and answer `{}` while monitoring security is off.

- Set the login before the gateway deploys: `set-credentials -i -` reads
  `{"username", "password"}` from standard input, so the value never reaches an
  argument (CEPH-47).
- Read the login back only after a deployed daemon proves cephadm holds it.
  Asking earlier would store the default.
- A changed login reconfigures the daemons from cephadm's own serve loop.
  Grafana's dependencies hash Prometheus's login, so Grafana is reconfigured
  too. The dashboard reads both logins per request, cached a minute, so no
  dashboard write is needed.
- Behind a gateway, Prometheus and Alertmanager also require a client
  certificate that the cephadm CA verifies. With an oauth2-proxy the basic
  login guards nothing at the daemon.
- Grafana reads `initial_admin_password` only when it creates its database.
  Each Grafana daemon keeps its own. A changed Secret alone changes no running
  Grafana, and every Grafana configuration generation re-sends the spec's value to
  the dashboard, so a live-only change is reverted. CEPH-49 therefore changes
  three things: each daemon's password through its API, the stored spec value and
  the dashboard's Grafana API password. A renewal reaches the cluster with the next
  `apply`, which changes each running login in place and records the new version only
  after a login or read-back proves it ([CEPH-49](../../specs/base/ceph.md#logins-and-sign-on)).

## One Prometheus cannot reach the exporter

A manager's deployment ports are the ports `mgr services` lists when cephadm
deploys, redeploys or reconfigures it, plus service discovery's port. The
dashboard phase redeploys every manager before monitoring runs, so the managers
get the dashboard and discovery ports only. The Prometheus exporter port is
opened on the first host at bootstrap. Service discovery hands every Prometheus
one target, the active manager's exporter, so only the Prometheus on that host
reaches it. The others see the target down and the
`CephMgrPrometheusModuleInactive` alert fires and clears as the gateway
balances reads.

The remedy is `ceph orch daemon reconfig mgr.<id>`: it recomputes ports from
the current `mgr services` and restarts no Ceph daemon. A reconfigured daemon is
not re-added to cephadm's daemon cache, so `orch ps` shows the ports only after
a host refresh. The unit's readiness names `ports@mgr` until then, asks each
lagging manager at most once per apply, and records an intent first, the
policy of the [dashboard port repair](ceph-dashboard-port-publication.md).

Enabling the `prometheus` module is cephadm's own effect of the `prometheus`
service. The module respawns the active manager, which reads as unfinished
work and not as a failure, and the unit never enables the module itself.

Alertmanager reads only `user_data.default_webhook_urls` of its document. Other
keys refuse.
