# Command line: scenarios

Rules: [cli](cli.md).

### CLI-S1 An ordinary change at a terminal

Proves: CLI-25, CLI-26.

- Given a terminal and a changed input of the `storage` binding, which targets
  `role: workload`
- When the operator runs `bootwright apply --kind KubernetesCluster --name east`
- Then Bootwright shows the plan and asks one question that names the context
  and `east`
- And the operator answers `yes`, and Bootwright starts the steps

### CLI-S2 A script without `--yes`

Proves: CLI-25, CLI-29.

- Given a script with no terminal and a plan with ordinary changes only
- When it runs `bootwright apply -o json` without `--yes` and without `--accept`
- Then Bootwright refuses the command with `cli.not-confirmed` and changes
  nothing
- And the same command with `--yes` starts without a question

### CLI-S3 Sensitive effects in automation

Proves: CLI-25, CLI-30, CLI-33.

- Given a script and a copy of `infra` that has diverged from the server
- When it runs `bootwright git publish --name infra --force --dry-run`
- Then Bootwright prints the plan and the acceptance id `3f9a1c0b2e7d` and
  changes nothing
- And the same command with `--dry-run --accept 3f9a1c0b2e7d` also changes
  nothing
- And the same command with `--yes` and no id is refused with
  `safety.acceptance-required`
- And the same command with `--accept 3f9a1c0b2e7d` asks no question and starts

### CLI-S4 Selections that are refused

Proves: CLI-19, CLI-22, CLI-23.

- Given no cluster with the label `role: archive`
- When the operator runs
  `bootwright apply --kind KubernetesCluster -l role=archive`
- Then Bootwright refuses the command with `cli.empty-selection` and changes
  nothing
- And `bootwright get --kind KubernetesCluster -l role=archive` prints an empty
  result and no diagnostic
- And `bootwright get --kind KubernetesCluster --name east -l role=hub` is
  refused with `cli.usage`

### CLI-S5 Forget is attended only

Proves: CLI-1, CLI-31, CLI-32.

- Given the cluster `west` that can no longer be reached
- When a script runs `bootwright forget --kind KubernetesCluster --name west
  --accept 3f9a1c0b2e7d`
- Then Bootwright refuses the command with `cli.usage`, because `forget` has no
  `--accept`
- And the same command without `--accept` in the script is refused with
  `cli.not-confirmed`
- And at a terminal, the operator types the acceptance id at the question

### CLI-S6 No current context

Proves: CLI-13, CLI-14, CLI-35, CLI-53.

- Given a controller with no current context
- When the operator runs `bootwright status`
- Then Bootwright refuses the command with `cli.no-context`
- And `bootwright validate --from-dir input-files` checks the folder without a
  context
- And `bootwright version` prints the version, the build id and
  `bootwright.io/v1alpha1`
- And a development binary copied outside its checkout still identifies the
  original commit and whether it included local changes, in text and JSON

### CLI-S7 Two proxy rules

Proves: CLI-38, CLI-39, CLI-50, CLI-51.

- Given `HTTPS_PROXY` set in the shell, and a controller Machine whose egress
  profile selects the `Proxy` `proxy`
- When the operator runs `bootwright catalog artifact add --name demo-media
  --from-url <url>`
- Then Bootwright fetches the file through `HTTPS_PROXY`, except for a
  destination in `NO_PROXY`
- And the elevated process of the command receives `HTTPS_PROXY` and `NO_PROXY`
  as `sudo` arguments before `--`
- And `bootwright apply` in the context ignores `HTTPS_PROXY` and uses the
  `Proxy` `proxy`
- And `HTTPS_PROXY=ftp://proxy.example.com` is refused with
  `cli.proxy-invalid` before `sudo` runs

### CLI-S8 Explain a code

Proves: CLI-13, CLI-16.

- Given any controller, with or without a context
- When the operator runs `bootwright explain --code cli.empty-selection`
- Then Bootwright prints the class `refused`, the situation and the next step

### CLI-S9 A scoped request

Proves: CLI-18, CLI-41, CLI-54.

- Given a Machine field that a Machine may inherit from its defaults
- When the operator runs `bootwright schema --kind Machine`
- Then the field is optional in the printed schema
- And with `--view effective` the same field is required
- And `--view rendered` is refused with `cli.usage`
- When the operator runs `bootwright apply --with-bindings` with no selection
- Then Bootwright refuses it with `cli.usage`
- And it accepts `bootwright apply --kind Machine --name node --with-bindings`

### CLI-S10 Help at any depth

Proves: CLI-3, CLI-4, CLI-9, CLI-10, CLI-11, CLI-12, CLI-52.

- When the operator runs `bootwright machine` or `bootwright git`
- Then each prints the same text as its `--help`
- And `machine check` names the missing `--name` or `--selector` and shows the
  usage
- And `machine exec --name example -- tool --help` passes `--help` to the tool
- And `--color always -o json machine --help` returns one uncolored document

### CLI-S11 Inspect and resume

Proves: CLI-42.

- Given `bootwright apply --kind KubernetesCluster --name east` was interrupted
  as operation `op-41`, and a newer commit was merged into `blueprint`
- When the operator runs `bootwright operation resume --id op-41 --dry-run`
- Then the plan covers only `east` and uses the pins of `op-41`
- When the operator runs `bootwright operation resume --id op-40` for an
  operation that is not the latest unfinished attempt
- Then Bootwright refuses it before any effect

### CLI-S12 Preflight reports and never consents

Proves: CLI-43.

- Given a plan for `east` with a Secret that is missing from the keyring
- When the operator runs
  `bootwright preflight --kind KubernetesCluster --name east`
- Then the credential check is `blocked` and the native checks are not run
- And the report shows no acceptance id, and the exit code is 1
- When the Secret is stored and the operator runs the same command
- Then the native checks are `unverified`, and the exit code is 0
- And `--observe` is needed to run them

### CLI-S13 A secret never on the command line

Proves: CLI-7, CLI-37.

- Given contexts `prod` and `lab` on one controller
- When the operator runs `bootwright secret set --name git-root-password
  --from-file pw` in `lab`
- Then the value is read from the file and stored in the keyring of `lab` only
- And `bootwright secret describe --name git-root-password --context prod`
  shows no new version
- And `bootwright secret set --name git-root-password --value pw` is refused
  with `cli.usage`, because no flag takes a secret value

### CLI-S14 Generic commands on objects of any extension

Proves: CLI-47, CLI-48.

- Given a context with the clusters `east` and `west` of two extensions, and an
  existing cluster `partner` without one
- When the operator runs `bootwright get --kind KubernetesCluster`
- Then the result holds all three, and shows the extension of each
- And `bootwright --help` lists the same commands, whatever extensions the
  catalog holds
- And `bootwright get --kind DemoCluster` is refused with `cli.usage`

### CLI-S15 Reference of an extension

Proves: CLI-13, CLI-16, CLI-17, CLI-49.

- Given version 1.1.0 of `demo-store` is active, with the diagnostic prefix
  `demo-store`
- When the operator runs `bootwright schema --kind StorageCluster --extension
  demo-store`
- Then Bootwright prints the schema of the kind with the `config` of version
  1.1.0, without the network and without a context
- And without `--extension` it prints the kind, and names the extensions that
  serve it where the `config` stands
- And `bootwright explain --code <code>` prints the row of a code
  `demo-store.*` from the specs of that version
- When no extension of the catalog has that name
- Then `schema` is refused with `cli.usage`
