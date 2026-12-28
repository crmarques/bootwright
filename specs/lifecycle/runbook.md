# Runbook

- **Area:** `runbook` (rules `RUNBOOK-n`, codes `runbook.*`)
- **Owns:** The pages that lead a person to the same platform without `apply`, and
  the `runbook` command
- **Related:** [build](build.md), [calls](../core/calls.md), [input](input.md),
  [secrets](../trust/secrets.md)

## Model

`apply` builds what the input files declare. A **runbook** says in Markdown how a
person does the first build with the tools of the vendors. They need not know the
platform: they paste its commands from top to bottom. `bootwright runbook --to <folder>`
writes it.

| Path | Holds |
| --- | --- |
| `README.md` | What to have ready, the variables with their values, the pages in order, the last step. |
| `functions.sh`, `take.json` | The shell functions that the pages use. What the last step gives Bootwright. |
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

It also lists the commands that give each secret its value.

### A page

A page says what it builds and which pages come before it. Then come its
instructions, each with a title, at most two sentences and one block of commands.
The last ones check the result.

````markdown
## 2. Create the network

One of somebody else stays as it is.

```sh
(
set -e
begin DATA_GATEWAY LOGIN_FILE OWNER

owner=$(netctl owner data --login "${LOGIN_FILE}")
[[ $owner = nobody || $owner = "${OWNER}" ]] || stop 'It belongs to somebody else.'
DATA_ID=$(netctl apply data --gateway "${DATA_GATEWAY}" --login "${LOGIN_FILE}")

keep DATA_ID
)
```
````

## Rules

### What it holds

- **RUNBOOK-4** Bootwright MUST write a runbook only for input that passes
  `validate`, and only from the input and the build of Bootwright. It contacts
  nothing and shows no secret. The same input gives the same bytes. It refuses a
  machine that another context (SAFETY-12) or this one (`runbook.recorded`) has
  recorded, and a unit that gives a value which is there already (SECRETS-114).
- **RUNBOOK-5** The runbook MUST have one page for each unit that `apply` would build
  for this input when nothing exists yet, after the pages of its needs. A cluster of
  others has a page too, which checks it.
- **RUNBOOK-6** When an implementation or an add-on has no instructions for a unit,
  Bootwright MUST refuse (`runbook.unsupported`), name each such unit and write
  nothing.
- **RUNBOOK-7** After a person followed every page, `read` of each unit MUST answer
  `present`, for a context with the same id. Only native ids, random values and times
  may differ from an `apply`, and the start page says so.
- **RUNBOOK-9** A page MUST use the tools of the vendor and common programs, never code
  of Bootwright besides the commands `secret`, `context` and `runbook`. The start page
  lists every program that must be there, and names those that `controller install` adds.
  For Helm and `kubectl`, which many distributions do not have, it has a block that gets
  the version of this build and compares its checksum.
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
  file in memory. Bootwright refuses a block that makes it an argument of a command
  (`runbook.unsafe`).
- **RUNBOOK-41** `functions.sh` MUST keep secrets only in shell variables that are not
  exported and in private files in memory that go when the shell ends. Only a boot medium
  and the folders in which its installer works may lie on a disk, because they are too
  large for the memory. They are private, and the page removes them at its end. The
  programs of a block also get the login of the controller's proxy in their environment,
  because `curl` and `oc` read it only there.
- **RUNBOOK-45** A secret that a page makes MUST go to `bootwright secret set
  --from-runbook` in the same block, so that a later page and a later `apply` find it. It
  never replaces a value of the operator (SECRETS-117).

### Safe to follow

- **RUNBOOK-40** A block MUST judge its result itself. It stops at the first command
  that fails and ends with `ok` only after success. A broken connection is a failure,
  never the answer "no".
- **RUNBOOK-29** A block MUST NOT start while one of its variables is empty. It names
  the empty one.
- **RUNBOOK-43** What creates or changes a thing MUST first check that it is absent or
  has the mark of this context (SAFETY-2). What erases a disk first proves the machine
  and the disk (SAFETY-6). The block that starts a physical machine first runs `runbook`
  again: another context can have it by now.
- **RUNBOOK-13** Before a block that loses data or trusts something new, the page MUST
  say what is lost or trusted, and how to see that it is the right thing.
- **RUNBOOK-14** A block MUST be safe to paste again, also after somebody removed by hand
  what it made. Ctrl+C ends it before its next command, and a person goes on at the page
  where they stopped. Without the functions or its first line, a block does nothing. Once
  an installer was started, each block that leads there stops: a second start erases the
  machine. It shows how to begin the page again after a failed install.

### Beside Bootwright

- **RUNBOOK-3** The start page MUST say: use the runbook or `apply`, never both, and
  until the last step no command of Bootwright that is not on the pages. Only one person
  follows them, one page after the other. What they keep belongs to one context and one
  commit of the input: with another one, and after the last step, each block stops and
  says what to do. The last step is `bootwright context take`, which proves each finished
  unit and records it (CONTEXT-21). Without it, the other commands refuse the platform
  (SAFETY-83). It MUST also say on what the pages were followed so far, and on what not.
- **RUNBOOK-46** When a page cannot end because the input is wrong, the person corrects it
  and writes a new runbook. Its start block MUST show the line that keeps what the finished
  pages left. The person removes by hand what was built from the wrong value, and begins
  those pages again. The first block of each page keeps the commit of its runbook, so the
  last step proves every unit against the new commit: it refuses one whose input changed
  after its page was begun.
- **RUNBOOK-24** `runbook --to <folder>` MUST refuse a folder that is not empty
  (`runbook.folder`). The runbook names the last commit that changed the input: others
  change no page.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `runbook.unsupported` | RUNBOOK-6 | Use `apply`, or leave the named units out of this input. |
| `runbook.unsafe` | RUNBOOK-12 | Report this defect of the extension or add-on that the message names. |
| `runbook.folder` | RUNBOOK-24 | Name an empty or a new folder. |
| `runbook.recorded` | RUNBOOK-4 | Go on with `apply`. |
