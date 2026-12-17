# Steps that run together collide on a name the graph never ordered

The engine runs independent steps in parallel and orders only by dependency
([architecture](../../specs/architecture.md)). Everything a sequential run hid
shows when two steps run at once. These are the shapes to check when adding a
step.

## A shared directory created on first use

Each step creates its own output directory lazily, so a first wave of several
steps races to create the same parent. The loser's `EEXIST` means a concurrent
creator won, not a foreign entry. Reopen the directory with exactly the checks an
existing directory passes (no-follow open, owner and mode), and sync the parent
again, since the loser can proceed before the winner's sync finishes. Files that
must be exclusive stay `O_EXCL` (for example the numbered attempt output in
[`internal/workspace/output.go`](../../internal/workspace/output.go), which tries
the next number). Paths created exclusively on purpose, such as one run's own
directory, must still refuse `EEXIST`.

## Two steps that write one place

The dependency graph does not order two steps that write the same object. Give
the object an owner:

- A step whose effect names a shared resource reports it through
  `ExclusiveResource()`, and the engine runs no two steps with the same
  resource together ([`schedule.go`](../../internal/engine/schedule.go), for
  example `libvirt/<machine>` and `node-image/<name>`).
- A short shared effect gets its own step that others depend on, so a long
  independent step does not hold the claim while it waits.
- Anything derived from something other than the step's own object is a
  candidate: a shared package tree, a derived pool name, a singleton daemon.

## Releasing a coarse claim needs three proofs

A claim over a whole cluster hid three races for a long time. Before narrowing
one, show each of these:

1. **One writer per native name.** A step adopts a same-name native object only
   on its own attempt record, which trusted the claim to admit one writer. Refuse
   a second owner of a name, including a pool a gateway derives (`<zone>.rgw.*`,
   `.rgw.root`).
2. **Manager restarts.** A module enable respawns the active Ceph manager while
   siblings run. A manager-served command must repeat until the manager it was
   sent to holds and the declaring module answers, or read as unfinished in an
   observation, and must read an effect back before declaring it again so a lost
   reply never doubles it.
3. **Shared private areas.** A proof that lists a directory and then `stat`s each
   name fails when a concurrent writer's staging name vanishes in between. Treat
   a vanished staging name as not-yet-published, not as corruption.

Keep scheduling priority separate from plan order: the order is inside the plan
digest, while priority only decides which ready step starts first.
