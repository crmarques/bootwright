package providers

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

// CredentialPrompt receives only controller-constructed labels and part names.
type CredentialPrompt func(ctx context.Context, label, part string) ([]byte, error)

type authorization struct {
	mu     sync.Mutex
	prompt CredentialPrompt
	logins map[string]map[string][]byte
	// sealed: the logins were collected before the first effect (SECRETS-73).
	sealed bool
	// refused: a vendor refused the login; no consumer sends it again.
	refused map[string]bool
}

var (
	askedDuringRun = diagnostics.ErrInteractionRequired.Detail("login requested after the run started")
	refusedEarlier = diagnostics.ErrLoginRefused.Detail("the vendor refused this login earlier in the run")
)

func clearLogin(parts map[string][]byte) {
	for _, data := range parts {
		clear(data)
	}
	clear(parts)
}

func (a *authorization) read(ctx context.Context, ref, label string, names []string) (map[string][]byte, error) {
	if a == nil {
		return nil, diagnostics.ErrInteractionRequired
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.refused[ref] {
		return nil, refusedEarlier
	}
	if login, ok := a.logins[ref]; ok {
		if login == nil {
			return nil, diagnostics.ErrInteractionRequired
		}
		return login, nil
	}
	if a.sealed {
		return nil, askedDuringRun
	}
	if a.prompt == nil {
		return nil, diagnostics.ErrInteractionRequired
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

func (a *authorization) answered(ref string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.logins[ref]
	return ok
}

// refuse forgets a refused login and keeps every consumer from sending it.
func (a *authorization) refuse(ref string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refused == nil {
		a.refused = map[string]bool{}
	}
	a.refused[ref] = true
	if login := a.logins[ref]; login != nil {
		clearLogin(login)
	}
	delete(a.logins, ref)
}

func (a *authorization) isRefused(ref string) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refused[ref]
}

func (a *authorization) seal() {
	a.mu.Lock()
	a.sealed = true
	a.mu.Unlock()
}

// operatorLogin is an authorization input that only an operator answer can
// supply: its bound Secret has no pinned value.
type operatorLogin struct {
	ref, label string
	names      []string
}

// resolve checks an authorization input. It returns the pinned value, or
// the login an operator must supply, or the refusal and its note.
func (d *playStep) resolve(input string) (map[string][]byte, *operatorLogin, string, error) {
	const denied = "The observer requested a credential outside its declared Machine login inputs."
	play := d.step.Ansible
	if play == nil || d.binding.TargetKind != api.Machine || !slices.Contains(play.Secrets, input) ||
		len(play.Hosts) != 1 || play.Hosts[0].Target == nil || !*play.Hosts[0].Target ||
		d.run.Package.SecretPolicy(input) != "prompt" || d.run.Binding.Inputs == nil {
		return nil, nil, denied, diagnostics.ErrUnfitValue
	}
	ref := d.run.Binding.Inputs.Secrets[input]
	key := "Secret/" + ref
	spec, ok := d.index[key].Spec.(*api.SecretSpec)
	if ref == "" || !ok || spec.Generate != nil || d.steps[key].Action != "verify" {
		return nil, nil, "Bind a dedicated operator Secret to the requested authorization input.", diagnostics.ErrUnfitValue
	}
	names := []string{"token"}
	if spec.Type == "usernamePassword" {
		names = []string{"username", "password"}
	} else if spec.Type != "token" {
		return nil, nil, denied, diagnostics.ErrUnfitValue
	}
	pin, planned := d.op.SecretVersions[ref]
	ring, err := d.active.Keyring()
	if err != nil {
		return nil, nil, "Cannot verify the controller secret store.", err
	}
	if pin != "" {
		v := ring.Pinned(d.op.SecretVersions, ref)
		if v.Expired(time.Now()) {
			return nil, nil, key + " has expired.", diagnostics.ErrExpiredValue
		}
		if v.ID == "" || v.Type != spec.Type || len(v.Parts) != len(names) || slices.ContainsFunc(names, func(n string) bool { return len(v.Parts[n]) == 0 }) {
			return nil, nil, "Verify the pinned version of " + key + ".", diagnostics.ErrUnfitValue
		}
		return v.Parts, nil, "", nil
	}
	if !planned || !d.steps[key].OptionalSecret || len(ring[ref]) != 0 {
		return nil, nil, "Verify the required version of " + key + ".", diagnostics.ErrMissingValue
	}
	label := d.run.Binding.Addon.Name + " — " + d.binding.ID() + " (" + input + ", " + key + ")"
	return nil, &operatorLogin{ref: ref, label: label, names: names}, "", nil
}

func (d *playStep) resume() string {
	return "bootwright operation resume --context " + d.active.Name + " --id " + d.op.ID
}

func (d *playStep) ref(input string) string {
	if d.run.Binding.Inputs == nil {
		return ""
	}
	return d.run.Binding.Inputs.Secrets[input]
}

func (d *playStep) refusedNote(input string) (string, error) {
	ref := d.ref(input)
	note := "The vendor refused the login of Secret/" + ref + ". Check the account and its permissions."
	next := d.resume()
	if d.op.SecretVersions[ref] != "" {
		next = "bootwright secret set --context " + d.active.Name + " --name " + ref
	}
	return note, engine.Remedy{Err: diagnostics.ErrLoginRefused, Next: next}
}

// lent returns the login a step received earlier, unless a vendor refused
// it since; then no consumer sends it again.
func (d *playStep) lent(input string) (map[string][]byte, bool, error) {
	login, ok := d.login[input]
	if !ok {
		return nil, false, nil
	}
	if d.authorization.isRefused(d.ref(input)) {
		delete(d.login, input)
		_, err := d.refusedNote(input)
		return nil, true, err
	}
	return login, true, nil
}

func (d *playStep) authorize(ctx context.Context, input string) (map[string][]byte, string, error) {
	parts, ask, note, err := d.resolve(input)
	if err == nil && d.authorization.isRefused(d.ref(input)) {
		return d.refusedLogin(input)
	}
	if err != nil || ask == nil {
		return parts, note, err
	}
	key := "Secret/" + ask.ref
	parts, err = d.authorization.read(ctx, ask.ref, ask.label, ask.names)
	switch {
	case errors.Is(err, diagnostics.ErrLoggedInput):
		return nil, "Cannot safely prompt for " + key + " under the current sudo logging policy.", err
	case errors.Is(err, refusedEarlier):
		return d.refusedLogin(input)
	case errors.Is(err, askedDuringRun):
		return nil, key + " was requested after the run started, and Bootwright asks for logins only before the first change. Resume the operation at a terminal or use bootwright secret set --name " + ask.ref + ".",
			engine.Remedy{Err: diagnostics.ErrInteractionRequired, Next: d.resume()}
	case err != nil:
		return nil, key + " is required. Run interactively in text mode or use bootwright secret set --name " + ask.ref + ".", err
	}
	return parts, "", nil
}

// refused reports a login that the vendor refused. Only an invocation
// answer is typed again on resume; a stored value is replaced with secret set.
func (d *playStep) refused(input string) (string, error) {
	d.authorization.refuse(d.ref(input))
	delete(d.login, input)
	return d.refusedNote(input)
}

func (d *playStep) refusedLogin(input string) (map[string][]byte, string, error) {
	note, err := d.refusedNote(input)
	return nil, note, err
}

// Login is one Secret that a step still to run may request (SECRETS-73).
type Login struct {
	Secret    string   `json:"secret"`
	Consumers []string `json:"consumers"`
}

// Seal closes the invocation to prompts after an acceptance that collects
// no login (SECRETS-73).
func (l *Logins) Seal() { l.session.seal() }

// Collect asks, after acceptance and before the first effect, for every
// operator login that a step still to run may request, once per Secret,
// and then closes the invocation to prompts (SECRETS-73).
func (l *Logins) Collect(ctx context.Context, decisions []engine.Decision, announce func([]Login)) error {
	session := l.session
	defer session.seal()
	asks := map[string]*operatorLogin{}
	consumers := map[string][]string{}
	for _, decision := range decisions {
		d := l.steps[decision.Step]
		if d == nil || decision.Decision == "unchanged" || d.step.Ansible == nil {
			continue
		}
		for _, input := range d.step.Ansible.Secrets {
			if d.run.Package.SecretPolicy(input) != "prompt" || d.login[input] != nil {
				continue
			}
			// An unfit binding refuses when the observer requests it.
			_, ask, _, err := d.resolve(input)
			if err != nil || ask == nil || session.answered(ask.ref) {
				continue
			}
			if asks[ask.ref] == nil {
				asks[ask.ref] = ask
			}
			consumers[ask.ref] = append(consumers[ask.ref], d.run.Binding.Addon.Name+" — "+d.binding.ID()+" ("+input+")")
		}
	}
	if len(asks) == 0 {
		return nil
	}
	refs := slices.Sorted(maps.Keys(asks))
	logins := make([]Login, 0, len(refs))
	named := make([]string, 0, len(refs))
	for _, ref := range refs {
		slices.Sort(consumers[ref])
		logins = append(logins, Login{Secret: "Secret/" + ref, Consumers: slices.Compact(consumers[ref])})
		named = append(named, "Secret/"+ref)
	}
	if session.prompt == nil {
		return diagnostics.ErrInteractionRequired.Detail("the run may request " + strings.Join(named, ", ") + ". Run apply at a terminal in text mode or store each with bootwright secret set")
	}
	if announce != nil {
		announce(logins)
	}
	for _, ref := range refs {
		_, err := session.read(ctx, ref, "Secret/"+ref, asks[ref].names)
		if errors.Is(err, diagnostics.ErrLoggedInput) {
			return diagnostics.ErrLoggedInput.Detail("cannot safely prompt for Secret/" + ref + " under the current sudo logging policy")
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return diagnostics.ErrInteractionRequired.Detail("Secret/" + ref + " was not entered. Nothing changed")
		}
	}
	return nil
}
