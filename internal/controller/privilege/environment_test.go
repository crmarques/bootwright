package privilege

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Proves: CONTROLLER-41.
func TestRootEnvironmentKeepsOnlySudoAndRouteVariables(t *testing.T) {
	kept := []string{"PATH=/usr/sbin:/usr/bin", "HOME=/root", "TERM=xterm", "LANG=C.UTF-8", "LC_ALL=C", "SUDO_USER=operator", "SUDO_UID=1000",
		"HTTPS_PROXY=http://proxy.example.com:3128", "https_proxy=http://proxy.example.com:3128", "NO_PROXY=.example.com", "no_proxy=.example.com", "COLORTERM=truecolor", "NO_COLOR=1"}
	foreign := []string{"ANSIBLE_CONFIG=/tmp/a.cfg", "XDG_DATA_DIRS=/tmp", "PYTHONPATH=/tmp", "http_proxy=http://proxy.example.com:3128", "SSL_CERT_FILE=/tmp/ca.pem", "DISPLAY=:0"}
	var unset []string
	record := func(name string) error { unset = append(unset, name); return nil }
	if err := confirmEnvironment(append(slices.Clone(kept), foreign...), record); err != nil {
		t.Fatal(err)
	}
	for _, entry := range foreign {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.Contains(unset, name) {
			t.Errorf("%s stays in the root process", name)
		}
	}
	if len(unset) != len(foreign) {
		t.Errorf("removed %v", unset)
	}
	if got := ElevationEnvironment(append(slices.Clone(foreign), kept...)); !slices.Equal(got, kept) {
		t.Errorf("sudo receives %v", got)
	}
}

// Proves: CONTROLLER-41.
func TestRootEnvironmentRefusesWhatActedBeforeMain(t *testing.T) {
	for _, entry := range []string{"GODEBUG=x509sha1=1", "GOTRACEBACK=crash", "GOGC=off", "GOMEMLIMIT=1", "GOMAXPROCS=1", "GORACE=log_path=/tmp/x",
		"LD_PRELOAD=/tmp/x.so", "LD_LIBRARY_PATH=/tmp", "GLIBC_TUNABLES=glibc.malloc.check=3", "MALLOC_CHECK_=3"} {
		var unset []string
		err := confirmEnvironment([]string{"PATH=/usr/bin", "ANSIBLE_CONFIG=/tmp/a.cfg", entry}, func(name string) error { unset = append(unset, name); return nil })
		name, _, _ := strings.Cut(entry, "=")
		if err == nil || !strings.HasPrefix(err.Error(), "controller.environment-refused:") || !strings.Contains(err.Error(), name) || len(unset) != 0 {
			t.Errorf("%s: %v, removed %v", entry, err, unset)
		}
		if got := ElevationEnvironment([]string{entry}); len(got) != 0 {
			t.Errorf("sudo receives %v", got)
		}
	}
	err := confirmEnvironment([]string{"ANSIBLE_CONFIG=/tmp/a.cfg"}, func(string) error { return errors.New("EINVAL") })
	if err == nil || !strings.HasPrefix(err.Error(), "controller.environment-refused:") {
		t.Errorf("a failed removal continues: %v", err)
	}
	if err := confirmEnvironment([]string{"GODEBUG\x1b[31m=1", "LD_\x00=1"}, func(string) error { return nil }); err == nil || strings.ContainsAny(err.Error(), "\x1b\x00") {
		t.Errorf("an unprintable name reaches the message: %q", err)
	}
}
