package providers

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// CredentialPrompt receives only controller-constructed labels and part names.
type CredentialPrompt func(ctx context.Context, label, part string) ([]byte, error)

type authorization struct {
	mu     sync.Mutex
	prompt CredentialPrompt
	logins map[string]map[string][]byte
}

func clearLogin(parts map[string][]byte) {
	for _, data := range parts {
		clear(data)
	}
	clear(parts)
}

func (a *authorization) read(ctx context.Context, ref, label string, names []string) (map[string][]byte, error) {
	if a == nil || a.prompt == nil {
		return nil, diagnostics.ErrInteractionRequired
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if login, ok := a.logins[ref]; ok {
		if login == nil {
			return nil, diagnostics.ErrInteractionRequired
		}
		return login, nil
	}
	// A canceled or failed prompt must not be repeated by another consumer.
	a.logins[ref] = nil
	parts := map[string][]byte{}
	for _, name := range names {
		value, err := a.prompt(ctx, label, name)
		if err != nil || len(value) == 0 || ctx.Err() != nil {
			clear(value)
			clearLogin(parts)
			if errors.Is(err, diagnostics.ErrLoggedInput) {
				return nil, diagnostics.ErrLoggedInput
			}
			return nil, diagnostics.ErrInteractionRequired
		}
		parts[name] = value
	}
	a.logins[ref] = parts
	return parts, nil
}

func (d *playStep) authorize(ctx context.Context, input string) (map[string][]byte, string, error) {
	const denied = "The observer requested a credential outside its declared Machine login inputs."
	play := d.step.Ansible
	if play == nil || d.binding.TargetKind != api.Machine || !slices.Contains(play.Secrets, input) ||
		len(play.Hosts) != 1 || play.Hosts[0].Target == nil || !*play.Hosts[0].Target ||
		d.run.Package.SecretPolicy(input) != "prompt" || d.run.Binding.Inputs == nil {
		return nil, denied, diagnostics.ErrUnfitValue
	}
	ref := d.run.Binding.Inputs.Secrets[input]
	key := "Secret/" + ref
	spec, ok := d.index[key].Spec.(*api.SecretSpec)
	if ref == "" || !ok || spec.Generate != nil || d.steps[key].Action != "verify" {
		return nil, "Bind a dedicated operator Secret to the requested authorization input.", diagnostics.ErrUnfitValue
	}
	names := []string{"token"}
	if spec.Type == "usernamePassword" {
		names = []string{"username", "password"}
	} else if spec.Type != "token" {
		return nil, denied, diagnostics.ErrUnfitValue
	}
	pin, planned := d.op.SecretVersions[ref]
	ring, err := d.active.Keyring()
	if err != nil {
		return nil, "Cannot verify the controller secret store.", err
	}
	if pin != "" {
		v := ring.Pinned(d.op.SecretVersions, ref)
		if v.Expired(time.Now()) {
			return nil, key + " has expired.", diagnostics.ErrExpiredValue
		}
		if v.ID == "" || v.Type != spec.Type || len(v.Parts) != len(names) || slices.ContainsFunc(names, func(n string) bool { return len(v.Parts[n]) == 0 }) {
			return nil, "Verify the pinned version of " + key + ".", diagnostics.ErrUnfitValue
		}
		return v.Parts, "", nil
	}
	if !planned || !d.steps[key].OptionalSecret || len(ring[ref]) != 0 {
		return nil, "Verify the required version of " + key + ".", diagnostics.ErrMissingValue
	}
	label := d.run.Binding.Addon.Name + " — " + d.binding.ID() + " (" + input + ", " + key + ")"
	parts, err := d.authorization.read(ctx, ref, label, names)
	if errors.Is(err, diagnostics.ErrLoggedInput) {
		return nil, "Cannot safely prompt for " + key + " under the current sudo logging policy.", err
	}
	if err != nil {
		return nil, key + " is required. Run interactively in text mode or use bootwright secret set --name " + ref + ".", err
	}
	return parts, "", nil
}
