# lab-3-nodes-ceph journey

IBM Storage Ceph on three RHEL 9.8 guests, `rhel-01` to `rhel-03`, each with
one virtual SSD for its OSD, beside managed DNS, time, proxy and artifact
services on the controller. The cluster `ceph-lab` carries every service group
by default: block (RBD), file (CephFS), object (RGW behind a TLS ingress), NFS,
SMB and observability behind a management gateway. NVMe-oF is off. Each group
is a switch in [values.yaml](values.yaml). The journey builds the cluster,
proves each service from a client, interrupts the build, fails a daemon and a
host, repeats the work, removes the cluster and the guests and leaves the host
clean. Read [lab journeys](../journey.md) first: it holds the conventions, the
capacity table, the host preparation, the evidence step and the cleanup that
this page uses.

The case needs 13 host CPUs, 26 GiB of available memory and 220 GiB of free
disk. With every group on, 8 GiB guests are tight: leave the host about 4 GiB
beyond that figure.

## What the journey proves

| Switch | Proof |
| --- | --- |
| default | A cluster at `HEALTH_OK` with three monitors, two managers and every OSD up and in; a replay that writes nothing. |
| `ceph.services.block` | A pool on a placement policy, an RBD image and a scoped client that writes and reads one image. |
| `ceph.services.file` | A file system with a standby MDS, subvolumes and a scoped client that mounts only its own subvolume. |
| `ceph.services.object` | A gateway with a TLS ingress and an S3 user, bucket and object round trip. |
| `ceph.services.nfs` | The export with the declared access, an allowed client that mounts it and writes, reads and compares a file, and a denied client that cannot mount it. |
| `ceph.services.smb` | The share, and the user that puts, gets and deletes a file through each gateway host while a wrong password is refused. |
| `ceph.services.observability` | The management gateway, Prometheus targets and Loki. |
| `ceph.services.nvmeof` | The gateways, the subsystem and its host list, an initiator that connects, writes and reads a block and disconnects, and a host NQN that the subsystem refuses. |

## 1. Choose the switches and the release

```sh
BLOCK=true
FILE=true
OBJECT=true
NFS=true
SMB=true
OBSERVABILITY=true
NVMEOF=false
```

NVMe-oF needs AVX-512 on the host CPU; check `grep -c avx512f /proc/cpuinfo`
before you set it. `nfs` and `smb` render nothing without `file`.

A release is your choice. Bootwright never picks one: the release fields move
together, and the vendor's tools judge installability. The case carries one
release in `ceph.daemonImage`, `ceph.hostPackageVersion`,
`ceph.preflightPackageVersion`, `ceph.auxiliaryImages.*` and `ceph.callHome`.
Put another release in a private values file, outside the repository, and
pass it with `--values`. Confirm each repository and tag with authenticated
registry metadata before the run. Set `rhel.repositories.baseURL` and
`gpgKeyURL` to a BaseOS and AppStream mirror that the guests reach: the
platform packages come from it, never from a Satellite alone
([CEPH-93](../../specs/base/ceph.md)).

## 2. Prepare

Prepare the host as [lab journeys](../journey.md#prepare-the-host) says. The
guests install from the DVD:

```sh
bootwright catalog artifact add --name rhel-9.8-x86_64-dvd.iso --from-file "$HOME/lab-media/rhel-9.8-x86_64-dvd.iso"
```

The render declares the IBM licence acceptance (`vendor.license.accept: true`).
Accepting the licence terms is your act. Keep the entitlement as an owner-only
file `$HOME/lab-secrets/ceph-registry-credentials` with two keys, `username`
(`cp`) and `password` (the entitlement key). `secret set` reads a multipart
value as a YAML map. The addresses `host.address`, the mirror and the
upstreams must be ones this host can use. Keep `198.51.100.60` and
`198.51.100.62` unused; they are the object ingress and the management
gateway.

## 3. Render, validate and start the context

```sh
labs/render.sh lab-3-nodes-ceph --out-dir "$HOME/lab-renders/lab-3-nodes-ceph" --set "ceph.services.block=$BLOCK" --set "ceph.services.file=$FILE" --set "ceph.services.object=$OBJECT" --set "ceph.services.nfs=$NFS" --set "ceph.services.smb=$SMB" --set "ceph.services.observability=$OBSERVABILITY" --set "ceph.services.nvmeof=$NVMEOF"
bootwright validate --from-dir "$HOME/lab-renders/lab-3-nodes-ceph" --effective
bootwright context init --name lab-3-nodes-ceph --from-dir "$HOME/lab-renders/lab-3-nodes-ceph"
bootwright context use --name lab-3-nodes-ceph
bootwright secret set --name ceph-registry-credentials --from-file "$HOME/lab-secrets/ceph-registry-credentials"
bootwright secret generate
bootwright secret list
```

`secret generate` creates the CephX-independent values: the SSH key of the
cluster, the dashboard, monitoring and Grafana logins, the certificates of the
object ingress and the management gateway, the S3 key of the canary user and
the SMB user's password. Set every Secret before the first apply.

## 4. Build the guests

```sh
bootwright controller prepare --dry-run
bootwright controller prepare
bootwright controller check
bootwright preflight --observe
bootwright apply --dry-run
```

Read the preview. It lists one `data-loss` effect per OSD disk, with the
Machine and the serial. The plan must not report `providers.capacity-exceeded`.
Install the guests first, so that you can check their disks before cephadm
sees them:

```sh
bootwright apply --kind Machine --name rhel-01,rhel-02,rhel-03
bootwright get --kind Machine
bootwright machine exec --name rhel-01,rhel-02,rhel-03 -- lsblk -b -o NAME,TYPE,SIZE,SERIAL,ROTA,FSTYPE,MOUNTPOINTS
bootwright machine exec --name rhel-01,rhel-02,rhel-03 -- getent hosts cp.icr.io
```

Require each guest `done`, its root at `/dev/vda`, each OSD disk at `/dev/sdb`
onward with a serial, `ROTA=0` and no filesystem, and the IBM registry host
resolving on every guest. A forwarder that does not answer fails the last
check ([CEPH-105](../../specs/base/ceph.md)).

## 5. Build the cluster and interrupt it

Two drills use this first build. Read both before you start:

| Drill | Action | Result of the next `apply` |
| --- | --- | --- |
| Interrupted bootstrap | Ctrl-C while the bootstrap of `CephCluster/ceph-lab` runs | The build resumes under the recorded FSID; the cluster is never `foreign` ([CEPH-73](../../specs/base/ceph.md)). |
| Interrupted resources | Ctrl-C once while a pool, the file system or a subvolume is created | The step reads not `done`, then `done` after the repeat; nothing is created twice. |

```sh
bootwright get --kind CephCluster --name ceph-lab -o yaml
bootwright apply
```

Press Ctrl-C once in the named phase. After each interruption read the state
and repeat:

```sh
bootwright status
bootwright get --kind CephCluster --name ceph-lab -o yaml
bootwright apply
```

The recorded FSID in the two reads must match. A bootstrap that cannot be
resumed blocks the cluster with `safety.unknown-state` and names `destroy
--kind CephCluster --name ceph-lab`, a `data-loss` effect, as the way out
([CEPH-74](../../specs/base/ceph.md)). Keep the input, the Secrets and the media
unchanged through the drills. A missed interruption leaves its drill untested.

## 6. Verify from a client

```sh
bootwright status
bootwright diff --observe --exit-code
bootwright get --kind CephCluster --name ceph-lab --detailed
bootwright apply
```

The `get` output holds the access facts: the dashboard URL with its
fingerprint, each monitor, the management gateway and `adminCommand`, the
prefix of `cluster exec` that runs `ceph` as the administrator. Copy its two
paths into `CEPH_CONF` and `CEPH_KEYRING`. Never print or save the keyring.

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" -s
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" pg stat
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" versions
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --refresh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd tree
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" config get osd osd_memory_target
```

Require `HEALTH_OK` (or only a Call Home report error while IBM is
unreachable), three monitors in quorum, one active and one standby manager,
every OSD up and in (three times `guest.osdDisks`), all placement groups
`active+clean`, one release for every daemon and the declared
`osd_memory_target` of 2 GiB ([CEPH-S18](../../specs/base/ceph.md)).

### Block

```sh
bootwright get --kind CephPool --name rbd-data -o yaml
bootwright get --kind CephRBDImage --name rbd-disk
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd pool ls detail
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd crush rule dump ssd-hosts
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n rbd --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" info rbd-data/rbd-disk
```

Require `rbd-data` replicated with `size` 2 and `min_size` 2 on the rule
`ssd-hosts` (device class `ssd`, host failure domain), the `rbd` application,
autoscale on, and an image of 1 GiB with the features `layering`,
`exclusive-lock`, `object-map`, `fast-diff` and `deep-flatten`.

The client checks are scripts of [checks](checks). Copy them once to the
guests. The Ceph checks run on the bootstrap host `rhel-01`, which carries the
`_admin` label and so holds the administrator files; the NFS checks run on
`rhel-02`, which the export allows, and on `rhel-03`, which it denies. Each
script makes its own scratch files and removes them:

```sh
bootwright machine cp --name rhel-01,rhel-02,rhel-03 --from labs/lab-3-nodes-ceph/checks --to /var/tmp/lab-checks
```

The block check runs as the scoped client `rbd-canary`:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n bash /var/tmp/lab-checks/rbd-client.sh "$CEPH_CONF" "$CEPH_KEYRING"
```

Require exit 0 and `rbd client check: OK`: a 1 MiB write and read-back, a
resize to 16 MiB, and a refusal outside the pool.

### File

```sh
bootwright get --kind CephFilesystem --name files
bootwright get --kind CephSubvolume --name cephfs-canary
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" fs get files
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" fs status files
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" fs subvolumegroup info files apps
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" fs subvolume info files docs --group_name apps
```

Require `max_mds` 1 and one standby wanted, rank 0 `active` with a standby,
the group `apps` with mode `750`, and `docs` with a 1 GiB quota, mode `750`,
uid and gid 2000 and a path under `/volumes/apps/`. Then the client check with
the kernel client of the RHEL guest:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n bash /var/tmp/lab-checks/cephfs-client.sh "$CEPH_CONF" "$CEPH_KEYRING"
```

Require exit 0 and `cephfs client check: OK`: the scoped client mounts only its
own subvolume, writes and compares 1 MiB, and is refused on `docs`. Record the
kernel and `ceph-common` versions with `uname -r` and `rpm -q ceph-common`.
Do not fall back to a user-space client after a kernel failure: that is a
different client and a different result.

### Object

```sh
bootwright get --kind CephObjectGateway --name objects --detailed
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --daemon_type rgw --refresh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd pool ls detail
```

Require two running `rgw.objects` daemons, the `rgw` application on the
gateway's pools and a reachable endpoint whose certificate fingerprint matches.
Read the S3 key and the CA into private files, never onto a command line. The
client is the AWS CLI, which the controller does not need and this lab does
not install: use it if you have it, or any S3 client.

```sh
install -d -m 0700 "$HOME/lab-secrets/lab-3-nodes-ceph"
bootwright secret reveal --name s3-canary-key --part username --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/access"
bootwright secret reveal --name s3-canary-key --part password --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/secret"
bootwright secret reveal --name ceph-rgw-tls --part ca.crt --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/ca.pem"
```

Build a credentials file from the two key files, then run the round trip
against the ingress address, which the certificate names:

```sh
VIP=198.51.100.60
printf '[default]\naws_access_key_id = %s\naws_secret_access_key = %s\n' "$(cat "$HOME/lab-secrets/lab-3-nodes-ceph/access")" "$(cat "$HOME/lab-secrets/lab-3-nodes-ceph/secret")" > "$HOME/lab-secrets/lab-3-nodes-ceph/credentials"
export AWS_SHARED_CREDENTIALS_FILE="$HOME/lab-secrets/lab-3-nodes-ceph/credentials" AWS_CA_BUNDLE="$HOME/lab-secrets/lab-3-nodes-ceph/ca.pem" AWS_DEFAULT_REGION=objects
head -c 1048576 /dev/urandom > "$HOME/lab-secrets/lab-3-nodes-ceph/in"
aws --endpoint-url "https://$VIP" s3api put-object --bucket s3-canary-bucket --key canary --body "$HOME/lab-secrets/lab-3-nodes-ceph/in"
aws --endpoint-url "https://$VIP" s3api list-objects-v2 --bucket s3-canary-bucket --query 'Contents[].Key'
aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key canary "$HOME/lab-secrets/lab-3-nodes-ceph/out"
cmp "$HOME/lab-secrets/lab-3-nodes-ceph/in" "$HOME/lab-secrets/lab-3-nodes-ceph/out"
curl -sS --cacert "$HOME/lab-secrets/lab-3-nodes-ceph/ca.pem" --connect-to "wrong.lab.example.test:443:$VIP:443" https://wrong.lab.example.test/
```

Require the put, list and get to succeed with identical bytes, and the last
request, to a name the certificate does not hold, refused by the name check.
Keep the files until the object drill of step 7 finishes.

### NFS and SMB

```sh
bootwright get --kind CephNFSExport --name docs --detailed
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --daemon_type nfs
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" nfs export info shares /docs
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" smb show --password-filter hidden
```

Require one running `nfs.shares` daemon and an export at `/docs` over the
`docs` subvolume with protocol 4, TCP, and the two client entries in the
declared order: deny `198.51.100.13`, then read-write for the subnet, all with
root squash. `smb show` without `--password-filter hidden` prints each local
user's password: never run it that way. Require the cluster `files`, the user
`smbuser` and the share `documents` over `smb-documents`.

The guests carry `nfs-utils` and `samba-client`, which the profile
`rhel` installs when `nfs` or `smb` is on. Set `NFS_SERVER` to the address of
the host that runs the `nfs.shares` daemon (`rhel-01`, the first of
`guest.addresses`). Every export entry squashes root and the subvolume belongs
to 2000:2000, so the allowed client `rhel-02` mounts the export and writes,
reads and compares a 1 MiB file as that owner, then removes the file. The
denied client `rhel-03` must fail to mount; the server hides an export from a
client whose entry is `NONE`, so the mount reports a missing path, not an
access error:

```sh
NFS_SERVER=198.51.100.11
bootwright cluster exec --name ceph-lab --node rhel-02 -- sudo -n bash /var/tmp/lab-checks/nfs-client.sh "$NFS_SERVER"
bootwright cluster exec --name ceph-lab --node rhel-03 -- sudo -n bash /var/tmp/lab-checks/nfs-denied.sh "$NFS_SERVER"
```

Require exit 0 with `nfs client check: OK` and `nfs denied check: OK`.

The SMB user's password never goes on a command line. Reveal it into a private
directory, copy that directory to `rhel-01` and run the check there. The
script puts, gets and deletes a 1 MiB file as `smbuser` through each of the two
gateway hosts `rhel-02` and `rhel-03` and compares the checksums; then a wrong
password must fail with `NT_STATUS_LOGON_FAILURE`. Samba maps `smbuser` to uid
1000, so the subvolume `smb-documents` belongs to 1000:1000 with mode 750.
Remove the password from the guest and the controller afterwards:

```sh
install -d -m 0700 "$HOME/lab-secrets/lab-3-nodes-ceph/smb"
bootwright secret reveal --name files-smb-user --part password --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/smb/password"
bootwright machine cp --name rhel-01 --from "$HOME/lab-secrets/lab-3-nodes-ceph/smb" --to /var/tmp/lab-smb
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n bash /var/tmp/lab-checks/smb-client.sh /var/tmp/lab-smb/password 198.51.100.12 198.51.100.13
bootwright machine exec --name rhel-01 --sudo -- rm -rf -- /var/tmp/lab-smb
rm -rf -- "$HOME/lab-secrets/lab-3-nodes-ceph/smb"
```

Require exit 0 and `smb client check: OK`. Remove the guest copy even when the
check failed.

### Observability

With `ceph.services.observability`:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ls
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --daemon_type prometheus
bootwright secret reveal --name ceph-mgmt-tls --part ca.crt --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/mgmt-ca.pem"
curl -sS --cacert "$HOME/lab-secrets/lab-3-nodes-ceph/mgmt-ca.pem" -o /dev/null -w '%{http_code}\n' https://198.51.100.62:9443/
```

Require prometheus, alertmanager, grafana, node-exporter, ceph-exporter, the
management gateway and its keepalived ingress running, and the gateway
answering over a certificate that the lab CA signed. The `monitoring` access
fact of `get --detailed` must read `reachable`. The Prometheus targets sit
behind the monitoring login:

```sh
bootwright secret reveal --name ceph-monitoring-admin --part password --output-file "$HOME/lab-secrets/lab-3-nodes-ceph/monitoring-password"
printf 'machine 198.51.100.62 login admin password %s\n' "$(cat "$HOME/lab-secrets/lab-3-nodes-ceph/monitoring-password")" > "$HOME/lab-secrets/lab-3-nodes-ceph/netrc"
curl -sS --cacert "$HOME/lab-secrets/lab-3-nodes-ceph/mgmt-ca.pem" --netrc-file "$HOME/lab-secrets/lab-3-nodes-ceph/netrc" https://198.51.100.62:9443/prometheus/api/v1/targets
```

Require the `ceph`, `ceph-exporter` and `node-exporter` targets `up`.

### NVMe-oF

With `ceph.services.nvmeof=true`:

```sh
bootwright get --kind CephNVMeoFSubsystem --name application -o yaml
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --daemon_type nvmeof
```

Require the gateways running and the subsystem with namespace 1 on `nvme-disk`
and the one declared host.

The guests carry `nvme-cli` when `nvmeof` is on. The initiator check runs on
`rhel-01` against the gateway on `rhel-02`. It loads `nvme-tcp`, discovers and
connects as the declared host NQN, finds namespace 1 of the subsystem, and
refuses it unless it is 1 GiB, carries no signature and is zero in its first
MiB. It writes 1 MiB, reads it back with direct I/O, compares the checksums,
restores the zero MiB and disconnects. A host NQN that the subsystem does not
list must then fail to connect:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n bash /var/tmp/lab-checks/nvme-client.sh 198.51.100.12
```

Require exit 0 and `nvme client check: OK`. A killed run can leave the
connection or a written MiB behind: read `nvme list-subsys` on `rhel-01`,
disconnect, and treat the result as unknown before another run.

## 7. Drills

A drill changes nothing declared unless it says so. Read `status` before and
after, and record the result.

### MDS failover

Fail rank 0 while a client holds a mount, and record the seconds that the
standby takes. The data stays readable and writable. No apply follows.

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n bash /var/tmp/lab-checks/mds-failover.sh "$CEPH_CONF" "$CEPH_KEYRING"
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" fs status files
```

Require `mds failover drill: OK` and rank 0 `active` with one standby again.

### Object failover

Stop one gateway daemon, not its guest: with 2/2 pools a stopped guest pauses
I/O on every placement group with a replica there. Take the daemon name from
`orch ps --daemon_type rgw` as `RGW_DAEMON`:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch daemon stop "$RGW_DAEMON"
aws --endpoint-url "https://$VIP" s3api put-object --bucket s3-canary-bucket --key failover --body "$HOME/lab-secrets/lab-3-nodes-ceph/in"
aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key failover "$HOME/lab-secrets/lab-3-nodes-ceph/failover-out"
cmp "$HOME/lab-secrets/lab-3-nodes-ceph/in" "$HOME/lab-secrets/lab-3-nodes-ceph/failover-out"
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch daemon start "$RGW_DAEMON"
```

Require the put and get through the ingress to succeed with the daemon
stopped, then start it again even when a request failed, and record the
failure. For the ingress, find the host that holds the address and its
keepalived daemon, stop that daemon, and read the object again:

```sh
bootwright machine exec --name rhel-02,rhel-03 -- ip -4 -o addr show
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch ps --service_name ingress.rgw.objects
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch daemon stop "$KEEPALIVED_DAEMON"
bootwright machine exec --name rhel-02,rhel-03 -- ip -4 -o addr show
aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key canary "$HOME/lab-secrets/lab-3-nodes-ceph/failover-out"
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" orch daemon start "$KEEPALIVED_DAEMON"
```

Require the address on the other host and the get to succeed before the
daemon starts. Then remove the objects and the private files:

```sh
aws --endpoint-url "https://$VIP" s3api delete-object --bucket s3-canary-bucket --key canary
aws --endpoint-url "https://$VIP" s3api delete-object --bucket s3-canary-bucket --key failover
rm -rf -- "$HOME/lab-secrets/lab-3-nodes-ceph"
```

### One-host outage

The checks run on `rhel-01`. Stop a host that is not the administrator node,
read the cluster and start it again. Recovery needs no apply.

```sh
bootwright machine power stop --name rhel-03
bootwright machine check --name rhel-03
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" health detail
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" mon stat
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd tree
bootwright machine power start --name rhel-03
bootwright machine exec --name rhel-03 -- uptime
```

Require health to leave `HEALTH_OK`, one monitor out of quorum and the OSDs of
`rhel-03` down. With 2/2 pools, I/O to placement groups with a replica there
pauses until the host returns; never lower `min_size`. Repeat `ceph -s` until
`HEALTH_OK` returns with three monitors and every OSD up and in.

### Replay

After the outage, cephadm keeps that host's daemons as offline in its cache
until its next refresh, and readiness reads that cache. Wait until `orch ps
--refresh` lists every daemon running, then the finished context settles:

```sh
bootwright apply
bootwright diff --observe --exit-code
```

Require an unchanged apply and `diff` exit 0.

### Observed drift

Change a native value that the declaration owns, read the difference, put it
back and read again. The pool `rbd-data` declares `size: 2`:

```sh
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd pool set rbd-data size 3
bootwright diff --observe --exit-code
bootwright cluster exec --name ceph-lab --node rhel-01 -- sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" osd pool set rbd-data size 2
bootwright diff --observe --exit-code
```

Require exit 1 and a difference for `CephPool/rbd-data` after the change, and
exit 0 after the restore.

## 8. Destroy, clean up and record

The cluster is removed while its guests run, then the guests and their disks
([CEPH-108](../../specs/base/ceph.md)). The removal is one `data-loss` effect
that names the cluster, its FSID, its hosts and each OSD disk by Machine and
serial. A whole cluster with a recorded identity can need the review file of
[DESTROY-48](../../specs/lifecycle/destroy.md); without it the command blocks
with `destroy.review-required` and names the path.

```sh
bootwright destroy --all --dry-run
bootwright destroy --all
bootwright status
bootwright get --kind CephCluster
virsh --connect qemu:///system list --all
virsh --connect qemu:///system net-list --all
```

Require no domain, disk or network of the context on the host. The copy of `checks` goes
with the guests. Then preserve the evidence, delete the context
and prove the host clean as [lab journeys](../journey.md#preserve-the-evidence)
says:

```sh
bootwright context delete --name lab-3-nodes-ceph
bootwright controller uninstall --dry-run
```

Record the release, the switches, the build, every check and drill with its
read-back, and the cleanup proof as
[lab journeys](../journey.md#record-the-result) says.

## Not covered

| Old journey | Why it is not here |
| --- | --- |
| Rebuild from observed drift: change the guest's minor, attach a hand disk, create a native pool, then rebuild the input from `diff --output-dir` | The old rebuild split the install profile by an observed minor and used `context update`. Neither is in the current build, so the `recovery.enabled` guest has no drill. The drift drill above reads one owned value instead. |
| Listener firewall services on each guest (`firewall-cmd --list-services`) | The rule now lives in [CEPH-101](../../specs/base/ceph.md) and has its own test; the lab does not check the guest's firewall. |
| Object ingress DNS name check by `s3.lab.example.test` | Bootwright publishes no DNS record for the gateway ([ceph-resources](../../specs/base/ceph-resources.md)). The step connects to the ingress address, which the certificate names. |
| Release-set comparison table with digests | The case carries one release. Use a private values file for another. |
| Machine file copy acceptance across two guests | [lab-rhel](../lab-rhel/runbook.md#7-drill-copy-a-file-to-the-guest) holds that drill. |

## Needs a live run

Every step above. No step has passed on a live host. The steps most likely to
need a correction are the client scripts of `checks/` (the NFS owner write, the
SMB owner of `smb-documents` and the NVMe namespace lookup first), the administrator paths
that `cluster exec` prints, the Prometheus read behind the
gateway, and the review file of step 8.
