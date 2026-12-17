package controller

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/runner"
)

// Proves: CONTROLLER-42.
func TestEntryChecksTheBaseInterpreterEveryTime(t *testing.T) {
	h, _ := fixture(t)
	ctx := t.Context()
	if _, err := h.Setup(ctx, false, false, func(Changes) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var checked []string
	unsafe := errors.New("controller.interpreter-unsafe: /usr/lib64/python3.12 is writable by group or others")
	h.base = func(path string) error { checked = append(checked, path); return unsafe }
	if _, err := h.Enter(ctx, &runner.Ansible{}); err != unsafe {
		t.Fatalf("entry admitted an unsafe base interpreter: %v", err)
	}
	if len(checked) != 1 || filepath.Base(checked[0]) != "python3" || filepath.Base(filepath.Dir(filepath.Dir(checked[0]))) != "runtime" {
		t.Fatalf("checked %v", checked)
	}
	h.base = func(string) error { return nil }
	release, err := h.Enter(ctx, &runner.Ansible{})
	if err != nil {
		t.Fatal(err)
	}
	release()
}
