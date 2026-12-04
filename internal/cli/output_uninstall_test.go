package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// The uninstall plan names each action by its identifier, dnf's preview
// verbatim and what stays, and a declined prompt refuses under the
// uninstall's own code with the command repeated with --yes.
func TestAnUninstallPlanAndPromptNameWhatTheyRemove(t *testing.T) {
	var out bytes.Buffer
	presenter := NewControllerPresenter(WithPresentation(&out, PresentationOptions{Format: "text"}), io.Discard, nil)
	err := presenter.PresentUninstallPlan(context.Background(), prerequisites.UninstallPlan{
		Actions: []prerequisites.UninstallAction{
			{ID: prerequisites.RemoveHostPackagesAction, Text: "Remove the host packages install added: podman"},
			{ID: prerequisites.RemoveStateAction, Text: "Remove Bootwright's state on this host: /var/lib/bootwright"},
		},
		Preview: &prerequisites.HostPackagePreview{Text: "Removing:\n podman  x86_64  5:5.6.1-1.fc44\n"},
		Kept:    []string{"openssh-clients (present before bootwright)", "the bootwright executable"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Controller uninstall", "dnf preview", " podman  x86_64  5:5.6.1-1.fc44",
		"remove-host-packages: Remove the host packages install added: podman", "remove-state: ", "Stays on this host", "openssh-clients (present before bootwright)"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the plan lacks %q:\n%s", want, out.String())
		}
	}
	answers := strings.NewReader("n\n")
	read := func(_ context.Context, p []byte) (int, error) { return answers.Read(p) }
	var prompt bytes.Buffer
	refusal := NewConfirmation(read, &prompt, func() (bool, error) { return true, nil }).Repeating([]string{"uninstall", "--keep-packages"}).
		Confirm(context.Background(), confirm.Question{Kind: confirm.Uninstall, Objects: []string{"this host"}})
	reported := diagnostics.Of(refusal)
	if prompt.String() != "Confirm uninstall on this host? [y/N] " || len(reported) != 1 || reported[0].Code != "controller.uninstall" ||
		!strings.Contains(reported[0].Remediation, "uninstall --keep-packages") || !strings.Contains(reported[0].Remediation, "--yes") {
		t.Fatalf("prompt %q, refusal %+v", prompt.String(), reported)
	}
}

// A discard removes no package, so it conflicts with --keep-packages before
// any service runs.
func TestADiscardWithKeepPackagesIsAUsageError(t *testing.T) {
	code, out, errOut, record := runRecorded([]string{"uninstall", "--discard-unreadable", "--keep-packages"})
	if code != 2 || out != "" || record.calls != 0 ||
		!strings.HasPrefix(errOut, "  error  cli.usage\n    --discard-unreadable conflicts with --keep-packages; a discard removes no package\n") {
		t.Fatalf("exit=%d stdout=%q stderr=%q calls=%d", code, out, errOut, record.calls)
	}
}

// A discard's plan names its action and what stays, the packages it never
// removes among them, and shows no dnf preview.
func TestADiscardPlanNamesWhatItDiscardsAndWhatStays(t *testing.T) {
	var out bytes.Buffer
	presenter := NewControllerPresenter(WithPresentation(&out, PresentationOptions{Format: "text"}), io.Discard, nil)
	err := presenter.PresentUninstallPlan(context.Background(), prerequisites.UninstallPlan{
		Actions: []prerequisites.UninstallAction{{ID: prerequisites.DiscardAction,
			Text: "Discard what this build cannot read or attribute, with everything beneath it: /var/lib/bootwright (a store this build cannot read)"}},
		Kept: []string{"every host package: --discard-unreadable removes none", "the bootwright executable"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"discard: Discard what this build cannot read or attribute", "Stays on this host", "every host package: --discard-unreadable removes none"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the plan lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "dnf preview") {
		t.Fatalf("a discard plan shows a dnf preview:\n%s", out.String())
	}
}

// dnf's output carries repository-controlled text, so it reaches the terminal
// escaped line by line, as every other native output does.
func TestDnfRemovalOutputReachesTheTerminalEscaped(t *testing.T) {
	var out bytes.Buffer
	output := NewControllerPresenter(WithPresentation(&out, PresentationOptions{Format: "text"}), io.Discard, nil).RemovalOutput()
	for _, chunk := range []string{"Removing: evil\x1b]0;owned\x07 pkg\r\n", "Complete\x1b[2J!\n"} {
		if n, err := output.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("%d %v", n, err)
		}
	}
	if want := "Removing: evil\\u001b]0;owned\\u0007 pkg\\r\nComplete\\u001b[2J!\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

func TestUninstallPreviewReportsActionsAndRetainedPackages(t *testing.T) {
	plan := &prerequisites.UninstallPlan{
		Actions: []prerequisites.UninstallAction{{ID: "remove-state", Text: "Remove the state root", Items: []string{"/path/to/state"}}},
		Kept:    []string{"openssh-clients"},
	}
	record := &dispatchRecord{result: commandResult{uninstall: &prerequisites.UninstallResult{Outcome: "planned", Plan: plan, Kept: plan.Kept}}}
	for _, format := range []string{"text", "json"} {
		var out, stderr bytes.Buffer
		code := New(Config{Out: &out, ErrOut: &stderr, Services: dispatchSpies(record)}).Run(t.Context(),
			[]string{"uninstall", "--dry-run", "--output", format})
		if code != 0 || stderr.Len() != 0 || !strings.Contains(out.String(), "remove-state") || !strings.Contains(out.String(), "openssh-clients") {
			t.Fatalf("%s preview: code=%d stdout=%s stderr=%s", format, code, &out, &stderr)
		}
	}
}
