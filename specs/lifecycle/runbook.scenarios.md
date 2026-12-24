# Runbook: scenarios

Rules: [runbook](runbook.md).

### RUNBOOK-S1 People provision

Proves: RUNBOOK-1, RUNBOOK-2, RUNBOOK-3.

- Given a context whose `blueprint` head has `provisioning: runbook`, and an
  unfinished operation from before
- When the operator runs `apply`, `destroy`, `operation resume`,
  `secret rotate`, `machine discover` and `machine power stop`
- Then each is refused with `runbook.people-provision` before any effect
- And `apply --dry-run`, `status`, `secret generate` and `git update` work
- And the start page says that people provision
- And with `both` the same `apply` runs, and the start page names the rule of
  one writer at a time
- And a `git update` whose folder changes `apply` to `both` commits a runbook

### RUNBOOK-S2 The same bytes on two hosts

Proves: RUNBOOK-4, RUNBOOK-24.

- Given a folder of input files, and two hosts with the same build and catalog,
  without a context, a network or a keyring
- When `runbook --from-dir` runs on both
- Then both folders `runbook/` have the same bytes, and no other file changed
- And with an unknown reference in one input file, the command ends with the
  code of `validate` and writes nothing

### RUNBOOK-S3 Every step of the plan, or none

Proves: RUNBOOK-5, RUNBOOK-6, EXTENSIONS-26.

- Given input files with a machine, a cluster on it and an add-on run
- When the runbook is written
- Then each step of the plan for an empty context is on one page, and the start
  page lists the pages so that each comes after its needs
- And each step of a Secret is on the start page, with the command that gives it a
  value, and on no other page
- When the extension of the cluster lacks the feature `runbook`
- Then the command is refused with `interfaces.unsupported`, names the cluster
  and the extension, and `runbook/` is as before
- And each implementation that a release ships has the feature

### RUNBOOK-S4 A person builds what `apply` builds

Proves: RUNBOOK-7, RUNBOOK-8, RUNBOOK-9.

- Given two empty fake products, and a context with the needed Secrets for each
- When one gets an `apply`, and a program pastes the block of the variables and
  then each page for the other, in the order of the start page
- Then `observe` answers `present` for each step on both
- And the facts are equal, except native ids, random values and times
- And an `apply` in the context of the second one finds nothing to do
- And no command of a page starts code of the extension
- And the host had only the programs that the start page lists, and with one of
  a too old version the page stops at the instruction that checks it

### RUNBOOK-S5 A name that looks like a command

Proves: RUNBOOK-10.

- Given an input value with a quote, a `$`, a backquote, a semicolon and a line
  end, in a field that allows them
- When the page is followed
- Then the tool gets exactly that value as one word, and nothing else runs
- And when the account or the address of a machine holds a line end, a quote or a
  `%`, the start page does not print `ready`, and no page works

### RUNBOOK-S6 A value that nobody gives

Proves: RUNBOOK-11, RUNBOOK-12, RUNBOOK-29, PROTOCOL-21.

- Given an implementation whose instruction uses `outputs/Network/data/id`
  before the instruction that gives it
- When the runbook is written
- Then it is refused with `runbook.invalid-instruction`, which names the value
  and the instruction
- And a value that an earlier instruction works out from a password, such as its
  hash, is treated as a secret too
- And the implementation got the place of the value, never a value
- And an instruction with the password of a Secret as a word of a command is
  refused in the same way, and one that gives it as a file is not
- And an instruction with a `Secret` manifest as a file is refused too, and one that
  keeps the answer of a command with a login, without saying whether this is a secret
- And a search of the written folder for a value of the keyring finds nothing
- When a person skips the page that gives `outputs/Network/data/id`
- Then the command that needs it does not start, and names the empty variable

### RUNBOOK-S7 A disk that is erased

Proves: RUNBOOK-8, RUNBOOK-13, RUNBOOK-15.

- Given a physical machine with `onInstall: overwrite`, whose medium a person
  has to put in by hand
- When its page is written
- Then the serial number of the disk, how to read it and what is lost come
  before the command that erases it
- And before that, commands make the SSH host keys, the random path of the medium
  and the install id, and the page later trusts exactly these host keys
- And the start page lists this page as one with work by hand

### RUNBOOK-S8 A person is interrupted

Proves: RUNBOOK-14, RUNBOOK-35.

- Given a page with four instructions, and a person who stopped after the third
- When the page is followed again from the first one
- Then each instruction succeeds, and there is one thing, not two
- And a random path and a password that the first pass made are still the same
- And when `secret set` failed once, or another shell made the password meanwhile,
  the product still has one login, with the password of the keyring
- And a second shell on the same page is refused while the first one follows it
- And with a page of a change, the person begins again with "Do", as the page
  says, and the change is whole at the end

### RUNBOOK-S9 One commit for input and runbook

Proves: RUNBOOK-16, RUNBOOK-17, RUNBOOK-18, STATE-127, INPUT-3.

- Given a published `blueprint` with `provisioning: both`, a clone of it, a note
  in `notes/`, and a page that a person corrected
- When the operator removes one object, adds another one and runs `git update`
- Then the preview names both objects, the pages and the change, and before the
  consent the folder is as it was
- And one commit holds the input files, the new page, no page of the removed
  object, and the note as it was
- And no file below `runbook/` was read as an input file
- And the corrected page has the text of Bootwright again
- And a second `git update` from the same folder ends without a commit

### RUNBOOK-S15 A folder that never had the runbook

Proves: RUNBOOK-16, RUNBOOK-17, RUNBOOK-20, RUNBOOK-25.

- Given a head with notes and the changes up to `0004`, and a folder with only
  the input files, in which one value was changed
- When the operator runs `runbook --from-dir .` there, which writes a runbook
  without a change, and then `git update`
- Then the commit has the notes, `0001` to `0004` as they were, and `0005` for
  the changed value
- And when a colleague merged only a note since, the same `git update` keeps that
  note and is not refused

### RUNBOOK-S20 A context from a folder that has a runbook

Proves: RUNBOOK-16, RUNBOOK-25, RUNBOOK-27.

- Given a clone with `provisioning: both`, the changes `0001` to `0004`, and one
  edited input file
- When `context init --from-dir` runs with it on a new controller
- Then the commit is the folder as it is, and `validate` shows `runbook.outdated`
- When `git update` runs with the same folder
- Then it adds `0005` for the edited value, and `0001` to `0004` are as they were

### RUNBOOK-S21 The runbook starts with an edit

Proves: RUNBOOK-25.

- Given a platform that `apply` built, and a head without `runbook/`
- When one `git update` sets `provisioning: runbook` and adds an object
- Then the commit has `build/` for everything, and `0001` with the new object only

### RUNBOOK-S10 The input files change

Proves: RUNBOOK-19, RUNBOOK-21, RUNBOOK-31, RUNBOOK-32.

- Given a runbook for three objects, with `0004` as its newest change
- When one object is new, one has another value in a `live` field, one in an
  `immutable` field, and a fourth one is gone
- Then the change `0005` says how to make the first, to change the second in
  place, and to remove and make again the third, with what is lost
- And it says at its end how to remove the fourth, which `apply` would keep
- And no page of `0005` has a link that leaves its folder, and its commands run
  with only this folder, the keyring and `$WORK`
- And another value in an `initial` field alone gives a note in the change, and
  another comment in a file gives no change

### RUNBOOK-S16 A change that takes others with it

Proves: RUNBOOK-21, RUNBOOK-32, RUNBOOK-35, RUNBOOK-36.

- Given a cluster with an add-on run and a placed Secret, a load balancer, and an
  input that Git owns since the hand-off
- When an `immutable` field of the cluster changes, the load balancer has a new
  name and the same port, and that input has a new value
- Then the change removes the run, the Secret and the cluster in the order of
  `destroy`, and makes all three again
- And it removes the old load balancer before it makes the new one
- And it names the file in the Git repository for the new value, and has no
  command that writes there
- And before each removal it shows who uses the thing, and says to stop at a user
  that it does not name
- When `destroy` and `apply` did all of this already, and a person follows the
  change
- Then "Look first" fails and "Check" succeeds on each page, and nothing is
  removed again

### RUNBOOK-S11 Two branches

Proves: RUNBOOK-20, RUNBOOK-25, RUNBOOK-34.

- Given two branches of one commit, which both changed the input files and wrote
  the change `0005`
- When the second one is merged
- Then Git reports a conflict in `runbook/changes/0005/`
- When its author, before the merge, runs `runbook` with the fetched target branch
  as `--base`
- Then it is refused with `cli.usage`, because the change would remove what the
  first branch added
- When its author merges the input files and runs `runbook` with the target branch
  as `--base`
- Then `0005` is as merged, `0006` holds only what this branch changes, and the
  notes of both branches stay

### RUNBOOK-S17 A change is taken back

Proves: RUNBOOK-20, RUNBOOK-26.

- Given `0005` on the target branch, and a branch with a `git revert` of the
  commit that added it
- When `runbook --from-dir . --base <target> --check` runs
- Then it ends with exit code 1 and `runbook.differs`, and names the files of
  `0005`
- When it runs without `--check`
- Then `0005` is as it was, and `0006` leads back to the former input

### RUNBOOK-S12 A new version of an extension

Proves: RUNBOOK-22, RUNBOOK-26.

- Given a runbook, and a newer active version of an extension that gives another
  sentence
- When `runbook --from-dir . --check` runs
- Then it ends with exit code 1 and `runbook.differs`, names the pages of that
  extension and the start page, and writes nothing
- When `runbook --from-dir .` runs
- Then those pages are new, and `changes/` is as before

### RUNBOOK-S13 A folder of somebody else

Proves: RUNBOOK-23.

- Given a folder `runbook/` with pages that people wrote, and no `input.yaml`
- When the runbook is written
- Then the command is refused with `runbook.folder-unusable`, and each file is
  as before
- And the same holds for a runbook of Bootwright in a folder without the right to
  write, and for a former `input.yaml` with the marks of a Git conflict

### RUNBOOK-S18 A former runbook that this build cannot read

Proves: RUNBOOK-33.

- Given a head whose `runbook/input.yaml` has a field that this build no longer
  knows, and input files in the new form
- When `git update` runs
- Then the preview shows `runbook.former-unreadable`
- And the new change says that nobody knows what differs, and names each object
  that is new or gone, and each page of `build/` with its check
- And it says to stop at a thing that exists and whose check fails, and never to
  make it anew

### RUNBOOK-S14 A runbook that is old or missing

Proves: RUNBOOK-27, RUNBOOK-30.

- Given a `blueprint` with `provisioning: apply` and a `runbook/` for older input
- When `validate`, `apply` and `status` run
- Then each shows the note `runbook.outdated`, and none after `runbook/` is
  deleted
- And with `provisioning: runbook` and no `runbook/`, each shows it too
- And with `provisioning: both`, `git update` in a context `prod` for an
  `Environment` with the name `lab` is refused with `runbook.other-name`

### RUNBOOK-S19 A second person

Proves: RUNBOOK-28, RUNBOOK-44.

- Given a platform that one person built with the runbook, and a second person
  with an empty `$WORK` and a context that a backup restored
- When the second one sets the variables and follows "Reach it" and "Check" of each
  page
- Then they succeed with the same owner id and the same secrets, nothing on the
  platform changed, and no value was made new
- And the start page ends with `recovery backup`
- And the second one can follow the next change

### RUNBOOK-S22 Only variables

Proves: RUNBOOK-37, RUNBOOK-38, RUNBOOK-39.

- Given input files with addresses, ports, an image and a Secret, an object named
  `path` whose value is called `home`, and a Secret and an object of one name with
  a value of one name
- When the runbook is written
- Then no page and no file beside a page holds an address, a port, the image or a
  value of the Secret, and each names a variable
- And one block of the start page gives each of them its value, and for the Secret
  the command that reads it
- And no two values share a variable, and none is `PATH_HOME` or another name that
  a tool reads
- When only an address in the input files changes
- Then the pages have the same bytes, and only the start page, `input.yaml` and the
  new change differ
- And a person who sets another value in the block follows the same pages

### RUNBOOK-S23 A person who only pastes

Proves: RUNBOOK-29, RUNBOOK-39, RUNBOOK-40, RUNBOOK-41, RUNBOOK-43.

- Given a page, and a person who pastes each block into a terminal and reads only
  whether it ends with `ok`
- When a port belongs to another program, a tool is too old, a machine does not
  answer, the thing belongs to another owner, or a file has other content
- Then the block that sees it ends without `ok`, and no later command of it ran
- And a page for a thing of another owner stops at its first block, and nothing
  there changed, also when it removes the thing
- When the connection breaks, or the person presses Ctrl-C, while a block asks
  whether something is there
- Then the block ends without `ok`, and does not act as if it were absent
- When the block of the variables fails in one line, or is pasted into a shell of
  another runbook
- Then it does not print `ready`, and no block of a page runs
- And no program took a line of a block as its input, also when `sudo` asks for a
  password
- When the shell ends
- Then no file in memory is left, and `$WORK` holds a secret only where a tool of the
  vendor needs a folder of its own
- And no process ever had a secret among its arguments or in its environment

### RUNBOOK-S24 A runbook from a context

Proves: RUNBOOK-42.

- Given a context whose `blueprint` head says `provisioning: apply`
- When `runbook --output-dir <dir>` runs with a new folder
- Then the folder holds the input files of the head and a whole runbook for them
- And the context, its copies and its records are as before
- And the same command with a folder that holds a file is refused, and changes
  nothing
