# A gateway or monitoring daemon dies with `host not found in upstream`

cephadm writes some peers into a daemon's configuration by name, using
`mgr.get_fqdn(host)`: the name the host reported at its last fact gathering, or
the inventory address before any. A host whose resolver cannot answer that name
starts the daemon with an upstream it cannot resolve. Both management gateway
daemons of one stretch run exited with nginx `host not found in upstream
"<node>.example.test:8443"` and cephadm raised `CEPHADM_FAILED_DAEMON`.

Which peers are by name, from the cephadm manager modules:

- Always by name: the gateway's dashboard upstreams (one per manager),
  Alertmanager's cluster peers, and the active manager's scrape target that
  service discovery gives Prometheus.
- By name when the daemon was placed with no address: the Prometheus targets
  that Grafana, Alertmanager and the dashboard read, the Loki host that
  Promtail and Alloy push to, and SNMP targets.
- By inventory address, never by name: the gateway's Prometheus, Alertmanager,
  Grafana and oauth2-proxy upstreams.

So every host that places `mgmt-gateway`, `alertmanager`, `grafana`,
`prometheus`, `loki`, `alloy` or `promtail`, and every manager host, must
resolve every node name. `getent ahosts <name>...` exits 2 when any name is
missing, so read the names one by one only to name the failing ones.

Current limit: no Bootwright preflight reads this. The vendor preflight does
not resolve peers, and the build records only the symptom above. Check name
resolution on the placement hosts first before changing a gateway
document. The host-name rule is [CEPH-33](../../specs/base/ceph.md#build).
