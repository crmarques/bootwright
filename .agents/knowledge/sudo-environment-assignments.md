# A proxy variable does not reach the elevated process through sudo

A command that belongs to no context ([CLI-38](../../specs/cli/cli.md)) makes
its outside connections through `HTTPS_PROXY` and `NO_PROXY`, but the work runs
in a process that `sudo` starts. `sudo` applies `env_reset`, so a variable in the
operator's shell does not reach that process unless it is passed deliberately.

- **Pass `NAME=value` before `--`.** `sudo` parses `NAME=value` as an
  environment assignment only before the option terminator. After `--` it is the
  command to execute. Probe: `sudo -n BWPROBE=1` answers a usage error (an
  assignment), `sudo -n -- BWPROBE=1` answers `a password is required` (a
  command). `sudoArgv` in
  [`delegate.go`](../../internal/cli/delegate.go) places the assignments first.
  Only a real `sudo` shows a reordering, so a vector test must pin the exact
  argument order.
- **Sudoers must allow it.** A command-line assignment needs `setenv` in the
  policy, a `SETENV:` tag on the rule, or a rule whose command is `ALL`. Without
  one, `sudo` answers `sorry, you are not allowed to set the following
  environment variables` and the invocation fails before the child starts. The
  diagnostic `cli.proxy-invalid` names the tag. A root caller needs no
  forwarding, since the process reads its own environment.
- **Only the proxy names cross.** The elevated process keeps `HTTPS_PROXY`,
  `NO_PROXY` and display variables ([`environment.go`](../../internal/controller/privilege/environment.go))
  and validates the route again as root, so a forwarded value cannot add another
  variable to a privileged invocation.
- **Rule matching sees `/proc/<pid>/exe`.** Sudo compares the base name of the
  command as run, so a rule that names the `bootwright` binary does not match a
  re-execution through `/proc/<pid>/exe`. Use `ALL`, or a `/proc/[0-9]*/exe`
  pattern, which `fnmatch` compares against the path as run.
- **A policy listing takes no `-u` with `-l`.** `sudo -n -u root -l` (a user and
  `-l` without a command) prints its usage text and exits 1 on `sudo` 1.9.17.
  `sudo -n -l -- <command>` parses.

The route is read and validated by
[`internal/controller/ambientroute`](../../internal/controller/ambientroute)
and [`ambient_route.go`](../../internal/cli/ambient_route.go). CLI-38 requires
every outside connection of such a command to use it, so a new download path
must take the route and not build a transport with no proxy.
