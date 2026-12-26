# One server

RHEL on one physical host, and nothing else. It is the smallest thing that Bootwright
builds. Use it to try your hardware, your network and your Red Hat Satellite before you
build a cluster.

```
 controller ──────► hardware controller (Redfish) ──► server-01     RHEL 9.8
 192.0.2.10:8443 ◄────── takes the boot medium ───────┘ 192.0.2.11
```

## What you must have

- A **controller**: the host on which you run Bootwright. It has Fedora or RHEL 9,
  SELinux in enforcing mode, the address `192.0.2.10` and the port 8443 free. Do not take
  one on which an older Bootwright looks after a platform.
- One server that nobody needs, switched off, with a hardware controller that speaks
  Redfish. The disk for the system must be blank.
- A way from the controller to the hardware controller, and from it and the server to the
  controller.
- A Red Hat Satellite with an activation key for RHEL 9.8, a DNS server and a time server.
- The file "Boot ISO" of RHEL 9.8 from the Red Hat Customer Portal.

## Change before you use it

| Where | What |
| --- | --- |
| All files | Names and addresses. `example.test` is no real domain. |
| `infra/hosts/server-01.yaml` | The address of the hardware controller, and all network ports with their MAC addresses |
| `infra/machines/server-01.yaml` | The disk for the system: `wwn` and `sizeBytes`. `bootwright machine inspect` shows them. |
| `infra/network-configs/one-port.yaml` | The name of the network port, `eno1`. It is also in the two files above. |
| `infra/os/rhel.yaml` | Where the boot image is, and its `sha256`. The zeros are invented. |
| `infra/providers/hardware.yaml` | `verification: unverified` means: the server does not check from whom it gets its boot medium. Use a network that nobody else can reach. Remove the block `config` when your hardware can check it. |

## Prepare: nothing changes on the server

Copy this folder to a place of your own and make it a Git repository. Bootwright reads
what you committed.

```
cp -r one-server ~/one-server
git -C ~/one-server init
git -C ~/one-server add .
git -C ~/one-server commit -m "First input"

bootwright controller install
bootwright validate --repository ~/one-server
bootwright context init --name one --repository ~/one-server
bootwright context use --name one
```

Give the five values that only you know. Bootwright makes the others. A command without
`--from-file` asks for the value.

```
bootwright secret set --name bmc-credentials
bootwright secret set --name bmc-ca-bundle --from-file bmc-ca.crt
bootwright secret set --name satellite-organization
bootwright secret set --name satellite-activation-key
bootwright secret set --name satellite-ca-bundle --from-file satellite-ca.crt
```

Now ask the hardware, and compare:

```
bootwright machine inspect --name server-01
bootwright plan
```

Go on only when all of this is true:

- Each MAC address is the declared one. By them Bootwright knows the server.
- The declared disk is there, with this size, and nobody needs what is on it.
- The power is off, and no medium is in.

When you change a file, commit it and look again.

## Build it

```
bootwright apply
bootwright status
bootwright ssh --name server-01 -- cat /etc/redhat-release
```

`apply` shows which disk it writes, and asks. The installer looks at the disk again. When
it is not blank, or is not the declared one, the installer stops before it writes. RHEL
took about 10 minutes in a virtual machine. A physical server takes longer.

You can press Ctrl+C. Run `apply` again, and it goes on. When it fails, `bootwright logs
--name Machine/server-01` shows what happened.

## Try it once more

These commands show that a build can be repeated. The second one removes the system.

```
bootwright apply
bootwright destroy --all
bootwright apply
```

The first `apply` says that nothing is to do. `destroy` clears the labels of the disk, but
old data can still be read from it.

Whether the server turns itself on after a power failure is a setting of its firmware.
Bootwright does not change it.

The same install ran on virtual machines, behind stand-ins for the hardware controller
and for the Satellite. It never ran on a real host with this version.
