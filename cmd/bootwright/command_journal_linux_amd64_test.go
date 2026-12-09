//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/machine"
	machineaccess "github.com/crmarques/bootwright/internal/machine/access"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func journalingServices(t *testing.T, repository *contextfs.Store, root string) cli.Services {
	t.Helper()
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository,
		Host:      testLifecycleHost{}, Guard: testLifecycleGuard{}, Selection: deps.Selection,
		Presenter: testLifecyclePresenter{}, Confirmer: deps.Confirmer,
		Capabilities: testLifecycleCapabilities{},
		Executable:   lifecycle.Executable{Version: "journal", SHA256: strings.Repeat("c", 64)},
		JournalActor: func(context.Context) (operationstore.JournalActor, error) {
			return operationstore.JournalActor{UID: 1000, Login: "operator"}, nil
		},
	}
	return assembleServices(deps)
}

func journalReceipts(t *testing.T, repository *contextfs.Store, name string) []operationstore.JournalReceipt {
	t.Helper()
	var receipts []operationstore.JournalReceipt
	if err := repository.ReadHistory(t.Context(), name, "", func(_ lifecycle.ContextIdentity, _ contexts.SelectionHistory, _ operationstore.Area, journal lifecycle.JournalRead) error {
		return journal(t.Context(), func(area operationstore.Area) error {
			view, err := operationstore.NewJournal(area, nil).Read(t.Context())
			if err != nil || len(view.Contradictions) != 0 {
				t.Fatalf("journal = %+v (%v)", view, err)
			}
			receipts = view.Receipts
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return receipts
}

// Every effectful command without a lifecycle admission leaves one admission
// with its verb and actor and its outcome; a check or a refusal before its
// first context step leaves none.
func TestEffectfulCommandsJournalTheirVerbAndOutcome(t *testing.T) {
	t.Parallel()
	_, repository, input, root := contextFixture(t)
	services := journalingServices(t, repository, root)
	addSecretInput(t, input, "secret.yaml", secretDocument("opaque", "opaque", ""))
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	contextRun(t, services, 0, "secret", "encryption", "init", "--context", "alpha")
	contextRun(t, services, 0, "secret", "set", "--context", "alpha", "--name", "opaque",
		"--value-file", addSecretInput(t, t.TempDir(), "value", "synthetic-canary"), "--yes")
	addSecretInput(t, input, "second.yaml", secretDocument("second", "opaque", ""))
	contextRun(t, services, 0, "context", "update", "--name", "alpha", "--input-dir", input, "--dry-run")
	contextRun(t, services, 0, "context", "update", "--name", "alpha", "--input-dir", input, "--yes")
	contextRun(t, services, 0, "secret", "encryption", "rotate", "--context", "alpha", "--yes")
	var verbs []string
	for _, receipt := range journalReceipts(t, repository, "alpha") {
		if receipt.Outcome != operationstore.InvocationSucceeded || receipt.Admission.Actor.Login != "operator" {
			t.Fatalf("receipt = %+v, want succeeded by the operator", receipt)
		}
		verbs = append(verbs, receipt.Admission.Verb)
	}
	if want := []string{"secret-encryption-init", "secret-set", "context-update", "secret-encryption-rotate"}; !slices.Equal(verbs, want) {
		t.Fatalf("journalled verbs = %q, want %q", verbs, want)
	}
}

// A session is admitted once its material is lent and before it runs.
func TestASessionIsAdmittedBeforeItRuns(t *testing.T) {
	t.Parallel()
	_, repository, input, root := contextFixture(t)
	services := journalingServices(t, repository, root)
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	reconciler, ok := services.Lifecycle.(lifecycle.Service)
	if !ok {
		t.Fatal("the lifecycle is not composed")
	}
	machines := []string{"service-host", "alpha-host", "service-host"}
	launcher := policySessionPort(func(ctx context.Context, _, name string, _ []string) (*machine.SessionResult, error) {
		err := reconciler.WithMaterial(ctx, lifecycle.MaterialRequest{ContextName: name}, func(context.Context, map[string]secrets.Material) error {
			receipts := journalReceipts(t, repository, "alpha")
			if len(receipts) != 1 || receipts[0].Admission.Verb != "machine-exec" || receipts[0].Outcome != operationstore.InvocationOpen || receipts[0].Interrupted {
				t.Fatalf("the running session reads %+v", receipts)
			}
			if want := []string{"alpha-host", "service-host"}; !slices.Equal(receipts[0].Admission.Scope.Machines, want) {
				t.Fatalf("the recorded Machines are %q, want %q", receipts[0].Admission.Scope.Machines, want)
			}
			return nil
		})
		return &machine.SessionResult{ExitCode: 7}, err
	})
	sessions := journaledSessions{machine: launcher, journal: commandJournal{lifecycle: reconciler}}
	result, err := sessions.Exec(t.Context(), machineaccess.ExecRequest{ContextName: "alpha", Names: machines})
	if err != nil || result == nil || result.ExitCode != 7 {
		t.Fatalf("session = %+v (%v), want client exit 7", result, err)
	}
	if receipts := journalReceipts(t, repository, "alpha"); len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationFailed {
		t.Fatalf("the finished session reads %+v", receipts)
	}
}
