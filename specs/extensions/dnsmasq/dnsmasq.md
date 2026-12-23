# dnsmasq

- **Extension:** `dnsmasq` (no rules of its own)
- **Implements:** `DNSServer`
- **Owns:** Answering names with dnsmasq
- **Related:** the extension `host-services`, `infra/services.md`
- **Background:** `knowledge_base/services/squid-dnsmasq-chrony-images.md`

## Model

A `DNSServer` with `extension: dnsmasq` is one dnsmasq container on UDP and TCP
port 53. Its records and zones come from SERVICES-24 to SERVICES-28.

The extension `host-services` runs the container, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for dnsmasq.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure dnsmasq | `dnsmasq.conf` | [dnsmasq manual](https://thekelleys.org.uk/dnsmasq/docs/dnsmasq-man.html) |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore the container.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| dnsmasq with its records | `systemctl start`, `stop` and `restart` of the unit | Nothing to renew | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | The unit file and `dnsmasq.conf` from your copy, then the same two commands |
