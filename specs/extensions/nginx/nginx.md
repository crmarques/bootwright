# nginx

- **Area:** `nginx` (rules `NGINX-n`, codes `nginx.*`)
- **Owns:** How the extension `nginx` runs an `ArtifactServer` on the controller: its
  container, its configuration, its access log, its firewall opening
- **Related:** `specs/infra/services.md`, `specs/core/calls.md`
- **Background:** `knowledge_base/services/nginx-image.md`,
  `knowledge_base/services/containers-under-quadlet.md`

## Model

The server is one nginx container. Podman runs it as an ordinary `systemd` service, from
a small file that `systemd` turns into a unit (a Quadlet). It keeps running without
Bootwright, and starts again with the host.

| Part | Name or place | Its owner mark |
| --- | --- | --- |
| Unit file | `/etc/containers/systemd/bootwright-<context>-<name>.container` | A comment in the file |
| Service and container | `bootwright-<context>-<name>` | A label of the container |
| Configuration, certificate | `/var/lib/bootwright/services/<context>/<name>/conf/` | That of the unit file |
| Access log | `/var/lib/bootwright/services/<context>/<name>/log/access.log` | That of the unit file |
| Firewall service | `bootwright-<context>-<name>` in firewalld | Its description |
| Served files | `/var/lib/bootwright/services/<context>/<name>/served/` | They belong to the core |

The unit file, with the example `platform` as context:

```ini
# bootwright.io/owner: <owner mark>
# bootwright.io/image: <declared image> <image with digest>
[Unit]
Description=File server for installs
Wants=network-online.target
After=network-online.target

[Container]
Image=registry.example.test/ubi9/nginx-124@sha256:<digest>
ContainerName=bootwright-platform-artifact-server
Label=bootwright.io/owner=<owner mark>
Label=bootwright.io/content=<digest of what the container starts with>
Network=host
User=0
Entrypoint=/usr/sbin/nginx
Exec=-g "daemon off;"
Pull=missing
Volume=<folder>/conf:/etc/bootwright-nginx:ro,Z
...

[Service]
Restart=always
TimeoutStartSec=180

[Install]
WantedBy=multi-user.target
```

## Rules

### Container

- **NGINX-1** `config.image` MUST be a full image name with registry, and a tag or a
  digest. `validate` refuses any other name, and the tag `latest` without a digest (`input.invalid`).
- **NGINX-2** `create` MUST pull the image with `podman pull` over verified TLS and
  through the proxy of the controller. It turns a tag into its digest once. The unit
  names only the digest, so a restart never runs another image.
- **NGINX-3** The container MUST use the network of the host, start nginx itself as its
  only command, and see the configuration and the served files read-only.
- **NGINX-4** `create` MUST bring any half made state to the declared one: it writes
  each part that differs, and restarts the service only when one did. So the
  implementation is `repeatable`.
- **NGINX-5** `create` MUST ask the port until nginx answers, for at most 2 minutes. An
  active unit proves nothing. `read` asks `/ready` through each endpoint in the same
  way. When no answer comes, `create` fails with the last lines of the log of the unit
  (`nginx.start`).

### Configuration

- **NGINX-6** nginx MUST run with this configuration. Only what stands in `<...>`
  changes. The line with `[::]` is left out when every endpoint is an IPv4 address: on
  a kernel without IPv6, nginx would not start with it.

  ```nginx
  user default root;                      # the files are readable for the group `root`
  worker_processes auto;
  error_log /dev/stderr warn;
  pid /run/nginx.pid;
  events { worker_connections 1024; }

  http {
      default_type application/octet-stream;
      server_tokens off;
      sendfile on;

      map $connection_requests $early { default 0; ~^[1-9]$ 1; }

      log_format bootwright escape=json
          '{"time":"$time_iso8601","client":"$remote_addr","method":"$request_method",'
          '"path":"$uri","query":"$args","range":"$http_range","status":"$status",'
          '"bytes":"$body_bytes_sent"}';
      access_log /var/log/nginx/access.log bootwright;

      server {
          listen <port> ssl;
          listen [::]:<port> ssl;
          ssl_certificate /etc/bootwright-nginx/tls.crt;       # with its whole chain
          ssl_certificate_key /etc/bootwright-nginx/tls.key;
          ssl_protocols TLSv1.2 TLSv1.3;
          root /srv/bootwright;                                # the folder `served/`
          autoindex off;

          location = /ready { access_log off; return 200; }
          location ~ ^/[0-9a-f]+/report/[a-z]+$ {
              limit_except GET { deny all; }
              return 204;
          }
          location / {
              access_log /var/log/nginx/access.log bootwright if=$early;
              limit_except GET { deny all; }
              try_files $uri =404;
          }
      }
  }
  ```

- **NGINX-7** The private key MUST be a file of `root` with mode `0600`. A served file
  has mode `0640`, a served folder `0711`, and the folder of the log `0700`.

### Access log

- **NGINX-8** The access log MUST have the format of SERVICES-81 on the level `http`. So
  also a request that nginx refuses early, such as one that is too long, gets this form.
- **NGINX-9** For files, nginx MUST log only the first nine requests of a connection
  (`$connection_requests`). A hardware controller reads a medium in hundreds of
  thousands of small pieces. For reports it logs each request (SERVICES-82).

### Firewall and removal

- **NGINX-10** While firewalld runs, `create` MUST make one firewalld service with the
  declared port, and add it to the zone of each interface that holds an endpoint
  address, permanently. Until the next start of firewalld it opens the port itself in
  the same zones. It never reloads firewalld, because that drops rules of others
  (SERVICES-10).
- **NGINX-11** `read` MUST answer `foreign` when a part of the table above exists
  without the owner mark of this context, `absent` when no part exists, `partial` when a
  part is missing or stopped, and `present` after SERVICES-14, with the real port and
  image in `declared`.
- **NGINX-12** `remove` MUST take the firewalld service out of every zone, also while
  firewalld does not run, then stop the unit, and remove the container, `conf/`, `log/`
  and, last, the unit file. The image stays.

### The runbook

- **NGINX-13** The page of an `ArtifactServer` MUST make the same unit file,
  configuration and firewalld service as `create`, with variables for their values.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `nginx.image` | NGINX-2: the image could not be pulled. | Check the name, the registry and the proxy of the controller. `podman pull <image>` shows the same error. |
| `nginx.start` | NGINX-5 | Read the named lines. `journalctl -u <unit>` shows more. |
