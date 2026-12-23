# Steps that run together collide on names that no need orders

- **Rules:** PLAN-22, PLAN-23, SAFETY-38, CEPH-RESOURCES-40
- **Source:** seen in the old code when steps ran in parallel; no vendor
  document was read
- **Code on main:** `internal/workspace/output.go`,
  `internal/engine/schedule.go`

Independent steps run at the same time, and only needs order them. What a
sequential run hid shows when two steps run at once. Check these shapes when
you add a step.

## A shared folder made on first use

- Symptom: `EEXIST` in the first wave of steps.
- Cause: each step makes its output folder only when it needs it, so several
  steps race to make the same parent.
- The `EEXIST` of the loser means that another creator won, not that a foreign
  entry is there. Open the folder again with exactly the checks of an existing
  folder: no-follow open, owner and mode.
- Sync the parent again. The loser can go on before the sync of the winner has
  finished.
- A file that must be exclusive stays `O_EXCL`. The numbered output file of an
  attempt then tries the next number.
- A path that is made exclusively on purpose, such as the own folder of one
  run, must still refuse `EEXIST`.

## Two steps that write one place

The needs do not order two steps that write the same thing. Give the thing an
owner:

- A step that uses a shared resource names it, and two steps with the same name
  never run together. The old code did this with `ExclusiveResource()`, for
  example `libvirt/<machine>` and `node-image/<name>`.
- A short shared effect gets a step of its own that the others need. So a long
  independent step does not hold the claim while it waits.
- Suspect everything that is derived from something other than the object of
  the step: a shared package tree, a derived pool name, a single daemon.

## Before you make a coarse claim narrower

A claim over a whole cluster hid three races for a long time. Show all three
points before you narrow such a claim.

1. **One writer per native name.** A step takes over a native object with the
   same name only on its own attempt record. That trusted the claim to let one
   writer in. Refuse a second owner of a name, also of a pool that a gateway
   derives (`<zone>.rgw.*`, `.rgw.root`).
2. **Manager restarts.** Enabling a Ceph manager module starts the active
   manager again while other steps run. A command that the manager serves must
   be repeated until the manager that got it stays and the module that declares
   the command answers. An observation may read it as unfinished instead. Read
   an effect back before you declare it again, so a lost reply never doubles
   it.
3. **Shared private folders.** A check that lists a folder and then calls
   `stat` on each name fails when the staging name of another writer disappears
   in between. Treat such a name as not yet published, not as damage.
