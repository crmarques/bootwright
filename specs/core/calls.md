# Calls

- **Area:** `calls` (rules `CALLS-n`, codes `calls.*`)
- **Owns:** The interfaces, the flows that use them, and how the core runs one
  operation of an extension or one program of an add-on
- **Related:** [extensions](extensions.md), [build](../lifecycle/build.md),
  [add-ons](../gitops/addons.md), [safety](../lifecycle/safety.md)

## Model

The core knows types, no products. For each type an **interface** says what the
core may ask. An extension answers with one Python module per interface, and each
operation is one function of it.

| Interface | Serves | Its operations beside `validate`, `read` and `remove` |
| --- | --- | --- |
| `MachineProvider` | `Machine` | `create`, `start`, `eject`, `power` |
| `MachineOS` | `Machine` with `spec.os.install` | `media`, `wait`, `create` |
| `ArtifactServer` | `ArtifactServer` | `create` |
| `KubernetesCluster` | `KubernetesCluster` | `media`, `wait`, `create` |
| `StorageCluster` | `StorageCluster` | `create` |
| `StorageObject` | Each object inside a storage cluster | `create` |
| `GitServer` | `GitServer`, `GitRepository` | `create`, `project` |
| `GitOpsEngine` | `GitOpsEngine` on one cluster | `render`, `create`, `compare`, `activate` |

Every interface also has `runbook`, a pure operation that gives the instructions for
a person ([runbook](../lifecycle/runbook.md)). `apis/core/interfaces/` has one file for
each, with the inputs and outputs of every operation. `call.yaml` there describes the
request, the result, the events and an instruction.

```
core ─► launcher ─► module of the extension ─► tool or API of the vendor
  │  request.json, private files                        │
  ◄── events (progress), result.json ◄──────────────────┘
```

A call is one process for one operation. It knows nothing of the plan, the order
or other units.

### Flows

A **flow** is the fixed list of operations that builds one unit. The core has these
and no other. Each ends with `read`, which must answer `present`.

| Unit | Operations, in order |
| --- | --- |
| `Machine` with `spec.os.provided` | None. The core only proves the login ([machines](../infra/machines.md)). |
| `Machine` with `spec.os.clusterInstalled` | provider `create` |
| `Machine` with `spec.os.install` | provider `create`; OS `media`; publish; provider `start`; OS `wait`, with looks at the power (OS-101); until the power is off; provider `eject`; provider `power on`; OS `create` |
| `KubernetesCluster` | `media`; publish; per member provider `start`; `wait`; per member provider `eject`; `create` |
| `ArtifactServer`, `StorageCluster`, storage object, `GitServer` | `create` |
| `GitRepository` | `project`; push ([repositories](../gitops/git.md)) |
| `GitOpsEngine` on a cluster | `render`; `create`; `compare`; push of the engine files; `activate` ([engine](../gitops/engine.md)) |
| Add-on on a target | Its own steps ([add-ons](../gitops/addons.md)) |

| Unit | Its removal |
| --- | --- |
| `Machine` with `spec.os.install` | OS `remove`, when the system answers; provider `remove` |
| `KubernetesCluster` | `remove`, when it answers: it shuts the members down; per member that Bootwright turned on, provider `power off` ([MACHINES-106](../infra/machines.md)); per member `eject` |
| `Machine` with `spec.os.provided` | Nothing is called. |
| Any other | `remove` |

**Publish** means: the core puts the files that `media` made below a random path
of the artifact server, or gives the file itself to a provider with `mediaBy: file`.
The core removes the files and the path when the flow ends, whatever its outcome, and
before it calls the removal of a failed try.

Right before `start`, `eject` and `power` for a member of a cluster, the core calls the
`read` of its provider. Another machine than the recorded one stops the flow.

### The report of an installer

An installer runs on a machine that has no system yet. It tells how it goes by
requests to the artifact server: `GET <path>/report/<stage>?<message>`. The server
writes them to its access log, and `wait` reads them there. So no port of the
machine is open during the install, and the same log proves that the hardware
controller really read the medium.

## Rules

### Interfaces

- **CALLS-1** The core MUST reach a product only through an operation of an
  interface. It finds the module by the interface and the `extension` of the
  object, never by comparing a name.
- **CALLS-2** `validate` and every other operation marked `pure` MUST need no
  network, no secret and no root, and MUST change nothing.
- **CALLS-3** `read` MUST change nothing and MUST give one of the five answers of
  [safety](../lifecycle/safety.md). It proves what it says on the real thing.
- **CALLS-4** `declared` of `read` MUST hold the real value of each field that the
  implementation lists in `reads`. The core compares them with the input. One that
  the input has and `declared` lacks is a difference. `read` gives a field that the input
  leaves out only when its real value is not the one that `create` sets without it. After
  a `create` such a field is not compared, and any other difference makes the unit
  `failed` (`calls.not-as-declared`).
- **CALLS-5** `create` MUST read before each effect whether it is needed. `remove`
  MUST succeed for a thing that is already gone.
- **CALLS-6** An implementation MUST use the documented tool or API of the vendor,
  a declarative one first. The README of the extension lists them.
- **CALLS-7** An implementation that `extends` another one MUST get every operation
  that it lacks from that one.

### The call

- **CALLS-10** Each call MUST be a new process in its own process group, started as
  `python3 -I` with the launcher of the build, with a clean environment: `PATH` of
  the system, `HOME` and `XDG_CACHE_HOME` in its work folder, `LANG=C.UTF-8` and the
  [proxy](../infra/networks.md) of the controller. Its umask is `077`.
- **CALLS-11** A module MUST import only the Python standard library, the helpers of
  the build and files of its own extension or add-on.
- **CALLS-12** The request MUST hold everything that the call may use. A module reads
  no input file, record or keyring, and calls no other extension.
- **CALLS-13** Bootwright MUST give a secret value only as a private file in memory,
  whose path is in the request. A module never puts one into an argument, an event, a
  message or a log, and not into an environment variable. The one exception is the
  login of a [proxy](../infra/networks.md), which common tools take only from there.
- **CALLS-14** The core MUST replace every secret value of a call in everything that
  the call prints, before it shows or stores it ([secrets](../trust/secrets.md)).
- **CALLS-15** A call MUST end with exactly one `result.json` that fits the schema.
  Without one, with one that does not fit, or with an output that neither the interface
  nor `produces` of the implementation names, the call failed (`calls.no-result`).
- **CALLS-16** When its time limit passes, the core MUST end every process of the call:
  its process group first with `SIGTERM`, and after 30 seconds every one that is left
  with `SIGKILL`, also one with a session of its own (`calls.time-limit`).
- **CALLS-17** The core MUST save an output that an event or a result gives before
  it makes the next call. What `read` gives is an answer and no output: it never enters
  the record. `read` and `remove` get every saved output of the unit,
  also of a try that failed. The other operations get those of the earlier calls of the
  same flow, and from a former try only those of `keeps` (BUILD-14). For a cluster that is
  complete after all (BUILD-19), the flow of its last try goes on. An output that a
  repeated call can leave out, because the kept value still works, is `x-optional`: the
  core goes on with the value that it has.
- **CALLS-18** When a call ends, the core MUST remove its work folder and its
  private files, on every machine too. A command that starts removes what an earlier
  one left. On another machine, the next call of this context that works there does so.
  Private files lie in memory there, so they never outlive a restart.

- **CALLS-30** What the operator should know although nothing failed MUST be a note: an
  event with a message and, where a rule names one, its code (else `calls.note`). The
  command shows every note of its calls again at its end, also when it fails later.
  `runbook` gives none.
- **CALLS-31** When nothing answers, `read` MUST say `unknown` with `safety.unknown` or
  with a code of its extension that ends with `.no-answer`. While the core waits until an
  installer has turned its machine off (MACHINES-107), it asks again only after such a
  code or `calls.time-limit`. Any other one ends the wait, because a hardware controller
  can lock the account after a few refused logins.
- **CALLS-28** After a removal that ended well, the core MUST drop every saved output
  except those of `keeps`, and except the disk of a system that stays (OS-99). So an old
  output never allows a later effect. After a `create` of a `GitServer` that ended well,
  it MUST drop `temporaryCredentials`: that login works no more.

### Remote machines

- **CALLS-20** A module MUST reach a machine over SSH only with the login and the
  host key of the request. A key that differs ends the call (`calls.host-key`). A
  machine whose key nobody knows is never connected to. It gives no answer, like one
  that is off, and a call for only such machines does not start (`calls.host-key`). So a
  lost member that was forgotten does not stop the work with the others. A module never
  asks for a password. When the server itself ends the
  connection before the command starts, new tries go on for about two minutes, because
  `sshd` refuses an address for some time after a login that broke.
- **CALLS-21** Work on a machine MUST run as one Python program or command that the
  module sends. The program and secret values go to its standard input, because `sudo`
  logs each command line. Nothing of it stays there. When its connection breaks or stays
  silent for 45 seconds, it ends with all that it started. Before a call works there, it
  waits until nothing of an earlier command of this context works there any more. So two
  tries never work at the same time. `read` does not wait, and nobody waits for a unit.
  Nobody waits either for the command that restarts a machine or turns it off, or for
  the looks after it: they prove another start, or that the machine is off. When the
  wait takes too long or a process cannot be ended, the call fails and names the
  processes.
- **CALLS-22** Work that can outlive its connection MUST run as a transient
  `systemd` unit whose name follows from the object, so that the next call finds or
  ends it (BUILD-16). Nothing that it started outlives it, no container either.

### Publishing

- **CALLS-29** A call with the login of a cluster MUST get the programs that the
  implementation of this cluster lists in `tools`, in the version of the cluster.
- **CALLS-25** Each publication MUST have a new random path with at least 128 bits,
  over HTTPS, and MUST hold only the files of one flow.
- **CALLS-26** A medium MUST hold no secret value. When the product allows no other
  way, as a cluster install does, the medium itself counts as secret: it lies only in
  the work folder of the call and in the publication, both for `root` only. The folder
  in which an installer builds it counts the same. The module removes it before the call
  ends.
- **CALLS-27** `wait` MUST end with the reason of the installer when one is in the
  log. When nothing read the medium within 15 minutes after the start, it fails
  (`calls.medium-not-read`).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `calls.no-result` | CALLS-15 | This is a defect of the extension. Report it with the log. |
| `calls.time-limit` | CALLS-16 | Read the log for the last step. Fix the cause, or run `apply` again. |
| `calls.not-as-declared` | CALLS-4 | Compare the named fields. Correct the input, or look for who changed the thing. |
| `calls.host-key` | CALLS-20 | Check that the machine is the right one. When it was installed again by others, correct its `hostKey`. |
| `calls.note` | CALLS-30: a note | What the message says. |
| `calls.medium-not-read` | CALLS-27 | Check route, name and trust between the hardware controller and the artifact server, or restart that controller. |
