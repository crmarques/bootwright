# chrony

- **Extension:** `chrony` (no rules of its own)
- **Implements:** `NTPServer`
- **Owns:** Serving time with chrony
- **Related:** the extension `host-services`, `infra/services.md`
- **Background:** `knowledge_base/services/squid-dnsmasq-chrony-images.md`

## Model

An `NTPServer` with `extension: chrony` is one chrony container on UDP port 123.
It serves the clock of its Machine and never sets it (SERVICES-30).

The extension `host-services` runs the container, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for chrony.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure chrony | `chrony.conf` | [chrony.conf(5)](https://chrony-project.org/doc/latest/chrony.conf.html) |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore the container.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| chrony | `systemctl start`, `stop` and `restart` of the unit | Nothing to renew | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | The unit file and `chrony.conf` from your copy, then the same two commands |
