# A container is active under systemd but does not serve

- **Rules:** NGINX-2, NGINX-3, NGINX-4, NGINX-5
- **Source:** seen with podman 5.8 and Quadlet. The last section was recorded without a
  place.
- **Code on main-v3:** `internal/services/managed.go`

Notes for one image: [nginx](nginx-image.md), [squid, dnsmasq and
chrony](squid-dnsmasq-chrony-images.md). Look again when an image changes its user, its
entry point or the path of its configuration.

## For every image

- Many images have an entry point or a default command that does not fit. Set
  `Entrypoint` and `Exec` in the unit, so that the unit alone decides what runs.
- With `User=0` and `Network=host`, the declared address and port are the real socket,
  and ports below 1024 can bind.
- podman reports "started" as soon as the container runs (`Type=notify` with
  `--sdnotify=conmon`). So an active unit never proves that the program answers. Ask
  each declared address, and accept any answer with a correct form, also a 404.
- A changed configuration file does not restart the container. Put a digest of the
  content into the unit, or restart it yourself.
- The volume option `:Z` gives the folder a private SELinux label. A file that is moved
  in later does not get it ([nginx](nginx-image.md)).

## `podman pull` exits 125 with `unknown flag: --signature-policy`

`--signature-policy` is a hidden flag of the subcommand `pull`, not a global one.
`podman pull --signature-policy P ...` works. A fake `podman` in a test that finds a
flag anywhere in the arguments hides this fault: compare the position too.

## A confined program reads nothing from a unit and still exits 0

systemd gives the text of `StandardInputText=` as a file in memory with the label
`tmpfs_t`. SELinux can keep a confined program from reading it. Then `nft -f -` loaded
nothing and exited 0. Give such a program a file from a folder with a label that it can
read, and look at the result afterwards. An exit status alone proves nothing.
