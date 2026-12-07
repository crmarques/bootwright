# lab-3-nodes-ceph

IBM Storage Ceph on three RHEL 9.8 guests, `rhel-01` to `rhel-03` at
`198.51.100.11` to `198.51.100.13`, each 4 vCPU and 8 GiB with a 40 GiB root
and one 30 GiB virtual SSD for its OSD, beside managed DNS, NTP, proxy and
artifact services on the controller. The cluster `ceph-e2e` carries every
service group by default: block (RBD), file (CephFS), object (RGW behind a TLS
ingress at `198.51.100.60`), NFS, SMB and observability (management gateway at
`198.51.100.62:9443`). NVMe-oF is off because the host lacks AVX-512. Each
group is a switch in [values.yaml](values.yaml). Context `lab-3-nodes-ceph`;
3 guests, 12 vCPU, 24 GiB.

It accepts [B626](../../specs/milestones/m2.md#b626): one run per IBM Storage
Ceph release set in `ceph.*`, each recorded as a row of the
[acceptance ledger](../../docs/acceptance.md). It rehearses
[B81](../../specs/milestones/m2.md#b81) (pools, placement and RBD),
[B492](../../specs/milestones/m2.md#b492) (CephFS),
[B477](../../specs/milestones/m2.md#b477) (object),
[B478](../../specs/milestones/m2.md#b478) (NFS),
[B489](../../specs/milestones/m2.md#b489) (scoped client access) and
[B686](../../specs/milestones/m2.md#b686) (crash collection) on one cluster.
Their live rows are the profile rows of [B484](../../specs/milestones/m2.md#b484),
so a run here claims none of them. The SMB, observability and NVMe-oF groups
are exercised without claiming their items: their rows are B484's P2, P3 and
P4.

Run every numbered step in order in one Bash session from the checkout under
test. A successful run includes all checks for the selected inputs, the
required drills and cleanup. An unexpected failure fails the run; retain its
private records for cleanup. Run each other input variant from the beginning.

The rendered guest SSH filters admit only the controller's guest bridge
address and the three manager-eligible node addresses. The manager service can
place its two instances on any of those nodes. The policy filters SSH ports
only, so Ceph's service and data traffic follows the existing firewall policy.

## Drills

A drill counts only when its read-back names its target block ([Journey row](../../docs/acceptance.md#journey-row)). Read back with `./bin/bootwright status --context "$CONTEXT" --output json` and the `lifecycle.blocks` entry whose `id` is the target block.

| Drill | Target block | Interruption | Read-back |
| --- | --- | --- | --- |
| Interrupted clusters stage (B492, B626) | `ceph-pool-rbd-data`, `ceph-filesystem-files` | Ctrl-C once while a pool or the filesystem block runs | entry `ceph-pool-rbd-data`, `ceph-filesystem-files` of the interrupted block reads not `done` after the interruption and `done` after the same apply |
| MDS failover (B492) | `ceph-filesystem-files` | fail rank 0 while a client holds the mount; no apply | entry `ceph-filesystem-files` reads `done` before and after the failover |
| Object failover (B477) | `ceph-gateway-objects` | stop one RGW daemon, not its guest; no apply | entry `ceph-gateway-objects` reads `done` before and after the failover |
| One-host outage | `ceph-host-ceph-e2e-rhel-03` | `machine stop` of `rhel-03`, then `machine start`; no apply | entry `ceph-host-ceph-e2e-rhel-03` reads `done` after recovery and the settled apply |
| Replay | `ceph-cluster-ceph-e2e` | apply and `diff --observe` on the finished context | entry `ceph-cluster-ceph-e2e` reads `done` with no new attempt |
| Rebuild from observed drift (B1118) | `os-install-rhel-01`, `machine-rhel-recovery-01`, `ceph-cluster-ceph-e2e` | owner changes the reported minor, attaches a disk and creates a native pool after apply | `os-install-rhel-01`, `machine-rhel-recovery-01` and `ceph-cluster-ceph-e2e` are `done` before observation and after rebuild; the observed diff exits 3 before recovery and 0 after |

Contract deviations open at this build: `storage-ceph-core-v1/runner-free-refuses-without-evidence`, `storage-ceph-smb-v1/runner-free-refuses-without-evidence`.

## 1. Choose the inputs

For the [B1118 recovery drill](#recovery-drill-b1118), obtain two approved
boot and DVD pairs for different supported RHEL 9 minors. The Ceph packages
and image must support both. Import the recovery pair by name before the run.
Set `RECOVERY_ENABLED=true` for Step 3. It adds `rhel-recovery-01`,
a root-only observer with 2 vCPU, 4 GiB RAM, one root disk and its own
emulated BMC port. Keep the shared managed-OS profile `rhel` for all
the Machines. The three Ceph guests keep their frozen OSD disk inventory.


| `--set` | Default | Effect |
| --- | --- | --- |
| `ceph.services.block=false` | `true` | no RBD pool, placement policy, image or `rbd-canary` |
| `ceph.services.file=false` | `true` | no CephFS, subvolumes or `cephfs-canary`; NFS and SMB then render nothing |
| `ceph.services.object=false` | `true` | no RGW, ingress, gateway, user or bucket |
| `ceph.services.nfs=false` | `true` | no NFS service or export (needs `file`) |
| `ceph.services.smb=false` | `true` | no SMB cluster, users or share (needs `file`) |
| `ceph.services.observability=false` | `true` | no monitoring stack or management gateway |
| `ceph.services.nvmeof=true` | `false` | NVMe-oF gateways, pools, image and subsystem; adds `nvme-cli` to the guests |
| `guest.osdDisks`, `guest.osdDiskGiB` | `1`, `30` | OSD disks per guest (at most 7) |
| `recovery.enabled=true` | `false` | add the root-only guest for the B1118 hand-disk drill |
| `guest.memoryMiB`, `guest.cpu` | `8192`, `4` | guest size; raise the memory or switch groups off if OSDs flap |

You set `ibm-registry` and, with SMB, `files-smb-user`; Bootwright generates
`ceph-cluster-key`, `rgw-objects-tls` (object), `grafana-admin` and
`management-tls` (observability). The addresses, upstreams, media names and
the OSD memory target are in [values.yaml](values.yaml).

### Releases (B626)

A release is chosen by you, never by Bootwright: these fields move together
and the native tools judge installability.

| Release | `ceph.packageVersion` | `ceph.callHome` | `ceph.image` |
| --- | --- | --- | --- |
| 9.9.2.0 (default) | `20.2.2-349.el9cp` | `enabled` | `cp.icr.io/cp/ibm-ceph/ceph-9-rhel10`, `v9.9.2-26947` |
| 9.9.1.2 | `20.2.1-405.el9cp` | `enabled` | `cp.icr.io/cp/ibm-ceph/ceph-9-rhel9`, `v9.9.1-25074`; IBM later lists `v9.9.1-27200` |
| 9.9.0.3 | `20.1.0-221` with the dist suffix of IBM's repository | `disabled` (opt-in Call Home) | not recorded; take the build tag your entitlement holds |

Also set `ceph.ansiblePackageVersion` to the full `cephadm-ansible` release the
repository publishes (`5.0.3-1.el9cp` for 9.9.2.0) and `ceph.images.*` to the
digests of the same build: the values carry those of `v9.9.2-26947`
([D171](../../specs/milestones/backlog.md#d171)), and the other releases have
none recorded. Each digest must identify the linux/amd64 platform manifest, not
the image index: `skopeo inspect` prints the top-level manifest's digest,
which is the index for a multi-platform image, and the resolver refuses an
index digest as `image-digest-mismatch`. Read the index with `skopeo inspect
--raw docker://BASE@DIGEST`, take the digest of its linux/amd64 entry, and
confirm that manifest's sha256 over its raw bytes. Confirm each repository and
tag pair with authenticated registry metadata before the run.

### Native cryptography and client protocols

Use the selected release's native cryptographic defaults and protocol
negotiation. The base template omits `CephCluster.spec.security`; do not add
`security.cephx.keyType` to this comparison profile: that declaration adds a
proof that every key is `aes256k`, while this profile reads the build's own
default. Keep the selected release, matching client packages and
versioned provider documentation with the private run evidence. Preserve the
case's authored disk encryption, TLS endpoints and service protocols.

For IBM 9.9.1.2's `20.2.1-405.el9cp` artifact, the authenticated source and
[native observations](../../.agents/knowledge/cephx-key-types.md#current-native-key-evidence)
establish AES256K defaults. Use those defaults without rotating keys or
changing the MON cipher policy to satisfy an older test expectation. IBM's
[9.9.1 on-wire documentation](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=components-ceph-wire-encryption)
describes v2-first connections with v1 fallback and a default `crc` mode;
the selected artifact retains separate mode preferences for MON and other
connections. Leave those native preferences intact. CephX authentication,
messenger encryption and disk encryption are separate checks; AES256K keys
alone do not prove encrypted network traffic.

The CephFS checks below use the RHEL kernel client, which IBM
[documents for 9.9.1](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=cephfs-mounting-ceph-file-system-as-kernel-client).
Record the actual kernel and client package versions and require the mounts
and data checks to pass with the native keys. IBM also documents a
[FUSE client](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=cephfs-mounting-ceph-file-system-as-fuse-client),
but that is a separate client choice, requiring matching packages and both
CephFS checks to be rerun. Do not silently fall back or change server cipher
policy after a kernel-client failure. A user-space result cannot qualify the
kernel client or a Data Foundation attachment. The owner's selected
non-FIPS comparison is recorded in [D218](../../specs/milestones/backlog.md#d218).

```sh
# Edit only these assignments; service defaults match values.yaml.
BLOCK_ENABLED="true"
FILE_ENABLED="true"
OBJECT_ENABLED="true"
NFS_ENABLED="true"
SMB_ENABLED="true"
OBSERVABILITY_ENABLED="true"
NVMEOF_ENABLED="false" # Enable only after the AVX-512 prerequisite passes.
RECOVERY_ENABLED="false" # Set true to rehearse B1118.
VALUES_FILE='' # Optional private YAML file with all release coordinates and image digests.
SMB_PASSWORD_FILE='' # Existing mode-0600 file containing the SMB password, needed only with file and smb.
IBM_REGISTRY_FILE="$HOME/ibm-ceph-registry.txt"
```

## 2. Prepare the host

Complete [host preparation](../README.md#prepare-the-host) now, including the RHEL 9.8 boot and
DVD ISOs added as media, and the IBM entitlement key
[secret file](../README.md#prepare-the-host) for `cp.icr.io`. The
rendered Entitlement carries `license.accept: true`; accepting the IBM license
terms is your act. With every group on, 8 GiB guests are tight; leave the
host and its services about 4 GiB beyond the gate below. Free ports as in the
host preparation, and `198.51.100.60` and `198.51.100.62` unused. The shared
preparation supplies `curl`, `dig` and `chronyd`. Also require
`python3` and, with object enabled, the AWS CLI from the host
administrator's approved packages:

```sh
command -v python3
if [ "$OBJECT_ENABLED" = true ]; then command -v aws; fi
```

For NVMe-oF, `grep -c avx512f /proc/cpuinfo` must be nonzero. The
[capacity gate](../../specs/substrates.md#capacity-admission) counts the three
guests and the provider reserve (1 vCPU, 2 GiB, 10 GiB): 13 host CPUs, 26 GiB
of available memory and, with one OSD disk per guest, 220 GiB free on the
filesystem that holds libvirt's guest disks (each further OSD disk adds 3
times `guest.osdDiskGiB`). The recovery variant adds 2 vCPU, 4 GiB and
one root disk, plus storage for the hand disk. Keep its address and BMC
port free.

<a id="run"></a>

## 3. Create and apply the context

```bash
RENDER_ARGS=()
if [ -n "$VALUES_FILE" ]; then
    RENDER_ARGS+=(--values "$VALUES_FILE")
fi
if [ "$RECOVERY_ENABLED" = true ]; then
    RENDER_ARGS+=(--set recovery.enabled=true)
fi
e2e/render.sh lab-3-nodes-ceph "${RENDER_ARGS[@]}" \
    --set "ceph.services.block=$BLOCK_ENABLED" \
    --set "ceph.services.file=$FILE_ENABLED" \
    --set "ceph.services.object=$OBJECT_ENABLED" \
    --set "ceph.services.nfs=$NFS_ENABLED" \
    --set "ceph.services.smb=$SMB_ENABLED" \
    --set "ceph.services.observability=$OBSERVABILITY_ENABLED" \
    --set "ceph.services.nvmeof=$NVMEOF_ENABLED"
CONTEXT="lab-3-nodes-ceph"; INPUT_DIR="$HOME/bootwright-e2e/lab-3-nodes-ceph"
CONTROLLER_ADDRESS=$(ip -4 route get 192.0.2.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')   # the host address
umask 077
RUN_DIR=$(mktemp -d) # Private records retained through final cleanup.
./bin/bootwright validate --input-dir "$INPUT_DIR"
./bin/bootwright context init --name "$CONTEXT" --input-dir "$INPUT_DIR"
./bin/bootwright secret generate --context "$CONTEXT"
install -m 0600 /dev/null "$RUN_DIR/ibm-password"
cut -d: -f2- "${IBM_REGISTRY_FILE:?Set IBM_REGISTRY_FILE to the IBM entitlement key file}" > "$RUN_DIR/ibm-password"
./bin/bootwright secret set --context "$CONTEXT" --name ibm-registry --username cp --password-file "$RUN_DIR/ibm-password" --yes
rm -f "$RUN_DIR/ibm-password"
if [ "$FILE_ENABLED" = "true" ] && [ "$SMB_ENABLED" = "true" ]; then
    ./bin/bootwright secret set --context "$CONTEXT" --name files-smb-user --value-file "${SMB_PASSWORD_FILE:?Set SMB_PASSWORD_FILE to the protected SMB password file}" --yes
fi
./bin/bootwright secret check --context "$CONTEXT"
./bin/bootwright apply --dry-run --context "$CONTEXT"
```

Set every `contextStore` Secret before the first apply: it freezes them. Apply
by stage and check each layer before the next:

```sh
./bin/bootwright apply --context "$CONTEXT" --stage controller --yes
```

The controller stage prepares the listener firewall. See
[Prepare listener firewall](../README.md#prepare-listener-firewall).

Require controller preflight to report `ready` before starting services:

```sh
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage controller
./bin/bootwright apply --context "$CONTEXT" --stage infrastructure-services,substrates --yes
```

The services answer on the host address `CONTROLLER_ADDRESS`:

```sh
curl -sk "https://$CONTROLLER_ADDRESS:8443/" -o /dev/null -w '%{http_code}\n'   # 404 on an empty root
dig @"$CONTROLLER_ADDRESS" +short controller.e2e.example.test
dig @"$CONTROLLER_ADDRESS" +tcp +short rhel-01.e2e.example.test
chronyd -Q -t 10 "server $CONTROLLER_ADDRESS iburst port 123"
```

```sh
./bin/bootwright apply --context "$CONTEXT" --stage machines --yes
./bin/bootwright machine list --context "$CONTEXT" --power-status
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01,rhel-02,rhel-03 -- lsblk -b -o NAME,TYPE,SIZE,SERIAL,ROTA,FSTYPE,MOUNTPOINTS
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01,rhel-02,rhel-03 -- getent hosts cp.icr.io public.dhe.ibm.com
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage clusters
```

The IBM hosts must resolve on every guest, and each OSD disk is nonrotational
(`ROTA=0`) at `/dev/sda`, with the root at `/dev/vda`: an unreachable
forwarder fails this check.

The guests run firewalld with the profile's `security.firewall.enabled`, so
the managed OS realizes each ingress's
[host port requirements](../../specs/managed-os.md#host-firewall-requirements)
as an owned firewalld service before the clusters stage: VRRP and `443/tcp` on
the object ingress hosts, `9443/tcp` and the gateway's internal `29443/tcp` on
the management ingress hosts. This run makes no manual firewall change.

Before the apply, read the plan's host firewall requirement rows
([`host-port` rows](../../specs/managed-os.md#host-firewall-requirements)). Review these rows before the apply runs. A repeated apply over the
completed, unchanged input would settle.

```sh
./bin/bootwright apply --dry-run --context "$CONTEXT"
```

After the apply, require each guest's `firewall-cmd --list-services` to list
the Bootwright services for the requirements of that guest's ingress. The
owner's run listed, for `rhel-01`, `bootwright-lab-3-nodes-ceph-ceph-service-ceph-e2e-mgmt-gateway`;
for `rhel-02`, both `...-ceph-gateway-objects` and `...-mgmt-gateway`; and for
`rhel-03`, `...-ceph-gateway-objects`:

```sh
for host in rhel-01 rhel-02 rhel-03; do
    ./bin/bootwright machine exec --context "$CONTEXT" --name "$host" -- sudo -n firewall-cmd --list-services
done
```

An ingress still refuses `ingress-firewall` before its first effect when a
zone does not permit what it publishes
([ingress firewall check](../../specs/ceph.md#ingress-host-firewall)); record
that as a B1022 failure rather than permitting the ports by hand.

Then realize the cluster, one
full image download per guest. The first clusters-stage apply is also the
interruption drill (B492, B626): press Ctrl-C once while a pool or the
filesystem block is running, then inspect and continue:

```sh
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage clusters
./bin/bootwright apply --context "$CONTEXT" --stage clusters --yes      # Ctrl-C once during a pool or filesystem block
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright apply --context "$CONTEXT" --stage clusters --yes
./bin/bootwright status --context "$CONTEXT"
```

The operation ID is unchanged, completed attempts are retained, and no pool,
image, filesystem, group or subvolume is created twice. Keep the input,
Secrets and media unchanged throughout the drill. A missed interruption
means the drill failed. The 20.2.x bootstrap license call must continue within
the same apply; a bootstrap refusal fails this run.

<a id="verify"></a>

## 4. Verify the result

Run every subsection for a service enabled in step 1. Disabled services have
no verification or failover drill in this run.

```sh
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright diff --context "$CONTEXT" --observe
./bin/bootwright cluster list --context "$CONTEXT"
./bin/bootwright cluster info --context "$CONTEXT" --name ceph-e2e
./bin/bootwright apply --context "$CONTEXT" --yes      # settles from records, no work
```

`cluster info` prints the administrator configuration and keyring paths in
`cephCommand`. Copy those paths into these variables; use only the printed
files beneath the cluster's directory in `/var/lib/bootwright/ceph/`.
Never print or save raw keys; the scripts keep key material in private files.

```sh
CEPH_CONF='' # Configuration path printed by cluster info.
CEPH_KEYRING='' # Administrator keyring path printed by cluster info.
: "${CEPH_CONF:?Set CEPH_CONF from cluster info}"
: "${CEPH_KEYRING:?Set CEPH_KEYRING from cluster info}"
```

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" -s
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" pg stat
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" versions
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --refresh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" mgr module ls
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --daemon_type crash
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" mon dump --format json
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- rpm -q ceph-common
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- uname -r
```

Retain the MON map's native cipher fields and protocol addresses, then compare
them with the selected artifact's defaults and provider documentation above.
Package identity and an advertised protocol alone do not prove that a client
can authenticate; the following data checks supply that evidence.

| Check | Required result |
| --- | --- |
| core | `./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" -s` is `HEALTH_OK`, or only `CHA_ERROR_SENDING_REPORT` while Call Home cannot reach IBM, with 3 mons, an active and a standby mgr, and every OSD (3 times `guest.osdDisks`) up and in; `pg stat` all `active+clean`; `versions` reports the release's Ceph for every daemon; `orch ps --refresh` daemon digests include the frozen digest of `cluster info` |
| B626 | `mgr module ls` shows `call_home_agent` enabled for 20.2.x builds and not enabled for 20.1.0-221; `cluster info` shows no refusal and any specialization line; the apply log shows the bootstrap license call continued within the same apply |
| B686 | `orch ps --daemon_type crash` shows one running crash daemon on each of the three hosts |

### Block: B81, B489

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd crush rule dump ssd-hosts
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd pool ls detail
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd pool application get rbd-data
```

Require rule `ssd-hosts` over root `default`, class `ssd`, host failure
domain; `rbd-data` on that rule, replicated `size=2`, `min_size=2`, autoscale
on and the `rbd` application. The small RBD pool caps PGs at 16, and with
NVMe-oF the `nvme-config` and `nvme-data` pools cap theirs at 8, so every
service combination fits three OSDs. Check the RBD pool's bound:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd pool get rbd-data pg_num_max
```

Require `pg_num_max: 16`. Read the image:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n rbd --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" info rbd-data/rbd-disk
```

Require 1 GiB, format 2, features `layering`, `exclusive-lock`, `object-map`,
`fast-diff`, `deep-flatten`.

Pool client. The capability check never prints the key:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" auth get client.rbd-canary --format json | python3 -c 'import json, sys; rows = json.load(sys.stdin); expected = {"mon": "profile rbd", "mgr": "profile rbd pool=rbd-data", "osd": "profile rbd pool=rbd-data"}; ok = len(rows) == 1 and rows[0].get("entity") == "client.rbd-canary" and rows[0].get("caps") == expected; print("pool client caps:", "OK" if ok else "FAIL"); sys.exit(0 if ok else 1)'
```

The data test runs as `--id rbd-canary` with its own keyring, copied to a
root-private scratch file on the admin guest, writes and compares 1 MiB, grows
a new retained image to 16 MiB and checks that another pool is refused. Run it
once; destroy removes the image:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n bash -s -- "${CEPH_CONF:?Set CEPH_CONF as described above}" "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" <<'CHECK'
set -euo pipefail
umask 077
conf=$1
admin_keyring=$2
check_dir=$(mktemp -d /var/tmp/ceph-client-check.XXXXXXXX)
printf 'Scratch directory on admin guest: %s\n' "$check_dir"
trap 'rm -f -- "$check_dir/client.keyring" "$check_dir/input" "$check_dir/output"; rmdir -- "$check_dir"' EXIT
ceph --conf "$conf" --keyring "$admin_keyring" auth get client.rbd-canary -o "$check_dir/client.keyring" >/dev/null
rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" ls --pool rbd-data --format json | python3 -c 'import json, sys; sys.exit("client-canary" in json.load(sys.stdin))'
head -c 1048576 /dev/urandom > "$check_dir/input"
rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" import "$check_dir/input" rbd-data/client-canary
rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" export rbd-data/client-canary "$check_dir/output"
cmp -n 1048576 "$check_dir/output" "$check_dir/input"
rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" resize --size 16M rbd-data/client-canary
rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" info rbd-data/client-canary
if rbd --conf "$conf" --id rbd-canary --keyring "$check_dir/client.keyring" ls --pool .mgr >/dev/null 2>&1; then echo 'the client listed a pool outside its scope'; exit 1; fi
CHECK
```

Require exit 0 and a 16 MiB image. An existing image stops the script before
writing. The custody handoff is
`./bin/bootwright cluster keyring --context "$CONTEXT" --name ceph-e2e --client rbd-canary | wc -c`,
which prints a byte count only.

### File: B492, B489

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" fs get files
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" fs status files
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" fs subvolumegroup info files apps
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" fs subvolume info files docs --group_name apps
```

Require `max_mds 1`, `standby_count_wanted 1`, `cephfs-metadata` and
`cephfs-data` replicated 2/2 with the `cephfs` application, rank 0 `active`
plus one standby, group `apps` mode `750`, `docs` with a 1073741824-byte quota,
mode `750` and a path under `/volumes/apps/`. The scoped client mounts only its
own subvolume, writes and compares 1 MiB, and is refused on another subvolume:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n bash -s -- "${CEPH_CONF:?Set CEPH_CONF as described above}" "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" <<'CHECK'
set -euo pipefail
umask 077
conf=$1
keyring=$2
check_dir=$(mktemp -d /var/tmp/cephfs-check.XXXXXXXX)
printf 'Scratch directory on admin guest: %s\n' "$check_dir"
mkdir "$check_dir/mnt" "$check_dir/other"
trap 'umount "$check_dir/mnt" 2>/dev/null || true; umount "$check_dir/other" 2>/dev/null || true; rm -f -- "$check_dir/secret" "$check_dir/input"; rmdir -- "$check_dir/mnt" "$check_dir/other" "$check_dir"' EXIT
ceph --conf "$conf" --keyring "$keyring" auth get-key client.cephfs-canary -o "$check_dir/secret" >/dev/null
own=$(ceph --conf "$conf" --keyring "$keyring" fs subvolume getpath files cephfs-canary --group_name apps)
docs=$(ceph --conf "$conf" --keyring "$keyring" fs subvolume getpath files docs --group_name apps)
opts="name=cephfs-canary,secretfile=$check_dir/secret,fs=files,conf=$conf"
mount -t ceph ":$own" "$check_dir/mnt" -o "$opts"
head -c 1048576 /dev/urandom > "$check_dir/input"
cp "$check_dir/input" "$check_dir/mnt/canary"
sync
cmp "$check_dir/mnt/canary" "$check_dir/input"
rm -f -- "$check_dir/mnt/canary"
if mount -t ceph ":$docs" "$check_dir/other" -o "$opts" && cp "$check_dir/input" "$check_dir/other/canary"; then echo 'the client wrote outside its subvolume'; exit 1; fi
CHECK
```

Require exit 0. The MDS failover drill below separately proves an administrator
mount with the administrator key.

### Object: B477, B489

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ls rgw --refresh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --daemon_type rgw --refresh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd pool ls detail
```

Require two running `rgw.objects` daemons and the eight `objects.rgw.*` pools
with the `rgw` application beside `.rgw.root`. The endpoint and the VIP have
no DNS record. Keep the keys in files, never on the command line:

```sh
umask 077; OBJECT_DIR="$RUN_DIR/object-checks"; mkdir "$OBJECT_DIR"; VIP="198.51.100.60"
./bin/bootwright secret show --context "$CONTEXT" --name rgw-objects-tls --part certificate > "$OBJECT_DIR/ca.pem"
curl -sS -i --cacert "$OBJECT_DIR/ca.pem" --connect-to "s3.e2e.example.test:443:$VIP:443" https://s3.e2e.example.test/
curl -sS -i --cacert "$OBJECT_DIR/ca.pem" --connect-to "wrong.e2e.example.test:443:$VIP:443" https://wrong.e2e.example.test/   # must fail the name check
./bin/bootwright cluster info --context "$CONTEXT" --name ceph-e2e --object-user s3-canary --output json > "$OBJECT_DIR/access.json"
python3 -I - "$OBJECT_DIR" <<'PY'
import json, sys
d = sys.argv[1]
def find(o):
    if isinstance(o, dict):
        if "objectUsers" in o:
            return o["objectUsers"]
        o = list(o.values())
    for v in o if isinstance(o, list) else []:
        r = find(v)
        if r:
            return r
u = find(json.load(open(d + "/access.json")))[0]
open(d + "/credentials", "w").write("[default]\naws_access_key_id = %s\naws_secret_access_key = %s\n" % (u["accessKey"], u["secretKey"]))
PY
export AWS_SHARED_CREDENTIALS_FILE="$OBJECT_DIR/credentials" AWS_CA_BUNDLE="$OBJECT_DIR/ca.pem" AWS_DEFAULT_REGION=objects
head -c 1048576 /dev/urandom > "$OBJECT_DIR/in"
aws --endpoint-url "https://$VIP" s3api put-object --bucket s3-canary-bucket --key canary --body "$OBJECT_DIR/in"
aws --endpoint-url "https://$VIP" s3api list-objects-v2 --bucket s3-canary-bucket --query 'Contents[].Key'
aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key canary "$OBJECT_DIR/out" && cmp "$OBJECT_DIR/in" "$OBJECT_DIR/out"
aws --endpoint-url "https://$VIP" s3api delete-object --bucket s3-canary-bucket --key canary
```

Require the status line of each request through the endpoint name, the
wrong-name request refused, and the put, list, get and delete to succeed. The
S3 keys are the only credential `cluster info --object-user` reveals. Keep
`$OBJECT_DIR` and its private credentials through the object failover drills below;
remove it only after those drills finish.

### NFS: B478

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --daemon_type nfs
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" nfs export info shares /docs
```

Require one running `nfs.shares` daemon and an export at `/docs` under
`/volumes/apps/docs/` with `access_type` `NONE`, protocols `[4]`, TCP, and the
two client entries in declared order: deny `198.51.100.13`, then read-write
for the subnet. Write the daemon's host from `orch ps` in `NFS_HOST`. The
allowed client `rhel-02` mounts, and writes and reads as the subvolume owner
(uid and gid 2000), because every entry squashes root:

```sh
NFS_HOST='' # Host column of the running nfs.shares daemon above.
: "${NFS_HOST:?Set NFS_HOST from orch ps}"
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-02 -- sudo -n bash -s -- "${NFS_HOST:?Set NFS_HOST as described above}" <<'CHECK'
set -euo pipefail
check_dir=$(mktemp -d)
trap 'umount "$check_dir/mnt" 2>/dev/null || true; rm -f -- "$check_dir/input"; rmdir -- "$check_dir/mnt" "$check_dir"' EXIT
chmod 0711 "$check_dir"
mkdir "$check_dir/mnt"
mount -t nfs4 -o proto=tcp "$1:/docs" "$check_dir/mnt"
head -c 1048576 /dev/urandom > "$check_dir/input"
chmod 0644 "$check_dir/input"
setpriv --reuid=2000 --regid=2000 --clear-groups -- cp "$check_dir/input" "$check_dir/mnt/nfs-check"
setpriv --reuid=2000 --regid=2000 --clear-groups -- cmp "$check_dir/input" "$check_dir/mnt/nfs-check"
setpriv --reuid=2000 --regid=2000 --clear-groups -- rm -- "$check_dir/mnt/nfs-check"
CHECK
```

The denied client `rhel-03` must fail to mount. NFS-Ganesha hides an export from
a client whose entry is `NONE`, so the mount reports `No such file or directory`
rather than `access denied by server`:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-03 -- sudo -n bash -s -- "${NFS_HOST:?Set NFS_HOST as described above}" <<'CHECK'
check_dir=$(mktemp -d)
trap 'umount "$check_dir" 2>/dev/null || true; rmdir -- "$check_dir"' EXIT
if mount -t nfs4 -o proto=tcp "$1:/docs" "$check_dir"; then echo 'the denied client mounted /docs'; exit 1; fi
CHECK
```

This case declares no NFS ingress, so ingress failover is not exercised.

### SMB

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" smb show --password-filter hidden
```

Without `--password-filter hidden`, `smb show` prints each local user's
password.

The password is read from the Secret you set, never from an argument, and the
guest script travels as one base64 argument because `cluster exec` refuses
control characters. The share takes a put, get and delete as `smbuser` through
each of the two hosts, and refuses a wrong user:

```sh
(
    set -eu
    umask 077
    pw=$(mktemp)
    trap 'rm -f -- "$pw"' EXIT
    ./bin/bootwright secret show --context "$CONTEXT" --name files-smb-user --part value > "$pw"
    script=$(base64 -w0 <<'GUEST'
IFS= read -r PASSWD || test -n "$PASSWD"
export PASSWD
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd -- "$scratch"
head -c 1048576 /dev/urandom > f
for h in rhel-02 rhel-03; do
    smbclient "//$h.e2e.example.test/documents" -U smbuser -c "put f"
    smbclient "//$h.e2e.example.test/documents" -U smbuser -c "get f g"
    cmp f g
    smbclient "//$h.e2e.example.test/documents" -U smbuser -c "del f"
    rm -f -- g
done
if denial=$(PASSWD=wrong smbclient //rhel-02.e2e.example.test/documents -U nobody -c ls 2>&1); then
    printf '%s\n' "Wrong-user SMB access unexpectedly succeeded" >&2
    exit 1
fi
printf '%s\n' "$denial" | grep -F NT_STATUS_LOGON_FAILURE
GUEST
)
    ./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n bash -euc 'eval "$(printf %s "$1" | base64 -d)"' smb-check "$script" < "$pw"
)
```

Require exit 0, with `NT_STATUS_LOGON_FAILURE` for the wrong user. Until
[B1031](../../specs/milestones/m2.md#b1031) settles the share owner, the put
is refused with `NT_STATUS_ACCESS_DENIED`: Samba maps `smbuser` to uid 1000,
while `smb-documents` belongs to 2000:2000 with mode 750.

### Observability

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ls
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --daemon_type prometheus
```

Require prometheus, alertmanager, grafana, node-exporter, ceph-exporter,
mgmt-gateway, ingress `mgmt`, loki and alloy running. Inspect daemon addresses:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --refresh
curl -k https://198.51.100.62:9443
LOKI_ENDPOINT='' # Scheme and host of the Loki daemon from orch ps, including port 3100.
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-03 -- curl --fail --silent --show-error "${LOKI_ENDPOINT:?Set LOKI_ENDPOINT from orch ps}/loki/api/v1/labels"
```

With the management gateway, cephadm serves Prometheus over mutual TLS behind
basic authentication, so read its targets through the gateway with cephadm's
Prometheus credentials, kept in a private netrc file and never printed:

```sh
(
    set -eu
    umask 077
    netrc=$(mktemp)
    trap 'rm -f -- "$netrc"' EXIT
    ./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch prometheus get-credentials \
        | python3 -I -c 'import json, re, sys; t = re.sub(r"^rhel-0[0-9]: ?", "", sys.stdin.read(), flags=re.M); v = json.loads(t[t.find("{"):]); print("machine 198.51.100.62 login %s password %s" % (v["user"], v["password"]))' > "$netrc"
    curl -k --fail --silent --show-error --netrc-file "$netrc" https://198.51.100.62:9443/prometheus/api/v1/targets \
        | python3 -I -c 'import json, sys; t = json.load(sys.stdin)["data"]["activeTargets"]; [print(x["labels"]["job"], x["scrapeUrl"], x["health"], x.get("lastError", "")) for x in t]'
)
```

Require the `ceph`, `ceph-exporter` and `node-exporter` targets `up`, and Loki
labels from daemon logs. On 9.9.1.2 the gateway's service discovery advertises
HTTPS for the haproxy, NFS and SMB metrics endpoints, which answer plain HTTP,
and lists the keepalive-only management ingress hosts as haproxy targets; those
`ingress`, `nfs` and `smb` targets stay down, a vendor limitation this run
records. The Grafana password is the `grafana-admin` Secret.

### NVMe-oF

With `ceph.services.nvmeof=true`. From `rhel-01`, with the kernel module loaded:

```sh
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo modprobe nvme-tcp
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo nvme discover -t tcp -a 198.51.100.12 -s 4420
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo nvme connect -t tcp -a 198.51.100.12 -s 4420 -n nqn.2026-01.test.example:application --hostnqn nqn.2026-01.test.example:initiator
```

Inspect the connected subsystem and namespaces before any I/O:

```sh
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n nvme list-subsys
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n nvme list -v
```

Run the I/O drill only on the fresh, dedicated `nvme-data/nvme-disk` image
from this successfully completed apply, through its trusted, ready Bootwright
gateway. Permit no concurrent consumers, device replacement or namespace
changes from discovery through cleanup. Namespace 1 must belong to the
application NQN and be exactly 1 GiB; the entire namespace must still be zero.
Never erase existing contents to make the drill pass.

The identity checks use the kernel's namespace ID described in the
[Linux NVMe sysfs ABI](https://raw.githubusercontent.com/torvalds/linux/master/Documentation/ABI/stable/sysfs-nvme)
and the controller identity returned for a namespace block device by
[nvme id-ctrl](https://raw.githubusercontent.com/linux-nvme/nvme-cli/master/Documentation/nvme-id-ctrl.txt).
They also refuse partitions, mounts, holders and existing signatures. Select
the observed namespace device from discovery, never an inferred disk number:

```sh
NVME_DEVICE='' # Namespace block-device path from the discovery output above.
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n bash -s -- "${NVME_DEVICE:?Set NVME_DEVICE from the observed application namespace}" <<'NVME_CHECK'
set -euo pipefail
umask 077
device=$(readlink -e -- "$1")
[ -b "$device" ]
sys="/sys/class/block/${device##*/}"
[ "$(cat "$sys/nsid")" = '1' ]
nvme id-ctrl "$device" -o json | python3 -c 'import json, sys; d = json.load(sys.stdin); sys.exit(0 if d["subnqn"].strip() == "nqn.2026-01.test.example:application" else 1)'
[ "$(blockdev --getsize64 "$device")" = '1073741824' ]
lsblk -Jp -o NAME,TYPE,MOUNTPOINTS "$device" | python3 -c 'import json, sys; rows = json.load(sys.stdin)["blockdevices"]; ok = len(rows) == 1 and rows[0]["name"] == sys.argv[1] and rows[0]["type"] == "disk" and not rows[0].get("children") and all(p in (None, "") for p in (rows[0].get("mountpoints") or [])); sys.exit(0 if ok else 1)' "$device"
holders=$(find "$sys/holders" -mindepth 1 -maxdepth 1 -print -quit)
[ -z "$holders" ]
signatures=$(wipefs --no-act --noheadings --output TYPE "$device")
[ -z "$signatures" ]
cmp -n 1073741824 "$device" /dev/zero

# Every identity and non-use proof above must pass before scratch or writes.
check_dir=$(mktemp -d /var/tmp/nvme-client-check.XXXXXXXX)
write_started='false'
cleanup() {
    result=$?
    trap - EXIT
    if [ "$write_started" = 'true' ]; then
        if ! dd if=/dev/zero of="$device" bs=1048576 count=1 conv=fsync,notrunc status=none; then
            printf '%s\n' 'FAIL: restoring the initially zero first MiB failed' >&2
            result=1
        elif ! cmp -n 1048576 "$device" /dev/zero; then
            printf '%s\n' 'FAIL: restored first MiB is not zero' >&2
            result=1
        fi
    fi
    rm -f -- "$check_dir/input" "$check_dir/output"
    rmdir -- "$check_dir"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
head -c 1048576 /dev/urandom > "$check_dir/input"
write_started='true'
dd if="$check_dir/input" of="$device" bs=1048576 count=1 conv=fsync,notrunc status=none
dd if="$device" of="$check_dir/output" bs=1048576 count=1 iflag=direct status=none
cmp "$check_dir/input" "$check_dir/output"
printf '%s\n' 'Namespace first-MiB write/read comparison: OK'
NVME_CHECK
```

Require exit 0, including the cleanup that restores the initially zero first
MiB. A killed process or lost connection can prevent cleanup; preserve the
outcome as unknown and inspect it before another drill. This recipe has not
been qualified by a live run.

Disconnect the authorized subsystem before testing the denied host NQN:

```sh
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n nvme disconnect -n nqn.2026-01.test.example:application
if ./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n nvme connect -t tcp -a 198.51.100.12 -s 4420 -n nqn.2026-01.test.example:application --hostnqn nqn.2026-01.test.example:denied; then
    printf '%s\n' 'FAIL: unauthorized host NQN connected' >&2
    ./bin/bootwright machine exec --context "$CONTEXT" --name rhel-01 -- sudo -n nvme disconnect -n nqn.2026-01.test.example:application
    exit 1
fi
```

Require an explicit authorization refusal; an unrelated connection error does
not prove host authorization.

### Machine file copy acceptance (B1189)

Use two disposable, SSH-ready Machines in a prepared context. Run as the ordinary
invoking account with the current build. Replace `rhel-01,rhel-02` with
their declared names. Both Machines need Linux, procfs and `/usr/bin/python3` (3.9 or newer).
Resolve host trust explicitly before a noninteractive or structured invocation.

1. Create an invoking-account-owned temporary source directory with a regular
   text file, a binary file, an empty file, an executable and a nested directory.
   Use a unique destination beneath a private directory writable by the resolved
   SSH account on each Machine.
2. Upload the source to both Machines:

   ```sh
   ./bin/bootwright machine cp --context "$CONTEXT" --name rhel-01,rhel-02 local:./copy-source remote:copy-acceptance/
   ```

   Verify bytes and ordinary permissions on each Machine through `machine exec`.
   Repeat without overwrite and verify refusal preserves existing bytes. Repeat
   with `--overwrite` and verify success.
3. Download into a new collection directory:

   ```sh
   ./bin/bootwright machine cp --context "$CONTEXT" --name rhel-01,rhel-02 --output json remote:copy-acceptance local:./copy-collected/
   ```

   Verify exactly one JSON document and an empty stderr, with both Machine rows.
   Check `copy-collected/<machine>/copy-acceptance/` for each Machine. Files must
   belong to the invoking account, including when Bootwright elevates for state.
4. Download one file from one Machine to an explicitly named local file. Verify
   that no Machine wrapper is added. Exercise an existing destination directory
   and a new destination ending in `/` as separate cases.
5. Add a source symlink and verify preflight refusal creates no destination
   payload. Try an unknown Machine, same-side operands, a missing parent and a
   file/directory conflict. Remove the source symlink before continuing.
6. Copy a large file and interrupt during streaming. Verify an executed partial
   result and exit 130, complete previously published files, and no partially
   published file. Check private staging cleanup. Repeat with one Machine's
   connection interrupted and verify the other completes and the exit is 1.
7. Repeat a structured copy with YAML. Check mode bits, binary contents, escaped
   unusual filenames and per-Machine result order. Confirm no file contents or
   credentials appear in output or retained operation logs.

The owner records acceptance and removes only these explicitly named test
artifacts. No fixture or unit result substitutes for this live acceptance.

## 5. Run the acceptance drills

Run the file and object drills when those services are enabled. The one-host
outage and replay drills are required for every run.

### MDS failover (B492)

Fail rank 0 while a client holds the mount and record the seconds the standby
takes to become active; the data stays readable and writable:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n bash -s -- "${CEPH_CONF:?Set CEPH_CONF as described above}" "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" <<'CHECK'
set -euo pipefail
umask 077
conf=$1
keyring=$2
check_dir=$(mktemp -d /var/tmp/mds-failover.XXXXXXXX)
printf 'Scratch directory on admin guest: %s\n' "$check_dir"
mkdir "$check_dir/mnt"
trap 'umount "$check_dir/mnt" 2>/dev/null || true; rm -f -- "$check_dir/secret" "$check_dir/input"; rmdir -- "$check_dir/mnt" "$check_dir"' EXIT
ceph --conf "$conf" --keyring "$keyring" auth get-key client.admin -o "$check_dir/secret" >/dev/null
path=$(ceph --conf "$conf" --keyring "$keyring" fs subvolume getpath files docs --group_name apps)
mount -t ceph ":$path" "$check_dir/mnt" -o "name=admin,secretfile=$check_dir/secret,fs=files,conf=$conf"
head -c 1048576 /dev/urandom > "$check_dir/input"
cp "$check_dir/input" "$check_dir/mnt/before"
sync
before=$(ceph --conf "$conf" --keyring "$keyring" fs get files --format json | python3 -c 'import json, sys; info = json.load(sys.stdin)["mdsmap"]["info"].values(); print(" ".join(str(d["gid"]) for d in info if d["rank"] == 0 and d["state"] == "up:active"))')
start=$(date +%s)
ceph --conf "$conf" --keyring "$keyring" mds fail files:0
now=
for _ in $(seq 1 300); do
  now=$(ceph --conf "$conf" --keyring "$keyring" fs get files --format json | python3 -c 'import json, sys; info = json.load(sys.stdin)["mdsmap"]["info"].values(); print(" ".join(str(d["gid"]) for d in info if d["rank"] == 0 and d["state"] == "up:active"))')
  if [ -n "$now" ] && [ "$now" != "$before" ]; then break; fi
  sleep 1
done
printf 'Active rank 0 changed in %s s\n' "$(( $(date +%s) - start ))"
[ -n "$now" ] && [ "$now" != "$before" ]
cmp "$check_dir/mnt/before" "$check_dir/input"
cp "$check_dir/input" "$check_dir/mnt/after"
sync
cmp "$check_dir/mnt/after" "$check_dir/input"
rm -f -- "$check_dir/mnt/before" "$check_dir/mnt/after"
CHECK
```

Then repeat `./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" fs status files` until rank 0 is `active` with one
standby again; no apply is needed.

### Object failover (B477)

Stop one RGW daemon, not its guest: with 2/2 pools a stopped guest pauses I/O on
every placement group with a replica there. The other host must keep answering
through the endpoint name and the VIP:

```sh
RGW_DAEMON='' # Daemon name from orch ps --daemon_type rgw above.
: "${RGW_DAEMON:?Set RGW_DAEMON from orch ps}"
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch daemon stop "${RGW_DAEMON:?Set RGW_DAEMON as described above}"
RGW_FAILOVER_OK="false"
if aws --endpoint-url "https://$VIP" s3api put-object --bucket s3-canary-bucket --key failover-canary --body "$OBJECT_DIR/in" &&
   aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key failover-canary "$OBJECT_DIR/rgw-failover-out" &&
   cmp "$OBJECT_DIR/in" "$OBJECT_DIR/rgw-failover-out"; then
    RGW_FAILOVER_OK="true"
else
    printf '%s\n' 'FAIL: object access during RGW outage' >&2
fi
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --daemon_type rgw --refresh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch daemon start "${RGW_DAEMON:?Set RGW_DAEMON as described above}"
[ "$RGW_FAILOVER_OK" = "true" ]
```

Retain the object-test private credentials and files until this drill finishes.
For ingress, put the canary object again, then find the host holding
`198.51.100.60` and its keepalived daemon:

```sh
aws --endpoint-url "https://$VIP" s3api put-object --bucket s3-canary-bucket --key canary --body "$OBJECT_DIR/in"
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-02,rhel-03 -- ip -4 -o addr show
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch ps --service_name ingress.rgw.objects
KEEPALIVED_DAEMON='' # Keepalived daemon on the host holding the VIP.
: "${KEEPALIVED_DAEMON:?Set KEEPALIVED_DAEMON from orch ps and the VIP host}"
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch daemon stop "${KEEPALIVED_DAEMON:?Set KEEPALIVED_DAEMON as described above}"
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-02,rhel-03 -- ip -4 -o addr show
INGRESS_FAILOVER_OK="false"
if aws --endpoint-url "https://$VIP" s3api get-object --bucket s3-canary-bucket --key canary "$OBJECT_DIR/failover-out" &&
   cmp "$OBJECT_DIR/in" "$OBJECT_DIR/failover-out"; then
    INGRESS_FAILOVER_OK="true"
else
    printf '%s\n' 'FAIL: object access during ingress outage' >&2
fi
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" orch daemon start "${KEEPALIVED_DAEMON:?Set KEEPALIVED_DAEMON as described above}"
[ "$INGRESS_FAILOVER_OK" = "true" ]
```

Require the VIP on the other host and the S3 get to succeed before starting
the daemon. Each AWS request and comparison must succeed; record a failure
before restoring a daemon, even if the restore succeeds. After both drills:

```sh
aws --endpoint-url "https://$VIP" s3api delete-object --bucket s3-canary-bucket --key canary
aws --endpoint-url "https://$VIP" s3api delete-object --bucket s3-canary-bucket --key failover-canary
rm -rf -- "${OBJECT_DIR:?Set OBJECT_DIR to the private object-test directory created above}"
```

### One-host outage

The checks run on `rhel-01`, so confirm `rhel-03` is not the admin node, then:

```sh
./bin/bootwright machine stop --context "$CONTEXT" --name rhel-03 --yes
./bin/bootwright machine list --context "$CONTEXT" --power-status
```

Run the following checks:

```sh
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" -s
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" health detail
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" mon stat
./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- sudo -n ceph --conf "${CEPH_CONF:?Set CEPH_CONF as described above}" --keyring "${CEPH_KEYRING:?Set CEPH_KEYRING as described above}" osd tree
```

Health leaves `HEALTH_OK`, one mon is out of quorum and the OSDs of `rhel-03` are
down. With 2/2 pools, I/O to placement groups with a replica there pauses until
the host returns; do not lower `min_size`. Then:

```sh
./bin/bootwright machine start --context "$CONTEXT" --name rhel-03
./bin/bootwright machine exec --context "$CONTEXT" --name rhel-03 -- uptime      # repeat until SSH answers
```

Repeat the checks until `HEALTH_OK` returns with 3 mons in quorum and every OSD
up and in. Recovery needs no apply.

### Replay

After the one-host outage, cephadm keeps that host's daemons as `host is
offline` in its daemon cache until its next refresh, up to about ten minutes,
even with `HEALTH_OK`; Bootwright's readiness reads that cache, so `diff`
reports every Ceph resource partially realized until then. Wait until
`orch ps --refresh` lists every daemon running. On the finished context these
then settle without work and show no difference:

```sh
./bin/bootwright apply --context "$CONTEXT" --yes
./bin/bootwright diff --context "$CONTEXT" --observe
```

### Recovery drill (B1118)

Use the `recovery.enabled=true` render. Start from a settled replay with all three target blocks `done`. Save
`./bin/bootwright status --context "$CONTEXT" --output json` before changing
the lab. Change only the `VERSION_ID` in the disposable `rhel-01`
guest's `/etc/os-release` to the recovery DVD's minor. Retain the original
value and independently read back the new one. This is a change to the
observed release marker. The later reinstall must actually use the matching
recovery media.

Attach one empty whole-GiB disk to the root-only `rhel-recovery-01`
outside its owned disk.
Create a one-PG Ceph pool in this context's Ceph cluster using the
administrator paths from Step 4. Verify the selected virtual disk target
and pool name are unused before the change. Keep the hand disk out of Ceph's OSD device
selection.

```sh
ceph_admin() {
    ./bin/bootwright cluster exec --context "$CONTEXT" --name ceph-e2e --node rhel-01 -- \
        sudo -n ceph --conf "$CEPH_CONF" --keyring "$CEPH_KEYRING" "$@"
}
HAND_DISK="/var/lib/libvirt/images/$CONTEXT-recovery-hand-disk.qcow2"
(
    set -e
    test ! -e "$HAND_DISK"
    test ! -L "$HAND_DISK"
    sudo qemu-img create -f qcow2 "$HAND_DISK" 1G
    sudo virsh --connect qemu:///system attach-disk "bootwright-$CONTEXT-rhel-recovery-01" "$HAND_DISK" vdz --driver qemu --subdriver qcow2 --live
)
ceph_admin osd pool create e2e-hand-pool 1
ceph_admin osd pool application enable e2e-hand-pool rbd
```

Require the pre-existing Ceph resources to be realized and wait for the new
pool's PG to be active and clean. Run the following comparison and record its
exit status. The output directory must be new or empty.

```sh
TREE_DIR="$RUN_DIR/recovery-diff"
./bin/bootwright diff --context "$CONTEXT" --observe --exit-code --color always --output-dir "$TREE_DIR"
diff_exit=$?
cat "$TREE_DIR/notes.txt"
```

Require exit `3` for observed drift. Exit `5` means an unreadable
side, and an `UNREAD` file means the tree is incomplete. Require only the
drift explained by these three observations:

1. The pinned install profile's observed minor differs for `rhel-01`.
   Require a split of `MachineInstallProfile/rhel` and the holder
   `Machine/rhel-01` to name the copy. The original profile stays on the
   other guests. This case uses `updates.policy: none`. With
   `toLatest`, a same-major minor change would instead be a note alongside
   the major projection and would leave this drill's split unproved.
2. `InfraProvider/lab-libvirt` reports an extra `vdz` disk of 1 GiB
   on the dedicated `recovery` profile.
3. `e2e-hand-pool` is observed as `unmanaged` on the owned Ceph
   cluster.

For the remaining B1111 checks, preserve the colored diff and invoke a local
comparison program with `--tool` in a separate invocation. Require it to
receive both file paths, including an empty desired side for the discovered
pool. Repeat the output-dir command over the populated directory and require
a refusal without replacing the saved trees.

```sh
cat > "$RUN_DIR/recovery-compare" <<'COMPARE'
#!/bin/sh
set -eu
test "$#" -eq 2
printf 'desired %s (%s bytes)\nreal %s (%s bytes)\n' "$1" "$(wc -c < "$1")" "$2" "$(wc -c < "$2")"
exec diff -u -- "$1" "$2"
COMPARE
chmod 0700 "$RUN_DIR/recovery-compare"
./bin/bootwright diff --context "$CONTEXT" --observe --tool "$RUN_DIR/recovery-compare"
./bin/bootwright diff --context "$CONTEXT" --observe --output-dir "$TREE_DIR"
```

Work in a private copy of the `real/` tree. Read its notes before editing.
Keep the new disk confined to its dedicated profile. For the split OS profile,
add a separate `MachineImage` for the recovery boot ISO and set
`spec.installer.anaconda.imageRef` and the hosted tree's
`fromMedia` to the matching recovery pair. Keep the original media on the
other profile. Specify the discovered pool's missing desired fields from the
notes. Give it an RBD role, the observed replication values and CRUSH rule,
and pin the PG bounds to one for this lab budget. Use the
[CephPool schema](../../specs/ceph-resources.md#cephpool). Validate the
completed tree before replacing the context's input.

```sh
RECOVERED_INPUT="$RUN_DIR/recovered-input"
cp -R -- "$TREE_DIR/real" "$RECOVERED_INPUT"
```

After completing the copy, validate and detach the individually created
disk. Keep the original image file until the domain is removed.

```sh
./bin/bootwright validate --input-dir "$RECOVERED_INPUT"
sudo virsh --connect qemu:///system detach-disk "bootwright-$CONTEXT-rhel-recovery-01" vdz --live
./bin/bootwright machine stop --context "$CONTEXT" --name rhel-01,rhel-02,rhel-03,rhel-recovery-01 --yes
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
./bin/bootwright status --context "$CONTEXT" --output json
```

Require a completed destroy and the absence of the old guests. Remove the
detached hand disk after verifying that the file is the one created above
and no domain holds it. Keep the context and its original records and apply
the completed real tree as a new operation.

```sh
./bin/bootwright context update --name "$CONTEXT" --input-dir "$RECOVERED_INPUT" --yes
./bin/bootwright apply --dry-run --context "$CONTEXT"
./bin/bootwright apply --context "$CONTEXT" --yes
./bin/bootwright status --context "$CONTEXT" --output json
./bin/bootwright diff --context "$CONTEXT" --observe --exit-code
```

Require the second apply to reach `done` and diff to exit `0`.
Before final cleanup, use the rebuilt cluster's administrator paths from
`cluster info` to read the new pool, and independently read the recovered
minor on `rhel-01` and the extra disk on `rhel-recovery-01`. Record the three target blocks, both exit statuses and the agreed
input completions in the
[Journey row](../../docs/acceptance.md#journey-row).

<a id="destroy"></a>

## 6. Destroy and clean up

Ceph retires with its three stopped hosts. Stop the guests before starting
destroy. A fresh destroy against a running target returns
`lifecycle.start-power` before it registers a removal. Once registered,
destroy may briefly start a guest to unregister it from RHSM and then prove
it off again. If removal is interrupted, repeat destroy to continue its
original plan.

```sh
./bin/bootwright destroy --dry-run --context "$CONTEXT"
if [ "$RECOVERY_ENABLED" = true ]; then
    ./bin/bootwright machine stop --context "$CONTEXT" --name rhel-recovery-01 --yes
fi
./bin/bootwright machine stop --context "$CONTEXT" --name rhel-01,rhel-02,rhel-03 --yes
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright cluster info --context "$CONTEXT" --name ceph-e2e
virsh --connect qemu:///system list --all
virsh --connect qemu:///system net-list --all
```

Require no domain, disk or network of the context to remain. Preserve the
operation logs and final status before deleting the context:

```sh
EVIDENCE_CONTEXT="$CONTEXT"
```

Complete [Preserve evidence before context purge](../README.md#preserve-evidence-before-context-purge).
Require its archive integrity and operation-log digest checks to pass, then
delete the context:

```sh
./bin/bootwright context delete --name "$CONTEXT" --purge --yes
```

Complete [Restore listener firewall](../README.md#restore-listener-firewall), then
[Remove diagnostic tools](../README.md#remove-diagnostic-tools). Only after
both succeed, delete this run's private scratch and rendered input:

```sh
rm -rf -- "${RUN_DIR:?Set RUN_DIR from step 3}" "${INPUT_DIR:?Set INPUT_DIR from step 3}"
```

## 7. Record the result

Record the release, selected service switches, build identity, every check,
the interruption drill and completed cleanup in the
[acceptance ledger](../../docs/acceptance.md). Mark success only after the
whole run passes. Keep host-specific evidence private. Shared media remains.
