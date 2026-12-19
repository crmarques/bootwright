# Command tree

- **Area:** none
- **Owns:** Command names, flags, interaction modes and links to behavior owners
- **Related:** [cli](cli.md), [output](output.md), [safety](../lifecycle/safety.md)

## Model

The marks:

| Mark | Meaning |
| --- | --- |
| R | The command reads only. |
| R (reveal) | The command reads only and reveals a secret value; [secrets](../trust/secrets.md) logs each reveal. |
| C | The command changes something and asks once. |
| S | The command may have sensitive effects. |
| C; S when *condition* | The command changes something, and has a sensitive effect only when the condition holds. Only then does it need the acceptance id; otherwise `--yes` accepts it. |
| X | Utility or direct session outside the lifecycle plan. Forwarded commands can change the target. |

A command marked C or S also takes `--dry-run` and `--yes`. A command marked
S or "C; S when *condition*" also takes `--accept <id>`, which accepts a plan
whose acceptance id matches, with or without sensitive effects, except the
attended-only commands and flags, which take no `--accept`.
See [CLI](cli.md) and [safety](../lifecycle/safety.md).

`<kind>` is a kind, `<name>` is one name, `<list>` is a comma-separated list of names
and `<selector>` is a label selector.

## Lifecycle

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `validate [--from-dir <dir>] [--effective\|--portable]` | Checks the input offline, prints the physical OS disk policy counts and shows what each binding selects. `--from-dir` checks a folder before it is committed. `--effective` prints resolved objects. `--portable` exports the complete reusable set. | R | [input](../lifecycle/input.md) |
| `preflight [--offline \| --observe] [--kind <kind> (--name <list> \| -l <selector>) [--with-bindings]]` | Checks readiness of the selected plan. Default offline. | R | [cli](cli.md) |
| `apply [--kind <kind> (--name <list> \| -l <selector>) [--with-bindings]] [--release-rebuild <method-or-cluster-list>]` | Applies selected intent, or resumes pinned work. Never retires workloads. | C; S when the plan has a sensitive effect | [apply](../lifecycle/apply.md) |
| `destroy (--all \| --kind <kind> (--name <list> \| -l <selector>) \| --name <Kind>/<name>,... \| --undeclared [--kind <kind> [--name <list>] \| --name <Kind>/<name>,...]) [--target <name>] [--disposition retain\|detach\|remove]` | Retires selected objects. Without `--kind`, `--name` takes kind-qualified names and may mix kinds. Select a disposition for individual or undeclared add-ons. | C; S when the plan has a sensitive effect | [destroy](../lifecycle/destroy.md) |
| `forget (--kind <kind> (--name <list> \| -l <selector>) \| --name <Kind>/<name>,...)` | Drops the records of objects that can no longer be reached. Removes nothing. Without `--kind`, `--name` takes kind-qualified names. Attended only: it has no `--accept`. | S | [destroy](../lifecycle/destroy.md) |
| `diff [--observe] [--exit-code] [--output-dir <dir>]` | Shows what the next `apply` would do and the changed field paths. `--observe` also reads the native objects. `--output-dir` writes the recorded and the desired document of each changed object into a new or empty folder. | R | [plan](../lifecycle/plan.md) |
| `status` | Reports operations, hand-off, desired and applied commits, the recoverable point, outstanding changes and the next action. | R | [state](../lifecycle/state.md) |
| `logs [--operation <id>] [--follow] [--raw --step <id> [--attempt <n>]]` | Reads the log of an operation, or with `--raw` the retained output of one step's effect attempt. | R | [state](../lifecycle/state.md) |
| `get --kind <kind> [--name <list> \| -l <selector>] [--detailed]` | Lists the objects of a kind with their outcome. `-o yaml` gives the declared object and what Bootwright recorded. `--detailed` and every output form add the recorded access facts: URLs, nodes, monitors, endpoints, certificate fingerprints and the Secret of each login. | R | [state](../lifecycle/state.md) |

## Maintenance and operations

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `maintenance status` | Shows pending maintenance and the replacement ID. | R | [maintenance](../lifecycle/maintenance.md) |
| `maintenance replace member --kind <kind> --name <cluster> --from <old> --to <new>` | Reviews and verifies one member replacement. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance replace disk --kind CephCluster --name <cluster> --machine <machine> --from <serial> --to <serial>` | Reviews and verifies one data disk replacement. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance resume --id <id>` | Rechecks the pending replacement using its recorded selection. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance recover --id <id>` | Rechecks the recorded original inventory when the replacement draft cannot be used. | S | [maintenance](../lifecycle/maintenance.md) |
| `maintenance cancel --id <id>` | Ends a pending maintenance freeze after verified native preservation. | S | [maintenance](../lifecycle/maintenance.md) |
| `operation list [--detailed]` | Lists recorded operations, newest first. | R | [state](../lifecycle/state.md) |
| `operation show --id <id>` | Shows recorded scope and step outcomes. | R | [state](../lifecycle/state.md) |
| `operation resume --id <id>` | Resumes the matching unfinished apply or destroy. | C; S when the plan has a sensitive effect | [apply](../lifecycle/apply.md) |
| `operation replan --id <id> [--release-rebuild <method-or-cluster-list>]` | Reviews a replacement plan for the recorded scope. | C; S when the plan has a sensitive effect | [apply](../lifecycle/apply.md) |

## Recovery

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `recovery export-git --name <name> --output-file <file> [--synced]` | Export one verified published branch and its history as a private Git bundle. | X | [state](../lifecycle/state.md) |
| `recovery backup --output-file <file> [--evidence <file>]` | Checks published revisions read-only and writes an encrypted archive with evidence and coverage gaps. | X | [state](../lifecycle/state.md) |
| `recovery restore --from-file <file> [--replace]` | Rebuilds a context from a backup. With `--replace`, restores a matching context while preserving newer evidence. | S | [state](../lifecycle/state.md) |
| `recovery reconstruct --name <name> --from-git <url> --owner-id <id>` | Reconstructs Git copies after controller loss. Reads one read credential per listed repository on standard input. Credentials and ownership require separate proof. Attended only: it has no `--accept`. | S | [state](../lifecycle/state.md) |
| `recovery status` | Shows the latest point, independent copy and pending activation. | R | [state](../lifecycle/state.md) |
| `recovery inspect --from-file <file>` | Authenticates an archive and displays the manifest. | R | [state](../lifecycle/state.md) |
| `recovery verify --from-file <file>` | Verifies archived local dependencies and checks coverage gaps. | R | [state](../lifecycle/state.md) |
| `recovery activate --point <id>` | Reobserves survivors and activates the restored point after approval. | S | [state](../lifecycle/state.md) |

## Context

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `context init --name <name> [--from-dir <dir>] [--default]` | Creates the context, id, keyring and first `blueprint` commit. With `--default`, selects it for the invoking account. | C | [state](../lifecycle/state.md) |
| `context use --name <name>` | Sets the current context. | X | [state](../lifecycle/state.md) |
| `context current` | Prints the current context and identity. | R | [state](../lifecycle/state.md) |
| `context show` | Shows context metadata, repositories and management boundaries. | R | [state](../lifecycle/state.md) |
| `context list [--detailed]` | Lists the contexts with their context id, and marks the current one. | R | [state](../lifecycle/state.md) |
| `context delete --name <name> [--abandon]` | Deletes a context. Refused while it owns anything. `--abandon` gives the context up with what it owns, also when its records cannot be read; it releases the context's claims. Attended only with `--abandon`: it then takes no `--yes` or `--accept`. | S | [state](../lifecycle/state.md) |

## Git

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `git update [--name <name>] --from-dir <dir> [--message <text>] [--local \| --base <commit>]` | Updates the blueprint of the selected context from a folder. Use `--context` to select the context and `--name` to select a repository. `--local` commits to the copy only. `--base` names the commit the folder was made from. | C | [state](../lifecycle/state.md) |
| `git list [--detailed]` | Lists repositories by branch, sync state and last sync. Details include the server, head and revision marks. | R | [git](../gitops/git.md) |
| `git log --name <name> [--path <path>] [--limit <count>]` | Shows the history, with the two marks. | R | [git](../gitops/git.md) |
| `git clone --name <name> --output-dir <dir>` | Makes a working clone for a person. | X | [git](../gitops/git.md) |
| `git sync [--name <list> \| -l <selector>]` | Syncs back now and prints the state of each repository. | C | [git](../gitops/git.md) |
| `git publish [--name <list> \| -l <selector>] [--force]` | Pushes the copy, also to a server that `apply` built again. `--force` puts the copy back over a diverged server. | C; S when `--force` is given | [git](../gitops/git.md) |
| `git repair-access --server <name>` | Repairs lost Git access without publication or deployment. | S | [secrets](../trust/secrets.md) |
| `git import --name <name>` | Takes the server's history as the copy. | C; S when commits of the copy would be lost | [git](../gitops/git.md) |
| `git check [--name <list> \| -l <selector>] [--candidate <name>=<commit> ...]` | Checks local copies or a candidate set before deployment. Repeat `--candidate` once per changed repository. | R | [compatibility](../gitops/compatibility.md) |
| `git delete --name <name>` | Removes the copy of a repository that is no longer declared. Never touches the server. | C; S when the server lacks commits | [git](../gitops/git.md) |

## Catalog

The catalog belongs to the controller and is shared by its contexts.

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `catalog addon add (--from-file <archive> \| --from-dir <dir>) [--sha256 <hex>]` | Adds a package and records its SHA-256. `--from-dir` packs the folder first. | C | [packages](../gitops/packages.md) |
| `catalog addon list [--detailed]` | Lists the packages in the catalog. | R | [packages](../gitops/packages.md) |
| `catalog addon show --name <name> [--version <version>]` | Shows the inputs and steps of a package, and where each input goes: Git or Bootwright. | R | [packages](../gitops/packages.md) |
| `catalog addon export --name <name> --version <version> --output-dir <dir>` | Unpacks a package into a folder. | X | [packages](../gitops/packages.md) |
| `catalog addon delete --name <name> --version <version>` | Deletes a package. Refused while a binding or a `metadata.yaml` of any context names that version. | C | [packages](../gitops/packages.md) |
| `catalog artifact add --name <name> (--from-file <file> \| --from-url <url> \| --from-url-file <file>) [--sha256 <hex>] [--format <format>] [--member <path>...]` | Adds a file that a step needs: OS install media, an installer, a client tool. `--from-url-file` reads a URL that holds a credential from a file, or `-` for standard input. | C | [trust](../trust/trust.md) |
| `catalog artifact show --name <name>` | Shows a local artifact. | R | [trust](../trust/trust.md) |
| `catalog artifact list [--detailed]` | Lists the artifacts in the catalog. | R | [trust](../trust/trust.md) |
| `catalog artifact delete --name <name>` | Deletes an artifact. | C | [trust](../trust/trust.md) |
| `catalog verify` | Hashes every entry again and compares. | R | [trust](../trust/trust.md) |

## Secrets

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `secret set (--name <name> \| --of <Kind>/<name>) [--part <part>] [--from-file <file>] [--expires <date>]` | Stores a value, from a file or from standard input. `--of` stores a produced value of an object, for example a saved kubeconfig. | C | [secrets](../trust/secrets.md) |
| `secret enroll --name <name> --user <id> --from-file <file>` | In manual mode, requests the first managed GitLab Owner token after installation using temporary administrator authorization. | S | [Git](../gitops/git.md) |
| `secret generate [--name <list> \| -l <selector>] [--renew]` | Generates declared values that are missing. `--renew` replaces them. | C | [secrets](../trust/secrets.md) |
| `secret describe --name <name>` | Lists consumers, versions and expiration without values. | R | [secrets](../trust/secrets.md) |
| `secret rotate --name <name>` | Coordinates managed Git grant rotation using a staged management credential. | C; S when the plan has a sensitive effect | [secrets](../trust/secrets.md) |
| `secret list [--produced] [--detailed]` | Lists credential status, type and expiry. Use `--produced` for credentials by object. Details include part names and expiry dates. | R | [secrets](../trust/secrets.md) |
| `secret reveal (--name <name> \| --of <Kind>/<name>) --part <part> [--output-file <file>]` | Reveals one part. The only reveal command. | R (reveal) | [secrets](../trust/secrets.md) |
| `secret delete --name <name>` | Removes a value. Refused while a record uses it. | C | [secrets](../trust/secrets.md) |
| `secret rekey` | Encrypts the keyring under a new key. | C | [secrets](../trust/secrets.md) |

## Machines

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `machine rsh --name <machine> [--ssh-user <user>] [--ssh-id-file <file>]` | Opens a shell on the machine. | X | [access](../trust/access.md) |
| `machine exec (--name <list> \| -l <selector>) [--ssh-user <user>] [--ssh-id-file <file>] [--sudo] -- <command>` | Runs a command on many machines, with the output prefixed by machine. | X | [access](../trust/access.md) |
| `machine cp (--name <list> \| -l <selector>) --from <src> --to <dst> [--overwrite] [--ssh-user <user>] [--ssh-id-file <file>]` | Copies files to machines. | C | [access](../trust/access.md) |
| `machine enroll (--name <list> \| -l <selector>) [--ssh-user <user>] [--ssh-id-file <file> \| --ssh-ask-password] [--sudo-ask-password]` | Sets up and verifies lifecycle logins on provided machines. Skips working logins and prompts once per administrator credential if setup is needed. Defaults to the invoking operator. At the sudo prompt, press Enter to reuse the SSH password. Use `--sudo-ask-password=false` for passwordless sudo. | C | [access](../trust/access.md) |
| `machine trust (--name <list> \| -l <selector>)` | Records the SSH host key of a machine whose key Bootwright did not make at install: a `provided` machine, or an installed one whose host-key trust was lost. | S | [trust](../trust/trust.md) |
| `machine discover (--name <list> \| -l <selector>)` | Reads the Redfish hardware and disk inventory independently per Machine. Retains successful results if another Machine fails. Where Redfish lacks OS disk identities, plans the RAM-only inventory step with its prerequisites, the serving `ArtifactServer` included, and records the run as an operation. Confirmation or `--yes` permits this on eligible uninstalled machines. Repeat the same selection to resume interrupted inventory. | C | [machines](../base/machines.md) |
| `machine check (--name <list> \| -l <selector>)` | Reads identity, power and media for each named machine, including before bare-metal installation. | R | [machines](../base/machines.md) |
| `machine power start (--name <list> \| -l <selector>)` | Powers machines on. The controller host is never a target. | C | [machines](../base/machines.md) |
| `machine power stop (--name <list> \| -l <selector>) [--hard]` | Powers machines off. The controller host is never a target. | C; S when `--hard` is given for a recorded cluster member | [machines](../base/machines.md) |
| `machine power restart (--name <list> \| -l <selector>) [--hard]` | Restarts machines. The controller host is never a target. | C; S when `--hard` is given for a recorded cluster member | [machines](../base/machines.md) |
| `machine media eject (--name <list> \| -l <selector>)` | Ejects verified virtual media. | C; S when bare-metal media has no receipt | [machines](../base/machines.md) |
| `machine bmc info (--name <list> \| -l <selector>)` | Read controller, power, media and drive status over verified TLS. No machine identity proof or previous installation required. | R | [machines](../base/machines.md) |
| `machine bmc restart (--name <list> \| -l <selector>)` | Restarts each physical machine's BMC while preserving host power. Requires empty media slots. | C | [machines](../base/machines.md) |

The `--ssh-*` flags override the login for this command only; a delegated
session refuses them ([access](../trust/access.md)).

## Clusters

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `cluster rsh --name <cluster> [--node <name>] [--ssh-user <user>] [--ssh-id-file <file>]` | Opens a shell on a node of the cluster. | X | [access](../trust/access.md) |
| `cluster exec --name <cluster> [--node <list>] [--ssh-user <user>] [--ssh-id-file <file>] [--sudo] -- <command>` | Runs a command on nodes of the cluster. | X | [access](../trust/access.md) |
| `cluster oc --name <cluster> -- <args>` | Runs the vendor client `oc` of the cluster's version with Bootwright's identity. | X | [access](../trust/access.md) |
| `cluster kubectl --name <cluster> -- <args>` | Runs the vendor client `kubectl` of the cluster's version with Bootwright's identity. | X | [access](../trust/access.md) |

## Controller and general

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `controller status` | Shows the installed controller and runtime identity. | R | [controller](../base/controller.md) |
| `controller check [--context <name>]` | Checks the host and the named or current context's local prerequisites. | R | [controller](../base/controller.md) |
| `controller install` | Prepares the controller host: packages, runtime, timer units, the default add-ons in the catalog. | C | [controller](../base/controller.md) |
| `controller prepare [--context <name>]` | Prepares host packages and approved clients for the selected scope. Accepts the apply selection flags, `--dry-run` and `--yes`. | C | [controller](../base/controller.md) |
| `controller uninstall [--discard-unreadable]` | Removes Bootwright from the controller host. Refused while any context exists. `--discard-unreadable` also discards the contexts and claims this build cannot read. Attended only with `--discard-unreadable`: it then takes no `--yes`. | C; S when `--discard-unreadable` is given | [controller](../base/controller.md) |
| `controller trust show` | Shows the tool policy of `/etc/bootwright/tools.json`: signers with fingerprint, scope, layout and key expiry, approved downloads, client pairs, release images and revocations. Never prints key material. | R | [controller](../base/controller.md) |
| `controller trust signer add --name <name> (--from-file <file> \| --from-url <url>) --fingerprint <hex> --tools <list> (--signed-list <file> \| --checksum-list <file> --checksum-signature <file> \| --signature-suffix <suffix>) [--origins <list>]` | Declares a vendor's signing key, the families it may approve, the origins it covers and where the vendor publishes its signatures. Adds the key only when the full fingerprint typed equals the key's. Attended only: it takes no `--yes` or `--accept`. | S | [controller](../base/controller.md) |
| `controller trust signer remove --name <name>` | Removes a signer and its key file. What it approved stays usable until revoked. | C | [controller](../base/controller.md) |
| `controller trust approve --artifact <name> (--sha256 <hex> \| --from-url <url> \| --remove)` | Approves the digest of one exact vendor download. `--from-url` downloads the file, shows its SHA-256 and keeps no bytes. Attended only with `--from-url`: it then takes no `--yes` or `--accept`. `--remove` withdraws the approval of that artifact. | C; S when `--from-url` is given | [controller](../base/controller.md) |
| `controller trust revoke --sha256 <hex> [--remove]` | Revokes a digest: no approval, signature or pin can use those bytes again. `--remove` undoes the revocation of that digest, attended only and with a warning: it then takes no `--yes` or `--accept`. | C; S when `--remove` is given | [controller](../base/controller.md) |
| `controller trust client set (--release <version> \| --provider <name>) --version <version> --sha256 <hex> [--server-version <version>]` | Approves the client pair of a running cluster, or the `virtctl` of a MachineProvider with its host version. | C | [controller](../base/controller.md) |
| `controller trust client remove (--release <version> \| --provider <name>)` | Removes a client pair approval. | C | [controller](../base/controller.md) |
| `controller trust release-image set --version <version> --sha256 <hex>` | Approves the release image digest for FIPS installer extraction of one exact OpenShift version. | C | [controller](../base/controller.md) |
| `controller trust release-image remove --version <version>` | Removes a release image approval. | C | [controller](../base/controller.md) |
| `access check --user <user> --kind Machine --name <name> --action rsh` | Tests delegated shell permission. | R | [access](../trust/access.md) |
| `access check --user <user> --kind Machine --name <name> --action exec -- <command>` | Tests the exact command without executing it. | R | [access](../trust/access.md) |
| `access set --from-file <file>` | Sets the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator only. | C | [access](../trust/access.md) |
| `access show` | Shows the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator; through the delegated entry, only the caller's own grants ([access](../trust/access.md)). | R | [access](../trust/access.md) |
| `access delete` | Deletes the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator only. | C | [access](../trust/access.md) |
| `version` | Prints the version of Bootwright. | X | [cli](cli.md) |
| `help` | Prints the top-level help. | X | [cli](cli.md) |
| `completion --shell <shell>` | Prints the shell completion script. | X | [cli](cli.md) |
| `explain --code <code>` | Prints the diagnostics row of a code. | X | [cli](cli.md) |
| `schema [--kind <kind>] [--view authored\|effective]` | Prints the authored or effective JSON schema of the kinds. | X | [cli](cli.md) |

## Parallelism

`--parallelism N` sets the maximum number of simultaneous Bootwright tasks
in one invocation. The default is 16. Use 1 for serial work. Supply a positive
decimal integer. The limit applies to independent targets in `apply`, `diff`,
`preflight`, `destroy`, `forget`, operation resume and replan, controller
preparation and checks, `get`, status, context, catalog and operation
reports, recovery activation, Git operations, Secret listing, generation
and rotation, machine checks, discovery, trust, enrollment, power, media, BMC, copy
and multi-target exec sessions. See command help for availability.

Nested Bootwright tasks share the same budget. An installer can borrow
spare slots for node operations. Vendor tools control their own threads.
Dependencies, shared writers and checks covering the entire selection
take precedence ([PLAN-23](../lifecycle/plan.md)). For example, Git
publication checks remote heads concurrently and rechecks the approved
set before each ordered push.

## Not in the tree

The tree has no `render`, `sbom`, `history`, `rebind-host`,
`cluster update-admin-creds`, `cluster kubeconfig`, `cluster keyring`,
`git info`, `git status`, `git server ...` or `catalog media`
command, and no sign-on suspend or resume command: set
`spec.access.dashboard.oidc.suspended` and run `apply`
([ceph](../base/ceph.md#logins-and-sign-on), DEC-128). No command has the flags
`--until`, `--stage`, `--keep-going` or `--authorize`. To
read a history, use `git log` and `status`. Install media are artifacts
of the catalog. The delegated entry `__bootwright_delegate` of
[access](../trust/access.md) is the one unlisted command: only `sudo` runs
it, and help and completion never show it.
