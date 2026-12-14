package providers

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

var trustPending = errors.New("apply.pending-object: verify the CA rollout for every consumer and repeat apply with all affected consumers")

type authorityReview struct {
	Context   string            `json:"context"`
	Bundle    string            `json:"bundle"`
	Phase     string            `json:"phase"`
	Previous  string            `json:"previous"`
	Next      string            `json:"next"`
	Consumers map[string]string `json:"consumers"`
	Copy      string            `json:"copy"`
	Checked   time.Time         `json:"checked"`
	Expires   time.Time         `json:"expires"`
}

func (p authorityReview) matches(now time.Time, owner, bundle string, change engine.TrustTransition) bool {
	return p.Context == owner && p.Bundle == bundle && p.Phase == change.Phase && p.Previous == change.Previous && p.Next == change.Next &&
		maps.Equal(p.Consumers, change.Consumers) && !now.Before(p.Checked) && now.Before(p.Expires) && p.Expires.Sub(p.Checked) <= 15*time.Minute
}
func trustReceipt(ctx context.Context, c workspace.Context, name string, change engine.TrustTransition) (string, error) {
	var proof authorityReview
	path := filepath.Join("/etc/bootwright/authorities", c.ID, name+".json")
	if protectedDocument(path, &proof) != nil || !proof.matches(time.Now(), c.ID, name, change) || change.Phase == "retire" && !c.VerifiedKeyring(ctx, proof.Copy) {
		return "", trustPending
	}
	// The reviewer can renew an expired window for the identical rollout.
	proof.Checked, proof.Expires = time.Time{}, time.Time{}
	return digest(proof), nil
}

// Trust pins live only in protected operation records. Every client reads
// the same two public certificates, including during a continuation.
// PlanScopedTrust requires coverage of every enrolled and declared
// consumer before allowing a scoped authority transition.
func PlanScopedTrust(ctx context.Context, c workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, available bool) error {
	if !available {
		return PlanTrust(ctx, c, op, state, false)
	}
	rt := newRuntime(c, b, op)
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	for name, id := range op.SecretVersions {
		key := "Secret/" + name
		r := state.Records[key]
		if r.Identity != "" && r.Identity != id && ring.Pinned(op.SecretVersions, name).Type == "caBundle" && !allConsumers(rt, state, key) {
			return trustPending
		}
	}
	if state.Last != nil && TrustPending(state.Last) {
		for name, change := range state.Last.Trust {
			if change.Phase != "retire" && !allConsumers(rt, state, "Secret/"+name) {
				return trustPending
			}
		}
	}
	return PlanTrust(ctx, c, op, state, true)
}

func PlanTrust(ctx context.Context, c workspace.Context, op *engine.Operation, state *engine.State, full bool) error {
	if state.Last != nil && TrustPending(state.Last) {
		if !full || !state.Last.Complete {
			return trustPending
		}
		for name, change := range state.Last.Trust {
			if change.Phase == "retire" {
				continue
			}
			if op.SecretVersions[name] != change.Next || state.Records["Secret/"+name].Identity != state.Last.SecretVersions[name] {
				return trustPending
			}
		}
	}
	if len(state.Records) == 0 {
		return nil
	}
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	hold := false
	for name, id := range op.SecretVersions {
		key := "Secret/" + name
		rec := state.Records[key]
		if rec.Identity == "" || rec.Identity == id || ring.Pinned(op.SecretVersions, name).Type != "caBundle" {
			continue
		}
		if !full || rec.Outcome != "done" || state.Rotation != nil {
			return trustPending
		}
		phase, old, next := workspace.AuthorityPin(rec.Identity)
		if phase == "" {
			old, next = rec.Identity, id
		}
		if next != id {
			return trustPending
		}
		change := engine.TrustTransition{Previous: old, Next: next, Consumers: map[string]string{}}
		dependencies := map[string]bool{key: true}
		for _, step := range op.Plan.Steps {
			for _, dep := range step.Needs {
				if dependencies[dep] {
					dependencies[step.ID] = true
					consumer := state.Records[step.ID]
					if consumer.Identity == "" || consumer.Outcome != "done" || consumer.Pins[name] != rec.Identity {
						return trustPending
					}
					change.Consumers[step.ID] = consumer.Identity
					break
				}
			}
		}
		for step, r := range state.Records {
			if r.Pins[name] != "" && step != key {
				for _, need := range r.Needs {
					if dependencies[need] && !dependencies[step] {
						return trustPending
					}
				}
			}
		}
		switch phase {
		case "":
			change.Phase = "overlap"
			hold = true
		case "overlap":
			change.Phase = "switch"
		case "switch":
			change.Phase = "retire"
		}
		if change.Phase != "overlap" {
			change.Approval, err = trustReceipt(ctx, c, name, change)
			if err != nil {
				return err
			}
		}
		if change.Phase != "retire" {
			op.SecretVersions[name] = change.Phase + "/" + old + "/" + next
		}
		if ring.Pinned(op.SecretVersions, name).ID == "" {
			return trustPending
		}
		if op.Trust == nil {
			op.Trust = map[string]engine.TrustTransition{}
		}
		op.Trust[name] = change
	}
	if hold {
		for name := range op.SecretVersions {
			rec := state.Records["Secret/"+name]
			if rec.Identity != "" && ring.Pinned(op.SecretVersions, name).Type == "tlsCertificate" {
				op.SecretVersions[name] = rec.Identity
			}
		}
	}
	return nil
}

// RecoverTrust selects the versions in use at a completed checkpoint.
// Recovery is read-only and must neither advance a rollout nor issue a grant.
func RecoverTrust(c workspace.Context, op *engine.Operation, state *engine.State) error {
	last := state.Last
	if last == nil || !TrustPending(last) {
		return nil
	}
	if !last.Complete || last.Commit != op.Commit || !maps.Equal(op.Commits, last.Commits) || len(op.SecretVersions) != len(last.SecretVersions) {
		return trustPending
	}
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	overlap := false
	for name, change := range last.Trust {
		if change.Phase == "retire" {
			continue
		}
		pin := last.SecretVersions[name]
		phase, previous, next := workspace.AuthorityPin(pin)
		if phase == "" || phase != change.Phase || previous != change.Previous || next != change.Next || op.SecretVersions[name] != next || state.Records["Secret/"+name].Identity != pin || ring.Pinned(last.SecretVersions, name).ID != pin {
			return trustPending
		}
		overlap = overlap || phase == "overlap"
	}
	for name, version := range op.SecretVersions {
		pin, ok := last.SecretVersions[name]
		if !ok {
			return trustPending
		}
		if version == pin {
			continue
		}
		if _, found := last.Trust[name]; found && last.Trust[name].Phase != "retire" {
			continue
		}
		v := ring.Pinned(last.SecretVersions, name)
		if !overlap || v.Type != "tlsCertificate" || ring.Current(name).Type != v.Type || v.ID != state.Records["Secret/"+name].Identity {
			return trustPending
		}
	}
	maps.Copy(op.SecretVersions, last.SecretVersions)
	op.Trust = maps.Clone(last.Trust)
	return nil
}

func VerifyTrust(ctx context.Context, c workspace.Context, op *engine.Operation, state *engine.State) error {
	if len(op.Trust) == 0 {
		return nil
	}
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	for name, change := range op.Trust {
		if ring.Current(name).ID != change.Next || ring.Pinned(op.SecretVersions, name).ID == "" {
			return trustPending
		}
		for id, identity := range change.Consumers {
			if identity == "" || state.Records[id].Identity != identity {
				return trustPending
			}
		}
		if change.Phase == "overlap" {
			continue
		}
		pin, err := trustReceipt(ctx, c, name, change)
		if err != nil || pin != change.Approval {
			return trustPending
		}
	}
	return nil
}

func TrustPending(op *engine.Operation) bool {
	for name := range op.Trust {
		if op.Trust[name].Phase != "retire" {
			return true
		}
	}
	return false
}
