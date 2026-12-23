# A service container starts but does not serve

- **Rules:** HOST-SERVICES-1, HOST-SERVICES-2
- **Source:** seen with podman 5.8 and Quadlet
- **Code on main:** `internal/services/managed.go` (the pinned images) and the
  templates in
  `ansible/collections/ansible_collections/bootwright/core/roles/infra_managed_service/templates/`

Notes for one image: [nginx](nginx-image.md),
[squid, dnsmasq and chrony](squid-dnsmasq-chrony-images.md). Look again when an
image changes its user, entry point or configuration path.

## For every image

- Each image has an entry point wrapper or a default command that does not fit.
  Set `Entrypoint` and `Exec` in the unit, so that the unit alone decides what
  runs.
- With `User=0` and `Network=host`, the declared address and port are the real
  socket, and ports 53 and 123 can bind.
- A unit of `Type=notify` with `--sdnotify=conmon` is active as soon as the
  container starts. So the state of the unit never proves that the daemon
  answers. Ask each declared address, and accept any well-formed answer, not one
  status code.

## `podman pull` exits 125 with `unknown flag: --signature-policy`

The hidden flag `--signature-policy` belongs to the subcommand `pull`, it is not
a global flag. `podman --signature-policy P pull ...` is refused.
`podman pull --signature-policy P ...` works. A fake engine in a test that finds
a flag anywhere in the arguments hides this: match the position of the
subcommand. `--hooks-dir` and `--default-mounts-file` are accepted before or
after `create`.
