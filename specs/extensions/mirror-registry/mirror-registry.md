# Mirror registry

- **Extension:** `mirror-registry` (rules `MIRROR-REGISTRY-n`, codes
  `mirror-registry.*`)
- **Implements:** `Registry`, with the feature `fill`
- **Owns:** Running the mirror registry for Red Hat OpenShift on one Machine:
  its account, its installer, its two users, and what a fill needs
- **Related:** the extension `host-services`, `infra/services.md`

## Model

A `Registry` with `extension: mirror-registry` is the **mirror registry for Red
Hat OpenShift**: a small Quay that Red Hat's own installer, the program
`mirror-registry`, sets up on one Machine. It has a web console, keeps its
images on the disk of that Machine and is not highly available. Lose the
Machine, and the next fill brings the images back.

One such Registry holds the images of Red Hat and of IBM side by side, each
under the path that it has at its vendor:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: image-mirror

spec:
  extension: mirror-registry
  machineRef: services-01
  bindAddress: 0.0.0.0
  port: 8443

  endpoints:
    - name: lab
      addressRef: lab

  tls:
    secretRef: mirror-server

  credentialsRef: mirror-writer
  pullCredentialsRef: mirror-reader
```

A cluster names it as a mirror of the vendor's registry (SERVICES-62), and then
its images are copied before the cluster needs them (SERVICES-50).

### What the vendors support

| Images | Support |
| --- | --- |
| Those that install a disconnected OpenShift: releases and Red Hat's operators | Red Hat, with each OpenShift subscription. It advises against one registry for several clusters. |
| Images of IBM, and all others | Nobody promises it. Red Hat limits its support to the row above. IBM describes the copy into a private registry and names no product that it supports. |

Red Hat's documents name the options of the installer. They do not say whether
a changed `config.yaml` (MIRROR-REGISTRY-4) stays supported.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Set up the registry | `mirror-registry install`, over SSH from the account to itself | [Creating a mirror registry](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/installing-mirroring-creating-registry), [source](https://github.com/quay/mirror-registry) |
| Let it run while nobody is logged in | `useradd`, `loginctl enable-linger` | [loginctl](https://www.freedesktop.org/software/systemd/man/latest/loginctl.html) |
| Give the containers their control groups | `setsebool -P container_manage_cgroup on`. On RHEL the installer sets it too. | [source](https://github.com/quay/mirror-registry) |
| Close it for guests and new users | Six values of `config.yaml` (MIRROR-REGISTRY-4) | [Configuration fields](https://docs.projectquay.io/config_quay.html) |
| Create the writer | `POST /api/v1/user/initialize`, once, on the empty database | [Quay API](https://docs.projectquay.io/api_quay.html) |
| Create the reader | `POST /api/v1/superuser/users/`, then `PUT /api/v1/superuser/users/<name>` with its password | [Quay API](https://docs.projectquay.io/api_quay.html) |
| Change the certificate, the address, the port or the version | `mirror-registry upgrade` | [Creating a mirror registry](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/installing-mirroring-creating-registry) |
| Remove it | `loginctl disable-linger`, `loginctl terminate-user`, `userdel --remove` (MIRROR-REGISTRY-12) | [Creating a mirror registry](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/installing-mirroring-creating-registry), [source](https://github.com/quay/mirror-registry) |

## Rules

### Place and address

- **MIRROR-REGISTRY-1** The Registry MUST run under an account of its own on
  the Machine, without a password and without a way to become root. Bootwright
  makes the account and lets its services run without a login. All that the
  installer makes is in that account: units, containers, images, data and the
  installer itself. The name is `bw-registry-` and eight digits of a digest of
  the context and the object. The firewall service is
  `bootwright-registry-` and the same digits.
- **MIRROR-REGISTRY-2** The Registry MUST declare `bindAddress: 0.0.0.0`.
  `validate` MUST refuse with `input.invalid` another or a missing one, more
  than one endpoint, an endpoint address of IPv6, and a port below 1024. The
  installer knows one server name, takes no IPv6 address and opens the port on
  every address of the Machine. The firewall decides who reaches it
  (SERVICES-10).

### First start

- **MIRROR-REGISTRY-3** The first `act` MUST follow this order. No declared
  password stands on a command line (SECRETS-3).

  | Order | Step |
  | --- | --- |
  | 1 | Prove that no account of that name exists. Make the marked service directory, which holds the name, then the account, and record its number in the directory. Unpack the installer in the home of the account. |
  | 2 | On RHEL, turn the SELinux boolean `container_manage_cgroup` on, as root. The plan names this change of the Machine. |
  | 3 | Give the account a new key pair that opens only itself, and run `mirror-registry install` with the declared address, port and certificate, and with a random password for a user that row 4 throws away. |
  | 4 | Stop Quay, delete both of its volumes, which hold no image yet, write the values of MIRROR-REGISTRY-4 and start it. |
  | 5 | Create the writer, then the reader, each with its declared password, over verified TLS. |
  | 6 | Write the final values, restart Quay, and prove that both users log in. |
  | 7 | Delete the key pair and its entry in `authorized_keys`. Then open the firewall. |

- **MIRROR-REGISTRY-4** The implementation MUST set these values in the
  `config.yaml` that the installer wrote, and leave all others. As installed,
  everyone can pull, and everyone can sign up, also as the superuser `admin`.

  | Field | Value | Why |
  | --- | --- | --- |
  | `FEATURE_ANONYMOUS_ACCESS` | `false` | Nobody pulls without a login (SERVICES-33). |
  | `FEATURE_USER_CREATION` | `false` | There are two users, and nobody adds one by signing up. |
  | `GLOBAL_READONLY_SUPER_USERS` | the reader | The pull login reads every image, also of a later fill. |
  | `FEATURE_RESTRICTED_USERS`, `RESTRICTED_USERS_WHITELIST` | `true`, the writer | The reader makes no organization and pushes nothing below its own name. |
  | `SUPER_USERS` | the writer until the first start is complete, then empty | The API needs one to create the reader. Later nothing does. |
  | `FEATURE_USER_INITIALIZE` | `true` until the first start is complete, then `false` | Only then the first user can be made. |

- **MIRROR-REGISTRY-5** A password of the writer or the reader with fewer than
  8 characters, or with white space, MUST be refused with `secrets.value-unfit`
  before any effect, because Quay refuses it. The two logins MUST have
  different user names.
- **MIRROR-REGISTRY-6** The first start is complete when row 6 of
  MIRROR-REGISTRY-3 has passed. The implementation then records that and the
  version in the service directory. When a first start was cut before, the next
  `act` MUST delete the account as MIRROR-REGISTRY-12 does and start again from
  row 1: no image is there yet.
- **MIRROR-REGISTRY-7** After a complete first start Bootwright MUST NOT run
  `mirror-registry install` again and MUST NOT delete a volume. The installer
  does not ask: a second run writes a new `config.yaml` over the old one.

### Changes and fills

- **MIRROR-REGISTRY-8** A changed certificate, address, port or `config.version`
  MUST go through `mirror-registry upgrade`, with a key pair as in row 3 of
  MIRROR-REGISTRY-3 only for that time. The upgrade keeps `config.yaml`, so
  Bootwright first writes a changed `SERVER_HOSTNAME` there, and afterwards
  reads the values of MIRROR-REGISTRY-4 back. Nobody can pull until Quay answers
  again, and the plan says so.
- **MIRROR-REGISTRY-9** Before an upgrade starts, the implementation MUST leave
  a start mark in the service directory with the version that the upgrade
  brings, also when only the certificate, the address or the port is new. After
  a complete first start, a `config.version` that is older than the recorded
  version or than that of the mark MUST block the object with
  `mirror-registry.version-older` before any effect, and before APPLY-7 decides.
  A cut upgrade may have changed the database, and the installer has no way
  back.
- **MIRROR-REGISTRY-13** An upgrade is complete when both users log in. Then the
  implementation records its version, removes the start mark and does row 7 of
  MIRROR-REGISTRY-3, in this order. While the mark, the key pair or its entry in
  `authorized_keys` exists, `observe` MUST answer `partial`. With the mark, the
  next `act` runs the upgrade again. Without it, only row 7 is left to do.
- **MIRROR-REGISTRY-10** A fill MUST change nothing in the service, so
  consumers can pull while it runs. Only the writer can push. This Quay has no
  switch that closes it for writing alone. So outside of a fill the login of
  the writer would still work, and Bootwright MUST NOT use it then or lend it
  to anything but a fill (SERVICES-65).
- **MIRROR-REGISTRY-11** After the first start, `act` MUST only prove both
  logins, never change a user. When Quay refuses the declared user or password,
  the object is blocked with `mirror-registry.login-refused`. Quay offers no
  documented way to change a password without a token or a browser.
- **MIRROR-REGISTRY-12** A removal MUST follow this order: the firewall service,
  the running services of the account, the account with its home directory, and
  the service directory last, because it proves the others. It can start again
  at each of them. Installed packages and the SELinux boolean stay.

  Bootwright does not run `mirror-registry uninstall`. That needs a key that
  opens the account, and stops units that a cut start or removal may not have.
  All that it would remove is in the account.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Service directory | The owner mark in it. It holds the name and the number of the account, the version and the start mark of an upgrade. Only root can write there. | Positive answer that the directory does not exist. |
| Account | The service directory names it, with the same number. Without a number there, a first start was cut right after it made the account. | Positive answer that no account of that name exists. |
| Units, containers, images and data | They belong to the account | They are absent with it. |
| Firewall service | The owner mark in its description | Positive answer that no firewall service of that name exists. |

A Quay that somebody set up with the same installer under another account is
not touched. It counts only when it holds the port (SERVICES-8).

## What a test must show first

This extension is new. Its rules follow the documents and the source code of
Quay and of the installer, and none of them has run yet. Before anybody plans
with it, one Machine with SELinux must show that:

- the installer works in an account that cannot become root. **On RHEL this is
  the first thing that can fail:** the installer sets the SELinux boolean itself
  and never becomes root for it, and row 2 of MIRROR-REGISTRY-3 may not be
  enough to let that task pass. If it fails, DEC-218 is open again, and the way
  out is the installer as root;
- the reader can be made while `FEATURE_USER_CREATION` is `false`, and pulls as
  a restricted user;
- an upgrade keeps the values of MIRROR-REGISTRY-4;
- `skopeo copy` and `oc-mirror` fill it with images of both vendors.

## Without Bootwright

The account owns everything, and the installer lies in its home directory. Open
a shell of that account with `machinectl shell <account>@`.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| Quay and Redis, in one pod | As the account: `systemctl --user start` and `stop` of `quay-pod`, `quay-redis` and `quay-app` | `mirror-registry upgrade` with `--sslCert` and `--sslKey` | `mirror-registry upgrade` of the new version | A copy of the home directory made while the units are stopped, or the images copied again |
| The two users | With Quay | A new password in the web console of Quay | With Quay | With the home directory |

New images: `oc-mirror --v2` or `skopeo copy` as the writer, at any time.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `mirror-registry.login-refused` | blocked | MIRROR-REGISTRY-11 | Set the password of the named user in the web console of Quay, or store the old password again. Another user name needs a new Registry. |
| `mirror-registry.version-older` | blocked | MIRROR-REGISTRY-9 | Declare the version that the message names or a newer one. After a cut upgrade, do it soon: until `apply` has finished it, a key still opens the account of the registry. To go back, remove the Registry, apply it again and let it fill. |

## Kinds

- `Registry`: `Registry/implementation.yaml`
