# A gateway or monitoring daemon dies with `host not found in upstream`

- **Rules:** CEPH-28, CEPH-33, CEPH-175
- **Source:** seen on a stretch cluster; the list of names read in the manager modules
  of cephadm

## Every host resolves every other one

cephadm writes some peers into the configuration of a daemon by name: the name that the
host reported last, or before that the address of the inventory. A host that cannot
resolve the name starts the daemon with a broken configuration. Both daemons of a
management gateway ended with nginx
`host not found in upstream "<node>.example.test:8443"`, and cephadm raised
`CEPHADM_FAILED_DAEMON`.

| Written by | Peers |
| --- | --- |
| Name, always | The dashboards behind the gateway (one for each manager), the peers of Alertmanager, the exporter of the active manager |
| Name, when the daemon was placed without an address | Prometheus as read by Grafana, Alertmanager and the dashboard; the Loki host of Promtail and Alloy |
| Address, never a name | Prometheus, Alertmanager, Grafana and oauth2-proxy behind the gateway |

Check with `getent ahosts <name>`, one name at a time: with several names it only says
that one is missing. The preparation of the vendor does not check this. Look here before
you change a document of the gateway.

## The name of the host itself

- `cephadm check-host --expect-hostname` compares with the plain name of the kernel. A
  host that others had installed had another name, and failed (seen). Set the full name
  with `hostnamectl set-hostname`.
- With full names, cephadm uses the full one, but monitors and the places of OSDs have
  the **short** one. `ceph mon set_location`, `ceph osd crush move` and
  `ceph mon enable_stretch_mode` take the short name.
- Two hosts that differ only after the first dot collide: Ceph sees one place for both,
  and refuses a second `mon.<name>`.
