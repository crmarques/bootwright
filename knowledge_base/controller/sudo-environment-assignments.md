# `sudo` drops a proxy variable, or refuses to set it

- **Rules:** CLI-38, CLI-50, CLI-51, CONTROLLER-41, ACCESS-35
- **Source:** probed with a real `sudo`; the `-l` case with `sudo` 1.9.17
- **Code on main:** `internal/cli/delegate.go`, `internal/cli/ambient_route.go`,
  `internal/controller/ambientroute`,
  `internal/controller/privilege/environment.go`

`sudo` applies `env_reset`, so a variable in the operator's shell, such as
`HTTPS_PROXY`, does not reach the elevated process unless it is passed on
purpose.

- **`NAME=value` counts only before `--`.** `sudo` reads it as an environment
  assignment only before the option terminator. After `--` it is the command to
  run. `sudo -n BWPROBE=1` answers a usage error (an assignment), and
  `sudo -n -- BWPROBE=1` answers `a password is required` (a command). Only a
  real `sudo` shows a wrong order, so a test must pin the exact argument vector.
- **The sudoers policy must allow it.** An assignment on the command line needs
  `setenv` in the policy, a `SETENV:` tag on the rule, or a rule whose command
  is `ALL`. Otherwise `sudo` answers `sorry, you are not allowed to set the
  following environment variables` and the command never starts. A root caller
  needs no forwarding.
- **Rules match the command as run.** `sudo` compares its base name, so a rule
  that names the `bootwright` binary does not match a re-execution through
  `/proc/<pid>/exe`. Such a run needs `ALL` or a `/proc/[0-9]*/exe` pattern,
  which `fnmatch` compares with the path as run.
- **A listing takes no `-u` with a bare `-l`.** `sudo -n -u root -l` prints its
  usage text and exits 1. `sudo -n -l -- <command>` parses, and asks whether one
  command is allowed without running it.
- **Check again as root.** The code of main validates the forwarded proxy values
  once more in the root process, so that a forwarded value cannot add anything
  to a privileged run.
- **Go ignores the variables by default in a new transport.** An
  `http.Transport` without `Proxy` connects directly. A new download path of a
  command that has no context must take the checked route.
