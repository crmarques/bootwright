package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// ValidReviewDigest checks the syntax of a digest copied from a plan preview.
func ValidReviewDigest(value string) bool {
	if len(value) != sha256.Size*2 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// reviewDigest identifies the effects presented by one invocation and the
// context and recorded progress they depend on. Plan.Digest remains the
// identity of the frozen plan in the operation store.
func (s engine) reviewDigest(identity ContextIdentity, input, plan string, decided operationPlan) (string, error) {
	if decided.finalize || decided.noop || decided.unclaimed || plan == "" {
		return "", nil
	}
	record := decided.basis
	var update string
	if record.update != nil {
		update = record.update.tip
	}
	review := struct {
		Context                  ContextIdentity
		Build                    Executable
		Input, Plan, Update      string
		Operation                operationstore.Operation
		Blocks                   reconciliation.BlockStates
		Attempts                 map[string]int
		Scope                    []string
		Erase                    map[string]string
		Unregistered, PoweredOff map[string]bool
		Parallelism              int
		KeepGoing                bool
	}{
		Context: identity, Build: s.options.Executable, Input: input, Plan: plan, Operation: record.record, Update: update,
		Blocks: record.blocks, Attempts: record.attempts,
		Scope: invocationFlags(decided.floor(), decided.selection, nil), Parallelism: s.concurrency(), KeepGoing: s.command.keepGoing,
		Erase: s.command.relaxing.methods, Unregistered: s.command.relaxing.unregistered, PoweredOff: s.command.relaxing.poweredOff,
	}
	encoded, err := json.Marshal(review)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte("bootwright.plan-review-v1\x00"), encoded...))
	return hex.EncodeToString(sum[:]), nil
}

type reviewedInput struct {
	identity ContextIdentity
	digest   string
}

func (s engine) verifyReview(view View, decided operationPlan) (*reviewedInput, error) {
	if s.command.expectPlan == "" {
		return nil, nil
	}
	plan, err := decided.plan.Digest()
	if err != nil {
		return nil, err
	}
	read := reviewedInput{identity: view.Identity(), digest: inputDigest(view)}
	actual, err := s.reviewDigest(read.identity, read.digest, plan, decided)
	if err != nil {
		return nil, err
	}
	if actual != s.command.expectPlan {
		return nil, reviewMoved(decided.verb, read.identity.Name, "the reviewed plan no longer matches the context and the selected work")
	}
	return &read, nil
}

func (read *reviewedInput) check(verb reconciliation.Verb, next func(View) error) func(View) error {
	if read == nil {
		return next
	}
	return func(view View) error {
		if view.Identity() != read.identity || inputDigest(view) != read.digest {
			return reviewMoved(verb, read.identity.Name, "the context or selected input changed after this plan was reviewed")
		}
		if next != nil {
			return next(view)
		}
		return nil
	}
}

// reviewAdmission re-proves the durable basis in the read-only part of
// admission, before the workspace can reclaim abandoned scratch.
func (s engine) reviewAdmission(ctx context.Context, decided operationPlan, next func(View) error) func(View) error {
	if decided.review == nil {
		return next
	}
	return decided.review.check(decided.verb, func(view View) error {
		store := s.store(view)
		changed := func(current basis) error { return s.contextChanged(decided, decided.basis, current) }
		if _, _, _, err := s.verifyBasis(ctx, store, decided.basis, changed); err != nil {
			return err
		}
		if decided.basis.claimed != "" {
			if err := s.verifyProtectedClaim(ctx, view, store, decided); err != nil {
				return err
			}
		}
		if next != nil {
			return next(view)
		}
		return nil
	})
}

func reviewMoved(verb reconciliation.Verb, context, reason string) error {
	return enginePlanMoved.Fail(reason, "repeat the "+string(verb)+" of "+context+" with the same scope, using --dry-run in place of --expect-plan, then use the review digest it prints")
}
