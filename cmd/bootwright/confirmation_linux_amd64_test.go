//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// An interactive process gives its confirmer the invocation's own arguments,
// so a confirmation refused for want of a terminal names exactly the command
// the operator ran, its stage selection or Machine selection included, with
// --yes. The process runs with standard input that is not a terminal.
func TestAnInteractiveProcessRepeatsItsInvocationWhenItsConfirmationIsRefused(t *testing.T) {
	if os.Getenv("BOOTWRIGHT_CONFIRMATION_HELPER") == "1" {
		for _, invocation := range []struct {
			kind confirm.Kind
			args []string
		}{
			{confirm.Apply, []string{"apply", "--stage", "infrastructure-services", "--authorize", "data-loss"}},
			{confirm.Trust, []string{"machine", "trust", "--name", "rhel-01", "--replace", "rhel-01"}},
		} {
			process, _ := interactiveProcess(cli.ClassifyInvocation(invocation.args), invocation.args, io.Discard, io.Discard, controller.Route{})
			for _, reported := range diagnostics.Of(process.Confirmer.Confirm(context.Background(), confirm.Question{Kind: invocation.kind, Context: "lab"})) {
				fmt.Println(reported.Remediation)
			}
		}
		os.Exit(0)
	}
	helper := exec.Command(os.Args[0], "-test.run=^TestAnInteractiveProcessRepeatsItsInvocationWhenItsConfirmationIsRefused$")
	helper.Env = append(os.Environ(), "BOOTWRIGHT_CONFIRMATION_HELPER=1")
	output, err := helper.Output()
	want := "review the plan, then repeat bootwright apply --context lab --authorize data-loss=<digest apply|destroy --dry-run prints> --stage infrastructure-services with --yes\n" +
		"review the plan, then repeat bootwright machine trust --context lab --name rhel-01 --replace rhel-01 with --yes\n"
	if err != nil || string(output) != want {
		t.Fatalf("the refused confirmations named %q (%v), want %q", strings.TrimSpace(string(output)), err, want)
	}
}

// A confirmation is asked on the terminal its answer is read from, as hidden
// input is, so a redirected standard error neither hides the question nor
// receives it (B1678). The question names the digest the plan printed last.
func TestAConfirmationFollowsItsTerminalWhenTheErrorStreamIsRedirected(t *testing.T) {
	if os.Getenv("BOOTWRIGHT_PROMPT_HELPER") == "1" {
		args := []string{"apply", "--context", "lab"}
		process, _ := interactiveProcess(cli.ClassifyInvocation(args), args, io.Discard, os.Stderr, controller.Route{})
		question := confirm.Question{Kind: confirm.Apply, Context: "lab", Plan: &confirm.PlanBinding{Digest: strings.Repeat("0123456789abcdef", 4), Steps: 3}}
		for _, reported := range diagnostics.Of(process.Confirmer.Confirm(context.Background(), question)) {
			fmt.Println(reported.Message)
		}
		os.Exit(0)
	}
	master, slave := openTestTerminal(t)
	redirected, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer redirected.Close()
	var out strings.Builder
	helper := exec.Command(os.Args[0], "-test.run=^TestAConfirmationFollowsItsTerminalWhenTheErrorStreamIsRedirected$")
	helper.Env = append(os.Environ(), "BOOTWRIGHT_PROMPT_HELPER=1")
	helper.Stdin, helper.Stdout, helper.Stderr = slave, &out, redirected
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	awaitTerminalText(t, master, "Confirm apply for context lab: plan 0123456789ab, 3 steps? [y/N] ")
	if _, err := master.Write([]byte("n\n")); err != nil {
		t.Fatal(err)
	}
	if err := helper.Wait(); err != nil || strings.TrimSpace(out.String()) != "apply confirmation was declined; nothing changed" {
		t.Fatalf("the helper reported %q (%v)", out.String(), err)
	}
	if written, err := os.ReadFile(redirected.Name()); err != nil || len(written) != 0 {
		t.Fatalf("the redirected error stream received %q (%v)", written, err)
	}
}
