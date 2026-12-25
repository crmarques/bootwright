# Runbook

- **Area:** `runbook` (rules `RUNBOOK-n`, codes `runbook.*`)
- **Owns:** The pages that lead a person to the same platform without `apply`, and
  the `runbook` command
- **Related:** [build](build.md), [calls](../core/calls.md), [input](input.md),
  [secrets](../trust/secrets.md)

## Model

The input files have two ways out. `apply` builds what they declare. A **runbook**
says in Markdown how a person builds the same with the tools of the vendors. A
person who does not know the platform pastes its commands from top to bottom and
ends with the same result.

```
                                      ┌─► apply:   Bootwright does each unit
 input files ─► validate ─► units ────┤
                                      └─► runbook: one page per unit
```

`bootwright runbook --to <folder>` writes it, for example into a folder of the input
repository. It covers the first build, where nothing exists yet.

| Path | Holds |
| --- | --- |
| `README.md` | What to have ready, the variables with their values, the pages in order, the last step. |
| `functions.sh`, `take.json` | The shell functions that the pages use. What the last step gives to Bootwright. |
| `<nn>-<Kind>-<name>.md` | How to build one unit. The number gives the order. |
| `<nn>-<Kind>-<name>/` | The files of this page, with variables. |

### Variables

The pages hold no value of the input and no secret, only variables. The start page
has the one block that sets them all. A person pastes it once in each new shell.

```sh
source ./functions.sh
context demo 5f0c2a9be1d84c37 3f9c1e0a772b  # name, id, commit of the input
programs bootwright jq netctl
value DATA_GATEWAY 192.0.2.1  # gateway
secret LOGIN bootwright secret reveal --context "$CONTEXT" --name login
ready
```

Before the first use, `bootwright secret set` or `secret generate` gives each secret
its value. The start page lists these commands. A person can use another vault.

### A page

A page says what it builds and which pages come before it. Then come its
instructions, each with a title, at most two sentences and one block of commands.
The last ones check the result.

````markdown
## 2. Create the network

One of somebody else stays as it is.

```sh
(
begin DATA_GATEWAY LOGIN_FILE OWNER

owner=$(netctl owner data --login "${LOGIN_FILE}")
[[ $owner = nobody || $owner = "${OWNER}" ]] || stop 'It belongs to somebody else.'
DATA_ID=$(netctl apply data --gateway "${DATA_GATEWAY}" --login "${LOGIN_FILE}")

keep DATA_ID  # for later pages
)
```
````

## Rules

### What it holds

- **RUNBOOK-4** Bootwright MUST write a runbook only for input that passes
  `validate`, and only from the input and the build of Bootwright. It contacts
  nothing and reads no secret. The same input gives the same bytes.
- **RUNBOOK-5** The runbook MUST have one page for each unit that `apply` would build
  for this input when nothing exists yet, after the pages of its needs.
- **RUNBOOK-6** When an implementation or an add-on has no instructions for a unit,
  Bootwright MUST refuse (`runbook.unsupported`), name each such unit and write
  nothing. A runbook with a gap never exists.
- **RUNBOOK-7** After a person followed every page, `read` of each unit MUST answer
  `present`, for a context with the same id. Only native ids, random values and times
  may differ from an `apply`.
- **RUNBOOK-9** A page MUST use the tools of the vendor and common programs, never code
  of Bootwright besides the commands `secret` and `context`. The start page lists every
  program that must be there.
- **RUNBOOK-15** Work without a command, such as putting a cable into a host, MUST be
  an instruction of its own. The start page lists each page that has one.

### Values and secrets

- **RUNBOOK-37** No page and no file beside it may hold a value of the input or of a
  Secret. It names a variable. A value is a text or a number of a field. A list or an
  object that only an earlier page knows is one variable that holds JSON. Keys, names of
  objects and of entries of a list, booleans and the words of an enumeration are no
  values: they decide what a page looks like.
- **RUNBOOK-38** Two inputs that differ only in values MUST give the same pages. Only
  the block of the start page differs.
- **RUNBOOK-12** A secret MUST reach a tool only through standard input or a private
  file in memory. A block that would make it an argument of a command is a fault of
  the implementation, and Bootwright refuses it (`runbook.unsafe`).
- **RUNBOOK-41** `functions.sh` MUST keep secrets only in shell variables that are not
  exported and in private files in memory that go when the shell ends. Only a boot medium
  and the files that its installer fetches may lie on a disk, in a private folder that
  the page removes at its end. The programs of a block also get the login of the
  controller's proxy in their environment, because `curl` and `oc` read it only there.
- **RUNBOOK-45** A secret that a page makes MUST go to `bootwright secret set` in the
  same block, so that a later page and a later `apply` find it.

### Safe to follow

- **RUNBOOK-40** A block MUST judge its result itself. It stops at the first command
  that fails and ends with `ok` only after success. A broken connection is a failure,
  never the answer "no".
- **RUNBOOK-29** A block MUST NOT start while one of its variables is empty. It names
  the empty one.
- **RUNBOOK-43** What creates or changes a thing MUST first check that the thing is
  absent or has the mark of this context (SAFETY-2). What erases a disk first proves the
  machine and the disk (SAFETY-6).
- **RUNBOOK-13** Before a block that loses data or trusts something new, the page MUST
  say what is lost or trusted, and how to see that it is the right thing.
- **RUNBOOK-14** A block MUST be safe to paste again. After an interruption a person
  goes on at the page where they stopped.

### Beside Bootwright

- **RUNBOOK-3** The start page MUST say: use the runbook or `apply`, never both at the
  same time, and only one person follows it, one page after the other. A machine whose
  installer has ended is never started from the medium again: that installs it anew. The
  last step is `bootwright context take`, which proves each finished unit
  and records it (CONTEXT-21). Without this step, `apply`, `capture` and `destroy` know
  nothing of the platform and refuse it (SAFETY-83).
- **RUNBOOK-24** `runbook --to <folder>` MUST write only into an empty folder or one
  that it wrote before. Else it refuses (`runbook.folder`). With `--check` it writes
  nothing and ends with exit code 3 when the folder differs. The runbook names the last
  commit that changed the input, so a commit of other files changes no page.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `runbook.unsupported` | RUNBOOK-6 | Build the named units with `apply`, or leave them out of this input. |
| `runbook.unsafe` | RUNBOOK-12 | This is a defect of the extension or add-on that the message names. Report it. |
| `runbook.folder` | RUNBOOK-24 | Name an empty folder, or remove the files that are not part of a runbook. |
