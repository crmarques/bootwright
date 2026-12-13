package runner

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExactArguments(t *testing.T) {
	args := []string{"/usr/bin/printf", "<%s>", "", "\n \n", "$(false)", "x ' \" ; *", "-n", "α"}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", dispatcher)
	cmd.Stdin = vector(args)
	data, err := cmd.CombinedOutput()
	if err != nil || string(data) != "<"+strings.Join(args[2:], "><")+">" {
		t.Fatal(err, string(data))
	}
	cmd = exec.CommandContext(t.Context(), "/bin/sh", "-c", dispatcher)
	cmd.Stdin = strings.NewReader("2\x00/bin/true\x00")
	if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 125 {
		t.Fatal(err)
	}
}

func TestSessionOutput(t *testing.T) {
	hosts := map[string]SSH{"alpha": {Address: "one"}, "beta": {Address: "two"}}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var ready sync.WaitGroup
	ready.Add(2)
	both := make(chan struct{})
	go func() { ready.Wait(); close(both) }()
	code, err := sessions(ctx, hosts, []string{"true"}, Streams{Out: &out, Err: &out}, func(h SSH, ctx context.Context, _ []string, s Streams) (int, error) {
		ready.Done()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-both:
		}
		io.WriteString(s.Out, "fi")
		io.WriteString(s.Out, "rst\nlast")
		io.WriteString(s.Err, "error\n")
		if h.Address == "one" {
			return 4, nil
		}
		return 17, nil
	})
	if err != nil || code != 17 {
		t.Fatal(code, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	slices.Sort(lines)
	if !slices.Equal(lines, []string{"alpha: error", "alpha: first", "alpha: last", "beta: error", "beta: first", "beta: last"}) {
		t.Fatal(lines)
	}
}

func TestClientSession(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "never")
	t.Setenv("KUBECONFIG", "never")
	c := Cluster{config: []byte("fixture"), binary: "/bin/sh"}
	var out bytes.Buffer
	args := []string{"-c", `test "$PATH" = "$HOME" && test -z "$HTTPS_PROXY" && test "$(/bin/cat "$KUBECONFIG")" = fixture || exit 2
read value && echo "$value" && echo "$KUBECONFIG" && echo "$HOME"
exit 19`}
	code, err := c.Session(t.Context(), args, Streams{In: strings.NewReader("input\n"), Out: &out, Err: &out})
	paths := strings.Fields(out.String())
	if code != 19 || err != nil || len(paths) != 3 || paths[0] != "input" {
		t.Fatal(code, err, paths)
	}
	for _, path := range paths[1:] {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("session file retained")
		}
	}
}
