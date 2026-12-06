//go:build linux && amd64

package localkeyring

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func TestAreaFailurePreservesWorkspaceLimit(t *testing.T) {
	original := secretstore.Failure("store.limit", "bounded secret storage is full")
	actual := areaFailure(context.Background(), "store.conflict", "secret publication failed", original)
	if actual != original || failureCode(actual) != "secret.store.limit" {
		t.Fatalf("area failure = %#v (%q), want original secret.store.limit", actual, failureCode(actual))
	}
}

// The Workspace reports a full or failing filesystem as bare secret.store with
// the kernel's cause and its remedy, which the keyring passes on unchanged
// rather than hiding it behind a conflict of its own.
func TestAreaFailurePassesTheWorkspaceStoreCause(t *testing.T) {
	original := diagnostics.NewFailureWithRemediation("secret.store", "state file could not be written: the filesystem holding the state root has no room: no space left on device (ENOSPC)", "",
		"free space, or raise the quota, on the filesystem that holds /var/lib/bootwright, then repeat the command")
	actual := areaFailure(context.Background(), "store.conflict", "secret publication failed", original)
	if actual != original || failureCode(actual) != "secret.store" {
		t.Fatalf("area failure = %#v (%q), want the original secret.store", actual, failureCode(actual))
	}
	other := diagnostics.NewFailure("secret.storage", "a code that only shares the prefix", "")
	if failureCode(areaFailure(context.Background(), "store.conflict", "secret publication failed", other)) != "secret.store.conflict" {
		t.Fatal("a failure that only shares the secret.store prefix passed as the Workspace's cause")
	}
}

// A publication that may have happened names the commands that inspect the
// store before a retry, bound to the store's context; one that provably did
// not happen needs none.
func TestPublicationFailurePreservesOnlyPrecommitTypedFailures(t *testing.T) {
	limit := secretstore.Failure("store.limit", "bounded secret storage is full")
	const inspect = "inspect with bootwright secret encryption status --context fixture and bootwright secret check --context fixture before retrying; bootwright secret encryption init --context fixture completes an interrupted cleanup"
	for _, test := range []struct {
		name      string
		outcome   secretstore.Outcome
		cause     error
		code      string
		message   string
		remedy    string
		certainty diagnostics.Certainty
	}{
		{"precommit limit", secretstore.NotCommitted, limit, "secret.store.limit", "bounded secret storage is full", "", diagnostics.CertaintyNone},
		{"precommit raw", secretstore.NotCommitted, errors.New("synthetic-error-canary"), "secret.store.conflict", "was not committed", "", diagnostics.CertaintyNone},
		{"uncertain limit", secretstore.Uncertain, limit, "secret.store.conflict", "uncertain durability", inspect, diagnostics.CertaintyUnproved},
		{"committed error", secretstore.Committed, limit, "secret.store.conflict", "committed but did not finish", inspect, diagnostics.CertaintyOwed},
		{"unknown outcome", secretstore.Outcome("invalid"), limit, "secret.store.conflict", "outcome is unknown", inspect, diagnostics.CertaintyUnproved},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := publicationFailure(context.Background(), "fixture", test.outcome, test.cause)
			diagnostics := diagnostics.Of(err)
			if failureCode(err) != test.code || len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, test.message) || strings.Contains(diagnostics[0].Message, "canary") || diagnostics[0].Remediation != test.remedy || diagnostics[0].Certainty != test.certainty {
				t.Fatalf("publication failure: %+v, want certainty %q and remedy %q", diagnostics, test.certainty, test.remedy)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := publicationFailure(ctx, "fixture", secretstore.NotCommitted, limit); !errors.Is(err, context.Canceled) {
		t.Fatalf("precommit cancellation: %v", err)
	}
	if err := publicationFailure(ctx, "fixture", secretstore.NotCommitted, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("precommit cancellation without a backend error: %v", err)
	}
	if err := publicationFailure(ctx, "fixture", secretstore.Uncertain, context.Canceled); errors.Is(err, context.Canceled) || failureCode(err) != "secret.store.conflict" {
		t.Fatalf("uncertain cancellation concealed the publication outcome: %v", err)
	}
}

func TestSecretCleanupRefusalsCarryOwedCertainty(t *testing.T) {
	ctx := context.Background()
	raw := errors.New("synthetic storage refusal")
	conflict := secretstore.Failure("store.conflict", "secret artifact changed during cleanup")
	const remedy = "complete it with bootwright secret encryption init --context fixture"
	for _, test := range []struct {
		name string
		err  error
	}{
		{"clean up prior metadata", cleanupIncomplete(ctx, "fixture", raw)},
		{"typed area conflict", cleanupIncomplete(ctx, "fixture", conflict)},
		{"cleanup after commit", cleanupFailure("fixture", raw)},
	} {
		t.Run(test.name, func(t *testing.T) {
			reported := diagnostics.Of(test.err)
			if len(reported) != 1 || reported[0].Code != "secret.store.conflict" ||
				reported[0].Certainty != diagnostics.CertaintyOwed || reported[0].Remediation != remedy {
				t.Fatalf("cleanup failure = %+v, want owed with remedy %q", reported, remedy)
			}
		})
	}
	if reported := diagnostics.Of(conflict); reported[0].Certainty != diagnostics.CertaintyNone {
		t.Fatalf("cleanup changed the original area failure: %+v", reported)
	}
}
