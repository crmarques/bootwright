# Monitoring logins default to admin, and manager ports go missing

- **Rules:** CEPH-17, CEPH-40, CEPH-47
- **Source:** behaviour of cephadm and Grafana, seen while building the code on main-v3
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_observability.py`

## Asking for a login writes one

`ceph orch prometheus get-credentials` and `ceph orch alertmanager get-credentials` are
write commands: with no stored login, cephadm stores and returns `admin`/`admin`. They
answer `{}` while the security of the monitoring is off. It is on once a `mgmt-gateway`
runs.

- Set the login before the gateway starts. `set-credentials -i -` reads
  `{"username": "...", "password": "..."}` from standard input.
- Behind a gateway, Prometheus and Alertmanager also want a client certificate of the
  authority of cephadm.
- Grafana reads `initial_admin_password` only when it creates its database, and each
  daemon has its own. The value stays in the stored document in plain text. To change it
  later, a person needs the API of each daemon, the document, and the Grafana password
  of the dashboard. cephadm sends the value of the document again and so undoes a change
  in one place.

## Manager ports

cephadm opens in firewalld exactly the ports that `ceph mgr services` lists while it
deploys or reconfigures a manager.

- **The port of the dashboard is missing.** The manager was deployed before the
  dashboard was there. Deploy the standby managers again, then `ceph mgr fail`, and wait
  for another active one. cephadm refuses to deploy the active manager again.
- **`CephMgrPrometheusModuleInactive` comes and goes, or a client cannot reach port
  9283.** Every Prometheus and also Data Foundation read the exporter of the active
  manager. Only the first host has the port open. `ceph orch daemon reconfig mgr.<id>`
  computes the ports again and restarts no daemon.
- With a `mgmt-gateway`, port 9283 speaks TLS with a certificate of the authority of
  cephadm: `ceph orch certmgr cert get cephadm_root_ca_cert`. A client without this
  authority fails. The `ServiceMonitor` that OpenShift makes for an external Ceph then
  stays down, and no way out is known.

## Traps of the reading

- `ceph orch ps --refresh` can still answer from the cache. Wait for a later
  `last_refresh` on every host.
- A `prometheus` service turns on its module, and the active manager starts again. That
  is unfinished work, not a failure.
