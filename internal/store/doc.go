// Package store keeps the contexts of a controller: identity, records, keyring, the commits that were used and their
// states, logs, export and import. specs/lifecycle/context.md says what must hold. The package prints nothing and asks
// nothing. An error that an operator can act on is a fail.Error; every other one is a defect or a broken disk.
//
//	/var/lib/bootwright/            for root only
//	  current-<uid>                 the choice of `context use`
//	  contexts/<name>/
//	    context.json                name, id, input repository
//	    lock                        who changes the context now
//	    key, keyring                the secret values (package keyring)
//	    records/<unit>.json         one file per unit
//	    commits.git/                each used commit; its tags are the states, and the input repository gets copies
//	    logs/<command>/<call>.log
//	    exported.json               what the last export held
//	    copies/                     the copies of the platform repositories, which only a fetch changes, under its own lock
//
// A file is replaced at once or not at all, and is on the disk when the function returns. So a command that is killed
// leaves the old content or the new one, and the next command needs no repair.
//
// # Reading
//
// Reading needs no lock, also while `apply` runs:
//
//	s := store.Store{Base: "/var/lib/bootwright", User: uidBehindSudo, Build: version}
//	c, err := s.Open(flagContext)              // an empty name is the chosen context
//	commit, files, err := c.Input(ctx)         // `validate`, `plan`: the checked out commit as an fs.FS
//	records, err := c.Records()                // an error here stops the command: a damaged record is not a missing one
//	ring, err := c.Keyring()
//	states, err := c.States(ctx)               // `state list`; Unbuilt names what `state show` compares
//	old, err := c.Files(ctx, states[0].Commit) // the input of an earlier state, for the fields that differ
//	others, err := c.Others()                  // the other contexts of this controller
//	note := c.ExportNote()                     // may be nil
//
// # apply
//
//	w, err := c.Lock("apply")                  // context.busy names the other command
//	defer w.Unlock()
//	... check, plan, ask ...
//	w.MarkApply(ctx, commit, digests)          // keeps the commit and marks it `incomplete`, before the first effect
//	logs := w.Logs("apply")
//	defer logs.Close()                         // Drop instead, for a command that only read and ended well
//	in parallel, per unit:
//	    r := store.Record{Unit: unit, State: store.Working, Built: store.Source{Commit: commit, Digest: digest}, ...}
//	    w.Put(r)                               // on the disk before the first call
//	    file, name, err := logs.New(unit, "create")
//	    w.ChangeKeyring(func(ring keyring.Ring) error { return ring.Give(...) }) // each secret output, at once
//	    r.Outputs, r.Secrets = ...; w.Put(r)   // each other output, before the next call
//	    r.State = store.Done; w.Put(r)         // refused while the keyring lacks a value of r.Secrets
//	w.MarkApply(ctx, commit, digests)          // now `applied`, `captured` or still `incomplete`
//
// `destroy` puts `working` with Destroying and Removing, calls `remove` and `read`, and then w.Drop(unit) takes the record
// away with every value that the unit gave. `forget` calls only w.Drop.
//
// # capture
//
//	w, err := c.Lock("capture")
//	parent, files, err := w.Input(ctx)         // refuses uncommitted changes
//	... read the platform, compare, ask ...
//	commit, err := w.Commit(ctx, parent, message, changes)
//	w.MarkCapture(ctx, commit, digests)        // first the state, so that the commit is kept
//	r.Known = store.Source{Commit: commit, Digest: digests[unit]}; w.Put(r) // for each unit that was read
//
// When a capture ends between Commit and Put, the files are true and the records are old. So `capture` sets Known for
// each unit whose real values equal the input, also when it changes no file.
package store
