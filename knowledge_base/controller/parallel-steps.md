# Steps that run together collide on names that no need orders

- **Rules:** BUILD-10, CEPH-RESOURCES-40
- **Source:** seen in the old code when steps ran in parallel; no vendor document was
  read
- **Code on main-v3:** `internal/workspace/output.go`, `internal/engine/schedule.go`

Independent steps run at the same time, and only references and needs order them. What a
sequential run hid shows when two steps run at once.

## A shared folder made on first use

- Symptom: `EEXIST` when the first steps start.
- Cause: several steps make the same parent folder. The `EEXIST` of the loser means that
  another one was faster, not that something foreign is there. Open the folder and check
  owner and mode as for an existing one.
- A thing that must belong to one step alone stays exclusive (`O_EXCL`), and there
  `EEXIST` is an error.
- A check that lists a folder and then calls `stat` on each name fails when another step
  renames its temporary file in between. Treat such a name as not yet there, not as
  damage.

## Several steps rewrite one file

Seen: parallel installs wrote one `known_hosts` file and lost entries of each other. Use
one file for each machine.

## Two steps that write one place

- Name the shared thing, so that two steps with the same name never run together
  (`x-exclusive`).
- Suspect everything that a product derives by itself: a pool name (`<zone>.rgw.*`,
  `.rgw.root`), a package database, a single daemon.
- **Manager restarts.** Turning a Ceph manager module on restarts the active manager
  while other steps run. A command that the manager serves can fail in this moment.
  Repeat it until the manager answers with the module that has the command, and read an
  effect back before you ask for it again.
