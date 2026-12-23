# Storage

- **Area:** `state` (rules `STATE-n`)
- **Owns:** Every place where Bootwright keeps something: on the controller
  and on a machine, its access, its life, and whether a backup holds it
- **Related:** [state](state.md), [operations](operations.md),
  [secrets](../trust/secrets.md), [recovery](recovery.md),
  [uninstall](../infra/controller-uninstall.md)

## Model

Five questions decide where something is kept:

| Question | Place |
| --- | --- |
| Did a person decide it? | Git: `blueprint` and the GitOps repositories. The controller holds copies. |
| Did the administrator of the controller decide it, for all contexts? | `/etc/bootwright` |
| Must Bootwright remember it? | `/var/lib/bootwright`, the **store** |
| Does it run or serve on the controller for a platform? | `/var/lib/bootwright-hosted`, the **hosted root** |
| Is it needed only while something runs? | `/var/lib/bootwright-staging` or `/run` |

So the store can be backed up without what runs beside it, a hosted service
survives a problem of the store, and the last row can always be deleted.

### The controller

```
/etc/bootwright/                          written by the administrator only
├── tools.json                            signers, approvals, revocations
├── trust/{signers,rpm}/                  public keys of vendors
├── fenced/<context-id>/                  fencing files
└── approvals/<context-id>/               approvals of a second person

/var/lib/bootwright/                      the store, shared by all contexts
├── .bootwright                           proof that the folder is Bootwright's
├── installation.json                     the build that prepared this host
├── runtime-<id>/                         the Ansible runtime of that build
├── claims.json                           which context drives which hardware
├── controller-packages.json              host packages that Bootwright added
├── selected/<user id>                    the context that an account chose
├── policies/<context-id>.yaml            who may open a session
├── catalog/{addons,extensions,artifacts}/   added packages and media
├── catalog/trees/<sha256>/               unpacked packages            (cache)
├── tools/<name>/<version>/               client programs              (cache)
└── contexts/<context>/                   one environment
    ├── id                                the context id
    ├── records, records.pending          what each step asked, did, proved
    ├── keyring, key-<sha256>             encrypted secret values, their key
    ├── hosts                             host keys of machines
    ├── layers/<repository>.git           copies of the Git repositories
    ├── recovery/                         recovery points and their evidence
    ├── activity.jsonl                    changes and sessions outside operations
    └── operations/<operation-id>/
        ├── operation.json                the operation record
        ├── log.jsonl                     its events
        └── <step-id>/attempt-<n>.output  the words of the vendor's tool

/var/lib/bootwright-hosted/<context>/     what a platform uses here
├── services/<kind>/<name>/               data of a managed service
├── machines/<name>/, clusters/<name>/    media and work of an install
└── <extension>/<name>/                   other parts of an implementation

/var/lib/bootwright-staging/runs/         scratch of one call
/run/bootwright/                          private files of one call, in memory
/var/log/bootwright/                      activity.jsonl, output of packages
```

A lock is an empty file `<name>.lock` beside what it protects.

### A machine

| Place | Holds | Life |
| --- | --- | --- |
| `/var/lib/bootwright-machine/<extension>/<kind>-<name>/` | What an implementation must find again on that machine: an owner mark, a receipt, a file that vendor software reads. | Until the object is removed. Nothing there runs (ARCHITECTURE-9). |
| `/run/bootwright/` | Private files of one attempt. | Until the attempt ends (ARCHITECTURE-6). |
| `/var/lib/bootwright-hosted/<context>/` | On a machine that carries a managed service: as on the controller. | Until the service is removed. |

Everything else is where the vendor's software expects it. On a controller that
is also a target, these places lie beside the store and never in it.

### One call

| What | The call sees it in | Kept where | Until |
| --- | --- | --- | --- |
| Request, lent secrets and files | `/run/bootwright/lent`, read-only | Memory of the controller | The call ends. |
| Scratch (`work`) | `/run/bootwright/work` | Staging | The call ends. |
| Outputs (`outputs`) | `/run/bootwright/outputs` | Staging | The core has read them. |
| A file that an output names, such as a boot medium | Lent to each later call that takes it | Hosted root, below the Machine or the cluster | [DATAFLOW-5](dataflow.md) |
| A secret output | Lent to each call that may read it | Keyring | [SECRETS-25](../trust/secrets.md) |
| Evidence and `state` | `record` of the next request | `records` | The object is removed. |
| What must stay on a machine | `folder` of that host in the request | That machine, as above | The object is removed. |

### Handed to the vendor's software

These parts lie where that software looks for them. They carry the owner mark.

| On the controller or a machine | Used by |
| --- | --- |
| `/etc/containers/systemd/bootwright-*`, `/etc/systemd/system/bootwright-*` | systemd and podman |
| `/etc/firewalld/services/bootwright-*.xml` | firewalld |
| `/etc/NetworkManager/system-connections/bootwright-*`, `/etc/bootwright-routing/` | NetworkManager and nftables |
| A folder that an extension names in its spec, such as one for disk images | That product |

### Access, backup and removal

| Place | Access | In a [backup](recovery.md) | Removed by |
| --- | --- | --- | --- |
| `/etc/bootwright` | Root writes. Bootwright only reads it, except through `controller trust`. | no | The administrator |
| The store | Folders `0700`, files `0600`, root (CONTROLLER-13) | see below | `controller uninstall` |
| `contexts/<context>` | As the store | All but logs and retained output (STATE-52) | `context delete`; logs and retained output also by `logs delete` (STATE-122) |
| `claims.json`, `policies` | As the store | no: they belong to this host | `context delete` releases the entries of the context |
| `catalog` | As the store; `trees` are readable by the account of a call | Small packages whole, large media by digest (STATE-52) | `catalog ... delete` |
| Caches | As `trees` | no | Anyone with root, at any time (STATE-115) |
| `/var/log/bootwright` | Files `0600`, root (CONTROLLER-13) | no | `logs delete --controller`, `controller uninstall` |
| Hosted root | As the service needs | no: data of a service has its own backup | `destroy` of the object |
| Staging, `/run/bootwright` | The account of the call | no | The end of the call, or the next command (ARCHITECTURE-14) |

## Rules

- **STATE-114** Bootwright MUST keep nothing outside the places of this file,
  except what it hands to the vendor's software on the controller, such as a
  unit file or a container. Those parts carry the owner mark, and `leftovers`
  finds them (EXTENSIONS-17).
- **STATE-115** Bootwright MUST be able to make each place marked `cache`
  again, with the same digest. A missing cache never changes a decision.
- **STATE-116** An implementation MUST keep files on a machine only in the
  `folder` that the request names for that host (PROTOCOL-15), and on the
  controller only in `work`, `outputs` and, when the controller is that host,
  the `folder`. It never writes to the store. The core forms each path of this
  file from the context, the extension, the kind and the name, and makes the
  folder before the first call that changes the object. An implementation
  never forms a path from text that a person wrote.
- **STATE-117** A name that is part of a path MUST be a DNS label or be
  escaped, so that no name leaves its folder or meets another one.
- **STATE-118** Before the first effect of an operation, Bootwright MUST check
  that the file systems of the store and of the hosted root have the space
  that the plan needs: 1 GiB for the store, the size of each download, and for
  each medium that the plan makes twice the size of the image that it starts
  from. Else it refuses (`state.no-space`) and names the file system, the free
  and the needed bytes, and what `catalog`, the caches and the logs of each
  context and of the controller use. What a managed service will hold later is
  not counted, and the plan says so.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.no-space` | refused | STATE-118 | Free space on the named file system, for example with `bootwright logs delete` (with `--controller` for the logs of the controller) or `bootwright catalog artifact delete`, or delete the named caches. Then run the command again. |
