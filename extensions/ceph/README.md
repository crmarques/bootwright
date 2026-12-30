# ceph

Ceph storage clusters, built with cephadm, and the pools, file systems, object gateways,
users and buckets in them. It serves `StorageCluster` and `StorageObject` with
`extension: ceph`, the community release. `ibm-ceph` extends it for IBM Storage Ceph.
The rules are in `specs/extensions/ceph/cluster.md` and `resources.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Shape | One site with three or more members, or a stretch cluster: two sites with the data and an arbiter at a third |
| Services | `mon`, `mgr`, `osd`, `mds`, `rgw`, `ingress`, `mgmt-gateway`, `prometheus`, `grafana`, `alertmanager`, `node-exporter`, `ceph-exporter` |
| Disks | Whole SAS, SATA and NVMe disks by WWN, one OSD on each, also encrypted, with the keys in the monitors |
| Pools | Replicated: 3 copies, in a stretch cluster always 4 |
| Object storage | One gateway for each cluster, S3 over TLS, users of a directory (LDAP), temporary credentials (STS) |
| Dashboard | Local administrator, and sign-on through an identity provider |
| Capture | The fields that `reads` lists. A password, a certificate, the gateway name and `bootstrapMachineRef` cannot be read. |
| Not | A change of a finished cluster, updates, erasure coding, quotas, bucket policies, CephX users, OSD keys in a TPM, separate disks for metadata, NFS, SMB, iSCSI, NVMe-oF, mirroring |

The smallest cluster has three members with one disk each:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: StorageCluster
metadata:
  name: store

spec:
  extension: ceph

  nodes:
    - machineRef: store-01
      labels:
        - _admin
        - mon
        - mgr

    - machineRef: store-02
      labels:
        - _admin
        - mon
        - mgr

    - machineRef: store-03
      labels:
        - mon

  networks:
    publicRefs:
      - storage

  registry:
    registryRef: quay

  ssh:
    keyPairRef: store-ssh

  adminRef: store-admin

  config:
    release:
      daemonImage: ceph/ceph:v20.2.6
      hostPackageVersion: 20.2.6-0.el9

    bootstrapMachineRef: store-01

    services:
      - service_type: mon
        placement:
          label: mon

      - service_type: mgr
        placement:
          label: mgr

      # The same for store-02 and store-03, each with its own disks.
      - service_type: osd
        service_id: store-01
        placement:
          hosts:
            - store-01.machines.example.test
        spec:
          data_devices:
            paths:
              - /dev/disk/by-id/wwn-0x5000c500000000d1
```

## What it needs

- Members with RHEL 9 or a rebuild of it, with working package repositories of the
  system. Each has its full DNS name as host name, and its time is in sync.
- DNS: every member resolves the full name of every other one. The name of a gateway
  resolves to the virtual IP of its ingress. Bootwright makes no record.
- OSD disks in `dataDisks` of the Machine, with `wwn`. They are blank, or said
  `onInstall: overwrite` already when the machine was installed: a finished one no
  longer takes that. Then clear a disk by hand, when nobody needs what is on it:
  `lsblk`, `pvs` and `wipefs --no-act <disk>` show it, `vgremove --force <group>` and
  `wipefs --all <disk>` remove it.
- From each member with a manager, SSH to all members. When `security.ssh` of a
  `MachineOS` has `allowedCIDRs` or `allowedMachineRefs`, name these machines there.
- A way from each member to the package repository and to the registry, direct or
  through a proxy without a login. A mirror counts when its Registry is the one in
  `registry`.
- firewalld on the members with a manager, for the sign-on.
- For the pages of `bootwright runbook`: `curl`, `gpg` and `jq` on the controller.

Without `config.packageRepository`, the package `cephadm` comes from
`https://download.ceph.com/rpm-<version>/<system>/noarch`, checked with
`https://download.ceph.com/keys/release.asc`. `<system>` is the end of
`hostPackageVersion`, for example `el9`. Declare the field for a mirror or for a key
that you want to give yourself.

### The images of a release

The program `cephadm` of a release knows the other images that belong to it. Run it as
`root` on a machine with podman. It needs no network:

```
cephadm list-images
```

A line such as `mgr/cephadm/container_image_haproxy = quay.io/ceph/haproxy:2.3` gives
the field `haproxy` of `config.auxiliaryImages`. Its value is the name without the
registry and the `repositoryPrefix`. This command gives the digest of an image, after a
login to the registry:

```
skopeo inspect --format '{{.Digest}}' docker://quay.io/ceph/haproxy:2.3
```

An image with the tag `latest` needs its digest (CEPH-83). A cluster that runs shows the
digests in `container_image_digests` of `ceph orch ps --format json`.

## Owner mark

In the cluster itself, in the store `ceph config-key`:

| Entry | Holds |
| --- | --- |
| `owner/StorageCluster/<name>` | The owner mark |
| `owner/<Kind>/<name>` | The owner mark and the native id: number of the pool, id of the file system, the zone or the bucket |

Each member has the mark in `/etc/bootwright/storage-cluster.json`, from its preparation
until its removal. The record holds the FSID and the list of OSD disks. They prove what
is ours on a host when the cluster does not answer.

## Without Bootwright

Nothing in the cluster needs Bootwright. The daemons start with their hosts, as
`systemd` units. Run each command on a member with the label `_admin`, in
`cephadm shell`. After a change of a declared thing, run `bootwright capture`. After a
new password, key or certificate, first run `bootwright secret set`.

| Task | How |
| --- | --- |
| Look | `ceph -s`, `ceph health detail`, `ceph orch ps`, `ceph osd tree`, `ceph log last 100 info cephadm` |
| Work on one host | `ceph orch host maintenance enter <host>`, then `exit` |
| Stop and start all on a host | `systemctl stop ceph-<fsid>.target`, then `start` |
| New password | `ceph dashboard ac-user-set-password <user> -i <file>`; `ceph orch prometheus set-credentials -i <file>`, the same for `alertmanager`; Grafana in its own web page |
| New login of the registry | On each member `podman login --authfile /etc/ceph/podman-auth.json <registry>` |
| New certificate of an ingress | `ceph orch ls --service_name ingress.<id> --export`, change `ssl_cert` and `ssl_key`, `ceph orch apply -i <file>`, `ceph orch reconfig ingress.<id>` |
| New certificate of the `mgmt-gateway` | The same, but remove the service with `ceph orch rm` before you apply it. It keeps the first certificate. |
| New bind password or STS key | Change the `rgw` service, apply it, then `ceph orch redeploy rgw.<id>`. A reconfigure is not enough. |
| New key of an object user | `radosgw-admin key create --uid <user> --gen-secret`, then `key rm` for the old one |
| Update | Read the notes of the release. `ceph orch upgrade start --image <image>`, `ceph orch upgrade status`. Then the package `cephadm` on each host, and `ceph config set mgr mgr/cephadm/container_image_<name> <image>` with `ceph orch redeploy` for each auxiliary service. |
| Update with a sign-on | Before it, compare the template `external_server.conf` in the new image, make the changes of CEPH-170 there, and store it with `ceph config-key set mgr/cephadm/services/mgmt-gateway/external_server.conf -i <file>`. Without them, a user who signed in can become administrator. |
| OSDs that somebody made with `tpm2: true` | Give each one a second key before the next restart or update: [the commands](../../knowledge_base/ceph/osds-with-tpm2.md). |
| Replace a disk | `ceph orch osd rm <id> --replace --zap`, change the disk, put its new WWN into the `osd` service and apply it. In the input files, write it into `dataDisks` of the Machine and into the `osd` service. |
| Replace a host | [Below](#replace-a-host) |
| Replace the arbiter | The new machine needs another name: Ceph does not let its arbiter go. Make it a member with the steps 2 and 4 [below](#replace-a-host), run `ceph mon set_new_tiebreaker <short name>`, and then take the old host out. |
| Restore | Ceph has no backup of itself. Copy the data to another system. A lost cluster is built again, empty, by `bootwright apply`. |

Files with an exported service hold private keys and passwords. Delete them after use.

### Replace a host

The new machine takes the name of the old one, and gets from a member that lives what every
member has. These commands ran against a simulated cluster, and never on a real one.

1. When the old host still works, empty it with `ceph orch host drain <host>`, and wait
   until `ceph orch ps <host>` shows nothing.
2. Install the new machine. Write the serial number of its root disk and the addresses of its
   ports into the input files. The data disks are those of the old machine, and blank. With
   others, [more has to be done](#with-other-data-disks). It is no member yet:

   ```sh
   bootwright forget --name Machine/ceph-03
   bootwright apply
   ```

3. Take the old host out of the cluster: `ceph orch host rm <host> --offline --force`. From
   now on, run no `bootwright capture` until step 6: it could take the host out of the
   input files.
4. Make the new machine a member. Write these commands into a file on the controller, change
   the values at the top, and start it with `bash`. When it ends with an error, it can start
   again.

   ```sh
   good=ceph-02 # the Machine of a member that lives and has the label `_admin`
   new=ceph-03 host=ceph-03.machines.example.test address=198.51.100.13 labels=mon,osd
   site=dc1 # only for a monitor of a stretch cluster, else empty

   set -euo pipefail
   on() { bootwright ssh --name "$1" -- "$2"; }
   ceph() { on "$good" "sudo cephadm shell -- ceph $*"; }

   # What every member has. It is no error when one of these files is missing.
   on "$good" 'cd / && sudo tar --ignore-failed-read -c etc/yum.repos.d/ceph-cluster.* \
     etc/containers/containers.conf.d/90-ceph-cluster.conf etc/containers/certs.d \
     etc/ceph/podman-auth.json etc/firewalld/policies/ceph-cluster.xml \
     etc/sudoers.d/ceph-cluster etc/sysctl.d/89-ceph-cluster.conf \
     etc/bootwright/storage-cluster.json' |
     on "$new" 'sudo tar -C / -x && sudo firewall-cmd --reload'
   version=$(on "$good" "rpm -q --queryformat '%{VERSION}-%{RELEASE}' cephadm")
   on "$new" "sudo env ACCEPT_EULA=yes dnf --assumeyes install \
     cephadm-$version podman lvm2 cryptsetup"
   on "$new" 'sudo install -d -m 0750 /var/log/ceph &&
     sudo install -m 0600 /dev/null /var/log/ceph/cephadm.log'

   # The account that the cluster uses.
   user=$(ceph cephadm get-user) key=$(ceph cephadm get-pub-key)
   on "$new" "getent passwd $user > /dev/null || sudo useradd --create-home $user"
   on "$new" "sudo install -d -m 0700 -o $user ~$user/.ssh &&
     echo '$key' | sudo tee ~$user/.ssh/authorized_keys > /dev/null &&
     sudo restorecon -R ~$user/.ssh"

   if [ -n "$site" ]; then # in stretch mode, a monitor must know its site when it starts
     ceph orch ls --service_name mon --export --format json |
       jq --arg host "$host" --arg place "datacenter=$site" \
         '.[0] | .spec.crush_locations[$host] = [$place]' | ceph orch apply -i -
   fi
   ceph orch host add "$host" "$address" --labels "$labels"
   ```

5. The host gets its daemons, and an OSD on each disk that the `osd` service names. In a
   stretch cluster, wait until `ceph osd tree` shows the host, then put it at its site:
   `ceph osd crush move <short name> root=default datacenter=<site>`.
6. With a sign-on, each host with a manager lets only known addresses in at port 8443. When
   the address is new, write it into `/etc/firewalld/policies/ceph-cluster.xml` there, and
   run `firewall-cmd --reload`. When `ceph -s` is healthy again, `bootwright capture --check`
   finds no difference.

#### With other data disks

The `osd` service names each disk. So the input of the finished cluster changes too, and
`apply` refuses every work (`build.locked`) until `bootwright capture` took it over:

1. Run the `forget` of step 2. Then take the old host and its service out of the cluster:
   `ceph orch host rm <host> --offline --force`, `ceph orch rm osd.<service_id> --force`.
2. Write the new numbers into `dataDisks` of the Machine and into the `osd` service. Commit
   them, and run `bootwright capture`. A stretch cluster is not ready now, because its sites
   are not equal, so the input stays as you wrote it. In another cluster, `capture` takes
   the host and its service out of the input files.
3. Run the `apply` of step 2, and go on with step 4. Then give Ceph the new `osd` service
   with `ceph orch apply -i`, and go on with step 5.
4. When `capture` took them out, write the host and its service back before step 6, commit
   that, and run `bootwright capture` again.

## What `destroy` leaves

- On each member: the packages, the images, the account of `ssh`, and ports that cephadm
  opened in firewalld. The log `/var/log/ceph/cephadm.log` goes with the cluster, and
  its folder when nothing else is in it.
- The Machines, with their system.
- An OSD disk that somebody added later and that no `capture` took over. `destroy` stops
  and names it.
- An OSD disk that its member no longer has, or that others use since, with everything
  on it. `destroy` names it and goes on.
- A member that is no longer of this cluster, because somebody took it out and others
  use it. `destroy` names it and changes nothing there.
- Values that cephadm set in the running kernel, until the next restart.
- On the bootstrap host, the line in `/root/.ssh/known_hosts` with its own host key.
  `cephadm` writes it.
- Of a removed `FileSystem`: its pools and the `mds` service. Before you apply it again,
  destroy its two pools too: Ceph takes no pool with data for a new file system.
- Of a removed gateway: the declared data pool.

Everything stored in the cluster is lost.

## Known limits

- The monitors keep the keys of encrypted OSDs as readable text for `root`. So the
  system disk of every host with a monitor must be encrypted too, also that of an
  arbiter that others installed. Bootwright warns when it is not (CEPH-210).
- `tpm2: true` for OSDs is refused (CEPH-206). `ceph-volume` binds the only key to the
  registers 9 and 12 of the TPM, and 9 changes with each new kernel. Before the option
  comes back, each volume needs a second key outside of its host, and register 7.
- With FIPS, `apply` refuses an image whose manager cannot work with certificates in
  FIPS mode, when a `mgmt-gateway` or an ingress with TLS is declared (CEPH-208). The
  community releases 20.2.1 and 20.2.6 have this fault:
  [what to look for](../../knowledge_base/ceph/fips-mode.md).
- Newer builds, such as 20.2.6, make only CephX keys of the type `aes256k`. The kernel of
  RHEL 9.8 mounts a file system with one, but not in FIPS mode. There a client needs a
  key of the older type:
  [the commands and their price](../../knowledge_base/ceph/fips-mode.md).
- The manager of cephadm does not check the SSH host keys of the members. Somebody who
  can take over the address of a member can pose as it. Use a network that you control.
- Ceph keeps some secrets as plain text in its service documents: the first Grafana
  password, the private keys of the certificates, the client secret of the sign-on, the
  bind password and the STS key. Everyone with the right to read hosts in the dashboard
  can see them. Use a bind account with few rights.
- A host that somebody adds by hand and that runs a manager does not refuse 8443/tcp.
  With a sign-on, set the firewall rules there first ([Replace a host](#replace-a-host)).
- On a member, the log folder of Ceph is for `root` only, and a container without a log
  driver of its own logs nothing: its output comes back to the caller. A member that
  others add does not get these settings ([Replace a host](#replace-a-host)).
- What is built later finds a gateway at the port of its build. When somebody changes
  `frontend_port` by hand, `capture` takes the new one into the input, but the facts
  `port` and `objectGateway` stay. So `fdf-external-ceph` on one more cluster looks at
  the old port and stops. Give the ingress the old port back before that.
- `destroy` refuses a cluster with a host that no object describes. When the cluster
  gives no answer, nobody can name such a host, and a note of `destroy` says so. Look at
  `ceph orch host ls` while it still answers.
- After a power cut or a killed controller during the removal of a pool, the monitors
  can go on to allow the deletion of pools. Take that back with
  `ceph tell mon.* config unset mon_allow_pool_delete`. The next `destroy` or a restart
  of the monitors also does.
- Without a sign-on, the login of Grafana behind the `mgmt-gateway` can fail with
  `origin not allowed`, or lose its session. Declare `dashboard.oidc`, or
  `anonymous_access: true` for the `grafana` service.

## Vendor tools and APIs

| Used for | Tool | Document |
| --- | --- | --- |
| Build and removal | `cephadm bootstrap`, `cephadm rm-cluster` | [Deploying a cluster](https://docs.ceph.com/en/latest/cephadm/install/), [Operations](https://docs.ceph.com/en/latest/cephadm/operations/) |
| Hosts and services | `ceph orch apply` | [Hosts](https://docs.ceph.com/en/latest/cephadm/host-management/), [Services](https://docs.ceph.com/en/latest/cephadm/services/), [OSD](https://docs.ceph.com/en/latest/cephadm/services/osd/), [RGW and ingress](https://docs.ceph.com/en/latest/cephadm/services/rgw/), [Monitoring](https://docs.ceph.com/en/latest/cephadm/services/monitoring/), [Management gateway](https://docs.ceph.com/en/latest/cephadm/services/mgmt-gateway/) |
| Clearing a disk | `ceph-volume lvm zap` | [zap](https://docs.ceph.com/en/latest/ceph-volume/lvm/zap/) |
| Two sites | `ceph mon enable_stretch_mode` | [Stretch mode](https://docs.ceph.com/en/latest/rados/operations/stretch-mode/) |
| Pools, file systems | `ceph osd pool`, `ceph fs` | [Pools](https://docs.ceph.com/en/latest/rados/operations/pools/), [CephFS](https://docs.ceph.com/en/latest/cephfs/administration/), [Subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/) |
| Gateway, users, buckets | `radosgw-admin`, S3 | [Zones](https://docs.ceph.com/en/latest/radosgw/multisite/), [Users](https://docs.ceph.com/en/latest/radosgw/admin/), [LDAP](https://docs.ceph.com/en/latest/radosgw/ldap-auth/), [STS](https://docs.ceph.com/en/latest/radosgw/STS/), [S3](https://docs.ceph.com/en/latest/radosgw/s3/) |
| Dashboard | `ceph dashboard` | [Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/), [oauth2-proxy](https://docs.ceph.com/en/latest/cephadm/services/oauth2-proxy/) |

## Not proved yet

In December 2026 this version built the community releases 20.2.1 and 20.2.6 on three
virtual hosts with RHEL 9.8: every service and object, encrypted OSDs, S3 over TLS and a
mounted file system. The removal ran there too, also after the controller lost its power
in the middle of it. So did a new build with the same FSID after a try that was cut, and
a start of all hosts together after a power cut. Earlier versions of Bootwright built
IBM Storage Ceph 9.9.1 with the same steps, also on physical machines. These parts never
ran on a real cluster:

- A stretch cluster with this version: host documents without `location`, and the
  arbiter in another network that only step 5 adds.
- Clearing a physical NVMe disk with `ceph-volume`. The lab cleared emulated ones, also
  with encrypted OSDs.
- `cgroupfs` as the way out of CEPH-178, and `dnf` through a proxy that opens TLS.
- FIPS as a whole. The lab built all parts with 20.2.6 on RHEL 9.8 in FIPS mode, also
  the encrypted OSDs and the algorithm list for the SSH of the manager. But first it
  corrected the fault of CEPH-208 in the running managers. No image without the fault
  ran. The check of the image ran alone on such a host, with the fault and without it,
  but not yet as a part of `apply`.
- Sign-in with LDAP and STS against a real directory.
- The sign-on of the dashboard with a real provider, such as Keycloak. The lab had a
  small one of its own. The changes of the template depend on the exact text of the
  image.
- The kernel of OpenShift nodes with keys of the type `aes256k`
  ([key types](../../knowledge_base/ceph/cephx-key-types.md)).
- The number of placement groups with many `bulk` pools on few disks.
- The runbook followed by a person on real hosts. The tests paste it into a real `bash`,
  against a made-up Ceph. It clears disks before the bootstrap, and `apply` after it: no
  `ceph-volume` ran so early on a real host. Only the request that makes a bucket also
  ran on a real gateway, with the `curl` 7.76.1 of RHEL 9.
- The login file `/etc/ceph/podman-auth.json`: cephadm uses it, but no document says so.
  Test it with each new release.
- What `cephadm rm-cluster` leaves on a host. No complete list exists.
