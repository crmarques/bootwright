package custody

import (
	"context"
	"crypto/subtle"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type Service struct {
	access    StoreAccess
	compiler  Compiler
	material  Materializer
	confirmer confirm.Confirmer
	holds     HoldReader
}

func New(access StoreAccess, compiler Compiler, material Materializer, confirmer confirm.Confirmer) *Service {
	return &Service{access: access, compiler: compiler, material: material, confirmer: confirm.Required(confirmer)}
}

func (s Service) Set(ctx context.Context, request SetRequest) (*MutationResult, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	if err = requireActive(selected); err != nil {
		return nil, err
	}
	d, err := findDeclaration(selected.Name, declarations, request.Name)
	if err != nil {
		return nil, err
	}
	if d.Source != "contextStore" {
		return nil, secrets.Refusal("source", "Secret "+d.Name+" is generated; secret set stores only a contextStore Secret", selected.Name, d.Name, secrets.Remedy(selected.Name, d, false))
	}
	input := request.Input
	input.ContextName = selected.Name
	if err = secrets.CheckInput(selected.Name, d, input); err != nil {
		return nil, err
	}
	result := &MutationResult{Context: selected, Name: request.Name, Parts: d.Parts()}
	held := s.readHolds(ctx, selected)
	switch {
	case input.UsesStdin():
		err = s.setFromStdin(ctx, selected, d, input, request.SkipConfirmation, held, result)
	case !request.SkipConfirmation:
		err = s.setConfirmed(ctx, selected, d, input, held, result)
	default:
		err = s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
			snapshot, err := session.Inspect(ctx)
			if err != nil {
				return err
			}
			if err := held.refuseWrite(snapshot, selected.Name, d.Name, false); err != nil {
				return err
			}
			material, err := s.material.Acquire(ctx, d, input)
			if err != nil {
				return acquisitionRefusal(err, selected.Name, d)
			}
			defer material.Clear()
			return storeHeld(ctx, session, snapshot, held, selected.Name, d, material, result)
		})
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// setConfirmed confirms a file-input replacement with no store lock and no
// context lease held, then proves under the lease that the version it asked
// about is still the current one before it reads the files and writes.
func (s Service) setConfirmed(ctx context.Context, selected secretstore.Context, d secrets.Declaration, input secrets.Input, held holdIndex, result *MutationResult) error {
	var seen secretstore.Version
	existed := false
	err := s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return secrets.Refusal("store.uninitialized", "the secret store of context "+selected.Name+" is not initialized", selected.Name, d.Name, secrets.Command(selected.Name, "encryption init"))
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		seen, existed = currentVersion(snapshot, d.Name)
		return held.refuseWrite(snapshot, selected.Name, d.Name, false)
	})
	if err != nil {
		return err
	}
	if existed {
		if err := s.confirm(ctx, confirm.ReplaceSecret, selected.Name, d.Name); err != nil {
			return err
		}
	}
	return s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		previous, exists := currentVersion(snapshot, d.Name)
		if exists != existed || (exists && previous.ID != seen.ID) {
			return changedMeanwhile(selected.Name, d.Name, "written")
		}
		if err := held.refuseWrite(snapshot, selected.Name, d.Name, false); err != nil {
			return err
		}
		material, err := s.material.Acquire(ctx, d, input)
		if err != nil {
			return acquisitionRefusal(err, selected.Name, d)
		}
		defer material.Clear()
		return storeHeld(ctx, session, snapshot, held, selected.Name, d, material, result)
	})
}

// changedMeanwhile refuses a confirmed change whose Secret another command
// changed between the read that the prompt was about and the lease.
func changedMeanwhile(contextName, name, outcome string) error {
	return secrets.Refusal("store.conflict", "Secret "+name+" changed in context "+contextName+" after this command read it; nothing was "+outcome, contextName, name,
		"review it with "+secrets.Command(contextName, "check")+", then repeat the command")
}

// setFromStdin reads standard input with no store lock held, so a value still
// being typed or piped blocks no other command. It decides under a shared read
// whether a replacement needs --yes, and proves that again under the exclusive
// lock before it writes.
func (s Service) setFromStdin(ctx context.Context, selected secretstore.Context, d secrets.Declaration, input secrets.Input, yes bool, held holdIndex, result *MutationResult) error {
	existed := false
	err := s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return secrets.Refusal("store.uninitialized", "the secret store of context "+selected.Name+" is not initialized", selected.Name, d.Name, secrets.Command(selected.Name, "encryption init"))
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		_, existed = currentVersion(snapshot, d.Name)
		if err := held.refuseWrite(snapshot, selected.Name, d.Name, false); err != nil {
			return err
		}
		if existed && !yes {
			return secrets.Refusal("input", "stdin replacement requires --yes before reading material", selected.Name, d.Name, "repeat the command with --yes after reviewing that Secret "+d.Name+" is replaced")
		}
		return nil
	})
	if err != nil {
		return err
	}
	material, err := s.material.Acquire(ctx, d, input)
	if err != nil {
		return acquisitionRefusal(err, selected.Name, d)
	}
	defer material.Clear()
	return s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		if err := held.refuseWrite(snapshot, selected.Name, d.Name, false); err != nil {
			return err
		}
		if _, exists := currentVersion(snapshot, d.Name); exists && !existed && !yes {
			return secrets.Refusal("store.conflict", "Secret "+d.Name+" was stored by another command while its value was read; nothing was written", selected.Name, d.Name,
				"review it with "+secrets.Command(selected.Name, "check")+", then repeat the command with --yes to replace it")
		}
		return storeHeld(ctx, session, snapshot, held, selected.Name, d, material, result)
	})
}

// storeHeld writes acquired material over the holds. A leafless holder admits
// only material equal to the version every presenting binding pins, which
// becomes current again with no new version, leaving no holder to update.
func storeHeld(ctx context.Context, session secretstore.StoreSession, snapshot secretstore.Snapshot, held holdIndex, contextName string, d secrets.Declaration, material secrets.Material, result *MutationResult) error {
	previous, exists := currentVersion(snapshot, d.Name)
	write, isHeld := held.holding(snapshot, d.Name)
	if !isHeld || len(write.leafless) == 0 {
		return store(ctx, session, d, previous, exists, material, pinnedVersions(snapshot, d, nil), result)
	}
	if candidates := pinnedVersions(snapshot, d, write.pinned); len(write.pinned) == 1 && len(candidates) == 1 {
		if exists && candidates[0] == previous.ID {
			if equal, err := equalCurrent(ctx, session, d, previous, material); err != nil || equal {
				result.Unchanged = min(1, boolCount(equal))
				return err
			}
		} else if done, err := reselect(ctx, session, d, candidates, material, result); err != nil || done {
			return err
		}
	}
	return held.leaflessRefusal(contextName, d.Name, write)
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

// pinnedVersions lists the retained versions of a Secret some binding pins,
// other than its current one and under its current declaration, among within
// when within is given.
func pinnedVersions(snapshot secretstore.Snapshot, d secrets.Declaration, within []string) []string {
	current, _ := currentVersion(snapshot, d.Name)
	var pinned []string
	for _, version := range snapshot.Versions {
		if version.Declaration.Name != d.Name || version.Declaration.Source == "produced" || version.Declaration.Fingerprint != d.Fingerprint ||
			within != nil && !slices.Contains(within, version.ID) {
			continue
		}
		if slices.ContainsFunc(snapshot.Bindings, func(binding secretstore.Binding) bool { return slices.Contains(binding.Versions, version.ID) }) {
			pinned = append(pinned, version.ID)
		}
	}
	if within != nil && slices.Contains(within, current.ID) && !slices.Contains(pinned, current.ID) && current.Declaration.Fingerprint == d.Fingerprint {
		pinned = append(pinned, current.ID)
	}
	return slices.DeleteFunc(pinned, func(id string) bool { return within == nil && id == current.ID })
}

func equalCurrent(ctx context.Context, session secretstore.StoreSession, d secrets.Declaration, previous secretstore.Version, material secrets.Material) (bool, error) {
	if previous.Declaration.Fingerprint != d.Fingerprint {
		return false, nil
	}
	old, err := session.Read(ctx, previous.ID)
	if err != nil {
		return false, err
	}
	defer old.Clear()
	return equalMaterial(old, material), nil
}

// reselect makes current again a pinned version whose material equals the
// candidate, comparing inside the session, with no new version.
func reselect(ctx context.Context, session secretstore.StoreSession, d secrets.Declaration, candidates []string, material secrets.Material, result *MutationResult) (bool, error) {
	reselector, ok := session.(secretstore.Reselector)
	if !ok || len(candidates) == 0 {
		return false, nil
	}
	done, err := reselector.Reselect(ctx, d.Name, candidates, material)
	if done && err == nil {
		result.Changed = 1
	}
	return done, err
}

// store writes acquired material as the Secret's new current version, unless
// its current version holds equal material for this declaration, or a version
// a binding pins does, which becomes current again.
func store(ctx context.Context, session secretstore.StoreSession, d secrets.Declaration, previous secretstore.Version, exists bool, material secrets.Material, pinned []string, result *MutationResult) error {
	if exists {
		equal, err := equalCurrent(ctx, session, d, previous, material)
		if err != nil || equal {
			result.Unchanged = boolCount(equal)
			return err
		}
	}
	if done, err := reselect(ctx, session, d, pinned, material, result); err != nil || done {
		return err
	}
	_, err := session.PutBatch(ctx, []secretstore.Put{{Declaration: d, Material: material}})
	if err == nil {
		result.Changed = 1
	}
	return err
}

// acquisitionRefusal names the Secret whose input acquisition refused, with
// the set command as the fallback remedy. A usage refusal already names it.
func acquisitionRefusal(err error, contextName string, d secrets.Declaration) error {
	if diagnostics.IsUsage(err) || len(diagnostics.Of(err)) == 0 {
		return err
	}
	return secrets.Attribute(err, contextName, d.Name, secrets.Remedy(contextName, d, false))
}

func (s Service) Generate(ctx context.Context, request GenerateRequest) (*MutationResult, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	if err = requireActive(selected); err != nil {
		return nil, err
	}
	allDeclarations := declarations
	if request.Name != "" {
		d, err := findDeclaration(selected.Name, declarations, request.Name)
		if err != nil {
			return nil, err
		}
		if d.Source != "generated" {
			return nil, secrets.Refusal("source", "Secret "+d.Name+" is a contextStore Secret; secret generate mints only generated Secrets", selected.Name, d.Name, secrets.Remedy(selected.Name, d, false))
		}
		declarations = []secrets.Declaration{d}
	}
	declarations, err = generationOrder(selected.Name, declarations, allDeclarations)
	if err != nil {
		return nil, err
	}
	result := &MutationResult{Context: selected, Name: request.Name}
	held := s.readHolds(ctx, selected)
	var confirmed map[string]string
	if request.Renew && !request.SkipConfirmation {
		if confirmed, err = s.confirmRenewal(ctx, selected, declarations, request, held); err != nil {
			return nil, err
		}
	}
	err = s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		replaced, err := replacements(snapshot, selected.Name, declarations, request, held)
		if err != nil {
			return err
		}
		if confirmed != nil && !maps.Equal(confirmed, replaced) {
			maps.Copy(confirmed, replaced)
			return changedMeanwhile(selected.Name, renewalSubject(confirmed), "renewed")
		}
		var writes []secretstore.Put
		materialBytes := 0
		defer func() {
			for _, write := range writes {
				write.Material.Clear()
			}
		}()
		for _, d := range declarations {
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.Source != "generated" {
				continue
			}
			previous, exists := currentVersion(snapshot, d.Name)
			if exists && previous.Declaration.Fingerprint == d.Fingerprint && !renews(request, d) {
				result.UnchangedNames = append(result.UnchangedNames, d.Name)
				continue
			}
			if held.refuseWrite(snapshot, selected.Name, d.Name, true) != nil {
				result.UnchangedNames = append(result.UnchangedNames, d.Name)
				continue
			}
			if len(writes) >= secrets.MaxVersions {
				return secretstore.Failure("store.limit", "generated selection exceeds the logical version limit")
			}
			material, err := s.generateOne(ctx, session, snapshot, allDeclarations, writes, d)
			if err != nil {
				return err
			}
			if material.Size() > secrets.MaxMaterialBytes-materialBytes {
				material.Clear()
				return secretstore.Failure("store.limit", "generated selection exceeds the material byte limit")
			}
			materialBytes += material.Size()
			writes = append(writes, secretstore.Put{Declaration: d, Material: material})
		}
		if len(writes) == 0 {
			return nil
		}
		if _, err = session.PutBatch(ctx, writes); err != nil {
			return err
		}
		for _, write := range writes {
			result.ChangedNames = append(result.ChangedNames, write.Declaration.Name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(result.ChangedNames)
	slices.Sort(result.UnchangedNames)
	result.Changed, result.Unchanged = len(result.ChangedNames), len(result.UnchangedNames)
	return result, nil
}

func (s Service) Check(ctx context.Context, request CheckRequest) (*CheckResult, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	result := &CheckResult{Context: selected, Secrets: []CheckRow{}}
	var found []diagnostics.Diagnostic
	err = s.access.View(ctx, selected, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		var snapshot secretstore.Snapshot
		if session != nil {
			var err error
			snapshot, err = session.Inspect(ctx)
			if err != nil {
				return err
			}
			if err := session.Verify(ctx); err != nil {
				return err
			}
		}
		for _, d := range declarations {
			if err := ctx.Err(); err != nil {
				return err
			}
			row, version, refused := presence(selected.Name, snapshot, d)
			var material secrets.Material
			if row.Status == "available" {
				var err error
				material, err = session.Read(ctx, version.ID)
				if err != nil {
					return err
				}
				if err = s.material.Validate(ctx, d, material); err != nil {
					row.Status = "invalid"
					refused = secrets.Attribute(err, selected.Name, d.Name, secrets.Remedy(selected.Name, d, true))
				}
			}
			material.Clear()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			found = append(found, diagnostics.Of(refused)...)
			result.Secrets = append(result.Secrets, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		diagnostics.Sort(found)
		return result, &diagnostics.Failure{Diagnostics: found}
	}
	return result, nil
}

func (s Service) Readiness(ctx context.Context, request ReadinessRequest) ([]ReadinessRow, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	rows := []ReadinessRow{}
	err = s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		var snapshot secretstore.Snapshot
		if session != nil {
			var err error
			if snapshot, err = session.Inspect(ctx); err != nil {
				return err
			}
		}
		for _, d := range declarations {
			if row, _, _ := presence(selected.Name, snapshot, d); row.Status != "available" {
				rows = append(rows, ReadinessRow{Name: d.Name, Status: row.Status, Remedy: secrets.Remedy(selected.Name, d, false)})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (s Service) List(ctx context.Context, request ListRequest) (*ListResult, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	result := &ListResult{Context: selected, Secrets: []ListRow{}}
	err = s.access.View(ctx, selected, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		bound := map[string]bool{}
		for _, b := range snapshot.Bindings {
			for _, id := range b.Versions {
				bound[id] = true
			}
		}
		rows := map[string]ListRow{}
		for _, v := range snapshot.Versions {
			d := v.Declaration
			// Produced material belongs to the lifecycle block that captured
			// it, never to a Secret declaration, so no secret command lists it.
			if d.Source == "produced" {
				continue
			}
			current, exists := currentVersion(snapshot, d.Name)
			if !bound[v.ID] && (!exists || current.ID != v.ID) {
				continue
			}
			row, present := rows[d.Name]
			if !present {
				row = ListRow{Name: d.Name, Type: d.Type, Source: d.Source, Parts: slices.Clone(v.Parts), State: "orphaned"}
			}
			if bound[v.ID] {
				row.BoundVersions++
			}
			if exists && current.ID == v.ID {
				id := v.ID
				row.CurrentVersion, row.CurrentSequence = &id, v.Sequence
				row.Type, row.Source, row.Parts = d.Type, d.Source, slices.Clone(v.Parts)
				if declared, found := lookupDeclaration(declarations, d.Name); found {
					row.State = "current"
					if declared.Fingerprint != d.Fingerprint {
						row.State = "stale"
					}
				}
			}
			rows[d.Name] = row
		}
		for _, row := range rows {
			result.Secrets = append(result.Secrets, row)
		}
		slices.SortFunc(result.Secrets, func(a, b ListRow) int {
			if a.Name < b.Name {
				return -1
			}
			if a.Name > b.Name {
				return 1
			}
			return 0
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if request.Names != nil {
		if err := selectListed(result, request.Names); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func selectListed(result *ListResult, names []string) error {
	present := make([]string, 0, len(result.Secrets))
	for _, row := range result.Secrets {
		present = append(present, row.Name)
	}
	if err := diagnostics.UnknownNames("Secret", result.Context.Name, names, present); err != nil {
		return err
	}
	result.Secrets = slices.DeleteFunc(result.Secrets, func(row ListRow) bool { return !slices.Contains(names, row.Name) })
	return nil
}

func (s Service) Show(ctx context.Context, request ShowRequest) (*RevealResult, error) {
	selected, declarations, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	d, err := findDeclaration(selected.Name, declarations, request.Name)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(d.Parts(), request.Part) {
		return nil, wrongPart(selected.Name, d, request.Part)
	}
	var material secrets.Material
	err = s.access.View(ctx, selected, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return secrets.Refusal("store.uninitialized", "secret store is not initialized", selected.Name, d.Name, secrets.Command(selected.Name, "encryption init"))
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		v, exists := currentVersion(snapshot, d.Name)
		if !exists {
			return missingMaterial(selected.Name, d)
		}
		if v.Declaration.Fingerprint != d.Fingerprint {
			return staleMaterial(selected.Name, d)
		}
		material, err = session.Read(ctx, v.ID)
		return err
	})
	if err != nil {
		material.Clear()
		return nil, err
	}
	if err = s.material.Validate(ctx, d, material); err != nil {
		material.Clear()
		return nil, secrets.Attribute(err, selected.Name, d.Name, secrets.Remedy(selected.Name, d, true))
	}
	return &RevealResult{Material: material, Part: request.Part}, nil
}

func (s Service) Delete(ctx context.Context, request DeleteRequest) (*MutationResult, error) {
	selected, _, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	if err = requireActive(selected); err != nil {
		return nil, err
	}
	if !validName(request.Name) {
		return nil, secrets.Refusal("declaration", "secret name is invalid", selected.Name, request.Name, secrets.Command(selected.Name, "list"))
	}
	result := &MutationResult{Context: selected, Name: request.Name}
	held := s.readHolds(ctx, selected)
	if !request.SkipConfirmation {
		err = s.deleteConfirmed(ctx, selected, request.Name, held, result)
	} else {
		err = s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
			snapshot, err := session.Inspect(ctx)
			if err != nil {
				return err
			}
			if _, exists := currentVersion(snapshot, request.Name); !exists {
				result.Unchanged = 1
				return nil
			}
			if err := refuseHeld(held, snapshot, selected.Name, request.Name); err != nil {
				return err
			}
			return deleteCurrent(ctx, session, request.Name, result)
		})
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// deleteConfirmed confirms a delete with no store lock and no context lease
// held, then proves under the lease that the version it asked about is still
// the current one before it deletes. A name with no current version changes
// nothing and asks nothing.
func (s Service) deleteConfirmed(ctx context.Context, selected secretstore.Context, name string, held holdIndex, result *MutationResult) error {
	var seen secretstore.Version
	existed := false
	err := s.access.View(ctx, selected, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return secretstore.Uninitialized(selected.Name)
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		seen, existed = currentVersion(snapshot, name)
		return refuseHeld(held, snapshot, selected.Name, name)
	})
	if err != nil {
		return err
	}
	if !existed {
		result.Unchanged = 1
		return nil
	}
	if err := s.confirm(ctx, confirm.DeleteSecret, selected.Name, name); err != nil {
		return err
	}
	return s.access.Mutate(ctx, selected, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		current, exists := currentVersion(snapshot, name)
		if !exists || current.ID != seen.ID {
			return changedMeanwhile(selected.Name, name, "deleted")
		}
		if err := refuseHeld(held, snapshot, selected.Name, name); err != nil {
			return err
		}
		return deleteCurrent(ctx, session, name, result)
	})
}

func deleteCurrent(ctx context.Context, session secretstore.StoreSession, name string, result *MutationResult) error {
	changed, err := session.Delete(ctx, name)
	if changed {
		result.Changed = 1
	} else {
		result.Unchanged = 1
	}
	return err
}

// confirm returns the confirmer's own refusal unchanged, which names the
// Secret, the context and the command that repeats the change with --yes.
func (s Service) confirm(ctx context.Context, kind confirm.Kind, contextName, name string) error {
	err := confirm.Required(s.confirmer).Confirm(ctx, confirm.Question{Kind: kind, Context: contextName, Objects: []string{name}})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func requireActive(selected secretstore.Context) error {
	if selected.Mode != "ready" {
		return secretstore.Failure("store.conflict", "secret mutation requires a ready context")
	}
	return nil
}

func missingMaterial(contextName string, d secrets.Declaration) error {
	return secrets.Refusal("input", "Secret "+d.Name+" has no stored material", contextName, d.Name, secrets.Remedy(contextName, d, false))
}

func staleMaterial(contextName string, d secrets.Declaration) error {
	return secrets.Refusal("source", "Secret "+d.Name+"'s stored material is stale for its declaration", contextName, d.Name, secrets.Remedy(contextName, d, false))
}

func wrongPart(contextName string, d secrets.Declaration, part secrets.Part) error {
	parts := d.Parts()
	names := make([]string, len(parts))
	for i, value := range parts {
		names[i] = string(value)
	}
	remedy := secrets.Command(contextName, "check")
	if len(names) > 0 {
		remedy = secrets.Command(contextName, "show") + " --name " + d.Name + " --part " + names[0]
	}
	return secrets.Refusal("part", "Secret "+d.Name+" ("+d.Type+") has no "+string(part)+" part; its parts are "+strings.Join(names, ", "), contextName, d.Name, remedy)
}

func presence(contextName string, snapshot secretstore.Snapshot, d secrets.Declaration) (CheckRow, secretstore.Version, error) {
	row := CheckRow{Name: d.Name, Type: d.Type, Source: d.Source, Parts: d.Parts(), Status: "available"}
	version, exists := currentVersion(snapshot, d.Name)
	if !exists {
		row.Status = "missing"
		return row, version, missingMaterial(contextName, d)
	}
	id := version.ID
	row.Version, row.Sequence = &id, version.Sequence
	if version.Declaration.Fingerprint != d.Fingerprint {
		row.Status = "stale"
		return row, version, staleMaterial(contextName, d)
	}
	return row, version, nil
}

func currentVersion(snapshot secretstore.Snapshot, name string) (secretstore.Version, bool) {
	for _, current := range snapshot.Current {
		if current.Name == name {
			for _, version := range snapshot.Versions {
				if version.ID == current.Version {
					return version, true
				}
			}
		}
	}
	return secretstore.Version{}, false
}

func equalMaterial(a, b secrets.Material) bool {
	if !slices.Equal(a.Parts(), b.Parts()) {
		return false
	}
	equal := 1
	for _, p := range a.Parts() {
		x, _ := a.Part(p)
		y, _ := b.Part(p)
		equal &= subtle.ConstantTimeCompare(x, y)
		clear(x)
		clear(y)
	}
	return equal == 1
}
