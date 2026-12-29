# After Ctrl+C, a shell goes on with its next line

- **Rules:** RUNBOOK-14
- **Source:** tried in a real terminal with bash 5.3.9 on Fedora 44 and 5.1.8 on RHEL
  9.8, also with the `sudo` 1.9.17 and the `ssh` 9.9 of RHEL 9.8
- **Code:** `internal/runbook/functions.sh` (`begin`, `runbook_look`, `runbook_pressed`)

## What bash does

The terminal sends `SIGINT` to all programs in the foreground. Bash waits for the end of
the one that runs. When that one dies from the signal, bash stops too. When it ends in
another way, with 0 or with 1, bash forgets the signal and starts the next command. In
the `( )` of an interactive shell this is so even with `trap ... INT`. Many programs end
well after Ctrl+C. So a block can still delete something or start an installer.

- A loop that tries again takes the end of the program for a normal failure. Tried: Ctrl+C
  could not end one that waits for a machine with `ssh`.
- With `tool "$(other)"`, bash starts `tool` also after Ctrl+C in `other`. No remedy
  helps here: give `tool` a variable.
- A script starts what is behind `&` with `SIGINT` and `SIGQUIT` ignored, and bash cannot
  trap a signal that was ignored when it started. A test that sends one fails only there.
  `env --default-signal=INT,QUIT` corrects it.

## What works

Start a second program in the block that does nothing and blocks the signals
(`env --block-signal=INT,QUIT,HUP`, then `tail --follow --pid`). The signal reaches all
programs of the group before the end of one of them can be seen. So after each program
(`trap ... CHLD`), look at that second one: `ShdPnd` in its `/proc/<pid>/status` is not
zero.

It must not die from the signal. When its parent cleans it up while another shell reads
its status, the kernel shows `ShdPnd` as zero and `Threads: 0`. Seen on Linux 7.3 in 4 of
8,000 tries, and with a busy computer in 3 of 2,400 blocks: the command after Ctrl+C ran.

## Two defects of bash 5.1

- `trap - CHLD` crashes the shell while such a signal waits for its command. `trap : CHLD`
  does not.
- `exit <code>` in a trap that runs inside of another one can lose the code.
  `exec bash -c 'exit "$0"' "$code"` keeps it.
