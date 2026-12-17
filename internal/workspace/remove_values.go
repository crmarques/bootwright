package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

var inUse = errors.New("destroy.in-use")

// Retain the credential generation used to resolve an interrupted write.
// A new grant plan must not supersede a partially retired pair.
func pinnedChange(s *engine.State, name string) bool {
	if s.OpenIntents().HasRotation() || s.Last != nil && !s.Last.Complete && s.Last.SecretVersions[name] != "" {
		return true
	}
	for _, r := range s.Records {
		if (r.StopRequired || r.Outcome == "retiring" || r.Outcome == "unknown") && r.Pins[name] != "" {
			return true
		}
	}
	return false
}

// Retain all versions while a consumer, continuation or restore depends
// on this name. Produced values are never addressed by this operation.
func (c Context) DeleteSecret(ctx context.Context, name string, approve func(string, int) error, dry bool) error {
	if !validName.MatchString(name) {
		return invalidValue
	}
	release, err := c.Maintenance()
	if err != nil {
		return err
	}
	defer release()
	if point, err := c.Recovery(); err != nil || point != nil {
		return errors.New("state.recovery-required")
	}
	state, err := c.Records()
	if err != nil {
		return err
	}
	if state.OpenIntents().HasReplacement() {
		return ErrReplacementPending
	}
	if c.checkJournal(state) != nil || pinnedChange(state, name) {
		return inUse
	}
	for _, r := range state.Records {
		if r.Object == "Secret/"+name || r.Pins[name] != "" {
			return inUse
		}
	}
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	current := ring.Current(name)
	if current.ID == "" {
		return diagnostics.ErrMissingValue
	}
	if err = approve(current.ID, len(ring[name])); err != nil || dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	delete(ring, name)
	return c.save(ring)
}

type CatalogRemoval struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Digest  string `json:"sha256"`
}

func (r CatalogRemoval) referenced(o api.Object) bool {
	ref := api.AddonRef{Name: r.Name, Version: r.Version}
	switch s := o.Spec.(type) {
	case *api.AddonBindingSpec:
		return r.Version != "" && s.Addon == ref
	case *api.AddonContentSpec:
		return r.Version != "" && s.Addon == ref
	case *api.MachineImageSpec:
		return r.Version == "" && (s.Artifact == r.Name || s.URL != "" && s.SHA256 != "" && ImageArtifact(s.SHA256) == r.Name)
	case *api.OpenShiftClusterSpec:
		return r.Version == "" && r.release(s.Release.Version)
	case *api.EnvironmentSpec:
		if r.Version != "" {
			return false
		}
		return slices.Contains(clientArtifactNames(consumerRenderer, func(artifact string, tool clientTool) string {
			if version := RendererOverride(s, artifact); version != "" {
				return version
			}
			return tool.defaultVersion
		}), r.Name)
	case *api.MachineProviderSpec:
		b, err := s.Backend()
		return r.Version == "" && err == nil && slices.Contains(clientArtifactNames(b.Name, func(_ string, tool clientTool) string { return tool.defaultVersion }), r.Name)
	}
	return false
}

func (r CatalogRemoval) release(v string) bool {
	return slices.Contains(clientArtifactNames(consumerOpenShift, func(string, clientTool) string { return v }), r.Name)
}

func (r CatalogRemoval) checkTree(ctx context.Context, c Context, blueprint bool, rev string) error {
	files, err := c.Files(ctx, rev)
	if err != nil {
		return inUse
	}
	if blueprint {
		inputs := map[string][]byte{}
		for _, file := range files {
			if strings.HasSuffix(file.Path(), ".yaml") || strings.HasSuffix(file.Path(), ".yml") {
				inputs[file.Path()] = file.Bytes()
			}
		}
		if len(inputs) == 0 {
			return nil
		}
		docs, err := api.DecodeBlueprint(inputs)
		if err != nil {
			return inUse
		}
		for _, o := range docs {
			if r.referenced(o) {
				return inUse
			}
		}
		return nil
	}
	for _, file := range files {
		if r.Version == "" || filepath.Base(file.Path()) != "metadata.yaml" || strings.Count(file.Path(), "/") != 1 {
			continue
		}
		objects, err := api.Decode(file.Bytes())
		if err != nil {
			return inUse
		}
		for _, o := range objects {
			if r.referenced(o) {
				return inUse
			}
		}
	}
	return nil
}

func (r CatalogRemoval) checkRecords(state *engine.State, pins map[string]bool) error {
	if op := state.Last; op != nil && !op.Complete {
		if op.Command != "apply" {
			return inUse
		}
		pins[op.Commit] = true
		for _, pin := range op.Tools {
			if r.Version == "" && pin.Artifact == r.Name {
				return inUse
			}
		}
		for _, s := range op.Plan.Steps {
			if r.Version != "" && s.PackageDigest == r.Digest {
				return inUse
			}
		}
		for _, build := range op.Rebuilds {
			if r.Version == "" && build.Artifacts[r.Name] != "" {
				return inUse
			}
		}
	}
	for _, record := range state.Records {
		pins[record.Commit] = true
		if r.Version == "" && strings.HasPrefix(record.Object, "MachineImage/") && ImageArtifact(record.ApprovedPin) == r.Name {
			return inUse
		}
		for _, receipt := range record.Receipts {
			if receipt.Kind == "OpenShiftRelease" && r.Version == "" && r.release(receipt.Name) {
				return inUse
			}
		}
	}
	return nil
}

func (r CatalogRemoval) checkContext(ctx context.Context, c Context) error {
	if point, err := c.Recovery(); err != nil || point != nil {
		return inUse
	}
	state, err := c.Records()
	if err != nil || c.checkJournal(state) != nil {
		return inUse
	}
	pins := map[string]bool{}
	if err = r.checkRecords(state, pins); err != nil {
		return err
	}
	copies, err := c.repositories()
	if err != nil {
		return inUse
	}
	for name, copy := range copies {
		if name != api.Blueprint && r.Version == "" {
			continue
		}
		refs, err := copy.branches(ctx)
		if err != nil {
			return inUse
		}
		head := refs.Refs[refs.Branch]
		if name == api.Blueprint {
			pins[head] = true
			continue
		}
		if err = r.checkTree(ctx, copy, false, head); err != nil {
			return err
		}
	}
	for pin := range pins {
		if err = r.checkTree(ctx, c, true, pin); err != nil {
			return err
		}
	}
	return nil
}

// The controller holds its exclusive host lock across this scan and
// rename, so no new context or declaration can race the reference check.
func (s Store) DeleteCatalog(ctx context.Context, name, version string, approve func(CatalogRemoval) error, dry bool) error {
	row := CatalogRemoval{Name: name, Version: version}
	var dir string
	if version == "" {
		// Deletion is the remedy for an entry without provenance (TRUST-48).
		a, err := s.entry(name, true)
		if err != nil && !errors.Is(err, errUnrecorded) {
			return err
		}
		dir = filepath.Join(s.artifactDir(), a.Name)
		row.Digest = a.Digest
	} else {
		all, err := s.Packages()
		if err != nil {
			return err
		}
		for _, pkg := range all {
			if pkg.Ref.Name == name && pkg.Ref.Version == version {
				dir = filepath.Join(s.addonDir(), packageKey(pkg))
				row.Digest = pkg.Digest
				break
			}
		}
		if dir == "" {
			return errors.New("packages.not-in-catalog")
		}
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return inUse
	}
	entries, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		c, err := s.Open(entry.Name)
		if err != nil || entry.ID == "" || entry.ID != c.ID {
			return inUse
		}
		if err = row.checkContext(ctx, c); err != nil {
			return err
		}
	}
	if err = approve(row); err != nil || dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(dir)
	temp, err := os.MkdirTemp(parent, ".new-removal-")
	if err != nil {
		return err
	}
	if err = os.Rename(dir, filepath.Join(temp, "entry")); err != nil {
		return err
	}
	if err = syncDir(parent); err != nil {
		return err
	}
	if err = os.RemoveAll(temp); err != nil {
		return err
	}
	return syncDir(parent)
}
