package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

var inUse = errors.New("destroy.in-use")

// heldError is a destroy.in-use refusal that says what holds the value.
type heldError string

func (e heldError) Error() string        { return "destroy.in-use: " + string(e) }
func (e heldError) Is(target error) bool { return target == inUse }

func held(format string, args ...any) error { return heldError(fmt.Sprintf(format, args...)) }

// pinned refuses a change to a value that unfinished work still pins.
func (c Context) pinned(name string) error {
	return held("Secret %s is pinned by an open rotation, an unfinished operation or a record that is stopping in context %s; finish that work, then run the same command again", name, c.Name)
}

// contextHolds names the context and its use, and the two ways to end it.
func contextHolds(what, context, use string) error {
	return held("%s is used by context %s (%s); remove that use, or delete the context with bootwright context delete --name %s (--abandon gives it up with what it owns; preview with --dry-run), then run the same command again", what, context, use, context)
}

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
	if c.checkJournal(state) != nil {
		return held("Secret %s cannot be checked: the operation journal of context %s does not match its records; run bootwright status --context %s", name, c.Name, c.Name)
	}
	if pinnedChange(state, name) {
		return c.pinned(name)
	}
	for _, object := range slices.Sorted(maps.Keys(state.Records)) {
		if r := state.Records[object]; r.Object == "Secret/"+name || r.Pins[name] != "" {
			return held("Secret %s is used by the installed record %s in context %s; destroy or forget that object, or change the input files and apply, then run the same command again", name, object, c.Name)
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

// what names the entry in a refusal.
func (r CatalogRemoval) what() string {
	if r.Version != "" {
		return "catalog add-on " + r.Name + " version " + r.Version
	}
	return "catalog artifact " + r.Name
}

// checkTree returns the use that the tree at rev makes of the entry, or
// the reason it cannot be read; where says which tree it is.
func (r CatalogRemoval) checkTree(ctx context.Context, c Context, blueprint bool, rev, where string) string {
	files, err := c.Files(ctx, rev)
	if err != nil {
		return where + " cannot be read"
	}
	if blueprint {
		inputs := map[string][]byte{}
		for _, file := range files {
			if strings.HasSuffix(file.Path(), ".yaml") || strings.HasSuffix(file.Path(), ".yml") {
				inputs[file.Path()] = file.Bytes()
			}
		}
		if len(inputs) == 0 {
			return ""
		}
		docs, err := api.DecodeBlueprint(inputs)
		if err != nil {
			return where + " cannot be decoded"
		}
		for _, o := range docs {
			if r.referenced(o) {
				return o.Identity() + " in " + where
			}
		}
		return ""
	}
	for _, file := range files {
		if r.Version == "" || filepath.Base(file.Path()) != "metadata.yaml" || strings.Count(file.Path(), "/") != 1 {
			continue
		}
		objects, err := api.Decode(file.Bytes())
		if err != nil {
			return file.Path() + " in " + where + " cannot be decoded"
		}
		for _, o := range objects {
			if r.referenced(o) {
				return o.Identity() + " in " + where
			}
		}
	}
	return ""
}

func (r CatalogRemoval) checkRecords(state *engine.State, pins map[string]bool) string {
	if op := state.Last; op != nil && !op.Complete {
		if op.Command != "apply" {
			return "an unfinished " + op.Command + " operation"
		}
		pins[op.Commit] = true
		for _, pin := range op.Tools {
			if r.Version == "" && pin.Artifact == r.Name {
				return "the unfinished apply pins it as a tool"
			}
		}
		for _, s := range op.Plan.Steps {
			if r.Version != "" && s.PackageDigest == r.Digest {
				return s.Object + " in the unfinished apply"
			}
		}
		for _, build := range op.Rebuilds {
			if r.Version == "" && build.Artifacts[r.Name] != "" {
				return "a rebuild of the unfinished apply"
			}
		}
	}
	for _, object := range slices.Sorted(maps.Keys(state.Records)) {
		record := state.Records[object]
		pins[record.Commit] = true
		if r.Version == "" && strings.HasPrefix(record.Object, "MachineImage/") && ImageArtifact(record.ApprovedPin) == r.Name {
			return "the installed record " + record.Object
		}
		for _, receipt := range record.Receipts {
			if receipt.Kind == "OpenShiftRelease" && r.Version == "" && r.release(receipt.Name) {
				return "the installed record " + object + " of release " + receipt.Name
			}
		}
	}
	return ""
}

// checkContext returns the first use that c makes of the entry, or why a
// use cannot be ruled out.
func (r CatalogRemoval) checkContext(ctx context.Context, c Context) string {
	if point, err := c.Recovery(); err != nil || point != nil {
		return "its recovery point is not yet verified"
	}
	state, err := c.Records()
	if err != nil {
		return "its records cannot be read"
	}
	if c.checkJournal(state) != nil {
		return "its operation journal does not match its records"
	}
	pins := map[string]bool{}
	if use := r.checkRecords(state, pins); use != "" {
		return use
	}
	copies, err := c.repositories()
	if err != nil {
		return "its repositories cannot be read"
	}
	head := ""
	for _, name := range slices.Sorted(maps.Keys(copies)) {
		if name != api.Blueprint && r.Version == "" {
			continue
		}
		refs, err := copies[name].branches(ctx)
		if err != nil {
			return "its " + name + " repository cannot be read"
		}
		if name == api.Blueprint {
			head = refs.Refs[refs.Branch]
			pins[head] = true
			continue
		}
		if use := r.checkTree(ctx, copies[name], false, refs.Refs[refs.Branch], "the "+name+" repository"); use != "" {
			return use
		}
	}
	for _, pin := range slices.Sorted(maps.Keys(pins)) {
		where := "the blueprint"
		if pin != head {
			where = "blueprint commit " + short(pin) + " that a record or operation was planned from"
		}
		if use := r.checkTree(ctx, c, true, pin, where); use != "" {
			return use
		}
	}
	return ""
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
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
		return held("%s has no readable directory in the catalog; run bootwright catalog verify", row.what())
	}
	entries, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		c, err := s.Open(entry.Name)
		if err != nil || entry.ID == "" || entry.ID != c.ID {
			return contextHolds(row.what(), entry.Name, "the context cannot be opened, so its use cannot be ruled out")
		}
		if use := row.checkContext(ctx, c); use != "" {
			return contextHolds(row.what(), entry.Name, use)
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
