package cli

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
)

const sudo = "/usr/bin/sudo"

var (
	proxyVariables = []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy"}
	proxyFile      = regexp.MustCompile(`^/dev/shm/bootwright-proxy-[0-9]+$`) // in memory, and nobody can replace this folder
)

// proxyPath is the variable with the path of the file that giveProxy made.
const proxyPath = "BOOTWRIGHT_PROXY"

// kept gives what may stay of an environment: the terminal, the language, and the variables that are named.
func kept(environment []string, more ...string) []string {
	return slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return !strings.HasPrefix(name, "LC_") && !slices.Contains([]string{"TERM", "LANG", "LANGUAGE"}, name) && !slices.Contains(more, name)
	})
}

// proxyLimit is more than the variables of a real shell need.
const proxyLimit = 1 << 16

// cleanEnvironment leaves what root may take from the caller (CONTROLLER-41). Without the proxy of the caller, root would
// take another way than the caller wants, so that is an error.
func cleanEnvironment() error {
	stay := kept(os.Environ(), append([]string{"SUDO_UID", "SUDO_GID", "SUDO_USER"}, proxyVariables...)...)
	var err error
	if path := os.Getenv(proxyPath); path != "" {
		var given []string
		given, err = takeProxy(path, caller())
		stay = append(stay, given...)
	}
	os.Clearenv()
	for _, entry := range stay {
		name, value, _ := strings.Cut(entry, "=")
		os.Setenv(name, value)
	}
	return err
}

// giveProxy writes the proxy variables into a private file for root, and gives its path. They can hold a login, and sudo
// writes every variable that it passes on into its log (CONTROLLER-41).
func giveProxy(environment []string) (string, error) {
	old, _ := filepath.Glob("/dev/shm/bootwright-proxy-*")
	for _, name := range old { // sudo refused, so root never took it. Nobody can remove the one of another account.
		if info, err := os.Lstat(name); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(name)
		}
	}
	given := slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		name, value, _ := strings.Cut(entry, "=")
		return value == "" || !slices.Contains(proxyVariables, name)
	})
	if len(given) == 0 {
		return "", nil
	}
	text := strings.Join(given, "\x00")
	if len(text) > proxyLimit {
		e := fail.New("controller.not-ready", "the proxy variables of your shell have %d bytes, and root takes at most %d", len(text), proxyLimit)
		e.Next = "Make NO_PROXY shorter, for example with a domain in the place of its hosts."
		return "", e
	}
	f, err := os.CreateTemp("/dev/shm", "bootwright-proxy-") // with the mode 0600
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	return f.Name(), errors.Join(err, f.Close())
}

// takeProxy reads the file of giveProxy, and removes it. It counts only as a private file of the account that called, and
// gives nothing but the proxy variables.
func takeProxy(path string, account int) ([]string, error) {
	refuse := func(why string) ([]string, error) {
		e := fail.New("controller.not-ready", "root cannot take the proxy variables of your shell: %s", why)
		e.Next = "Run the command again."
		return nil, e
	}
	if !proxyFile.MatchString(path) {
		return refuse(proxyPath + " names another file than Bootwright makes")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return refuse(err.Error())
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Mode() != 0o600 || int(info.Sys().(*syscall.Stat_t).Uid) != account {
		return refuse(path + " is no private file of your account")
	}
	defer os.Remove(path)
	text, err := io.ReadAll(io.LimitReader(f, proxyLimit+1))
	if err != nil {
		return refuse(err.Error())
	}
	if len(text) > proxyLimit {
		return refuse(path + " is too large")
	}
	return slices.DeleteFunc(strings.Split(string(text), "\x00"), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return !slices.Contains(proxyVariables, name)
	}), nil
}

// caller gives the account that called sudo, or that of the process.
func caller() int {
	if uid, err := strconv.Atoi(os.Getenv("SUDO_UID")); err == nil && uid >= 0 {
		return uid
	}
	return os.Getuid()
}

func shellProxy() call.Proxy {
	get := func(name string) string { return cmp.Or(os.Getenv(name), os.Getenv(strings.ToLower(name))) }
	return call.Proxy{HTTPS: get("HTTPS_PROXY"), HTTP: get("HTTP_PROXY"), Exceptions: get("NO_PROXY")}
}

// asVariables gives a proxy as tools expect it.
func asVariables(proxy call.Proxy) (list []string) {
	for name, value := range map[string]string{"https_proxy": proxy.HTTPS, "http_proxy": proxy.HTTP, "no_proxy": proxy.Exceptions} {
		if value != "" {
			list = append(list, name+"="+value, strings.ToUpper(name)+"="+value)
		}
	}
	return list
}

// sudoLine gives the command line that starts Bootwright again. The path of the file with the proxy is no secret.
func sudoLine(proxy, self string, args []string) []string {
	line := []string{sudo}
	if proxy != "" {
		line = append(line, "--preserve-env="+proxyPath)
	}
	return append(append(line, "--", self), args...)
}

// becomeRoot replaces this process with sudo (CONTROLLER-81). It only comes back with an error.
func becomeRoot(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	proxy, err := giveProxy(os.Environ())
	defer os.Remove(proxy) // sudo did not start
	if err != nil {
		return err
	}
	err = syscall.Exec(sudo, sudoLine(proxy, self, args), append(kept(os.Environ()), proxyPath+"="+proxy))
	e := fail.New("controller.not-ready", "this command needs root, and %s cannot be started: %v", sudo, err)
	e.Next = "Install sudo, or run the command as root."
	return e
}
