//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/privilege"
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

type wired struct{}

// A root process restricts its creation mask, then sweeps ended runs, before
// it wires any service; a process that must still elevate does neither.
func TestARootProcessRestrictsThenSweepsBeforeItWiresServices(t *testing.T) {
	args := []string{"machine", "stop", "--name", "rhel-01"}
	for _, uid := range []int{0, 1000} {
		var steps []string
		boundary := privilegeBoundary{
			lookupEnv: func(string) (string, bool) { return "", false },
			accounts:  boundaryAccounts{},
			guard:     func(int) (func(), error) { return func() {}, nil },
			euid:      func() int { return uid },
			elevate: func(context.Context, privilege.Invocation) privilege.Outcome {
				steps = append(steps, "elevate")
				return privilege.Outcome{}
			},
			restrict: func() { steps = append(steps, "restrict") },
			sweep:    func() error { steps = append(steps, "sweep"); return nil },
			wire: func(processDependencies) (cli.Services, func()) {
				steps = append(steps, "wire")
				panic(wired{})
			},
		}
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					if _, ok := recovered.(wired); !ok {
						panic(recovered)
					}
				}
			}()
			var out, errOut bytes.Buffer
			boundary.run(t.Context(), args, &out, &errOut)
		}()
		want := []string{"restrict", "sweep", "wire"}
		if uid != 0 {
			want = []string{"elevate"}
		}
		if !slices.Equal(steps, want) {
			t.Fatalf("as uid %d the boundary ran %v, want %v", uid, steps, want)
		}
	}
}
