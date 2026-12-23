# Distribution

- **Extension:** `distribution` (no rules of its own)
- **Implements:** `Registry`, with the feature `fill`
- **Owns:** A small image registry with CNCF Distribution
- **Related:** the extension `host-services`, `infra/services.md`

## Model

A `Registry` with `extension: distribution` is one container of CNCF
Distribution. It fits a mirror for a few clusters. It has no web console, no
database and no users beside the two that the object names.

The login of SERVICES-33 is an `htpasswd` file. Distribution cannot tell a
reader from a writer. So outside of a fill it runs read-only with the pull
login, and during a fill only the writer gets in (SERVICES-65). **While a fill
runs, no consumer can pull.** Where that is too long, use another extension for
`Registry`.

The extension `host-services` runs the container, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for CNCF Distribution.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure the registry and its password file | The configuration file of Distribution, with an `htpasswd` file of bcrypt entries | [Configuring a registry](https://distribution.github.io/distribution/about/configuration/) |
| Fill the registry (feature `fill`) | `skopeo copy --all --preserve-digests` | [skopeo copy](https://github.com/containers/skopeo/blob/main/docs/skopeo-copy.1.md) |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore the container.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The registry with its images | `systemctl start`, `stop` and `restart` of the unit | New certificate files in the service directory, or `htpasswd -B` on its password file, then `systemctl restart` | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart`. New images: `skopeo copy`, after its configuration accepts a writer again (SERVICES-65) | A copy of the service directory, or `skopeo copy` again |
