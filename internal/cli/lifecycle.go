package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

func (c *command) load(ctx context.Context) (*blueprint.Admission, string, error) {
	var files []desiredstate.SourceFile
	input := c.dir
	if c.dir != "" {
		src, err := c.Reader.ReadDirectory(ctx, c.dir)
		if err != nil {
			return nil, "", err
		}
		files = src.Files
	} else {
		active, err := c.Store.Open(c.context)
		if err != nil {
			return nil, "", err
		}
		c.context = active.Name
		input, files, err = active.Read(ctx)
		c.inputCommit = input
		if err != nil {
			return nil, "", err
		}
	}
	var packages []addons.Package
	var err error
	if c.Controller != nil && c.dir != "" && c.context == "" {
		packages, err = addons.Catalog()
	} else if parallelCommand(c.path) {
		packages, err = c.Store.PackagesContext(ctx)
	} else {
		packages, err = c.Store.Packages()
	}
	// Directory validation is also a nonprivileged CI entry point. A
	// private controller catalog cannot grant access to extra packages.
	if c.dir != "" && errors.Is(err, os.ErrPermission) {
		packages, err = addons.Catalog()
	}
	if err != nil {
		return nil, input, err
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return nil, input, fmt.Errorf("input.invalid: %s: %w", input, err)
	}
	c.selectorNotes(b)
	return b, input, nil
}

func (c *command) selectorNotes(b *blueprint.Admission) {
	for _, field := range b.EmptySelections {
		c.notes = append(c.notes, diagnostic{Code: "objects.empty-selection", Class: "note", Message: field + " matched no objects"})
	}
}

func physicalRootPolicy(o api.Object) string {
	m, ok := o.Spec.(*api.MachineSpec)
	if !ok || m.OS.Provided != nil || m.Hardware == nil || m.Hardware.HostRef == "" || m.Hardware.RootDisk == nil {
		return ""
	}
	if m.Hardware.OverwritesRoot() {
		return "overwrite"
	}
	return "requireBlank"
}

func (c *command) validate(ctx context.Context) error {
	if c.portable && c.effective {
		return invalid("choose --portable or --effective")
	}
	b, input, err := c.load(ctx)
	if err != nil {
		return err
	}
	if _, err = plan.Build(b, nil, false); err != nil {
		return err
	}
	result := map[string]any{"input": input, "count": len(b.Objects)}
	policies := map[string]int{"requireBlank": 0, "overwrite": 0}
	for _, o := range b.Objects {
		if policy := physicalRootPolicy(o); policy != "" {
			policies[policy]++
		}
	}
	if policies["requireBlank"]+policies["overwrite"] > 0 {
		result["physicalOSDisks"] = policies
	}
	if rows := b.Selections(b.Objects); len(rows) > 0 {
		result["selections"] = rows
	}
	if len(b.Bindings) > 0 {
		result["bindings"] = b.Bindings
	}
	if c.portable {
		portable, err := b.Portable()
		if err != nil {
			return err
		}
		result["portable"] = portable
	}
	if c.effective {
		result["objects"] = b.Objects
		if e := b.EgressSelections(); len(e) > 0 {
			result["egress"] = e
		}
		if len(b.ImageSources) > 0 {
			result["imageSources"] = b.ImageSources
		}
	}
	c.result = result
	return nil
}

func (c *command) scope() (*api.TargetSet, error) {
	if c.savedScope != nil {
		return c.savedScope, nil
	}
	if c.kind == "" {
		if c.name != "" || c.selector != "" || c.bindings || c.path == "get" {
			return nil, invalid("a selection requires --kind")
		}
		return nil, nil
	}
	if api.Kind(c.kind).Location() != api.Input {
		return nil, invalid("choose a blueprint --kind such as Machine or OpenShiftCluster")
	}
	if c.name != "" && c.selector != "" {
		return nil, invalid("--name and --selector cannot be combined")
	}
	set := &api.TargetSet{Kind: api.Kind(c.kind)}
	if c.name != "" {
		for _, name := range strings.Split(c.name, ",") {
			if name == "" || strings.ContainsAny(name, " \t\n") || slices.Contains(set.Names, name) {
				return nil, invalid("use distinct comma-separated names without spaces for --name")
			}
			set.Names = append(set.Names, name)
		}
	} else if c.selector != "" {
		sel, err := api.ParseSelector(c.selector)
		if err != nil {
			return nil, invalid(err.Error())
		}
		set.Selector = sel
	} else if c.path != "get" {
		return nil, invalid("--kind requires --name or --selector")
	}
	return set, nil
}

func batchNames(objects []api.Object, scope *api.TargetSet) []string {
	if scope.Selector == nil {
		return scope.Names
	}
	names := []string{}
	for _, o := range objects {
		if scope.Matches(o) {
			names = append(names, o.Metadata.Name)
		}
	}
	slices.Sort(names)
	return names
}

func labelNames(objects []api.Object, kind api.Kind, expr string, readOnly bool) ([]string, error) {
	sel, err := api.ParseSelector(expr)
	if err != nil {
		return nil, invalid(err.Error())
	}
	names := batchNames(objects, &api.TargetSet{Kind: kind, Selector: sel})
	if len(names) == 0 && !readOnly {
		return nil, errors.New("cli.empty-selection")
	}
	return names, nil
}

func (c *command) selected(ctx context.Context) (*blueprint.Admission, string, *api.TargetSet, error) {
	set, err := c.scope()
	if err != nil {
		return nil, "", nil, err
	}
	b, head, err := c.load(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	if set != nil {
		for _, name := range set.Names {
			if !slices.ContainsFunc(b.Objects, func(o api.Object) bool { return o.Kind == set.Kind && o.Metadata.Name == name }) {
				return nil, "", nil, fmt.Errorf("cli.unknown-object: %s/%s", set.Kind, name)
			}
		}
		if c.path != "get" && c.path != "machine check" && c.path != "machine bmc info" && c.path != "preflight" && !slices.ContainsFunc(b.Objects, set.Matches) {
			return nil, "", nil, errors.New("cli.empty-selection")
		}
	}
	return b, head, set, nil
}

func (c *command) get(ctx context.Context) error {
	b, head, set, err := c.selected(ctx)
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	recovery, err := active.Recovery()
	if err != nil {
		return err
	}
	var selected []api.Object
	for _, o := range b.Objects {
		if o.Kind == set.Kind && (set.Names == nil && set.Selector == nil || set.Matches(o)) {
			selected = append(selected, o)
		}
	}
	byObject := map[string]map[string]engine.Record{}
	for id, r := range state.Records {
		if recovery != nil {
			r.Outcome = "unknown"
		}
		if byObject[r.Object] == nil {
			byObject[r.Object] = map[string]engine.Record{}
		}
		byObject[r.Object][id] = r
	}
	list := make([]map[string]any, len(selected))
	err = parallel.Each(ctx, len(selected), func(_ context.Context, i int) error {
		o := selected[i]
		records := byObject[o.Identity()]
		outcome := ""
		for _, r := range records {
			outcome = combinedOutcome(outcome, r.Outcome)
		}
		if records == nil {
			records = map[string]engine.Record{}
			outcome = "unknown"
		}
		item := map[string]any{"kind": o.Kind, "name": o.Metadata.Name, "outcome": outcome}
		var access []engine.Access
		for _, id := range slices.Sorted(maps.Keys(records)) {
			access = append(access, records[id].Access...)
		}
		if len(access) > 0 {
			item["access"] = access
		}
		if c.output == "yaml" || c.output == "text" && c.detailed {
			item["declared"] = o
			item["records"] = records
		}
		list[i] = item
		return nil
	})
	if err != nil {
		return err
	}
	c.result = map[string]any{"commit": head, "objects": list}
	return nil
}
