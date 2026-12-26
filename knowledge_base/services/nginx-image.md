# The image `ubi9/nginx-124` prints its usage, or answers 404 for a file that exists

- **Rules:** NGINX-3, NGINX-5, NGINX-6, NGINX-7, SERVICES-41, SERVICES-79, SERVICES-80
- **Source:** seen with podman 5.8 and Quadlet. The 404 was seen with a real hardware
  controller.
- **Code on main-v3:** `nginx.conf.j2` and `nginx.container.j2` in the role
  `infra_managed_service`

## Start

- The image is a builder image: its default command prints usage. To serve, it needs
  `Entrypoint=/usr/sbin/nginx` and `Exec=-g "daemon off;"`.
- It declares `USER 1001`, which cannot bind a port below 1024. Run it with `User=0`.
  The workers still give up their rights through the configuration.
- `user default;` fails with `getgrnam("default") failed`: the user `default` (1001) has
  the group `root` and no group of its own name. Write `user default root;`. `/run`,
  `/var/lib/nginx` and `/var/log/nginx` are writable for group 0 only.

## 404 or 403 for a file that exists

- **SELinux.** A file that was moved into the served folder keeps its old label, for
  example `var_lib_t`. nginx in a container reads only `container_file_t`. The hardware
  controller then says only `ConnectionFailed`. Copy the label:
  `chcon --reference=<served folder> <file>`. **Never run `restorecon` there:** it sets
  the default label of the path, and then no file is readable.
- **Mode.** The workers read as uid 1001 with the group `root`. A file with
  `0600 root:root` is not readable. Use `0640 root:root`, and `0711` for a folder. Uid
  1001 as the owner would give the file to an account of the host with this number.
- Set mode and label before the move into place, whatever the umask is.
- An argument of `chcon` or `mv` is visible in `/proc` for every account. A random path
  in it is no secret any more. Work inside the folder with relative names.

## Hardware controllers and installers as clients

- A controller reads an image in small ranges. nginx supports ranges by itself. Ask for
  one byte (`Range: bytes=0-0`) and accept 200 and 206, so that a test never loads an
  image into memory.
- Such a test from the host itself proves nothing about a firewall between the server
  and the network of the hardware controllers.
- Weaker ciphers (`SECLEVEL=0`) never helped a controller. The cause was the label.
- To compare a certificate, use the SHA-256 of its DER form.
