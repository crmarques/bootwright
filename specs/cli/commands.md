# Command tree

- **Area:** none
- **Owns:** Command names, flags, interaction modes and links to behavior owners
- **Related:** [cli](cli.md), [output](output.md),
  [safety](../lifecycle/safety.md)

## Model

| Mark | Meaning |
| --- | --- |
| R | The command reads only. |
| R (reveal) | The command reads only and reveals a secret value; [secrets](../trust/secrets.md) logs each reveal. |
| C | The command changes something and asks once. |
| S | The command may have sensitive effects or confirmations. |
| C; S when *condition* | As C, with a sensitive effect or a confirmation only when the condition holds. Only then does it need the acceptance id; otherwise `--yes` accepts it. |
| X | A utility or a direct session outside the lifecycle plan. A forwarded command can change the target. |

The tables leave out four flags. A command marked C or S also takes
`--dry-run` and `--yes`. A command marked S or "C; S when *condition*" also
takes `--leave-out` and `--accept <id>`, which accepts a plan with that
acceptance id, with or without sensitive effects. The commands and flags that
are attended only ([CLI-31](cli.md)) take no `--yes` and no `--accept`.

`<kind>` is a [kind](../api/kinds.md) (CLI-48). `<list>` is a comma-separated
list of names. `specs/commands.go` reads these tables, so each row keeps its
four columns.

## Lifecycle

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `validate [--from-dir <dir>] [--effective\|--portable]` | Checks the input offline and shows the disk policies of physical machines and what each binding selects. `--from-dir` checks a folder before its commit. `--effective` prints resolved objects, `--portable` the complete reusable set. | R | [input](../lifecycle/input.md) |
| `preflight [--offline \| --observe] [--kind <kind> (--name <list> \| -l <selector>) [--with-bindings]]` | Checks readiness of the selected plan. Default offline. | R | [cli](cli.md) |
| `apply [--kind <kind> (--name <list> \| -l <selector>) [--with-bindings]] [--release-rebuild <method-or-cluster-list>]` | Applies selected intent, or resumes pinned work. Never retires workloads. | C; S when the plan has a sensitive effect | [apply](../lifecycle/apply.md) |
| `destroy (--all \| --kind <kind> (--name <list> \| -l <selector>) \| --name <Kind>/<name>,... \| --undeclared [--kind <kind> [--name <list>] \| --name <Kind>/<name>,...]) [--target <name>] [--disposition retain\|detach\|remove]` | Retires selected objects. Kind-qualified names may mix kinds. A disposition is for individual or undeclared add-ons. | C; S when the plan has a sensitive effect | [destroy](../lifecycle/destroy.md) |
| `forget (--kind <kind> (--name <list> \| -l <selector>) \| --name <Kind>/<name>,...)` | Drops the records of objects that can no longer be reached. Removes nothing. Attended only. | S | [destroy](../lifecycle/destroy.md) |
| `diff [--observe] [--exit-code] [--output-dir <dir>]` | Shows what the next `apply` would do and the changed fields. `--observe` also reads the native objects. `--output-dir` writes both documents of each changed object into a new or empty folder. | R | [preview](../lifecycle/preview.md) |
| `runbook --from-dir <dir> [--base <commit>] [--check]` | Writes how people do what `apply` does into `runbook/` of the folder. `--base`: the commit since which it works out the change. `--check` only names what differs. | X | [runbook](../lifecycle/runbook.md) |
| `status` | Reports operations, hand-off, desired and applied commits, the recovery point and the next action. | R | [state](../lifecycle/state.md) |
| `logs [--operation <id> \| --activity \| --controller] [--follow] [--raw --step <id> [--attempt <n>]]` | Reads the log of an operation, of other commands, or of the controller. `--raw`: the retained output of one attempt. | R | [operations](../lifecycle/operations.md) |
| `logs list [--controller] [--detailed]` | Lists the logs with their size and age. | R | [operations](../lifecycle/operations.md) |
| `logs delete (--operation <list> [--raw] \| [--older-than <age>] [--max-size <size>] [[--keep-last <count>] [--raw] \| --activity \| --controller])` | Deletes the selected logs. | C | [operations](../lifecycle/operations.md) |
| `get --kind <kind> [--name <list> \| -l <selector>] [--detailed]` | Lists the objects of a kind with their outcome. `-o yaml` gives the declared object and its record. `--detailed` and every output form add the access facts, such as endpoints and the Secret of each login. | R | [state](../lifecycle/state.md) |

## Maintenance and operations

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `maintenance status` | Shows pending maintenance and the replacement ID. | R | [maintenance](../lifecycle/maintenance.md) |
| `maintenance replace member --kind <kind> --name <cluster> --from <old> --to <new>` | Reviews and verifies one member replacement. The kind needs the feature `replaceMember`. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance replace disk --kind <kind> --name <cluster> --machine <machine> --from <serial> --to <serial>` | Reviews and verifies one data disk replacement. The kind needs the feature `replaceDisk`. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance resume --id <id>` | Rechecks the pending replacement using its recorded selection. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance recover --id <id>` | Rechecks the recorded original inventory when the draft cannot be used. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance cancel --id <id>` | Ends a pending maintenance freeze after verified native preservation. | S | [maintenance](../lifecycle/maintenance.md) |
| `operation list [--detailed]` | Lists recorded operations, newest first. | R | [state](../lifecycle/state.md) |
| `operation show --id <id>` | Shows recorded scope and step outcomes. | R | [state](../lifecycle/state.md) |
| `operation resume --id <id>` | Continues one unfinished `apply` or `destroy` with exactly its recorded scope and pins. | C; S when the plan has a sensitive effect | [apply](../lifecycle/apply.md) |

## Recovery

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `recovery export-git --name <name> --output-file <file> [--synced]` | Exports one verified published branch with its history as a private Git bundle. | X | [recovery](../lifecycle/recovery.md) |
| `recovery backup --output-file <file> [--evidence <file>]` | Checks the published commits read-only and writes an encrypted archive with evidence and coverage gaps. | X | [recovery](../lifecycle/recovery.md) |
| `recovery restore --from-file <file> [--replace]` | Rebuilds a context from a backup. `--replace` restores a matching context and keeps newer evidence. | S | [recovery](../lifecycle/recovery.md) |
| `recovery reconstruct --name <name> --from-git <url> --owner-id <id> [--ca-file <file>]` | Reconstructs Git copies after controller loss. Reads one read credential per repository on standard input. | S | [reconstruction](../lifecycle/reconstruction.md) |
| `recovery status` | Shows the latest point, independent copy and pending activation. | R | [recovery](../lifecycle/recovery.md) |
| `recovery inspect --from-file <file>` | Authenticates an archive and shows its manifest. | R | [recovery](../lifecycle/recovery.md) |
| `recovery verify --from-file <file>` | Verifies archived local dependencies and coverage gaps. | R | [recovery](../lifecycle/recovery.md) |
| `recovery activate --point <id>` | Reobserves survivors and activates the restored point after approval. | S | [recovery](../lifecycle/recovery.md) |

## Context

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `context init --name <name> [--from-dir <dir>] [--default]` | Creates the context, id, keyring and first `blueprint` commit. With `--default`, selects it for the invoking account. | C | [state](../lifecycle/state.md) |
| `context use --name <name>` | Sets the current context. | X | [state](../lifecycle/state.md) |
| `context current` | Prints the current context and identity. | R | [state](../lifecycle/state.md) |
| `context show` | Shows metadata, repositories and management boundaries. | R | [state](../lifecycle/state.md) |
| `context list [--detailed]` | Lists the contexts with their id, and marks the current one. | R | [state](../lifecycle/state.md) |
| `context delete --name <name> [--abandon]` | Deletes a context. Refused while it owns anything. `--abandon` gives it up with what it owns, also with unreadable records, and releases its claims. Attended only with `--abandon`. | S | [state](../lifecycle/state.md) |

## Git

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `git update [--name <name>] --from-dir <dir> [--message <text>] [--local \| --base <commit>]` | Updates the blueprint, or the repository of `--name`, from a folder. `--local` commits to the copy only. `--base` names the commit the folder was made from. | C | [state](../lifecycle/state.md) |
| `git list [--detailed]` | Lists repositories by branch, sync state and last sync. Details include the server, head and commit marks. | R | [git](../gitops/git.md) |
| `git log --name <name> [--path <path>] [--limit <count>]` | Shows the history, with the two marks. | R | [git](../gitops/git.md) |
| `git clone --name <name> --output-dir <dir>` | Makes a working clone for a person. | X | [git](../gitops/git.md) |
| `git sync [--name <list> \| -l <selector>]` | Syncs back now and prints the state of each repository. | C | [git](../gitops/git.md) |
| `git publish [--name <list> \| -l <selector>] [--force]` | Pushes the copy, also to a server that `apply` built again. `--force` puts the copy back over a diverged server. | C; S when `--force` is given | [git](../gitops/git.md) |
| `git repair-access --server <name>` | Repairs lost Git access without publication or deployment. | S | [rotation](../trust/rotation.md) |
| `git import --name <name>` | Takes the server's history as the copy. | C; S when commits of the copy would be lost | [git](../gitops/git.md) |
| `git check [--name <list> \| -l <selector>] [--candidate <name>=<commit> ...]` | Checks local copies or a candidate set before deployment. | R | [compatibility](../gitops/compatibility.md) |
| `git delete --name <name>` | Removes the copy of a repository that is no longer declared. Never touches the server. | C; S when the server lacks commits | [git](../gitops/git.md) |

## Extensions and add-ons

Both belong to the controller and are shared by its contexts.

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `extension list [--for <kind>] [--detailed]` | Lists each extension with its active version, what it serves and who accepted it. | R | [extensions](../core/extensions.md) |
| `extension show --name <name> [--version <version>]` | Shows its README, the kinds that it serves, each `config`, its types of `StorageResource`, its features, rights and client tools. | R | [extensions](../core/extensions.md) |
| `extension check --from-dir <dir> [--output-file <archive>]` | Checks a folder as `extension add` would and runs its conformance suite. `--output-file` writes the archive when all passed. | X | [extensions](../core/extensions.md) |
| `extension add (--from-file <archive> \| --from-dir <dir>) [--sha256 <hex>]` | Adds an extension, records its SHA-256 and makes this version the active one. `--from-dir` packs the folder first. Runs no code of it. | C; S when the build does not ship the package | [extensions](../core/extensions.md) |
| `extension export --name <name> [--version <version>] --output-file <archive>` | Writes its archive, for another controller. | X | [extensions](../core/extensions.md) |
| `extension delete --name <name> --version <version>` | Deletes a version that nothing names (EXTENSIONS-17). | C; S when the version is revoked | [extensions](../core/extensions.md) |
| `addon list [--detailed]` | Lists the add-ons in the catalog. | R | [packages](../gitops/packages.md) |
| `addon show --name <name> [--version <version>]` | Shows the inputs and steps of an add-on, and where each input goes. | R | [packages](../gitops/packages.md) |
| `addon check --from-dir <dir> [--output-file <archive>]` | Checks a folder as `addon add` would. `--output-file` writes the archive when it passed. | X | [packages](../gitops/packages.md) |
| `addon add (--from-file <archive> \| --from-dir <dir>) [--sha256 <hex>]` | Adds an add-on and records its SHA-256. `--from-dir` packs the folder first. | C; S when the build does not ship the package | [packages](../gitops/packages.md) |
| `addon export --name <name> --version <version> --output-dir <dir>` | Unpacks an add-on into a folder. | X | [packages](../gitops/packages.md) |
| `addon delete --name <name> --version <version>` | Deletes an add-on. Refused while a binding or a `metadata.yaml` of any context names that version. | C | [packages](../gitops/packages.md) |

## Catalog

The files of the controller that are no package, and the check of everything.

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `catalog artifact add --name <name> (--from-file <file> \| --from-url <url> \| --from-url-file <file>) [--sha256 <hex>] [--format <format>] [--member <path>...]` | Adds a file for a step, such as OS media or a client tool. `--from-url-file` reads a URL with a credential from a file, or `-` for standard input. | C | [trust](../trust/trust.md) |
| `catalog artifact show --name <name>` | Shows a local artifact. | R | [trust](../trust/trust.md) |
| `catalog artifact list [--detailed]` | Lists the artifacts in the catalog. | R | [trust](../trust/trust.md) |
| `catalog artifact delete --name <name>` | Deletes an artifact. | C | [trust](../trust/trust.md) |
| `catalog verify` | Hashes every entry again and compares. | R | [trust](../trust/trust.md) |

## Secrets

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `secret set (--name <name> \| --of <Kind>/<name>) [[--part <part>] --from-file <file>]... [--expires <date>]` | Stores a value, from files or standard input. `--of` stores a produced value of an object, for example a saved kubeconfig. | C | [secrets](../trust/secrets.md) |
| `secret enroll --name <name> --user <id> --from-file <file>` | In manual mode, requests the first management token of a managed Git server with temporary administrator authorization. | S | [Git](../gitops/git.md) |
| `secret generate [--name <list> \| -l <selector>] [--renew]` | Generates declared values that are missing. `--renew` replaces them. | C | [secrets](../trust/secrets.md) |
| `secret describe --name <name>` | Lists consumers, versions and expiration without values. | R | [secrets](../trust/secrets.md) |
| `secret rotate --name <name>` | Replaces the grants of a managed Git server, or the value of a Secret that a step fills. | C; S when the plan has a sensitive effect | [rotation](../trust/rotation.md) |
| `secret list [--produced] [--detailed]` | Lists credential status, type and expiry. `--produced` lists by object. | R | [secrets](../trust/secrets.md) |
| `secret reveal (--name <name> \| --of <Kind>/<name>) --part <part> [--output-file <file>]` | Reveals one part. The only reveal command. | R (reveal) | [secrets](../trust/secrets.md) |
| `secret delete --name <name>` | Removes a value. Refused while a record uses it. | C | [secrets](../trust/secrets.md) |
| `secret rekey` | Encrypts the keyring under a new key. | C | [secrets](../trust/secrets.md) |

## Machines

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `machine rsh --name <machine> [--ssh-user <user>] [--ssh-id-file <file>]` | Opens a shell on the machine. | X | [access](../trust/access.md) |
| `machine exec (--name <list> \| -l <selector>) [--ssh-user <user>] [--ssh-id-file <file>] [--sudo] -- <command>` | Runs a command on many machines, with the output prefixed by machine. | X | [access](../trust/access.md) |
| `machine cp (--name <list> \| -l <selector>) --from <src> --to <dst> [--overwrite] [--ssh-user <user>] [--ssh-id-file <file>]` | Copies files to machines. | C | [access](../trust/access.md) |
| `machine enroll (--name <list> \| -l <selector>) [--ssh-user <user>] [--ssh-id-file <file> \| --ssh-ask-password] [--sudo-ask-password]` | Sets up and verifies lifecycle logins on provided machines. Skips working logins. | C | [access](../trust/access.md) |
| `machine trust (--name <list> \| -l <selector>)` | Records the SSH host key of a `provided` machine, or of an installed one whose host-key trust was lost. | S | [trust](../trust/trust.md) |
| `machine discover (--name <list> \| -l <selector>)` | Reads hardware and disk inventory, independently per Machine. Where the hardware controller lacks OS disk identities, plans a RAM-only inventory step on eligible uninstalled machines, which the confirmation or `--yes` permits. The same selection resumes it. | C; S when *an attempt that was cut needs `attempt-stopped`* | [machines](../infra/machines.md) |
| `machine check (--name <list> \| -l <selector>)` | Reads identity, power and media of each machine, also before a physical one is installed. | R | [machines](../infra/machines.md) |
| `machine power start (--name <list> \| -l <selector>)` | Powers machines on. | C | [machines](../infra/machines.md) |
| `machine power stop (--name <list> \| -l <selector>) [--hard]` | Powers machines off. | C; S when `--hard` is given for a recorded cluster member | [machines](../infra/machines.md) |
| `machine power restart (--name <list> \| -l <selector>) [--hard]` | Restarts machines. | C; S when `--hard` is given for a recorded cluster member | [machines](../infra/machines.md) |
| `machine media eject (--name <list> \| -l <selector>)` | Ejects verified virtual media. | C; S when bare-metal media has no receipt | [machines](../infra/machines.md) |
| `machine bmc info (--name <list> \| -l <selector>)` | Reads status, power, media and drives from the hardware controller over verified TLS. Needs no earlier installation. | R | [machines](../infra/machines.md) |
| `machine bmc restart (--name <list> \| -l <selector>)` | Restarts the hardware controller and keeps the machine's power. Needs empty media slots. | C | [machines](../infra/machines.md) |

`machine power` never takes the controller host as a target. The `--ssh-*`
flags override the login for this command only; a delegated session refuses
them.

## Clusters

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `cluster rsh --name <cluster> [--node <name>] [--ssh-user <user>] [--ssh-id-file <file>]` | Opens a shell on a member of the cluster. | X | [access](../trust/access.md) |
| `cluster exec --name <cluster> [--node <list>] [--ssh-user <user>] [--ssh-id-file <file>] [--sudo] -- <command>` | Runs a command on members of the cluster. | X | [access](../trust/access.md) |
| `cluster client --name <cluster> [--client <name>] -- <args>` | Runs a client program of the cluster's version with Bootwright's identity. | X | [access](../trust/access.md) |

## Controller and general

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `controller status` | Shows the installed controller and runtime identity. | R | [controller](../infra/controller.md) |
| `controller check [--context <name>]` | Checks the host and the named or current context's local prerequisites. | R | [controller](../infra/controller.md) |
| `controller install` | Prepares the controller host: packages, runtime, timer units and the shipped catalog content. | C | [controller](../infra/controller.md) |
| `controller prepare [--context <name>]` | Prepares host packages and approved clients for the selected scope. Accepts the apply selection flags, `--dry-run` and `--yes`. | C | [controller](../infra/controller.md) |
| `controller uninstall [--discard-unreadable]` | Removes Bootwright from the controller host. Refused while any context exists. `--discard-unreadable` also discards contexts and claims that this build cannot read, attended only. | C; S when `--discard-unreadable` is given or an extension is revoked | [controller](../infra/controller.md) |
| `controller trust show` | Shows the tool policy of `/etc/bootwright/tools.json`: signers, approvals and revocations. Never prints key material. | R | [downloads](../infra/downloads.md) |
| `controller trust signer add --name <name> (--from-file <file> \| --from-url <url>) --fingerprint <hex> --tools <list> (--signed-list <file> \| --checksum-list <file> --checksum-signature <file> \| --signature-suffix <suffix>) [--origins <list>]` | Declares a vendor's signing key, its tool families, origins and signature places. The full fingerprint must equal the key's. Attended only. | S | [downloads](../infra/downloads.md) |
| `controller trust signer remove --name <name>` | Removes a signer and its key file. What it approved stays usable until revoked. | C | [downloads](../infra/downloads.md) |
| `controller trust approve --artifact <name> (--sha256 <hex> \| --from-url <url> \| --remove)` | Approves the digest of one exact vendor download, under the artifact name that its extension defines. `--from-url`, attended only, downloads the file, shows its SHA-256 and keeps no bytes. `--remove` withdraws the approval. | C; S when `--from-url` is given | [downloads](../infra/downloads.md) |
| `controller trust revoke --sha256 <hex> [--remove]` | Revokes a digest: nothing can use those bytes again. Names what uses them. `--remove` undoes it, attended only and with a warning. | C; S when `--remove` is given | [downloads](../infra/downloads.md) |
| `controller trust client set --for <Kind>/<name> --version <version> --sha256 <hex> --server-version <version>` | Approves the client for the named object, such as a cluster, while its server reports that version. | C | [downloads](../infra/downloads.md) |
| `controller trust client remove --for <Kind>/<name>` | Removes that approval. | C | [downloads](../infra/downloads.md) |
| `access check --user <user> --kind Machine --name <name> --action rsh` | Tests delegated shell permission. | R | [access](../trust/access.md) |
| `access check --user <user> --kind Machine --name <name> --action exec -- <command>` | Tests the exact command without executing it. | R | [access](../trust/access.md) |
| `access set --from-file <file>` | Sets the `SessionAccessPolicy`. Host administrator only. | C | [access](../trust/access.md) |
| `access show` | Shows the `SessionAccessPolicy`. Host administrator, or the caller's own grants through the delegated entry. | R | [access](../trust/access.md) |
| `access delete` | Deletes the `SessionAccessPolicy`. Host administrator only. | C | [access](../trust/access.md) |
| `version` | Prints the version of Bootwright. | X | [cli](cli.md) |
| `help` | Prints the top-level help. | X | [cli](cli.md) |
| `completion --shell <shell>` | Prints the shell completion script. | X | [cli](cli.md) |
| `explain --code <code>` | Prints the diagnostics row of a code of the core or of an extension. | X | [cli](cli.md) |
| `schema [--kind <kind>] [--extension <name>] [--view authored\|effective]` | Prints the JSON schema of the kinds. With `--extension`, also what that extension puts into `config`. | X | [cli](cli.md) |

## Parallelism

`--parallelism N` sets the maximum number of simultaneous Bootwright tasks
in one invocation: a positive decimal integer, 16 by default. Use 1 for
serial work. The limit applies to independent targets in:

- `apply`, `diff`, `preflight`, `destroy`, `forget`, `operation resume`
  and `recovery activate`;
- `get`, `status`, and the context, catalog and operation reports;
- controller preparation and checks, and Git operations;
- Secret listing, generation and rotation;
- machine checks, discovery, trust, enrollment, power, media, hardware
  controllers and copy, and `exec` sessions with several targets.

Nested tasks share the same budget, and an installer can borrow spare slots.
Vendor tools control their own threads. Dependencies, shared writers and
checks of the entire selection take precedence (PLAN-23 in
[plan](../lifecycle/plan.md)).

## Not in the tree

- There is no command `render`, `sbom`, `history`, `rebind-host`,
  `cluster update-admin-creds`, `cluster kubeconfig`, `cluster keyring`,
  `git info`, `git status`, `git server ...` or `catalog media`. Use
  `git log` and `status` for a history, and `catalog artifact` for media.
- No command belongs to one product. A state such as a suspended sign-on is a
  field of the object, and `apply` sets it (DEC-128).
- No command has the flag `--until`, `--stage`, `--keep-going` or
  `--authorize`.
