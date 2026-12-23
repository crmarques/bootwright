# nginx

- **Extension:** `nginx` (no rules of its own)
- **Implements:** `ArtifactServer`
- **Owns:** Serving files with nginx
- **Related:** the extension `host-services`, `infra/services.md`
- **Background:** `knowledge_base/services/nginx-image.md`

## Model

An `ArtifactServer` with `extension: nginx` is one nginx container that serves
the folder of the service over HTTPS, on the declared port.

The extension `host-services` runs the container, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for nginx.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure nginx | `nginx.conf` | [nginx core module](https://nginx.org/en/docs/http/ngx_http_core_module.html) |
| Publish and withdraw files | Own: files below the served folder of the service directory, one path for each consumer (SERVICES-37 to SERVICES-40, SERVICES-56) | [nginx core module](https://nginx.org/en/docs/http/ngx_http_core_module.html) |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore the container.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| nginx with its files | `systemctl start`, `stop` and `restart` of the unit | New certificate files in the service directory, then `systemctl restart` | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | The unit file and the service directory from your copy, then the same two commands |
