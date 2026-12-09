package custody

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/availability"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func (s Service) WithHolds(reader HoldReader) *Service {
	s.holds = reader
	return &s
}

type holdIndex struct {
	bindings map[string]Hold
	listed   map[string]bool
	unnamed  bool
	atRest   bool
	finish   string
	exits    map[string]string
}

func (s Service) readHolds(ctx context.Context, selected secretstore.Context) holdIndex {
	index := holdIndex{bindings: map[string]Hold{}}
	if s.holds == nil {
		return index
	}
	index.listed = map[string]bool{}
	err := s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		snapshot, err := session.Inspect(ctx)
		for _, binding := range snapshot.Bindings {
			index.listed[binding.ID] = true
		}
		return err
	})
	if err != nil {
		index.unnamed = true
		return index
	}
	listed, err := s.holds.SecretHolds(ctx, selected.Name)
	switch {
	case errors.Is(err, availability.ErrNotImplemented):
		return index
	case err != nil:
		index.unnamed = true
		return index
	}
	index.unnamed, index.atRest, index.finish, index.exits = listed.Registering, listed.AtRest, listed.Finish, listed.Exits
	for _, hold := range listed.Bindings {
		known, seen := index.bindings[hold.Binding]
		if seen {
			hold.Secrets = append(slices.Clone(known.Secrets), hold.Secrets...)
			hold.Presenting = append(slices.Clone(known.Presenting), hold.Presenting...)
			hold.All = hold.All || known.All
			hold.Operation = known.Operation
			hold.Unleafed = mergedSteps(known.Unleafed, hold.Unleafed)
		}
		index.bindings[hold.Binding] = hold
	}
	return index
}

func mergedSteps(left, right map[string][]string) map[string][]string {
	merged := map[string][]string{}
	for _, side := range []map[string][]string{left, right} {
		for secret, steps := range side {
			merged[secret] = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(merged[secret]), steps...))))
		}
	}
	return merged
}

// heldWrite is how bindings hold a Secret: strict when a binding is unnamed or
// unclassified, so only a take-back frees it; leafless names the holder steps
// that cannot update it in place, and pinned the versions presented to holders.
type heldWrite struct {
	holder   string
	strict   bool
	leafless []string
	pinned   []string
}

func (h holdIndex) holder(snapshot secretstore.Snapshot, name string) (string, bool) {
	write, held := h.holding(snapshot, name)
	return write.holder, held
}

func (h holdIndex) holding(snapshot secretstore.Snapshot, name string) (heldWrite, bool) {
	current, exists := currentVersion(snapshot, name)
	if !exists || current.Declaration.Type == "caBundle" {
		return heldWrite{}, false
	}
	versions := map[string]bool{}
	for _, version := range snapshot.Versions {
		if version.Declaration.Name == name && version.Declaration.Source != "produced" {
			versions[version.ID] = true
		}
	}
	var write heldWrite
	held := false
	for _, binding := range snapshot.Bindings {
		at := slices.IndexFunc(binding.Versions, func(id string) bool { return versions[id] })
		if at < 0 {
			continue
		}
		hold, named := h.bindings[binding.ID]
		switch {
		case !named && (h.unnamed || h.listed != nil && !h.listed[binding.ID]):
			return heldWrite{holder: "the Secret binding " + binding.ID + ", which an apply still registering may name", strict: true}, true
		case hold.All:
			return heldWrite{holder: hold.Operation + " as effect material", strict: true}, true
		case slices.Contains(hold.Secrets, name):
			if !held {
				write.holder, held = hold.Operation+" as effect material", true
			}
			if steps := hold.Unleafed[name]; len(steps) != 0 {
				write.leafless = slices.Compact(slices.Sorted(slices.Values(append(write.leafless, steps...))))
			}
			if (slices.Contains(hold.Presenting, name) || len(hold.Unleafed[name]) != 0) && !slices.Contains(write.pinned, binding.Versions[at]) {
				write.pinned = append(write.pinned, binding.Versions[at])
			}
		}
	}
	return write, held
}

// refuseWrite admits a new version of a held Secret only when every holder
// updates it in place over a lineage at rest. leafless false defers a
// leafless holder to the check that reads the candidate, which a reselect of
// the version every live holder pins admits.
func (h holdIndex) refuseWrite(snapshot secretstore.Snapshot, contextName, name string, leafless bool) error {
	write, held := h.holding(snapshot, name)
	switch {
	case !held:
		return nil
	case write.strict || !h.atRest && h.finish == "":
		return heldMaterial(contextName, name, write.holder)
	case !h.atRest:
		return secrets.Refusal("held", "Secret "+name+" is held by "+write.holder+" in a lineage with an unfinished operation, which a new version may not overtake; nothing was written",
			contextName, name, "finish it with "+h.finish+", then repeat the command")
	case leafless && len(write.leafless) != 0:
		return h.leaflessRefusal(contextName, name, write)
	}
	return nil
}

func (h holdIndex) leaflessRefusal(contextName, name string, write heldWrite) error {
	remedy := "take back the steps with bootwright destroy --context " + contextName + ", which releases the binding, then repeat the command"
	if exit := h.exits[name]; exit != "" {
		remedy = "take back the steps with " + exit + ", then repeat the command"
	}
	return secrets.Refusal("held",
		"Secret "+name+" is held by "+write.holder+", and step "+strings.Join(write.leafless, ", ")+" cannot place a new version of it in place; nothing was written",
		contextName, name, remedy+", or store the version those steps hold again")
}

func heldMaterial(contextName, name, holder string) error {
	return secrets.Refusal("held",
		"Secret "+name+" is held by "+holder+", and no command reveals a version other than the current one; nothing was written",
		contextName, name,
		"take the context back with bootwright destroy --context "+contextName+", which releases the binding, then repeat the command")
}

func refuseHeld(held holdIndex, snapshot secretstore.Snapshot, contextName, name string) error {
	if holder, refused := held.holder(snapshot, name); refused {
		return heldMaterial(contextName, name, holder)
	}
	return nil
}

func renews(request GenerateRequest, d secrets.Declaration) bool {
	return request.Renew && (request.Name == "" || request.Name == d.Name)
}

func replacements(snapshot secretstore.Snapshot, contextName string, declarations []secrets.Declaration, request GenerateRequest, held holdIndex) (map[string]string, error) {
	replaced := map[string]string{}
	for _, d := range declarations {
		previous, exists := currentVersion(snapshot, d.Name)
		if d.Source != "generated" || !exists || (previous.Declaration.Fingerprint == d.Fingerprint && !renews(request, d)) {
			continue
		}
		if err := held.refuseWrite(snapshot, contextName, d.Name, true); err != nil {
			if request.Name == d.Name {
				return nil, err
			}
			continue
		}
		replaced[d.Name] = previous.ID
	}
	return replaced, nil
}

func (s Service) confirmRenewal(ctx context.Context, selected secretstore.Context, declarations []secrets.Declaration, request GenerateRequest, held holdIndex) (map[string]string, error) {
	replaced := map[string]string{}
	err := s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		replaced, err = replacements(snapshot, selected.Name, declarations, request, held)
		return err
	})
	if err != nil || len(replaced) == 0 {
		return replaced, err
	}
	command := secrets.Command(selected.Name, "generate")
	if request.Name != "" {
		command += " --name " + request.Name
	}
	if err := s.confirm(ctx, confirm.RenewSecret, selected.Name, renewalSubject(replaced)); err != nil {
		return nil, err
	}
	return replaced, nil
}

func renewalSubject(replaced map[string]string) string {
	return strings.Join(slices.Sorted(maps.Keys(replaced)), ", ")
}
