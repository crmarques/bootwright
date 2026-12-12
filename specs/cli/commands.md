# Command tree

This file lists every Bootwright command with its own flags, a one-line
summary, its mark and the file that owns its behavior. It states no behavior
itself. To learn what a command does, open the file in the Owner column.

- **Area:** none
- **Owns:** which commands exist, their own flags, their marks, and which file owns each one
- **Related:** [cli](cli.md), [output](output.md), [safety](../lifecycle/safety.md), [state](../lifecycle/state.md)

## Scope

- The grammar, the global flags, the selection flags, `--dry-run`, `--yes` and `--accept`: [cli](cli.md).
- Text output, the JSON document, exit codes and the diagnostic model: [output](output.md).
- Sensitive effects and the acceptance id: [safety](../lifecycle/safety.md).

## Model

The marks:

| Mark | Meaning |
| --- | --- |
| R | The command reads only. |
| R (reveal) | The command reads only and reveals a secret value; [secrets](../trust/secrets.md) logs each reveal. |
| C | The command changes something and asks once. |
| S | The command may have sensitive effects. |
| X | Utility or direct session outside the lifecycle plan. Forwarded commands can change the target. |

A command marked C or S also takes `--dry-run` and `--yes`, and for S
`--accept <id>` except for the two attended-only commands. See [CLI](cli.md).

`K` is a kind, `<n>` is one name, `<list>` is a comma-separated list of names
and `<sel>` is a label selector.

## Lifecycle

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `validate [--from-dir <dir>] [--effective]` | Checks the input offline and prints what each binding selects. `--from-dir` checks a folder before it is committed. `--effective` prints the objects with their defaults. | R | [input](../lifecycle/input.md) |
| `apply [--kind K (--name <list> \| -l <sel>)] [--release-rebuild replay\|direct] [--replan <operation> \| --recover <point-id>]` | Applies selected intent, resumes pinned work, replans or restores a recovery point. Never retires workloads. | C, S | [apply](../lifecycle/apply.md) |
| `destroy (--all \| --kind K --name <list> \| --undeclared [--kind K [--name <list>]]) [--target <name>] [--disposition retain\|detach\|remove] [--replan <operation>]` | Retires selected objects. Select a disposition for individual or undeclared add-ons. | C, S | [destroy](../lifecycle/destroy.md) |
| `forget --kind K --name <list>` | Drops the records of objects that can no longer be reached. Removes nothing. Attended only: it has no `--accept`. | S | [destroy](../lifecycle/destroy.md) |
| `diff [--observe] [--exit-code]` | Shows what the next `apply` would do. `--observe` also reads the native objects. | R | [plan](../lifecycle/plan.md) |
| `status` | Reports operations, hand-off, desired and applied commits, the recoverable point, outstanding changes and the next action. | R | [state](../lifecycle/state.md) |
| `logs [--operation <id>] [--follow]` | Reads the log of an operation. | R | [state](../lifecycle/state.md) |
| `get --kind K [--name <list> \| -l <sel>]` | Lists the objects of a kind with their outcome. `-o yaml` gives the declared object and what Bootwright recorded. | R | [state](../lifecycle/state.md) |

## Context

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `context init --name <n> [--from-dir <dir>]` | Creates the context, its id, its keyring and `blueprint` with a first commit. | C | [state](../lifecycle/state.md) |
| `context init --name <n> --from-git <url> --owner-id <id>` | Reconstructs Git copies after controller loss. Credentials and ownership require separate proof. Attended only: it has no `--accept`. | S | [state](../lifecycle/state.md) |
| `context update [--repository <name>] --from-dir <dir> [--message <text>] [--local]` | Makes the tree of a copy equal to a folder, as one commit. `--local` commits to the copy only. | C | [state](../lifecycle/state.md) |
| `context use --name <n>` | Sets the current context. | X | [state](../lifecycle/state.md) |
| `context list` | Lists the contexts with their context id, and marks the current one. | R | [state](../lifecycle/state.md) |
| `context delete --name <n>` | Deletes a context. Refused while it owns anything. | S | [state](../lifecycle/state.md) |
| `context backup --output-file <f> [--evidence <f>]` | Writes an encrypted backup with its recovery manifest and any supplied evidence. | X | [state](../lifecycle/state.md) |
| `context restore --from-file <f> [--replace]` | Rebuilds a context from a backup. With `--replace`, restores a matching context while preserving newer evidence. | S | [state](../lifecycle/state.md) |

## Git

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `git repo list` | Lists the repositories with server, branch, head, state against the server, time of the last sync, applied mark and compatible mark. | R | [git](../gitops/git.md) |
| `git repo log --name <n> [--path <p>] [--limit <n>]` | Shows the history, with the two marks. | R | [git](../gitops/git.md) |
| `git repo clone --name <n> --output-dir <dir>` | Makes a working clone for a person. | X | [git](../gitops/git.md) |
| `git repo sync [--name <list>]` | Syncs back now and prints the state of each repository. | C | [git](../gitops/git.md) |
| `git repo publish [--name <list>] [--force]` | Pushes the copy, also to a server that `apply` built again. `--force` puts the copy back over a diverged server. | C; `--force` S | [git](../gitops/git.md) |
| `git repo import --name <n>` | Takes the server's history as the copy. | C; S if commits of the copy would be lost | [git](../gitops/git.md) |
| `git repo check [--name <list>] [--candidate <name>=<commit> ...]` | Checks local copies or a candidate set before deployment. Repeat `--candidate` once per changed repository. | R | [compatibility](../gitops/compatibility.md) |
| `git repo delete --name <n>` | Removes the copy of a repository that is no longer declared. Never touches the server. | C; S if the server lacks commits | [git](../gitops/git.md) |

## Catalog

The catalog belongs to the controller and is shared by its contexts.

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `catalog addon add (--from-file <tgz> \| --from-dir <dir>) [--sha256 <hex>]` | Adds a package and records its SHA-256. `--from-dir` packs the folder first. | C | [packages](../gitops/packages.md) |
| `catalog addon list` | Lists the packages in the catalog. | R | [packages](../gitops/packages.md) |
| `catalog addon info --name <n> [--version <v>]` | Shows the inputs and steps of a package, and where each input goes: Git or Bootwright. | R | [packages](../gitops/packages.md) |
| `catalog addon export --name <n> --version <v> --output-dir <dir>` | Unpacks a package into a folder. | X | [packages](../gitops/packages.md) |
| `catalog addon delete --name <n> --version <v>` | Deletes a package. Refused while a binding or a `metadata.yaml` of any context names that version. | C | [packages](../gitops/packages.md) |
| `catalog artifact add --name <n> (--from-file <f> \| --from-url <url> \| --from-url-file <f>) [--sha256 <hex>]` | Adds a file that a step needs: OS install media, an installer, a client tool. `--from-url-file` reads a URL that holds a credential from a file, or `-` for standard input. | C | [trust](../trust/trust.md) |
| `catalog artifact list` | Lists the artifacts in the catalog. | R | [trust](../trust/trust.md) |
| `catalog artifact delete --name <n>` | Deletes an artifact. | C | [trust](../trust/trust.md) |
| `catalog verify` | Hashes every entry again and compares. | R | [trust](../trust/trust.md) |

## Secrets

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `secret set (--name <n> \| --of <Kind>/<name>) [--part <p>] [--from-file <f>] [--expires <date>]` | Stores a value, from a file or from standard input. `--of` stores a produced value of an object, for example a saved kubeconfig. | C | [secrets](../trust/secrets.md) |
| `secret generate [--name <list>] [--renew]` | Generates declared values that are missing. `--renew` replaces them. | C | [secrets](../trust/secrets.md) |
| `secret list [--produced]` | Lists the declared Secrets with type, parts, expiry and `present`, `missing` or `unused`. `--produced` lists the produced values by object. | R | [secrets](../trust/secrets.md) |
| `secret show (--name <n> \| --of <Kind>/<name>) --part <p> [--output-file <f>]` | Reveals one part. The only reveal command. | R (reveal) | [secrets](../trust/secrets.md) |
| `secret delete --name <n>` | Removes a value. Refused while a record uses it. | C | [secrets](../trust/secrets.md) |
| `secret rotate-key` | Encrypts the keyring under a new key. | C | [secrets](../trust/secrets.md) |

## Machines

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `machine rsh --name <m> [--ssh-user <u>] [--ssh-id-file <f>]` | Opens a shell on the machine. | X | [access](../trust/access.md) |
| `machine exec (--name <list> \| -l <sel>) [--ssh-user <u>] [--ssh-id-file <f>] [--sudo] -- <command>` | Runs a command on many machines, with the output prefixed by machine. | X | [access](../trust/access.md) |
| `machine cp --name <list> --from <src> --to <dst> [--overwrite] [--ssh-user <u>] [--ssh-id-file <f>]` | Copies files to machines. | C | [access](../trust/access.md) |
| `machine enroll --name <m> [--ssh-user <u>] [--ssh-id-file <f> \| --ssh-ask-password]` | Sets up the declared lifecycle login on a `provided` machine. | C | [access](../trust/access.md) |
| `machine trust --name <list>` | Records the SSH host key of a machine whose key Bootwright did not make at install: a `provided` machine, or an installed one whose host-key trust was lost. | S | [trust](../trust/trust.md) |
| `machine discover --name <list>` | Reads the hardware and disk inventory. | C | [machines](../base/machines.md) |
| `machine check --name <m>` | Reads power, hardware and media state through the provider. | R | [machines](../base/machines.md) |
| `machine start --name <list>` | Powers machines on. The controller host is never a target. | C | [machines](../base/machines.md) |
| `machine stop --name <list> [--hard]` | Powers machines off. The controller host is never a target. | C | [machines](../base/machines.md) |
| `machine restart --name <list> [--hard]` | Restarts machines. The controller host is never a target. | C | [machines](../base/machines.md) |
| `machine media eject --name <list>` | Ejects the virtual media through the BMC. | C | [machines](../base/machines.md) |
| `machine bmc restart --name <list>` | Restarts the BMC of each machine through the BMC. | C | [machines](../base/machines.md) |

The `--ssh-*` flags override the login for this command only; a delegated
session refuses them ([access](../trust/access.md)).

## Clusters

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `cluster rsh --name <c> [--node <n>] [--ssh-user <u>] [--ssh-id-file <f>]` | Opens a shell on a node of the cluster. | X | [access](../trust/access.md) |
| `cluster exec --name <c> [--node <list>] [--ssh-user <u>] [--ssh-id-file <f>] [--sudo] -- <command>` | Runs a command on nodes of the cluster. | X | [access](../trust/access.md) |
| `cluster oc --name <c> -- <args>` | Runs the vendor client `oc` of the cluster's version with Bootwright's identity. | X | [access](../trust/access.md) |
| `cluster kubectl --name <c> -- <args>` | Runs the vendor client `kubectl` of the cluster's version with Bootwright's identity. | X | [access](../trust/access.md) |

## Controller and general

| Command | Does | Mark | Owner |
| --- | --- | --- | --- |
| `install` | Prepares the controller host: packages, runtime, timer units, the default add-ons in the catalog. | C | [controller](../base/controller.md) |
| `uninstall` | Removes Bootwright from the controller host. Refused while any context exists. | C | [controller](../base/controller.md) |
| `policy set --from-file <f>` | Sets the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator only. | C | [access](../trust/access.md) |
| `policy show` | Shows the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator; through the delegated entry, only the caller's own grants ([access](../trust/access.md)). | R | [access](../trust/access.md) |
| `policy delete` | Deletes the `SessionAccessPolicy`. Acts on the policy of the context of `--context` (default: the current context). Host administrator only. | C | [access](../trust/access.md) |
| `version` | Prints the version of Bootwright. | X | [cli](cli.md) |
| `help` | Prints the top-level help. | X | [cli](cli.md) |
| `completion --shell <s>` | Prints the shell completion script. | X | [cli](cli.md) |
| `explain --code <c>` | Prints the diagnostics row of a code. | X | [cli](cli.md) |
| `schema [--kind <K>]` | Prints the JSON schema of the kinds. | X | [cli](cli.md) |

## Not in the tree

The tree has no `render`, `sbom`, `history`, `rebind-host`,
`cluster update-admin-creds`, `cluster kubeconfig`, `cluster keyring`,
`git repo info`, `git repo status`, `git server ...` or `catalog media`
command, and no sign-on suspend or resume command. No command has the flags
`--until`, `--stage`, `--keep-going`, `--parallelism` or `--authorize`. To
read a history, use `git repo log` and `status`. Install media are artifacts
of the catalog. The delegated entry `__bootwright_delegate` of
[access](../trust/access.md) is the one unlisted command: only `sudo` runs
it, and help and completion never show it.
