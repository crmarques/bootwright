# Ceph clusters

- **Area:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Owns:** How a Ceph cluster is declared, built with cephadm, read and removed
- **Related:** [its objects](resources.md), `specs/lifecycle/safety.md`,
  `specs/infra/disks.md`, `knowledge_base/ceph/`

## Model

**cephadm** makes the first monitor and manager. This manager starts all other daemons
over SSH, as containers.

| Word | Meaning |
| --- | --- |
| FSID | The id of one Ceph cluster |
| Member | A Machine in `nodes`. Its `labels` are labels of cephadm. |
| Administration host | A member with the label `_admin`. The first that answers runs `cephadm shell`. |
| Service | One document in `config.services`, with the fields of cephadm |
| Short name | The host name up to the first dot |
| Data site, arbiter | In a stretch cluster: one of the two sites with data; the member at the third |

### The build

| # | Step | Ends when | Limit |
| --- | --- | --- | --- |
| 1 | Check every member | CEPH-28 holds. | 5 min |
| 2 | Save the FSID | The core has it (CEPH-25). | |
| 3 | Prepare all members at once: packages, account, firewall, images, a test container | Each part is read back. | 60 min |
| 4 | Bootstrap on `config.bootstrapMachineRef` | `ceph fsid` is ours, `ceph orch status` says `available`. | 30 min |
| 5 | Owner mark, dashboard password, then the settings: images, public networks, `mgr/cephadm/host_check_interval` 60 | `ceph config dump` shows them. | 5 min |
| 6 | Hosts, `mon` and `mgr` | All hosts online, all monitors in the quorum, one manager active. | 10 min |
| 7 | The `osd` services | CEPH-189 holds. | 15 min, or 1 min for each OSD; longer while their number grows |
| 8 | Stretch mode, where declared | CEPH-190 holds, all placement groups are `active+clean`. | 10 min |
| 9 | Monitoring logins, the other services (a [gateway](resources.md) starts its own), `mgmt-gateway` and its ingress last | Each has all its daemons. | 15 min |
| 10 | Sign-on, where declared | CEPH-51 holds. | 10 min |
| 11 | The whole check | CEPH-40 holds. | 30 min |

### The removal

1. Reach every member, else change nothing (`safety.unknown`).
2. Try `ceph mgr module disable cephadm`, and stop all managers (CEPH-66).
3. On each member, stop `ceph-<fsid>.target`, clear the disks (CEPH-195), run
   `cephadm rm-cluster --force --fsid <fsid>` and take back the rest (CEPH-197).
4. Prove each one clean (CEPH-196).

## Rules

### What `validate` refuses

Its code is `ceph.invalid`. What only the value of a Secret or the image shows, `create`
refuses.

- **CEPH-1** A cluster MUST have at least three members and three monitors.
- **CEPH-9** `services` MUST hold one `mon`, one `mgr`, at least one `osd` and at most
  one `rgw` service.
- **CEPH-166** `ssh`, `adminRef` and `registry` MUST be declared. A login of the
  registry is a `usernamePassword`. `ssh.user` defaults to `ceph-admin` and is never
  `cephadm`, that of the package. The password of `adminRef` has at least 8 characters.
- **CEPH-2** A `provided` member MUST NOT run an OSD.
- **CEPH-4** The bootstrap Machine MUST be a member that Bootwright installed, with the
  label `_admin`, a monitor and a manager.
- **CEPH-175** Two members MUST NOT share a short name.
- **CEPH-5** Each member MUST have an address in a Network of `networks.publicRefs`, a
  `provided` one as a contact: its address in cephadm.
- **CEPH-6** With `networks.privateRefs`, each member with an OSD MUST have an address
  in one of them.
- **NETWORKS-28** A private Network MUST NOT overlap a public one.
- **CEPH-16** A virtual IP MUST lie in a public Network and belong to nothing else. Only
  a `mgmt-gateway` and its `keepalive_only` ingress share one. Two ingress services
  differ in `first_virtual_router_id`.
- **CEPH-10** A placement MUST select at least one member. `hosts` holds full DNS names.
- **CEPH-12** An OSD disk MUST be a data disk that the Machine in the placement
  declares: `/dev/disk/by-id/wwn-<wwn>` for a `wwn` with `0x`, else
  `/dev/disk/by-id/nvme-<wwn>`. No disk stands in two services.
- **CEPH-206** An `osd` service MUST NOT have `tpm2: true`: only the TPM has the key,
  and a new kernel locks it. `read` names a real one in a note.
- **CEPH-183** Two services MUST NOT use one port on a member. The dashboard has 8443 on
  each member with a manager.
- **CEPH-83** `auxiliaryImages` MUST name exactly the images that the services need,
  each with a digest or a tag, never `latest`.

  | Service | Images |
  | --- | --- |
  | `prometheus`, `grafana`, `alertmanager`, `node-exporter` | The one with this name (`node_exporter`) |
  | `ingress` | `keepalived`; without `keepalive_only` also `haproxy` |
  | `mgmt-gateway` | `nginx`; with a sign-on also `oauth2_proxy` |

- **CEPH-17** `prometheus` and `alertmanager` MUST have `monitoringRef`, `grafana`
  `grafanaRef`.
- **CEPH-18** `dashboard.oidc` MUST come with a `mgmt-gateway`, and
  `firewall.enabled: true` in the `MachineOS` of each member with a manager.
- **CEPH-7** With `security.fips.enabled`, each `MachineOS` MUST turn FIPS on, and the
  key of `ssh` is no `ed25519` one.
- **CEPH-208** With FIPS and a `mgmt-gateway` or an ingress with `ssl`, `md5_hash` of
  the manager MUST work in the image before the bootstrap, else cephadm fails.
- **CEPH-199** The proxy of a member MUST NOT ask for a login: podman would keep it.

In a stretch cluster also:

- **CEPH-20** Each data site MUST have at least two monitors and two members with OSDs.
  All members but the arbiter are at a data site.
- **CEPH-21** The arbiter MUST be at a third site and run only a monitor.
- **CEPH-88** `mgr`, `mds`, `rgw` and `ingress` MUST be placed at both data sites, with
  a `count` that gives each a daemon.
- **CEPH-90** The OSD disks of both sites MUST have the same sum of `sizeBytes`.

### Hosts

- **CEPH-28** `create` MUST check all members before it changes one. It names every
  failure (`ceph.host`).

  | Check | Passes when |
  | --- | --- |
  | Name | The host name is the full DNS name of the Machine. Each member's name leads to its public address. |
  | Time | `timedatectl` says `NTPSynchronized=yes`. |
  | FIPS | `/proc/sys/crypto/fips_enabled` is `1`, where declared. |
  | Room | The ports of its services are free. No package has a Ceph daemon. |
  | No other Ceph | No daemon or folder of another FSID, and no `ceph.conf`, `ceph.client.*` or login in `/etc/ceph` (`safety.foreign`) |
  | Disks | CEPH-37 and CEPH-39 |

- **CEPH-25** `create` MUST choose the FSID and save it as `clusterID` before its first
  effect. A later try uses it again.
- **CEPH-29** `create` MUST install `cephadm` in exactly the declared version, `podman`,
  `lvm2`, and `cryptsetup` for encrypted OSDs. The repository file has `gpgcheck=1` and
  `gpgkey`. No version gets lower.
- **CEPH-41** An image is `<registry>/<repositoryPrefix>/<name>`. Before the bootstrap,
  each member MUST have pulled every image that it can run. One name with different
  content on two members ends `create` (`ceph.registry`).
- **CEPH-42** The `trustBundleRef` of the Registry MUST count on a member only for that
  registry, the one of `packageRepository` only for `dnf`.
- **CEPH-168** `create` MUST log in with `podman login --password-stdin` into
  `/etc/ceph/podman-auth.json` on every member, never with `registry-login` or
  `--registry-*`.
- **CEPH-45** The pulls of a member MUST use the proxy of its Machine (NETWORKS-42),
  from a file for podman with `http_proxy = false`: no daemon inherits it.
- **CEPH-207** Before `cephadm` changes a member, `/var/log/ceph` (0750) and its
  `cephadm.log` (0600) MUST be for `root` only, and no link or pipe. `remove` deletes
  empty ones. A short container logs nothing: its output comes back to the caller.
- **CEPH-178** Before the bootstrap, each member MUST run a container of the image. If
  only the cgroup manager `cgroupfs` works, `create` sets it.
- **CEPH-179** The account of `ssh` MUST get its public key and `sudo` without a
  password on every member, proved by a login from the bootstrap host. An existing
  account stays.
- **CEPH-91** With FIPS, the SSH configuration of the manager MUST name its `Ciphers`,
  `MACs` and `KexAlgorithms`, only AES, SHA-2 and NIST curves or groups.
- **CEPH-180** Where firewalld runs, `create` MUST open what cephadm does not: `vrrp`
  for an ingress, 29443/tcp for a `mgmt-gateway`.
- **CEPH-205** `create` MUST write into `/etc/sysctl.d` what cephadm leaves out when the
  running kernel has it: `net.ipv4.ip_nonlocal_bind` for an ingress, `fs.aio-max-nr` for
  OSDs.

### Bootstrap and services

- **CEPH-30** `create` MUST bootstrap with these options. Only `ibm-ceph` adds some:

  ```text
  cephadm --image <image> bootstrap --fsid <fsid> --mon-ip <public address>
    --allow-fqdn-hostname [--cluster-network <CIDR>,...]
    --ssh-user <user> --ssh-private-key <file> --ssh-public-key <file>
    --config <file> --initial-dashboard-user <user> --dashboard-password-noupdate
    --skip-pull --skip-monitoring-stack --no-cleanup-on-failure
  ```

- **CEPH-182** The file of `--config` MUST hold only the public Networks of the
  bootstrap Machine: cephadm refuses others.
- **CEPH-32** Right after the bootstrap, `create` MUST write the owner mark into
  `owner/StorageCluster/<name>` of `ceph config-key`. A member without its mark file is
  ours with the FSID of the record, unless this entry shows another mark. A `ceph.conf`
  with another FSID is of others.
- **CEPH-204** Each command MUST name the FSID: else `cephadm` takes the one it finds.
- **CEPH-33** Step 6 MUST be one `ceph orch apply`. A host has its full name, public
  address, declared labels and no `location`: it misplaces OSDs.
- **CEPH-185** After each `ceph orch apply`, `create` MUST read hosts and services back:
  a refused document can end with 0 (`ceph.command`).
- **CEPH-37** Right before step 7 and any clearing, `create` MUST prove on the member the
  machine, by its SSH host key and MAC addresses, and the serial number, WWN and size of
  each OSD disk (SAFETY-6, DISKS-15).
- **CEPH-39** `create` MUST refuse a disk that is not blank (DISKS-5,
  `safety.disk-not-empty`). With `onInstall: overwrite` it runs
  `ceph-volume lvm zap --destroy` and reads it as blank. Neither it nor `remove` clears
  one that the system uses or that shares its volume group. The runbook clears one only
  while no host has the cluster.
- **CEPH-188** Before step 7 and any clearing, `create` MUST save the OSD disks as
  `disks`: Machine, serial number, WWN, size (SAFETY-84).
- **CEPH-189** Each declared disk MUST have exactly one OSD, up and in, on its member,
  encrypted where declared.
- **CEPH-47** The logins of Prometheus and Alertmanager MUST be set before the
  `mgmt-gateway` starts. `create` never runs `get-credentials`: it writes a default
  login.
- **CEPH-191** The first document of the `mgmt-gateway` MUST have the certificate of
  `dashboard.certificateRef`, as separate `ssl_cert` and `ssl_key`: cephadm keeps it.

### Stretch mode

- **CEPH-23** `create` MUST run `ceph mon enable_stretch_mode` only after it read all of
  this back:

  1. The bucket with the short name of each data member is below the `datacenter` bucket
     of its site. The arbiter has none.
  2. Both sites have the same weight, above zero.
  3. Each monitor has a location, also the arbiter.
  4. `stretch_rule` puts two copies on two hosts of each site.
  5. The election strategy is `connectivity`.

- **CEPH-190** Then every pool MUST be on `stretch_rule` with size 4 and minimum 2, also
  `.mgr`.

### Sign-on

- **CEPH-50** With `dashboard.oidc`, `create` MUST run an `oauth2-proxy` on the members
  of the `mgmt-gateway` and set `enable_auth` there.
- **CEPH-170** The gateway MUST use the template `external_server.conf` of the Ceph
  image with changes behind the `oauth2-proxy`: the dashboard gets an empty
  `Cookie` header, its path `/api/auth/check` only the token of the `oauth2-proxy`, and
  Grafana always the role `Viewer`. A template without these places ends the call
  (`ceph.sign-on`). `$host` becomes `$http_host`, else a sign-in ends at port 443.
- **CEPH-173** On each member with a manager, firewalld MUST refuse 8443/tcp from all
  but the members and the virtual IP of the gateway.
- **CEPH-51** `create` MUST run `ceph dashboard sso enable oauth2` only after it read
  CEPH-170 in each running gateway and CEPH-173 on each member. Then a request without a
  login must lead to the provider.

### Reading and secrets

- **CEPH-40** The cluster MUST be `present` only when all members are online, all
  monitors in the quorum, CEPH-189 holds, each service runs as many daemons as it
  wants, stretch mode and sign-on are on where declared, and the health is `HEALTH_OK`.
  `create` waits for it and names what is missing or could not start
  (`ceph.not-ready`). `read` takes the members and services that Ceph has now: other
  declared ones are a difference (CALLS-4).
- **CEPH-192** Else `read` MUST answer by the first row that fits:

  | Found | Answer |
  | --- | --- |
  | A member does not answer. | `unknown` |
  | A member has things of others, or CEPH-32 shows another mark. | `foreign` |
  | Every member is clean (CEPH-196). | `absent` |
  | Anything else | `partial` |

  With an FSID in the record, `read` and `remove` pass by a member that only has things
  of others. `remove` names it in a note (`safety.foreign`).

- **CEPH-193** `declared` MUST leave out secrets, what Ceph fills in and what Bootwright
  adds. An `rgw` or ingress that waits for its gateway counts as declared.
- **CEPH-198** A secret MUST reach a member on standard input, or in a file below `/run`
  that goes with the program. The output of a command that can show one never enters a
  log or a message: `bootstrap`, `ac-user-set-password`, `orch ls`, `config dump` and
  `show`, `radosgw-admin user` and `zone`, `pvs` with tags, `ceph-volume`,
  `health detail`.

### Removal

- **CEPH-66** `remove` MUST first stop and disable each unit `ceph-<fsid>@mgr.*` and its
  container on all members, and prove that none runs: a living one puts its files back.
  A host of the cluster that no object describes ends `remove` before any change. So
  does a cluster with OSDs that refuses to name them. When it gives no answer, a note
  says so.
- **CEPH-195** `remove` MUST clear only a disk that `disks` or an `osd` service names,
  after CEPH-37, and that holds a volume of the cluster: one with the tag
  `ceph.cluster_fsid=<fsid>`, or, on one of `disks`, what a cut `ceph-volume` leaves:
  `ceph-*/osd-*` with the tag `null` or none, or an unused label of LVM. Another volume
  beside it ends `remove` before any change (`safety.foreign`). Each other one of
  `disks` that is missing or not blank stays, with a note (`destroy.not-cleared`). A
  member without our mark or FSID is not asked.
- **CEPH-196** A member MUST count as clean only when two looks find no unit, container,
  volume or folder of the FSID and nothing of CEPH-197, and each cleared disk was blank
  then (`ceph.not-clean`).
- **CEPH-197** `remove` MUST take back the files, firewall entries, key line and `sudo`
  right that `create` put on a member, also when no bootstrap ran. The mark in its
  comment makes a key line ours, also an old one. Packages, images and account stay.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `ceph.invalid` | "What `validate` refuses", here and in [objects](resources.md) | Correct the named field. |
| `ceph.host` | CEPH-28, or a member could not be prepared | Correct the hosts, repeat `apply`. |
| `ceph.registry` | CEPH-41, or a login or pull failed | Try `podman pull` on the host: login, name, proxy. |
| `ceph.bootstrap` | Step 4 failed | Read `/var/log/ceph/cephadm.log` on that host, fix the cause, repeat `apply`. |
| `ceph.command` | Ceph refused a command or a document | Read its answer, correct the input. |
| `ceph.not-ready` | A wait ended, or cephadm failed | See `ceph health detail`, `ceph orch ps`. `apply` takes a repaired cluster as done, or builds a new one. |
| `ceph.sign-on` | CEPH-170, or CEPH-51 found no way to the provider | Check the provider. With an unknown template: another image, or no `dashboard.oidc`. |
| `ceph.not-clean` | CEPH-66, CEPH-196 | Remove the named rest if it is of this cluster, repeat. |

## Kinds

- `StorageCluster`
