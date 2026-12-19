// Package blueprint is the admission boundary shared by local inspection and
// provider compilation. Only validated effective objects may reach a provider.
package blueprint

import (
	"context"
	"errors"
	"strings"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/yamlstream"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

type Admission struct {
	*api.ResolvedBlueprint
	*api.Dependencies
	Packages map[api.AddonRef]addons.Package
}

func Resolve(ctx context.Context, files []desiredstate.SourceFile, packages []addons.Package) (*Admission, error) {
	// Apply the same stream limits as the context importer before decoding.
	var yamlFiles []desiredstate.SourceFile
	for _, f := range files {
		if strings.HasSuffix(f.Path(), ".yaml") || strings.HasSuffix(f.Path(), ".yml") {
			yamlFiles = append(yamlFiles, f)
		}
	}
	if _, issues, err := (yamlstream.Parser{}).Parse(ctx, yamlFiles); err != nil {
		return nil, err
	} else if len(issues) > 0 {
		for i := range issues {
			issues[i].Code = "input.invalid"
		}
		return nil, &diagnostics.Failure{Diagnostics: issues}
	}
	tree := make(map[string][]byte, len(files))
	for _, f := range files {
		if _, dup := tree[f.Path()]; dup {
			return nil, errors.New("duplicate blueprint path")
		}
		tree[f.Path()] = f.Bytes()
	}
	admission, err := addons.Admit(tree, packages)
	if err != nil {
		return nil, inputFailure(err)
	}
	catalog := map[api.AddonRef]addons.Package{}
	for _, p := range packages {
		catalog[p.Ref] = p
	}
	return &Admission{admission.ResolvedBlueprint, admission.Dependencies, catalog}, ctx.Err()
}

func inputFailure(err error) error {
	var list []diagnostics.Diagnostic
	var collect func(error)
	collect = func(e error) {
		if group, ok := e.(interface{ Unwrap() []error }); ok {
			for _, child := range group.Unwrap() {
				collect(child)
			}
			return
		}
		var issue *api.InputIssue
		if errors.As(e, &issue) {
			d := diagnostics.Diagnostic{Severity: "error", Code: issue.Code, Message: issue.Reason, Field: issue.Field, Source: &diagnostics.SourceLocation{Path: issue.File, Line: issue.Line, Column: issue.Column}}
			if kind, name, ok := strings.Cut(issue.Identity, "/"); ok {
				d.Object = &diagnostics.ObjectIdentity{Kind: kind, Name: name}
			}
			list = append(list, d)
		}
	}
	collect(err)
	if len(list) == 0 {
		return err
	}
	diagnostics.Sort(list)
	return &diagnostics.Failure{Diagnostics: list}
}
