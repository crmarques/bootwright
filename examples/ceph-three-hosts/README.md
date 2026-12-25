# Ceph on three hosts

The smallest storage that is useful: S3 storage for applications, on three physical
hosts. Each object has a copy on each host. One host can fail, and the storage goes on.
There is no Kubernetes and no Git server.

```
 application ──► https://s3.example.test      192.0.2.20
                          │                   (moves to a host that works)
         ┌────────────────┼────────────────┐
     ┌───┴────┐       ┌───┴────┐       ┌───┴────┐
     │ceph-01 │       │ceph-02 │       │ceph-03 │    RHEL 9.8, Ceph 20.2.1
     │ .11    │       │ .12    │       │ .13    │    2 data disks each
     └────────┘       └────────┘       └────────┘
```

| Object | What it is |
| --- | --- |
| `StorageCluster/ceph` | The cluster. It uses the free images of the Ceph community. |
| `StoragePool/objects` | The place for the content of all buckets |
| `ObjectGateway/s3` | The S3 address |
| `ObjectUser/app`, `Bucket/app-data` | A user for your application, and its first bucket |

## What you must have

- A **controller**: the host on which you run Bootwright. It has Fedora or
  RHEL 9, the address `192.0.2.10` and the port 8443 free. For each host that installs,
  it needs about 5 GB of free disk.
- Three hosts, switched off. Each has a hardware controller with Redfish, one disk of at
  most 960 GB for the system, and two empty data disks. All disks must be blank.
- A way from the controller to the hardware controllers, and from them and the hosts to
  the controller.
- DNS names for the three hosts and for `s3.example.test`, before the build.
- A Red Hat Satellite with an activation key for RHEL 9.8, and a time server.
- The file "Boot ISO" of RHEL 9.8 from the Red Hat Customer Portal.
- A way from the hosts to `quay.io` and `download.ceph.com`.

## Change before you use it

| Where | What |
| --- | --- |
| All files | Names, addresses, MAC addresses. `example.test` is no real domain. |
| `infra/network-configs/one-port.yaml` | The name of the network port, `eno1`. It is also in `infra/hosts/` and `infra/machines/`. |
| `infra/machines/ceph/` | Serial number, WWN and size of each data disk. `bootwright machine inspect` shows them. |
| `clusters/ceph/cluster.yaml` | The same WWNs again. Also the full DNS name of each host. |
| `infra/os/rhel.yaml` | Where the boot image is, and its `sha256`. The zeros are invented. |
| `infra/providers/hardware.yaml` | `verification: unverified` means: the host does not check from whom it gets its boot medium. The medium holds secrets, so use a network that nobody else can reach. Remove the block `config` when your hardware can check it. |

Check also the tags of `haproxy` and `keepalived` in `clusters/ceph/cluster.yaml`. They
must exist at `quay.io/ceph`.

## Build it

Copy this folder to a place of your own and make it a Git repository. Bootwright reads
what you committed.

```
cp -r ceph-three-hosts ~/storage
git -C ~/storage init
git -C ~/storage add .
git -C ~/storage commit -m "First input"

bootwright controller install
bootwright validate --repository ~/storage
bootwright context init --name storage --repository ~/storage
bootwright context use --name storage
```

Give the five values that only you know. Bootwright makes all others. A command without
`--from-file` asks for the value.

```
bootwright secret set --name bmc-credentials
bootwright secret set --name bmc-ca-bundle --from-file bmc-ca.crt
bootwright secret set --name satellite-organization
bootwright secret set --name satellite-activation-key
bootwright secret set --name satellite-ca-bundle --from-file satellite-ca.crt
bootwright secret list
```

Look at the plan, then build. `plan` changes nothing. `apply` asks before it starts.

```
bootwright plan
bootwright apply
bootwright status
bootwright export --to storage.backup
```

When a part fails, correct the cause and run `apply` again. Finished parts stay.

| Part | Time |
| --- | --- |
| RHEL on one host | About 10 minutes in a virtual machine. Physical hosts take longer. |
| Ceph disks | About 21 seconds for each disk, one host after the other |
| The rest | Not measured |

## Use it

Your application needs the address, the key of the user, and the authority that signed
the certificate:

```
bootwright secret reveal --name app-access-key --part username
bootwright secret reveal --name app-access-key --part password
bootwright secret reveal --name s3-tls --part ca.crt
```

## After the build

There is no Git here, so there is no hand-over. Ceph runs without Bootwright.

- Change it with the tools of Ceph. `ceph-01` has them: `sudo cephadm shell`.
- `bootwright capture` then writes the new values into your input files.
- The certificate of the S3 address has an end date. `bootwright secret list` shows it.
- Keep the file of `export`, its passphrase and your input repository at another place.
  With them, a new controller can go on.
- `bootwright destroy --all` removes everything, also the data.

This example never ran on real hosts.
