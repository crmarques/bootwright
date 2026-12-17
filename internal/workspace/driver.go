package workspace

import (
	"context"
	"errors"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// SecretDriver operates on one declaration. Explicit renewals use Generate
// so all certificates dependent on a rotating CA change atomically.
type SecretDriver struct {
	Context Context
	Spec    *api.SecretSpec
	Pins    map[string]string
}

func (d SecretDriver) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	k, err := d.Context.Keyring()
	if err != nil {
		return engine.Observation{}, err
	}
	name := strings.TrimPrefix(s.Object, "Secret/")
	v := k.Pinned(d.Pins, name)
	if v.ID == "" {
		if pin, planned := d.Pins[name]; s.OptionalSecret && planned && pin == "" && d.Spec.Generate == nil && r.Identity == "" && len(k[name]) == 0 {
			return engine.Observation{State: "omitted", Note: "No stored value. The add-on controls whether authorization is needed."}, ctx.Err()
		}
		if r.Identity != "" || d.Spec.Generate == nil || k.Current(name).ID != "" || d.Pins[name] == "" {
			return engine.Observation{}, diagnostics.ErrMissingValue
		}
		return engine.Observation{State: "absent", Stopped: true}, ctx.Err()
	}
	now := time.Now()
	if v.Expired(now) {
		return engine.Observation{}, diagnostics.ErrExpiredValue
	}
	if v.Type != d.Spec.Type {
		return engine.Observation{}, invalidValue
	}
	o := engine.Observation{State: "present", Identity: v.ID, Verified: true}
	if v.ExpiresSoon(now) {
		o.Note = "secrets.expires-soon"
	}
	if v.Type == "caBundle" && r.Identity != "" {
		phase, old, next := AuthorityPin(v.ID)
		last, prev, target := AuthorityPin(r.Identity)
		if phase == "overlap" && old == r.Identity || phase == "switch" && last == "overlap" && old == prev && next == target || last == "switch" && v.ID == target {
			o.Supersedes = r.Identity
		}
	}
	for _, prior := range k[name] {
		if prior.ID == v.ID {
			break
		}
		if prior.ID == r.Identity && prior.Type == v.Type {
			o.Supersedes = prior.ID
		}
	}
	return o, ctx.Err()
}

func (d SecretDriver) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	keyringWrites.Lock()
	defer keyringWrites.Unlock()
	unlock, err := d.Context.lock("keyring", false)
	if err != nil {
		return err
	}
	defer unlock()
	k, err := d.Context.Keyring()
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(s.Object, "Secret/")
	if k.Current(name).ID != "" {
		return errors.New("credential already present")
	}
	pinned := Keyring{}
	for ref := range d.Pins {
		if value := k.Pinned(d.Pins, ref); value.ID != "" {
			pinned[ref] = []Version{value}
		}
	}
	parts, err := pinned.generate(d.Spec)
	if err != nil {
		return err
	}
	v, err := validatedVersion(d.Spec, parts, "")
	if err != nil {
		return err
	}
	v.ID = d.Pins[name]
	if v.ID == "" {
		return invalidValue
	}
	k[name] = append(k[name], v)
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.Context.save(k)
}

func (d SecretDriver) ExclusiveResource() string {
	if d.Spec != nil && d.Spec.Generate == nil {
		return ""
	}
	return "keyring"
}

// PinCredentials reserves random version IDs for generation before any
// consumer can run. A continuation reads the original set, even when a
// newer version was added during the interruption.
func (c Context) PinCredentials(op *engine.Operation, continuing bool) error {
	if !continuing {
		op.SecretVersions = map[string]string{}
	}
	var ring Keyring
	var state *engine.State
	for _, s := range op.Plan.Steps {
		name, ok := strings.CutPrefix(s.Object, "Secret/")
		if !ok {
			kind, _, _ := strings.Cut(s.Object, "/")
			contract, _ := plan.Contract(api.Kind(kind))
			produced := contract.PinnedParts()
			if len(produced) > 0 && !continuing {
				if ring == nil {
					var err error
					ring, err = c.Keyring()
					if err != nil {
						return err
					}
				}
				for _, part := range produced {
					key := s.Object + "/" + part
					id := ring.Current(key).ID
					if id != "" && state == nil {
						var err error
						state, err = c.Records()
						if err != nil {
							return err
						}
					}
					if id == "" || retiredOutput(state, s.Object, key, id) {
						id = randomID()
					}
					op.SecretVersions[key] = id
				}
			}
			continue
		}
		if continuing {
			if pin, ok := op.SecretVersions[name]; !ok || pin == "" && !s.OptionalSecret {
				return diagnostics.ErrMissingValue
			}
			continue
		}
		if ring == nil {
			var err error
			ring, err = c.Keyring()
			if err != nil {
				return err
			}
		}
		id := ring.Current(name).ID
		if id == "" && (s.Action == "generate" || s.Action == "enroll") {
			id = randomID()
		}
		op.SecretVersions[name] = id
	}
	return nil
}

func (k Keyring) Pinned(pins map[string]string, name string) Version {
	if phase, old, next := AuthorityPin(pins[name]); phase != "" {
		var previous Version
		for _, v := range k[name] {
			if v.Type != "caBundle" {
				continue
			}
			if v.ID == old {
				previous = v
			}
			if v.ID == next {
				if previous.ID == "" || len(previous.Parts["ca.crt"]) == 0 || len(v.Parts["ca.crt"]) == 0 {
					return Version{}
				}
				ca := append([]byte(nil), previous.Parts["ca.crt"]...)
				ca = append(append(ca, '\n'), v.Parts["ca.crt"]...)
				expires := v.Expires
				if !previous.Expires.IsZero() && (expires.IsZero() || previous.Expires.Before(expires)) {
					expires = previous.Expires
				}
				return Version{ID: pins[name], Type: "caBundle", Expires: expires, Parts: map[string][]byte{"ca.crt": ca}}
			}
		}
		return Version{}
	}
	for _, v := range k[name] {
		if v.ID == pins[name] && v.ID != "" {
			return v
		}
	}
	return Version{}
}

func EncodeAuthorityPin(phase, old, next string) string {
	return phase + "/" + old + "/" + next
}

func AuthorityPin(id string) (phase, old, next string) {
	pieces := strings.Split(id, "/")
	if len(pieces) != 3 || pieces[0] != "overlap" && pieces[0] != "switch" || pieces[1] == "" || pieces[2] == "" || pieces[1] == pieces[2] {
		return "", "", ""
	}
	return pieces[0], pieces[1], pieces[2]
}
