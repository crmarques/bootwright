# squid

- **Extension:** `squid` (no rules of its own)
- **Implements:** `Proxy`
- **Owns:** Forwarding HTTP and HTTPS with squid
- **Related:** the extension `host-services`, `infra/services.md`
- **Background:** `knowledge_base/services/squid-dnsmasq-chrony-images.md`

## Model

A `Proxy` with `extension: squid` is one squid container on the declared port,
without a cache and without a login (SERVICES-23). Its own management interface
(SERVICES-20) is the cache manager.

The extension `host-services` runs the container, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for squid.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure squid | `squid.conf` | [Squid directives](https://www.squid-cache.org/Doc/config/) |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore the container.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| squid | `systemctl start`, `stop` and `restart` of the unit | Nothing to renew | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | The unit file and `squid.conf` from your copy, then the same two commands |
