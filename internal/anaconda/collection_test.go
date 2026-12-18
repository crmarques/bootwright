package anaconda

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const collectionKey = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBExample="

// preLines is the rendered %pre between its header and its %end.
func preLines(t *testing.T) []string {
	t.Helper()
	rendered, err := RenderKickstart(goldenBase())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(rendered, "\n")
	for start, line := range lines {
		if strings.HasPrefix(line, "%pre ") {
			for end := start; end < len(lines); end++ {
				if lines[end] == "%end" {
					return lines[start+1 : end]
				}
			}
		}
	}
	t.Fatal("the Kickstart renders no pre section")
	return nil
}

func between(t *testing.T, lines []string, first, last string) []string {
	t.Helper()
	start := -1
	for index, line := range lines {
		if start < 0 && strings.HasPrefix(line, first) {
			start = index
		}
		if start >= 0 && strings.HasPrefix(line, last) {
			return lines[start : index+1]
		}
	}
	t.Fatalf("no lines from %q to %q", first, last)
	return nil
}

// collectorRun runs the endpoint start of the %pre with a fake sshd and
// ssh-keygen, in a temporary directory in place of /run.
func collectorRun(t *testing.T, key string) (string, string) {
	t.Helper()
	root := t.TempDir()
	directory, sshd, calls := filepath.Join(root, "collect"), filepath.Join(root, "sshd"), filepath.Join(root, "calls")
	if err := os.WriteFile(sshd, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+calls+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	script := strings.Join(between(t, preLines(t), "bootwright_collect_key=", "bootwright_collector ||"), "\n")
	script = strings.NewReplacer(CollectionKeyToken, key, CollectionDirectory, directory, "/usr/sbin/sshd", sshd, "/dev/console", filepath.Join(root, "console")).Replace(script)
	mocks := "ssh-keygen() { local f; while [ $# -gt 0 ]; do if [ \"$1\" = -f ]; then f=$2; fi; shift; done; printf 'key\\n' > \"$f\"; printf 'pub\\n' > \"$f.pub\"; }\nsetsid() { \"$@\"; }\n"
	command := exec.Command("/bin/bash", "-c", "set -euo pipefail\n"+mocks+script+"\necho continued\n")
	output, err := command.CombinedOutput()
	if err != nil || !strings.HasSuffix(string(output), "continued\n") {
		t.Fatalf("the endpoint start stopped the %%pre: %v\n%s", err, output)
	}
	data, _ := os.ReadFile(calls)
	return directory, string(data)
}

// Proves: OS-75
func TestThePreStartsAKeyOnlyEvidenceEndpoint(t *testing.T) {
	directory, calls := collectorRun(t, collectionKey)
	config := directory + "/sshd_config"
	if calls != "-t -f "+config+"\n-f "+config+"\n" {
		t.Fatalf("sshd was not checked and started on its own configuration:\n%s", calls)
	}
	keys, err := os.ReadFile(filepath.Join(directory, "authorized_keys"))
	if err != nil || string(keys) != `restrict,from="192.0.2.5",command="`+directory+`/report" `+collectionKey+"\n" {
		t.Fatalf("the endpoint admits another key: %q %v", keys, err)
	}
	server, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Port 22", "ListenAddress 192.0.2.10", "AllowUsers root@192.0.2.5", "PermitRootLogin forced-commands-only", "PasswordAuthentication no", "PermitEmptyPasswords no", "AuthenticationMethods publickey", "PermitTTY no", "DisableForwarding yes", "ForceCommand " + directory + "/report"} {
		if !strings.Contains("\n"+string(server), "\n"+line+"\n") {
			t.Fatalf("the endpoint configuration lacks %q:\n%s", line, server)
		}
	}
	if info, err := os.Stat(filepath.Join(directory, "report")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the report command is not root's alone: %v %v", info, err)
	}
	if info, err := os.Stat(directory); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the endpoint directory is open: %v %v", info, err)
	}
}

// Proves: OS-75
func TestAnUnsubstitutedKeyStartsNoEndpoint(t *testing.T) {
	for _, key := range []string{CollectionKeyToken, "", "ssh-rsa AAAAB3NzaC1yc2E=", collectionKey + " extra"} {
		directory, calls := collectorRun(t, key)
		if _, err := os.Stat(directory); !os.IsNotExist(err) || calls != "" {
			t.Fatalf("%q started an endpoint: %v %q", key, err, calls)
		}
	}
}

func reportRun(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lines := between(t, preLines(t), "cat > "+CollectionDirectory+"/report", "BOOTWRIGHT_COLLECT_EOF")
	script := strings.ReplaceAll(strings.Join(lines[1:len(lines)-1], "\n"), "/tmp/", root+"/")
	output, err := exec.Command("/bin/bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("the report failed: %v\n%s", err, output)
	}
	return string(output)
}

func numbered(prefix string, count int) string {
	var b strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "%s %d\n", prefix, i)
	}
	return b.String()
}

// Proves: OS-76
func TestTheReportAnswersRunningUntilTheInstallerStops(t *testing.T) {
	if got := reportRun(t, map[string]string{"anaconda.log": "progress\n"}); got != CollectionReady+"\n" {
		t.Fatalf("a running installer was reported stopped:\n%s", got)
	}
	refusal := "Bootwright: the declared root device /dev/disk/by-id/wwn-0x5000c500a1b2c3d4 is not a whole disk; refusing before any disk is touched."
	got := reportRun(t, map[string]string{"bootwright-install-refusal": refusal + "\nsecond\n", "anaconda.log": numbered("anaconda", 250), "storage.log": "storage\n"})
	want := CollectionStopped + "\n=== refusal\n" + refusal + "\n"
	if !strings.HasPrefix(got, want) || strings.Contains(got, "second") {
		t.Fatalf("the refusal is not the report's first section:\n%s", got)
	}
	if !strings.Contains(got, "=== log anaconda.log\nanaconda 51\n") || strings.Contains(got, "anaconda 50\n") || !strings.Contains(got, "anaconda 250\n") || !strings.Contains(got, "=== log storage.log\nstorage\n") {
		t.Fatalf("the log tail is not its last 200 lines:\n%s", got)
	}
}

// Proves: OS-76
func TestTheReportKeepsATracebackWithoutItsLocalVariables(t *testing.T) {
	traceback := "anaconda 34.25 exception report\nTraceback (most recent call last):\n  File \"/usr/lib64/python3.9/site-packages/pyanaconda/core/threads.py\", line 280, in run\n    threading.Thread.run(self)\npyanaconda.modules.common.errors.installation.StorageInstallationError: device is busy\n\nLocal variables in innermost frame:\nself: secret-looking state\n"
	got := reportRun(t, map[string]string{"anaconda-tb-x1y2z3": traceback})
	if !strings.HasPrefix(got, CollectionStopped+"\n=== traceback anaconda-tb-x1y2z3\nanaconda 34.25 exception report\n") || !strings.Contains(got, "StorageInstallationError: device is busy\n") || strings.Contains(got, "Local variables") || strings.Contains(got, "secret-looking") {
		t.Fatalf("the traceback section is not the stack alone:\n%s", got)
	}
}

// Proves: OS-76
func TestTheReportKeepsTheFourNewestScriptLogs(t *testing.T) {
	files := map[string]string{"bootwright-install-refusal": "Bootwright: refused.\n"}
	for i := range 6 {
		files[fmt.Sprintf("ks-script-%d.log", i)] = fmt.Sprintf("script %d\n", i)
	}
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		var index int
		if _, err := fmt.Sscanf(name, "ks-script-%d.log", &index); err == nil {
			stamp := time.Unix(1_700_000_000+int64(index)*60, 0)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
	}
	lines := between(t, preLines(t), "cat > "+CollectionDirectory+"/report", "BOOTWRIGHT_COLLECT_EOF")
	script := strings.ReplaceAll(strings.Join(lines[1:len(lines)-1], "\n"), "/tmp/", root+"/")
	output, err := exec.Command("/bin/bash", "-c", script).CombinedOutput()
	got := string(output)
	if err != nil || strings.Count(got, "=== log ks-script-") != 4 || strings.Contains(got, "script 0") || strings.Contains(got, "script 1") || !strings.Contains(got, "=== log ks-script-5.log\nscript 5\n") {
		t.Fatalf("the report does not keep the four newest script logs: %v\n%s", err, got)
	}
}

// Proves: OS-75
func TestNoPublicationHostAddressStartsNoEndpoint(t *testing.T) {
	for _, collector := range []string{"", "2001:db8::5", "artifacts.example.com", "192.0.2.05"} {
		input := goldenBase()
		input.Collector = collector
		rendered, err := RenderKickstart(input)
		if err != nil {
			t.Fatalf("%q: %v", collector, err)
		}
		if strings.Contains(rendered, "bootwright_collector") || strings.Contains(rendered, CollectionKeyToken) {
			t.Fatalf("%q started an endpoint without one source it can admit", collector)
		}
	}
}

// Proves: OS-76
func TestTheReportCutsLogsInWholeLines(t *testing.T) {
	long := strings.Repeat("x", 999)
	var b strings.Builder
	for i := range 250 {
		fmt.Fprintf(&b, "%03d%s\n", i, long)
	}
	got := reportRun(t, map[string]string{"bootwright-install-refusal": "Bootwright: refused.\n", "anaconda.log": b.String()})
	section := strings.SplitN(strings.SplitN(got, "=== log anaconda.log\n", 2)[1], "\n\n", 2)[0]
	lines := strings.Split(section, "\n")
	if len(section) > 65536 || len(lines) < 60 || lines[len(lines)-1] != "249"+long {
		t.Fatalf("the log tail is not its last whole lines within the bound: %d bytes, %d lines", len(section), len(lines))
	}
	for _, line := range lines {
		if len(line) != 1002 || !strings.HasSuffix(line, long) {
			t.Fatalf("the cut split a line: %q", line[:min(len(line), 16)])
		}
	}
}

// Proves: OS-75
func TestTheGeneratedIncludesAreGoneBeforeThePackages(t *testing.T) {
	input := goldenBase()
	input.DiskEncryption = &KickstartEncryption{}
	input.Subscription = &KickstartSubscription{Hostname: "sat.example.test", Release: "9", ContentBaseURL: "https://sat.example.test/pulp/content"}
	rendered, err := RenderKickstart(input)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(rendered, "\n")
	withdrawal := between(t, lines, "%pre-install ", "%end")
	order := []string{"%include " + storageInclude, "%pre-install ", "%packages"}
	at := -1
	for _, marker := range order {
		index := strings.Index(rendered, "\n"+marker)
		if index <= at {
			t.Fatalf("%q is not after the storage include and before the packages", marker)
		}
		at = index
	}
	root := t.TempDir()
	for _, file := range []string{storageInclude, subscriptionInclude} {
		if err := os.WriteFile(filepath.Join(root, filepath.Base(file)), []byte("autopart --passphrase=example-passphrase\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.ReplaceAll(strings.Join(withdrawal[1:len(withdrawal)-1], "\n"), "/tmp/", root+"/")
	if output, err := exec.Command("/bin/bash", "-c", "set -eu\n"+script).CombinedOutput(); err != nil {
		t.Fatalf("the withdrawal failed: %v\n%s", err, output)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("the generated includes outlive the storage phase: %v", entries)
	}
	if plain, _ := RenderKickstart(goldenBase()); strings.Contains(plain, "%pre-install") {
		t.Fatal("an installation with no generated include withdraws one")
	}
}
