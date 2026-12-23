# A gateway or monitoring daemon dies with `host not found in upstream`

- **Rules:** CEPH-33, CEPH-122
- **Source:** seen on a stretch cluster; peer list read in the cephadm
  manager modules

cephadm writes some peers into a daemon's configuration by name, with
`mgr.get_fqdn(host)`: the name that the host reported at its last fact
gathering, or the inventory address before any. A host that cannot resolve the
name starts the daemon with a broken upstream. Both management gateway daemons
exited with nginx `host not found in upstream "<node>.example.test:8443"`, and
cephadm raised `CEPHADM_FAILED_DAEMON`.

| Written by | Peers |
| --- | --- |
| Name, always | The gateway's dashboard upstreams (one per manager), Alertmanager's cluster peers, the active manager's scrape target from service discovery. |
| Name, when the daemon was placed with no address | Prometheus targets read by Grafana, Alertmanager and the dashboard; the Loki host of Promtail and Alloy; SNMP targets. |
| Inventory address, never a name | The gateway's Prometheus, Alertmanager, Grafana and oauth2-proxy upstreams. |

So every manager host, and every host that places `mgmt-gateway`,
`alertmanager`, `grafana`, `prometheus`, `loki`, `alloy` or `promtail`, must
resolve every node name.

Check with `getent ahosts <name>...`: it exits 2 when any name is missing, so
read names one by one to name the failing ones. The vendor's preflight does
not check this. Look at name resolution before changing a gateway document.
