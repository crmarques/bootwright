# `sudo` drops a proxy variable, refuses to set it, or hangs at the password

- **Rules:** CLI-38, CLI-52, CONTROLLER-41, CONTROLLER-81
- **Source:** tried with a real `sudo`; the case `-l` with `sudo` 1.9.17
- **Code on main-v3:** `internal/cli/delegate.go`,
  `internal/controller/privilege/environment.go`

`sudo` applies `env_reset`. A variable of the operator's shell, such as `HTTPS_PROXY`,
reaches the command only when it is passed on purpose.

- **`NAME=value` counts only before `--`.** After `--` it is the command to run.
  `sudo -n BWPROBE=1` answers a usage error (an assignment), and `sudo -n -- BWPROBE=1`
  answers `a password is required` (a command). Only a real `sudo` shows a wrong order.
- **The rules of `sudo` must allow it.** It needs `setenv`, a `SETENV:` tag, or a rule
  whose command is `ALL`. Otherwise:
  `sorry, you are not allowed to set the following environment variables`.
- **Give `sudo` the terminal itself, never pipes.** With `use_pty`, `sudo` runs the
  command in the background when its output is no terminal. A later question for a
  password then hangs. A program that replaces itself with `sudo` avoids this.
- **A rule names a path.** One that names the `bootwright` binary does not fit a start
  through `/proc/<pid>/exe`. Start the file by its real path.
- **`sudo -n -u root -l` prints its usage and exits 1.** `sudo -n -l -- <command>` asks
  whether one command is allowed, without running it.
- **`SUDO_UID` proves nothing alone.** Every shell of `root` can set it. Look whether
  the parent process really is `/usr/bin/sudo`.
- **`sudo` can record the terminal** (`log_input`), and so a password that somebody
  types into the program. `sudo -ll` shows the setting.
- **A long command ends the login of `sudo`.** The next command asks for the password
  again.
- **In Go, an `http.Transport` without `Proxy` connects directly.** It ignores the
  variables.
