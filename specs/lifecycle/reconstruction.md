# Reconstruction

- **Area:** `state` (rules `STATE-n`)
- **Owns:** A context without a backup, made again from published Git
- **Related:** [recovery](recovery.md), [state](state.md),
  [evidence](evidence.md), [safety](safety.md)

## Model

A backup brings back a context ([recovery](recovery.md)). Without one, only
what Git published can come back: the desired state, but no login, record or
proof of ownership. `recovery reconstruct` makes such a context. Everything
else is observed, taken back or set again, one thing at a time.

## Rules

### A controller without a backup

These rules rest on DEC-85.

- **STATE-66** `recovery reconstruct --name <name> --from-git <url> --owner-id
  <id>` MUST create a context with that id, and `blueprint` from the URL, only
  after the fencing file with the subject `controller` is admitted
  (SAFETY-79). The id must be known independently. A mark that was read on an
  object never establishes it.
- **STATE-67** If the Git server at the URL does not answer, the command MUST
  refuse before any change (`git.server-required`).
- **STATE-68** The command MUST import a copy of each GitOps repository that
  the head of `blueprint` declares and whose server answers. Another one is
  reported apart; `git import` adds it once its server answers and its
  identity and access are proved.
- **STATE-69** The `trust` effect of the command MUST name the context id, the
  report of the fencing file, and for each repository its URL, branch, head
  commit and the fingerprint of the authority that verifies the server.
- **STATE-70** After the command, the context MUST have an empty keyring, no
  records, no operations and no host-key trust. No credential, access grant,
  ownership record or publication receipt is imported.
- **STATE-76** The command MUST first fetch `blueprint` from the URL that the
  operator typed, with the credential for that URL alone. Every other URL
  comes from that `blueprint`, so Bootwright MUST NOT send a credential to one
  before the operator accepted the plan that shows it. A missing, duplicate or
  unlisted credential refuses before any change (`state.recovery-incomplete`).
- **STATE-107** Bootwright MUST read the short-lived read credential of each
  listed repository from standard input at run time
  ([form](#reconstruction-credentials)) and use it only for the `url` of that
  repository. It MUST NOT store it in the keyring, the records, a copy, a Git
  configuration or the output. The received `blueprint` cannot choose a new
  destination for a credential.

`--ca-file <file>` names a PEM bundle that verifies the servers, when the
host does not trust them already.

A controller administrator cuts the old controller off and writes the fencing
file. The administrator of the server issues one read-only credential per
project. Preview with `--dry-run`, then repeat to accept the exact commits.

| Thing | Without a backup |
| --- | --- |
| A thing with an owner mark | Can be taken back under [safety](safety.md), with its native id and proof of provenance. |
| A cluster | Verify the mark and the identity. Bootwright has no login on it until the operator stores a saved administrator credential with `secret set --of <Kind>/<name>`. A cluster that is reached through its hosts also needs the next row. Until then it stays `unknown`. |
| A system that Bootwright installed on a physical machine | Reached only with the saved key pair of that Machine (`secret set`) and after `machine trust`. Without the key it stays `unknown`. The operator proves the loss or fences the original before a separately authorized replacement. |
| A thing that cannot carry a mark, such as an account in a product | `foreign`: its object is blocked, and Bootwright never removes it. A person removes it with the vendor tool; then `apply` creates it again. |
| An add-on package | Added to the catalog again, in the version that `blueprint` names. |
| An extension that the build does not ship | Added to the catalog again. Nothing in Git says which version was active: take it from a saved plan or log, or take a newer one. |
| Secret values | Set again with `secret set`. A value that running things already use must be the saved one. Otherwise `secret generate` makes a new value, which takes effect by the change class of its field ([plan](plan.md)). |
| Hardware identities | Read again by `machine discover`. |
| Intents of effects that cannot be observed, the recorded `state` of implementations | Lost. Without evidence the effects stay `unknown`. |
| Local commits that the server never got, the marks, the operations | Lost. |

## Input

### Reconstruction credentials

Standard input carries one read credential for each repository that the plan
lists, and nothing else.

- A terminal: one hidden prompt per repository, in name order. The answer is
  `<username>:<password>`.
- A pipe: one line per repository, in any order: `<repository>
  <username>:<password>`. It is read whole, at most 64 KiB, before any fetch.

The username is the text before the first colon. The password is the rest of
the line and is not empty.
