# State: scenarios

Rules: [state](state.md).

### STATE-S1 A first context and a change of the input

Proves: STATE-1, STATE-5, STATE-8, STATE-11, STATE-12.

- Given a controller where `controller install` has run and no context exists
- When the operator runs
  `bootwright context init --name lab --from-dir ./input-files --default`
- Then this account selects the new context
- And the context gets a new `ctx-` id, and `blueprint` has one commit whose
  tree equals the folder
- When the operator edits `addon-bindings/ingress.yaml` and runs
  `bootwright git update --from-dir ./input-files`
- Then Bootwright shows `~ AddonBinding ingress`, asks once, and makes one
  commit
- And no Git server is contacted, because `blueprint` is not published yet

### STATE-S2 A change while the Git server is down

Proves: STATE-19, STATE-20.

- Given a published `blueprint`, and `hub`, which runs the Git server, does
  not answer
- When the operator runs `bootwright git update --from-dir ./input-files`
- Then the command refuses with `git.server-required`, and the copy is
  unchanged
- When the operator runs the same command with `--local`
- Then the commit is made in the copy only, and no Git server is contacted

### STATE-S3 Status after a failed apply

Proves: STATE-23, STATE-35, STATE-37, STATE-38.

- Given an `apply` `op-41` where the run of the add-on `storage` on `hub`
  failed
- When the operator runs `bootwright status`
- Then it shows `op-41` as failed, the failed and blocked objects, and
  `bootwright logs --operation op-41` as the next command
- And the applied mark of `blueprint` has not moved, so the pinned commit
  counts as a commit since the mark
- And `status` neither contacts the Git server nor observes `hub`

### STATE-S6 Deleting a context that still owns things

Proves: STATE-45, STATE-49.

- Given the context `lab` with records of `store` and its Machines
- When the operator runs `bootwright context delete --name lab`
- Then the command refuses with `destroy.in-use` and names the objects
- And nothing on the Git server, in the catalog or on a native object changes

### STATE-S10 Preload content for the first install

Proves: STATE-8, STATE-15, STATE-21, STATE-71.

- Given an unpublished repository `infra` and a local `blueprint`
- When the operator loads a reviewed folder with a local update
- Then the first plan names that commit, keeps the files of the folder and
  blocks a conflicting generated file before publication

### STATE-S13 A folder made from an older head

Proves: STATE-16, STATE-77, STATE-95.

- Given a published `blueprint` that the operator cloned at `c1` into `./draft`
- And a merged commit `c2` on the server changes `addon-bindings/ingress.yaml`
- When the operator edits `machines/east-01.yaml` in `./draft` and runs
  `bootwright git update --from-dir ./draft`
- Then the sync back brings `c2`, and the command refuses with
  `state.base-moved` and names `addon-bindings/ingress.yaml`
- And the copy has no new commit and nothing is pushed
- When the operator clones `c2`, repeats the edit and runs the command again
- Then Bootwright commits only the change to `machines/east-01.yaml`

### STATE-S16 Two applies publish records at once

Proves: STATE-29, STATE-72.

- Given two `apply` operations on disjoint objects of one context
- When both finish a step at the same moment
- Then one publication wins the predecessor digest, and the other reads the
  new records and publishes on them
- And neither operation waits for the other to end, and no record is lost

### STATE-S17 A newer folder does not vouch for an older one

Proves: STATE-77, STATE-95.

- Given a published `blueprint` that the operator cloned at `c1` into `./first`
- And a merged commit `c2` on the server changes `shared.yaml`
- When the operator runs `bootwright git sync` and clones `c2` into `./second`
- And edits `infra-basic.yaml` in `./first` and runs
  `bootwright git update --from-dir ./first`
- Then the command checks `./first` against `c1`, refuses with
  `state.base-moved` and names `shared.yaml`
- And nothing is pushed, so `c2` is not reverted
- When the operator copies `./first` to `./third` and runs the command on
  `./third`
- Then the command refuses with `state.base-moved`, because no base is
  recorded for `./third`

### STATE-S18 A context name supplied as a repository

Proves: STATE-8, STATE-13, STATE-15, STATE-71.

- Given a context `lab` made from `./draft` with a GitOps repository `apps`
- When the operator runs `git update --context lab --name lab --from-dir
  ./draft`, with or without `--local`
- Then Bootwright reports `state.unknown-repository` and changes no copy
- And `git update --context lab --from-dir ./draft` makes no new commit
- And an update with `--name apps` still requires `--local`

### STATE-S19 Deleting an unused context after hardware control

Proves: STATE-45, STATE-47, STATE-49, SAFETY-13, DESTROY-3.

- Given a restart of its hardware controller reserved the Machine `store-01`
  before any installation
- When the operator runs `destroy --all`
- Then there is no installation to remove
- And `context delete --dry-run` lists the reservation and leaves it held
- And the approved deletion releases it without touching the host or another
  context
- When the Machine becomes claimed before the deletion instead
- Then the command refuses with `destroy.in-use` and keeps the claim

### STATE-S20 Read the output of a failed installation

Proves: STATE-79, STATE-80, STATE-98.

- Given `op-41` failed while the playbook of `KubernetesCluster/east`
  installed it, and the installer's progress went to the play's output
- When the operator runs
  `bootwright logs --context lab --raw --step KubernetesCluster/east/install`
- Then the output of the step's last attempt in `op-41` is printed, each line
  escaped, with lent values shown as `[redacted]`
- And the step's record names the file under `operations/op-41/`
- And with `--follow -o json` during a later run, each new line arrives as one
  JSON object, then the document
- And `--attempt 2` for an attempt that kept no output refuses with
  `state.no-output`

### STATE-S21 Reaching a built cluster

Proves: STATE-81, STATE-82.

- Given `east` and `store` are built and verified, and the definition of each
  kind marks facts with `access: true`
- When the operator runs
  `bootwright get --kind KubernetesCluster --name east --detailed`
- Then the block has one labelled line per recorded fact, here the `apiURL`
- When the operator runs
  `bootwright get --kind StorageCluster --name store -o yaml`
- Then the member `access` lists the facts of `store`: one `node` per member
  with its role, and the `login` with the Secret that holds it
- And neither output has the value of a password, key or token
- And no host was contacted

### STATE-S22 Abandoning a context that another build wrote

Proves: STATE-83, STATE-84, STATE-99.

- Given the context `lab` whose records another build wrote, and a claim on
  the Machine `east-01`
- When the operator runs `bootwright context delete --name lab`
- Then the command refuses with `state.store-format` and reads no record
- When the operator runs
  `bootwright context delete --name lab --abandon --dry-run`
- Then the `data-loss` effect lists the claim on `east-01` and the repository
  copies, and names the records as unreadable
- And while an operation of `lab` holds its lock, the same command refuses
  with `safety.object-busy`
- When the operator types the acceptance id at the question
- Then the folder of the context and the claim are gone, and nothing on a Git
  server, in the catalog or on a native object changes

### STATE-S23 A claim ledger with a field of another build

Proves: STATE-86.

- Given a context that declares a physical Machine, and a hardware claim
  ledger in which one claim holds a field that this build does not define
- When the operator runs `bootwright apply`
- Then the command refuses with `state.store-format` before its first effect
  and names the ledger
- And the bytes of the ledger are unchanged

### STATE-S24 A deletion that was killed

Proves: STATE-87, STATE-88.

- Given a `bootwright context delete --name lab` that was killed while it
  removed the folder of the context
- Then the name `lab` no longer resolves, whichever file the kill came at
- And no sync timer, `SessionAccessPolicy` or reservation of `lab` remains
- When the operator runs `bootwright context delete --name lab` again
- Then the command first removes what the earlier deletion left, and neither
  the keyring nor its key remains on the controller
- And it then answers `cli.no-context`, because `lab` no longer exists
- When the kill comes before the name stops resolving instead
- Then `lab` still resolves and the same command deletes it

### STATE-S25 A write that was killed

Proves: STATE-85, STATE-87.

- Given no context, and a `bootwright addon add` that was killed while
  it copied the package into the catalog
- When the operator runs `bootwright controller uninstall --dry-run`
- Then the partly written package does not refuse the command
- When the operator runs `bootwright addon add` for the same package
- Then the command first removes the partly written package and then adds the
  package
- And it leaves in place the partly written package of a `bootwright addon
  add` that still runs

### STATE-S26 Records that disagree

Proves: STATE-27.

- Given a context whose current records differ from the operation snapshot
  that they name
- When the operator runs `bootwright status`
- Then the command reports `state.records-damaged`, names both files and
  changes neither

### STATE-S27 Abandoning a context beside an unreadable claim ledger

Proves: STATE-84, STATE-99.

- Given a readable context `lab` and a hardware claim ledger that this build
  cannot decode
- When the operator runs `bootwright context delete --name lab --abandon` and
  accepts its `data-loss` effect
- Then the preview names the claim ledger as a part that it cannot read
- And the context is given up while the bytes of the ledger are unchanged
- And `bootwright controller uninstall --discard-unreadable --dry-run` then
  lists the ledger for discarding instead of refusing

### STATE-S28 Why a step stopped

Proves: STATE-90, STATE-97, STATE-79, STATE-80.

- Given `op-42` in which the observation of `AddonBinding/patch` on
  `Machine/east-01` before its effect reported `secrets.login-refused`
- When the operator runs `bootwright operation show --id op-42`
- Then the step shows `failed`, the code `secrets.login-refused`, the note of
  the observation and the next command `bootwright operation resume`
- When the step's playbook ran and failed instead
- Then the step shows `unknown`, unless the observation after the attempt
  proved it absent and stopped, with the bounded cause of the playbook
- And `bootwright logs --raw --step <step>` prints the output of the play
- And a step that needs the stopped step stays `blocked` with no cause

### STATE-S29 A later command continues from the record

Proves: STATE-91, STATE-92, STATE-93.

- Given the cluster `store`, installed by version `1.0.0` of its extension,
  whose implementation gave `state`, the fact `endpoint` and a secret output
- Then the record of the step names the extension with its SHA-256, the
  implementation and its `stateVersion`, and the version of the Secret that
  holds the output, never its value
- When a later `apply` adds a `DemoVolume` on `store`
- Then its call gets the recorded fact, and the next call for `store` gets the
  same bytes of `state`
- When a call for `store` gives a task id in `prepared` and is killed after
  the core answered
- Then the record of the attempt holds that task id
