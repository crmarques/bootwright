package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Proves: CONTROLLER-11, CONTROLLER-41, CONTROLLER-52.
func TestSudoSupervisor(t *testing.T) {
	for _, mode := range []string{"text", "json", "yaml"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", "http://proxy.example.test")
			path := filepath.Join(t.TempDir(), "sudo")
			// Require the same parent, an isolated stdin and a clean environment.
			// Simulate an expired timestamp on the second validation.
			script := `#!/bin/sh
case "$*" in
  "-n -ll")
    printf 'Matching Defaults entries for test on host:\n    timestamp_timeout=0.01\n\n'
    ;;
  "-n -u #0 -v")
    test -z "$HTTPS_PROXY" || exit 3
    if read -r line; then exit 4; fi
    echo "$PPID" >> "$0.log"
    echo "suppressed" >&2
    test "$(wc -l < "$0.log")" -lt 2
    ;;
  "-- /fixture apply")
    read -r line || exit 5
    printf '%s' "$line"
    for i in $(seq 1 200); do
        if test -f "$0.log" && test "$(wc -l < "$0.log")" -ge 2; then
            sleep 0.4
            exit 7
        fi
        sleep .02
    done
    exit 6
    ;;
  *) exit 8 ;;
esac
`
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			c := command{App: App{In: strings.NewReader("result\n"), Out: &out, Err: &stderr}, options: options{output: mode}}
			err := c.superviseSudo(t.Context(), sudoArgv(path, nil, "/fixture", []string{"apply"}))
			if err != nil || c.report(err) != 7 || out.String() != "result" {
				t.Fatalf("status %d output %q: %v", c.code, out.String(), err)
			}
			got, err := os.ReadFile(path + ".log")
			if err != nil || string(got) != strings.Repeat(strconv.Itoa(os.Getpid())+"\n", 2) {
				t.Fatalf("unexpected validation calls %q: %v", got, err)
			}
			if strings.Contains(stderr.String(), "suppressed") || (mode == "text" && strings.Count(stderr.String(), "refresh stopped") != 1) || (mode != "text" && stderr.Len() != 0) {
				t.Fatal(stderr.String())
			}
		})
	}
}

// Proves: CONTROLLER-52.
func TestSudoInterrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sudo")
	script := `#!/bin/sh
case "$*" in
  "-n -ll")
    printf 'Matching Defaults entries for test on host:\n    timestamp_timeout=0.01\n\n'
    exit 0
    ;;
  "-n -u #0 -v")
    echo "$$" > "$0.refresh"
    touch "$0.running"
    exec sleep 20
    ;;
esac
trap 'exit 130' TERM INT
touch "$0.ready"
while :; do sleep .05; done
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var c command
	done := make(chan error, 1)
	go func() { done <- c.superviseSudo(ctx, []string{path, "--", "/fixture"}) }()
	for ctx.Err() == nil {
		if _, err := os.Stat(path + ".ready"); err == nil {
			if _, err := os.Stat(path + ".running"); err == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil || c.report(err) != 130 {
			t.Fatalf("exit %d: %v", c.code, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sudo did not receive cancellation")
	}
	data, err := os.ReadFile(path + ".refresh")
	if err != nil {
		t.Fatal("expected cancellation during a running refresh", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		t.Fatal("invalid helper PID")
	}
	if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); !os.IsNotExist(err) {
		t.Fatal("refresh process was not reaped")
	}
}
