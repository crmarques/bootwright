# Hand-over

- **Area:** `handover` (rules `HANDOVER-n`, codes `handover.*`)
- **Owns:** The one moment at which the clusters go from Bootwright to Git, and
  what must work without Bootwright afterwards
- **Related:** [build](build.md), [capture](capture.md),
  [repositories](../gitops/git.md), [engine](../gitops/engine.md)

## Model

Bootwright installs every add-on itself. When all of them stand, it gives their
content to Git once, and the engine of each cluster takes over.

```
 all add-ons done ─► push the repositories ─► per cluster: logins, limits,
 applications that only compare ─► no difference ─► automatic sync
```

| Before | After |
| --- | --- |
| Bootwright applies the content of an add-on. | The engine of the cluster applies it from its repository. |
| The add-on package and the binding give the content. | The repository gives it. The package is not used again. |
| A change needs `destroy` and `apply`. | A change is a commit in the repository. |

An environment without a `GitOpsEngine` has no hand-over. It is complete when
its units are `done`.

What stays outside Git: the engine itself, its root application, its limits and
logins, and each placed Secret. They grant rights, so an administrator changes
them with the tools of the vendor.

## Rules

### Order

- **HANDOVER-1** The hand-over of a cluster MUST start only when every add-on run on it
  is `done`, and each Git server of its repositories answers with its declared identity.
- **HANDOVER-2** Bootwright MUST push all content repositories before the first engine
  gets an application. So the hand-over of one cluster waits until the work on the others
  has ended, but never until it ended well.
- **HANDOVER-3** On each cluster the hand-over MUST go in this order: logins for the
  content, limits, applications without automatic sync, comparison, login for the engine
  files, automatic sync, check. Each step can run again.

### Repositories

- **HANDOVER-4** The first push to a repository MUST go only to a branch that does
  not exist, that holds exactly what Bootwright would push, or that is the
  [copy](copies.md) of this repository. Else it refuses (`handover.not-empty`). Bootwright
  never pushes with force and never rewrites history.
- **HANDOVER-5** Once a repository was pushed, its content on the server MUST count
  as the truth. A later hand-over adds the folders of new runs and changes no
  existing file.
- **HANDOVER-6** What is pushed MUST be byte for byte what was applied, together
  with the files that build it, and MUST hold no Secret.

### Taking over

- **HANDOVER-7** Before an application may change anything, Bootwright MUST compare
  what the engine renders at the last commit of the branch with what Bootwright applied.
  The marks of the engine and the owner mark do not count. When anything else differs,
  the application stays without automatic sync, and the message names each object and
  field (`handover.differs`).
- **HANDOVER-8** The hand-over of a cluster is `done` only when every application of a
  run reports this commit or a later one, in sync and healthy, and the `ready` checks of
  each add-on still hold. An engine can have made something start again a moment ago, on
  this cluster or on another one. So an add-on that does not stand, and whatever gives no
  answer, gets two more looks, a minute apart.
- **HANDOVER-9** Then each run with `gitOps` on this cluster MUST get `handedOver` in its
  record. From then on Bootwright only reads it. A run that is built later is handed over
  by the next `apply` in the same way.
- **HANDOVER-10** When a cluster is built again, its runs MUST be installed from
  `gitops-repos/` where the folder exists there, and the hand-over then finds the
  repository as it is (HANDOVER-5).

### Without Bootwright

- **HANDOVER-11** A finished platform MUST run without the program, the context and
  the keyring. No installed service of the platform calls Bootwright. No cluster holds an API
  object of Bootwright.
- **HANDOVER-12** What Bootwright leaves running MUST start again by itself with its
  host, by a setting of the vendor's product.
- **HANDOVER-13** The report of an `apply` MUST list what the platform still has
  from this controller: a service that runs on it, a value that only the keyring
  holds, and each certificate that nobody renews, with its date.
- **HANDOVER-14** The README of each extension and add-on MUST say how an operator
  starts, renews, upgrades and restores what it leaves, with the tools of the
  vendor.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `handover.not-empty` | HANDOVER-4 | Name an empty project or another branch, or run `bootwright capture` when this content is the truth. When there is a copy too, the message shows how to delete the wrong one of both. |
| `handover.differs` | HANDOVER-7 | Compare the named fields. Correct the file in the repository, or the add-on, then run `apply` again. |
| `handover.not-ready` | HANDOVER-8: the time limit passed, or the add-on did not stand at the third look | Look at the named application in the engine, or at the named add-on, then run `apply` again. |
