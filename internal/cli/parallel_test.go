package cli

import (
	"bytes"
	"strings"
	"testing"
)

// Proves: PLAN-23.
func TestParallelismFlag(t *testing.T) {
	for _, path := range []string{"apply", "destroy", "operation resume", "machine power stop", "machine cp", "cluster exec", "git sync", "controller prepare", "secret generate"} {
		var out bytes.Buffer
		app := App{Out: &out, Err: &out}
		if code := app.Run(t.Context(), append(strings.Fields(path), "--help")); code != 0 || !strings.Contains(out.String(), "--parallelism") {
			t.Fatal(path, code, out.String())
		}
	}
	for _, n := range []string{"0", "-1", "2.5", "x", "99999999999999999999999"} {
		var out bytes.Buffer
		if code := (App{Out: &out, Err: &out}).Run(t.Context(), []string{"apply", "--parallelism", n}); code == 0 || !strings.Contains(out.String(), "--parallelism") {
			t.Fatal(n, code, out.String())
		}
	}
}
