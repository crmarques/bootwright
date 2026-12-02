//go:build linux && amd64

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The elevated process sets its creation mask before it wires anything, so
// a child it starts, such as ansible-playbook, creates files private to root.
func TestAnElevatedProcessStartsItsChildrenUnderAPrivateCreationMask(t *testing.T) {
	if os.Getenv("BOOTWRIGHT_UMASK_CHILD") == "1" {
		restrictCreationMask()
		output, err := exec.Command("/bin/sh", "-c", "umask").Output()
		if err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.Write(output)
		os.Exit(0)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestAnElevatedProcessStartsItsChildrenUnderAPrivateCreationMask$")
	command.Env = append(os.Environ(), "BOOTWRIGHT_UMASK_CHILD=1")
	output, err := command.Output()
	if err != nil || strings.TrimSpace(string(output)) != "0077" {
		t.Fatalf("a child of the elevated process reads umask %q (%v)", output, err)
	}
	if boundary := processBoundary(); boundary.restrict == nil || boundary.sweep == nil {
		t.Fatal("the process boundary sets no creation mask or sweeps no ended run")
	}
}
