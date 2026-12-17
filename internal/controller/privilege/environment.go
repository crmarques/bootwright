package privilege

import (
	"errors"
	"slices"
	"strings"
)

var sudoVariables = []string{"HOME", "LOGNAME", "USER", "USERNAME", "MAIL", "SHELL", "PATH", "TERM", "LANG", "LANGUAGE",
	"SUDO_COMMAND", "SUDO_USER", "SUDO_UID", "SUDO_GID", "SUDO_HOME", "SUDO_TTY"}

// The ambient proxy route is validated again by the root process.
var keptVariables = []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "COLORTERM", "NO_COLOR"}

var actingVariables = []string{"GODEBUG", "GOTRACEBACK", "GOGC", "GOMEMLIMIT", "GOMAXPROCS", "GORACE", "GLIBC_TUNABLES"}

// KeptVariable reports whether CONTROLLER-41 keeps the variable in a root
// process that sudo started.
func KeptVariable(name string) bool {
	return slices.Contains(sudoVariables, name) || slices.Contains(keptVariables, name) || strings.HasPrefix(name, "LC_")
}

// Go and the dynamic loader read these before main, so removing them later
// cannot undo their effect.
func actingVariable(name string) bool {
	return slices.Contains(actingVariables, name) || strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "MALLOC_")
}

// ElevationEnvironment is the environment the unprivileged process hands to
// sudo: only the variables the root process would keep.
func ElevationEnvironment(environ []string) []string {
	var kept []string
	for _, entry := range environ {
		if name, _, found := strings.Cut(entry, "="); found && KeptVariable(name) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func confirmEnvironment(environ []string, unset func(string) error) error {
	for _, entry := range environ {
		if name, _, _ := strings.Cut(entry, "="); actingVariable(name) {
			return errors.New("controller.environment-refused: this root invocation was given " + printableName(name) + ", which acts on the process before it can be removed; nothing was done")
		}
	}
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if KeptVariable(name) {
			continue
		}
		if err := unset(name); err != nil {
			return errors.New("controller.environment-refused: the variable " + printableName(name) + " cannot be removed; nothing was done")
		}
	}
	return nil
}

func printableName(name string) string {
	if name == "" || len(name) > 64 || strings.IndexFunc(name, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return "a variable with an unprintable name"
	}
	return "variable " + name
}
