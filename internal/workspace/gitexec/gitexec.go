// Package gitexec builds the hardening every Git exec shares.
package gitexec

// Path is the only Git binary Bootwright executes; PATH is never searched.
const Path = "/usr/bin/git"

// Hardened returns the leading arguments and environment shared by every Git
// exec: no system or ambient global configuration, attributes, hooks, replace
// refs or prompts. Each caller appends its own keys after these.
func Hardened(home, globalConfig string) (args, env []string) {
	return []string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null"},
		[]string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + globalConfig, "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
}
