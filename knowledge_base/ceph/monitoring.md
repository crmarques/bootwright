# Monitoring logins default to admin, and manager ports go missing

- **Rules:** CEPH-17, CEPH-40, CEPH-47, CEPH-48, CEPH-49
- **Source:** cephadm and Grafana behaviour, seen while building the code on
  main
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_native_observability.py`, `ceph_native_units.py`,
  `ceph_native_dashboard.py`)

## Asking for a login writes one

`ceph orch prometheus get-credentials` and `ceph orch alertmanager
get-credentials` are write commands: with no stored login, cephadm stores and
returns `admin`/`admin`. They take no `--format`, and answer `{}` while
monitoring security is off (it is on once a `mgmt-gateway` runs).

- Set the login before the gateway deploys. `set-credentials -i -` reads
  `{"username", "password"}` from standard input. Read it back only after a
  deployed daemon proves that cephadm holds it.
- A changed login reconfigures the daemons from cephadm's serve loop. Grafana
  too, because its dependencies hash Prometheus's login. The dashboard reads
  both logins per request (cached a minute).
- Behind a gateway, Prometheus and Alertmanager also require a client
  certificate of the cephadm CA. With oauth2-proxy the basic login guards
  nothing at the daemon.
- Grafana reads `initial_admin_password` only when it creates its database,
  and each Grafana daemon has its own. Every configuration generation re-sends
  the spec's value to the dashboard, which reverts a live-only change. So a
  change needs the daemons' API, the stored spec and the dashboard's Grafana
  API password.
- Alertmanager takes only `user_data.default_webhook_urls`; other keys refuse.

## Manager ports

A manager's deployment ports are what `mgr services` lists when cephadm
deploys, redeploys or reconfigures it, plus the service discovery port.
cephadm opens exactly those in firewalld.

**The dashboard port is missing after a redeploy.** The manager was
redeployed before its endpoint was published (a stored certificate does not
mean published). Wait for the endpoint, then redeploy standbys first. For the
active one, `ceph mgr fail` and wait for another: cephadm refuses to redeploy
the active manager, and the failover clears the services map. A scheduled
redeploy runs later, on whichever manager is active then, so fail over only
when every other missing manager is replaced.

**One Prometheus sees the manager target down**, and
`CephMgrPrometheusModuleInactive` fires and clears. Service discovery gives
every Prometheus one target, the active manager's exporter, but only the first
host has its port open (from the bootstrap). `ceph orch daemon reconfig
mgr.<id>` recomputes the ports and restarts no Ceph daemon.

Traps:

- `orch ps --refresh` can return the cached inventory. Require a later
  `last_refresh` on every host, with the same containers. A reconfigured
  daemon shows its ports only after a host refresh.
- The host cache is stored in numbered keys (`mgr/cephadm/host.<name>;0`).
  Reading the unnumbered key can answer `ENOENT` while the manager runs. Read
  by prefix.
- A mix of old and new containers is a valid state between. A wait that needs
  all old or all new times out.
- Applying the `prometheus` service enables the module, which respawns the
  active manager. That is unfinished work, not a failure.
