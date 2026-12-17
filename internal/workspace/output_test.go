package workspace

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Proves: OUTPUT-34, STATE-79.
func TestAttemptOutputsLiveInTheOperationLogArea(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := "op-" + strings.Repeat("a", 32)
	const step = "OpenShiftCluster/ocp-east/install"
	for want := 1; want <= 2; want++ {
		file, rel, err := c.OpenOutput(op, step)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.WriteString("attempt output\n"); err != nil {
			t.Fatal(err)
		}
		file.Close()
		expected := filepath.Join("operations", op, "OpenShiftCluster%2Focp-east%2Finstall", "attempt-00000"+string(rune('0'+want))+".output")
		if rel != expected {
			t.Fatal(rel)
		}
		info, err := os.Stat(c.OutputPath(rel))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
	}
	attempts, err := c.Attempts(op, step)
	if err != nil || !slices.Equal(attempts, []int{1, 2}) {
		t.Fatal(attempts, err)
	}
	file, _, err := c.ReadOutput(op, step, 2)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(file)
	file.Close()
	if string(data) != "attempt output\n" {
		t.Fatal(string(data))
	}
	if _, _, err = c.ReadOutput(op, step, 3); err != ErrNoOutput {
		t.Fatal(err)
	}
	if _, _, err = c.OpenOutput("../escape", step); err == nil {
		t.Fatal("an invalid operation id named a path")
	}
	if attempts, err = c.Attempts(op, "other"); err != nil || attempts != nil {
		t.Fatal(attempts, err)
	}
	if _, err = c.Operations(t.Context()); err != nil {
		t.Fatal("the output directory broke the operation list", err)
	}
}
