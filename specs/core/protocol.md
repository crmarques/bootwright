# Protocol

- **Area:** `protocol` (rules `PROTOCOL-n`)
- **Owns:** How the core calls one operation of an implementation, what the
  call may do, and how it answers
- **Related:** [interfaces](interfaces.md), [extensions](extensions.md),
  [trust](../trust/trust.md), [output](../cli/output.md)
- **Background:** `knowledge_base/ansible/extra-vars-are-templates.md`,
  `knowledge_base/ansible/role-argument-specs.md`,
  `knowledge_base/ansible/retries-and-timeouts.md`,
  `knowledge_base/ansible/cancelled-run-leaves-processes.md`,
  `knowledge_base/controller/output-of-a-running-tool.md`

## Model

One call is one process on the controller. It runs one operation for one step
and ends. There is no server and no plugin in the memory of the core, so an
implementation can be written in any language and added without a build.

| `runtime` | The runner starts | Use it for |
| --- | --- | --- |
| `ansible` | The playbook `<Interface>/<operation>.yaml`, with the Ansible that ships with Bootwright. | Work on machines and with vendor command lines. |
| `exec` | The program `<Interface>/bin/<os>-<arch>/<Interface>` for the platform of the controller, with the operation as its only argument. | Work with an API, and pure operations. |

One implementation may use both: an operation uses the playbook when the file
exists, else the program. A playbook uses the roles, modules and plugins of
`shared/` by the name of their collection (EXTENSIONS-22). The wheels of
`python/`, of this extension and of those that it requires, are on its search
path.

The documents of a call are defined as data in
[protocol.yaml](../../apis/core/interfaces/protocol.yaml), with
[one whole call](../../apis/core/interfaces/examples/boot.yaml). The check
`check-protocol` ([harness](../harness.md)) is a small runner that really makes
such calls, to a small extension with a fake product.

| Document | How it passes |
| --- | --- |
| `Request` | The variable `bw` in a playbook, or the JSON file that `BW_REQUEST` names. Both runtimes get the same content. An add-on playbook gets the members that [playbooks](../gitops/playbooks.md) lists. |
| `Record` | One JSON object per line on the result channel, the descriptor that `BW_RESULT` names. The action plugin `bootwright.core.result` and the package `sdk` write them: an ordinary Ansible module does not get the descriptor. The last one is `completed` or `refused`. An add-on playbook writes none: it answers with files, and the runner makes the records from them. |
| A reply | The line `proceed <ack>` on the reply channel, the descriptor that `BW_REPLY` names (PROTOCOL-16). |
| An output | One file in the folder `bw.outputs`, named like the output. |

An output file holds raw bytes for a string or a single Secret part, a JSON
object of base64 values by part name for a multipart Secret, else JSON of the
declared type. An expiry output is an RFC 3339 string.

A file that an output names, such as a boot medium, is there too, and the core
keeps it (DATAFLOW-5). The core reads both as PROTOCOL-18 says.

The facts of a kind leave a call as outputs. `state` is a document that only
the implementation reads. It holds no secret value: a value that must stay
secret is an output of a Secret type, and goes to the
[keyring](../trust/secrets.md).

## Rules

### The call

- **PROTOCOL-1** The runner MUST start a call with a new environment that holds
  only what this table says, in its work folder, with no terminal and no
  inherited file but the two channels. For a playbook it adds the `ANSIBLE_*`
  settings that the runtime needs.

  | Variable | Value |
  | --- | --- |
  | `PATH` | `/usr/bin:/usr/sbin` |
  | `HOME`, `TMPDIR`, `PWD` | The work folder. |
  | `LANG`, `LC_ALL` | `C.UTF-8` |
  | `BW_REQUEST` | The path of the request. |
  | `BW_RESULT`, `BW_REPLY` | The numbers of the two descriptors. |
  | `PYTHONPATH` | Only for a playbook: the runtime, then the wheels of `python/`. |

- **PROTOCOL-2** The runner MUST give values as data that Ansible never
  templates.
- **PROTOCOL-19** The runner MUST build the inventory of a playbook of an
  implementation only from the member `hosts` of its request: one group with
  the name of each right (`machine`, `members`, `host`), and each host with its
  lent key, its only host keys and `sudo` where it says so. A host with `local`
  is this controller, reached without SSH. A play for `localhost` runs in the
  call itself. For an add-on, PACKAGES-16 holds.
- **PROTOCOL-15** A request MUST hold the inputs that the operation lists and
  what this table says, and nothing else.

  | Member | Holds |
  | --- | --- |
  | `step` | The step, its operation, attempt and deadline, and the owner mark for new things. In a rotation also `renew`: the produced values to make again beside the ones in use ([SECRETS-98](../trust/rotation.md)). |
  | `object` | The object that the call is about, with the effective `spec` of the request of PLAN-78. For a provider or an installer it is the Machine, also in the flow of a cluster. For any other implementation it is its own object, such as the `ArtifactServer` for `publish`. |
  | `objects` | Each object that a reference field of it names, with its facts. Its `spec` too. The references of an object that this implementation also serves, or that only describes something, follow. A Secret is only named. A fact of type `file` is there only with the right `cluster`. |
  | `declared` | Only for `validate`: every declared object, to compare its own with them (INPUT-29). |
  | `secrets` | Each Secret that `object` names, or that an object in `objects` names which this implementation also serves or which only describes something, such as an identity provider. Never the key pair of a Machine: its public part is in `system`, and a login with it in `hosts`. And each value that this implementation `produces` for the object, by its name: a Secret that the object fills is there only in this way, and not while `renew` names it and no new value exists. |
  | `tools` | The client programs that the descriptor lists. |
  | `hosts` | For each right of PROTOCOL-12, the machines of that group, with a login that is lent for this call ([access](../trust/access.md)): `machine` is the Machine of `object`, `members` are the machines of its cluster, `host` is each one that `machineRef` or `machineRefs` of a service or a provider names, or that `record` or `unverified` still names (SERVICES-75). Each has a `folder`, the one place that is kept there for this object ([storage](../lifecycle/storage.md)). For `leftovers`, `host` is the controller, without a `folder`. For `report`, `machine` is the evidence endpoint with its own login (OS-76). |
  | `confirmed` | What the operator confirmed for this step in this command (SAFETY-70), of the names that the extension declares. |
  | `record` | What the last verified attempt gave. |
  | `unverified` | What each operation with an effect of this implementation gave for the step since then, also one that was cut off. So `observe` can look for its task, and `eject` knows what `trustMedia` changed. In the flow of a cluster, a call for one member gets only what was given for that member. |

  So in one flow no implementation gets the Secrets of another. The login of a
  service or a repository comes only in the inputs `services` and
  `repository`.
- **PROTOCOL-3** An implementation MUST ignore a member of the request that it
  does not know: a later build with the same protocol number may send one more.
  A change that an older implementation cannot ignore takes a new number. The
  schema of `Request` is closed because it says what this build sends.
- **PROTOCOL-4** A build states the protocol numbers that it speaks, and MUST
  refuse an extension with another one when it is added
  (`extensions.invalid`).
- **PROTOCOL-5** At the deadline or on an interrupt, the runner MUST send
  `SIGTERM` to the call, wait at most 5 seconds and then end every process that
  the call started. The step is then decided as
  [apply](../lifecycle/apply.md) states.

### Rights

- **PROTOCOL-12** The runner MUST give a call only its own files and the
  `rights` that the descriptor lists for the operation, as this table states.
  When the controller cannot enforce this, no call starts
  (`controller.not-ready`). When a call ends, the runner ends each process of
  it.

  | Right | What the call may do |
  | --- | --- |
  | none | It runs as the account `bootwright-call` (CONTROLLER-75), without a capability or a way to gain one, and without network. It sees only its own processes. It reads the programs of the host (`/usr`), an `/etc` with only its own account, the runtime, the trees of its extension and of those that this one requires, its clients and its lent files. It writes only `bw.work`, `bw.outputs` and a private `/dev/shm`. |
  | `network` | Also open connections from the controller, and read the public settings of the host for names, certificates and cryptography. |
  | `cluster` | Also `network`, and the login file of each cluster that `objects` or an input names: administration of that cluster. |
  | `machine`, `members`, `host` | Also `network`, and root on the machines of that group. The lent key also opens each other Machine that has the same key (ACCESS-63). When such a machine is the controller itself, the call has `root`. |
  | `root` | Run as root on the controller, and read and change everything there. It keeps its own environment and process table, and shares files, mounts and network with the host. |

  What a call hands to a daemon, for example a task of the service manager, is
  not one of its processes. It counts as work that outlives the call
  (PROTOCOL-11).

- **PROTOCOL-14** A pure operation (INTERFACES-5) MUST get no right, whatever
  the descriptor lists, and no Secret, client or login, also not as a fact.
  Before the controller is installed (CONTROLLER-10), it runs as the calling
  account, and only for an extension that the build ships.
- **PROTOCOL-21** In a request for `runbook`, a value that only a run gives MUST
  stand as a `Later` in the place of the value, also as a fact. The check of the
  schema takes it for a value of any type. For a part of a Secret, the
  implementation writes the `Later` itself, with the path that
  [runbook](../lifecycle/runbook.md#the-work-folder) gives.
- **PROTOCOL-8** Each Secret part, lent login and secret output MUST be a file
  that only the account of the call can read. It exists only during the attempt
  (ARCHITECTURE-6, ARCHITECTURE-13).

### Records and results

- **PROTOCOL-6** The result of a call MUST come only from its records. The
  first one is `loaded`, the last one `completed` or `refused`. Without that
  last one the call has no result. Exit status and printed text never give
  one.
- **PROTOCOL-7** The runner MUST end a call without a result when one of its
  records is not valid as a `Record`, comes after the last one, lacks the
  member that its operation needs (`evidence`, for `observe` with its `answer`,
  `findings` or `steps`), or passes a limit: 64 KiB per record
  with its line end, 4096 `group` records, 64 other records, 16 warnings.
- **PROTOCOL-16** After `loaded` and after `prepared` a call MUST wait for the
  reply. The core replies only when it has saved what the record holds, and
  deleted each file that `release` of it names (DATAFLOW-5).
  Without the reply, or when its `ack` differs, the call ends and changes
  nothing more.
- **PROTOCOL-11** Before an operation starts work that can outlive the call, it
  MUST give in `prepared` what finds that work again: a name that it chose, the
  id of its request or the owner mark. Right after the start it MAY add the id
  that the product answered, in a second one. Work that `observe` finds without
  help, and any other operation, needs no `prepared`.
- **PROTOCOL-20** While earlier work of an operation that `provesStop` lists
  ([definitions](../api/definitions.md)) still runs, `observe` MUST answer
  `partial` when the operation goes on by waiting for that work, else
  `unknown`. So it is continued without a confirmation
  ([SAFETY-67](../lifecycle/evidence.md)).
- **PROTOCOL-17** An operation with `points` in its interface MUST give a
  `prepared` record with that `point` when it reaches each one, in their
  order. A call that completes without one of them has failed. The core saves
  the point with the attempt.
- **PROTOCOL-18** The core MUST open each file in `bw.outputs` below that
  folder without following a link, and take only a regular file with one name
  that belongs to the account of the call. An output has at most 1 MiB, and a
  file that an output names has the size that the output states. Anything else
  is a wrong output (INTERFACES-4).
- **PROTOCOL-10** `reason` MUST be a code that INTERFACES-13 allows. The core
  shows any other reason as an unknown error. `detail` MAY hold one fixed word
  that the spec of the extension lists, for example which proof failed. It
  selects no diagnostic.
- **PROTOCOL-13** No record may hold a secret value. Before the core records
  or shows anything that a call wrote, it MUST replace every value that was
  lent to the call or that the call gave as a secret output with `[redacted]`,
  except a `public` part (SECRETS-100), and bound and escape each text
  (OUTPUT-26). It finds a value only as it is, not an encoded one.
- **PROTOCOL-9** The runner MUST keep printed text only as
  [retained output](../cli/output.md) of the step. It is never parsed.
