package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// The plan ends with its digest and the question that confirms it names the
// same digest and what it does, so an answer is bound to the plan read
// whatever order the plan and the prompt reach the terminal in (B609).
func TestTheQuestionNamesTheDigestThePlanPrintsLast(t *testing.T) {
	digest := strings.Repeat("fedcba9876543210", 4)
	result := &lifecycle.PlanResult{Verb: "destroy", Context: lifecycle.ContextIdentity{Name: "lab"}, Plan: digest,
		Steps: []lifecycle.PlanStep{{ID: "machine-rhel-01", Description: "remove rhel-01", Kind: "Machine", Object: "rhel-01", State: "pending", Consumes: []string{"data-loss"}}}}
	var plan bytes.Buffer
	if err := NewLifecyclePlanPresenter(&plan).PresentLifecyclePlan(context.Background(), *result); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(plan.String()), "\n")
	if last := strings.Fields(lines[len(lines)-1]); len(last) != 3 || last[0]+" "+last[1] != "Plan digest" || last[2] != ShownDigest(digest) {
		t.Fatalf("the plan ends with %q, want its digest", lines[len(lines)-1])
	}
	var prompt bytes.Buffer
	answer := strings.NewReader("n\n")
	question := confirm.Question{Kind: confirm.Destroy, Context: "lab", Plan: &confirm.PlanBinding{Digest: digest, Steps: 1, Consuming: 1, Machines: []string{"rhel-01"}, Disks: 2}}
	err := NewConfirmation(func(_ context.Context, p []byte) (int, error) { return answer.Read(p) }, &prompt, func() (bool, error) { return true, nil }).
		Repeating([]string{"destroy", "--context", "lab"}).Confirm(context.Background(), question)
	want := "Confirm destroy for context lab: plan " + ShownDigest(digest) + ", 1 step, 1 losing data on Machines rhel-01 (2 disks)? [y/N] "
	if prompt.String() != want {
		t.Fatalf("prompt = %q, want %q", prompt.String(), want)
	}
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Remediation != "review the plan, then repeat bootwright destroy --context lab with --yes" {
		t.Fatalf("a declined destroy = %+v", reported)
	}
}

// A declined or unasked question over a plan an unattended run refuses never
// suggests --yes, which would only refuse again: it names the same command,
// to be asked again in a terminal (E9-02).
func TestARefusalOverAnAttendedPlanNamesNoYes(t *testing.T) {
	args := []string{"destroy", "--context", "lab", "--authorize", "abandon=rhel-01"}
	question := confirm.Question{Kind: confirm.Destroy, Context: "lab", Plan: &confirm.PlanBinding{Digest: "0123456789abcdef", Steps: 2, Attended: true}}
	for name, terminal := range map[string]bool{"declined": true, "not a terminal": false} {
		answer := strings.NewReader("n\n")
		err := NewConfirmation(func(_ context.Context, p []byte) (int, error) {
			if !terminal {
				return 0, errors.New("unexpected read")
			}
			return answer.Read(p)
		}, io.Discard, func() (bool, error) { return terminal, nil }).Repeating(args).Confirm(context.Background(), question)
		want := "review the plan, then repeat bootwright destroy --context lab --authorize abandon=rhel-01 in a terminal to be asked again"
		if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Remediation != want || strings.Contains(reported[0].Remediation, "--yes") {
			t.Fatalf("%s: refusal = %+v, want the remedy %q", name, reported, want)
		}
	}
}

// OD37: a waiver that leaves Ceph data on disks names each such disk before
// the digest the answer binds.
func TestTheCephDiskWaiverQuestionListsEachDisk(t *testing.T) {
	var prompt bytes.Buffer
	answer := strings.NewReader("y\n")
	question := confirm.Question{Kind: confirm.Destroy, Context: "lab", Plan: &confirm.PlanBinding{Digest: "0123456789abcdef", Steps: 2, Attended: true,
		Retained: []string{"Machine/metal-01 /dev/disk/by-id/wwn-0x1", "Machine/metal-01 /dev/disk/by-id/wwn-0x2"}}}
	if err := NewConfirmation(func(_ context.Context, p []byte) (int, error) { return answer.Read(p) }, &prompt, func() (bool, error) { return true, nil }).
		Confirm(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	want := "Confirm destroy for context lab: keeping Ceph data on Machine/metal-01 /dev/disk/by-id/wwn-0x1, Machine/metal-01 /dev/disk/by-id/wwn-0x2, plan " + ShownDigest("0123456789abcdef") + ", 2 steps? [y/N] "
	if prompt.String() != want {
		t.Fatalf("prompt = %q, want %q", prompt.String(), want)
	}
}

// A staged destroy's human preview names the power each kept Machine must be
// in, which the run proves, so an operator who follows the help does not stop
// a host the destroy needs running.
func TestAStagedPreviewNamesTheKeptPower(t *testing.T) {
	result := &lifecycle.PlanResult{Verb: "destroy", Context: lifecycle.ContextIdentity{Name: "lab"},
		Steps: []lifecycle.PlanStep{{ID: "installation", Description: "remove installation", State: "pending"}},
		Scope: &lifecycle.StagedScope{Floor: "clusters", Removed: []string{"installation"}, Kept: []string{"machine"}, KeptPowerTargets: []string{"Machine/node stays on", "Machine/spare off"}}}
	var plan bytes.Buffer
	if err := NewLifecyclePlanPresenter(&plan).PresentLifecyclePlan(context.Background(), *result); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "Kept power") || !strings.Contains(plan.String(), "Machine/node stays on; Machine/spare off") {
		t.Fatalf("the staged preview reads %q, want its kept power", plan.String())
	}
}

// B1566: an abandonment names every Machine it leaves in place, the guests an
// abandoned provider host expanded to among them, before the digest.
func TestAnAbandonmentQuestionNamesEveryMachineLeftInPlace(t *testing.T) {
	var prompt bytes.Buffer
	answer := strings.NewReader("y\n")
	question := confirm.Question{Kind: confirm.Destroy, Context: "lab", Plan: &confirm.PlanBinding{Digest: "0123456789abcdef", Steps: 3, Attended: true,
		Abandoned: []string{"Machine/guest-a", "Machine/guest-b", "Machine/hypervisor"}, Remains: 3}}
	if err := NewConfirmation(func(_ context.Context, p []byte) (int, error) { return answer.Read(p) }, &prompt, func() (bool, error) { return true, nil }).
		Confirm(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	want := "Confirm destroy for context lab: leaving Machine/guest-a, Machine/guest-b, Machine/hypervisor in place unmanaged with their disks, data and ownership marks, plan " +
		ShownDigest("0123456789abcdef") + ", 3 steps, 3 Machines keep effects named under Remains? [y/N] "
	if prompt.String() != want {
		t.Fatalf("prompt = %q, want %q", prompt.String(), want)
	}
}
