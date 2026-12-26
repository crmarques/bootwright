# A command runs twice, or a time limit does not end it

- **Rules:** CALLS-22, REDFISH-18
- **Source:** seen in runs of the old code, with OpenSSH and GNU coreutils
- **Code on main-v3:** `internal/runner/ssh.go`

## `ssh` exits 255

255 has three meanings: `ssh` could not connect, the session was lost **after** the
command started, or the remote command itself ended with 255. So never repeat a command
that changes something only because of 255. Read the state first.

`-o ConnectionAttempts=3` repeats only the TCP connection. That is always safe.

## `ssh` hangs although `ConnectTimeout` is set

`ConnectTimeout` covers only the TCP connection. A server that accepts and then says
nothing holds `ssh` for minutes (seen with physical servers that were starting). Put a
hard limit around each `ssh` that only looks, 15 to 60 seconds. `ServerAliveInterval`
finds a lost server while a long command runs.

## `timeout` of GNU coreutils

It ends with 124 when the time is over. With `--signal=KILL` it kills itself too: a
shell shows 137, and Python shows `-9`. `-9` can also be any other kill.

## A shared connection

A `ControlMaster` socket outlives the command that made it. A later command then uses
the old login, although the key or the account changed. Set `ControlMaster=no`.

## A wait

- Compute the remaining time in each round. A limit that was computed once before the
  loop never gets smaller.
- A round whose answer cannot be read is a round without an answer. It ends neither the
  wait nor the program.
- When the time is over, the message names the address, the account, the limit and the
  last answer. Otherwise nobody can tell a closed port from a wrong key.

## `sudo` on another host

With `requiretty` or `use_pty` in its rules, `sudo` needs a terminal. Through a pipe, a
question for a password hangs or fails. This meets machines that others installed.
