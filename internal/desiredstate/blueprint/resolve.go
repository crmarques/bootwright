// Package blueprint is the admission boundary shared by local inspection and
// provider compilation. Only validated effective objects may reach a provider.
package blueprint

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
	b, err := api.ResolveBlueprint(tree)
	if err != nil {
		return nil, inputFailure(err)
	}
	catalog := map[api.AddonRef]addons.Package{}
	var descriptors []api.Object
	for _, p := range packages {
		catalog[p.Ref] = p
		descriptors = append(descriptors, p.Descriptor)
	}
	if err := b.CheckReferences(descriptors); err != nil {
		return nil, inputFailure(err)
	}
	if err := checkTrust(b.Objects, catalog); err != nil {
		return nil, inputFailure(b.Locate(err))
	}
	bindings, err := api.ResolveDependencies(b.Objects, descriptors)
	if err != nil {
		return nil, inputFailure(b.Locate(err))
	}
	if err := addons.CheckBindings(bindings); err != nil {
		return nil, inputFailure(b.Locate(err))
	}
	for _, o := range b.Objects {
		s, ok := o.Spec.(*api.GitServerSpec)
		if !ok || s.Managed == nil {
			continue
		}
		for _, binding := range bindings.Bindings {
			if binding.BindingRef != s.Managed.AddonBindingRef {
				continue
			}
			ref := bindings.Runs[binding.ID()].Binding.Addon
			if !catalog[ref].Trusted("gitServer") {
				return nil, inputFailure(b.Locate(&api.ObjectProblem{Identity: o.Identity(), Field: "spec.managed.addonBindingRef", Code: "git.invalid", Cause: errors.New("no trusted Git server adapter for this package")}))
			}
		}
	}
	if err := applyDefaults(b.Objects); err != nil {
		return nil, err
	}
	return &Admission{b, bindings, catalog}, ctx.Err()
}

// TRUST-46: first-run consent cannot stand in for the shipped digest here.
func checkTrust(objects []api.Object, catalog map[api.AddonRef]addons.Package) error {
	var problems []error
	for _, o := range objects {
		s, ok := o.Spec.(*api.AddonBindingSpec)
		if !ok {
			continue
		}
		p := catalog[s.Addon]
		spec, ok := p.Descriptor.Spec.(*api.AddonSpec)
		var cause error
		switch {
		case !ok:
			cause = errors.New("the package has no descriptor")
		case spec.Provides("gitOpsEngine") && !p.Trusted("gitOpsEngine"):
			cause = fmt.Errorf("package %s %s delivers gitOpsEngine but is not the package this build ships", s.Addon.Name, s.Addon.Version)
		case api.RoleOf(s.Addon.Name) != "" && !p.Trusted(string(api.RoleOf(s.Addon.Name))):
			cause = fmt.Errorf("package %s %s has the role %s but is not the package this build ships", s.Addon.Name, s.Addon.Version, api.RoleOf(s.Addon.Name))
		default:
			continue
		}
		problems = append(problems, &api.ObjectProblem{Identity: o.Identity(), Field: "spec.addon", Code: "trust.package-untrusted", Cause: cause})
	}
	return errors.Join(problems...)
}

var admissionOrder = []api.Kind{
	api.Environment, api.Secret, api.MachineProvider, api.BareMetalHost, api.Machine,
	api.Network, api.MachineNetworkConfig, api.MachineImage, api.MachineInstallProfile,
	api.Entitlement, api.EgressProfile, api.Proxy, api.DNSServer, api.NTPServer,
	api.ArtifactServer, api.Registry, api.LoadBalancer, api.OIDCProvider,
	api.LDAPServer, api.OpenShiftCluster, api.CephCluster, api.CephPlacementPolicy,
	api.CephPool, api.CephRBDImage, api.CephClient, api.CephFilesystem,
	api.CephSubvolume, api.CephObjectGateway, api.CephObjectUser, api.CephObjectBucket,
	api.CephNFSExport, api.CephSMBResource, api.CephNVMeoFSubsystem, api.CephReplication,
	api.AddonBinding, api.GitServer, api.GitRepository, api.GitOpsEngine,
	api.GitOpsBinding, api.Fleet,
}

// Present resolved input in the order of specs/api/kinds.md. Preserve
// authored source and provenance separately on the resolved blueprint.
func applyDefaults(objects []api.Object) error {
	for _, o := range objects {
		if !slices.Contains(admissionOrder, o.Kind) {
			return fmt.Errorf("kind %s has no admission rank", o.Kind)
		}
	}
	slices.SortFunc(objects, func(a, b api.Object) int {
		return cmp.Or(cmp.Compare(slices.Index(admissionOrder, a.Kind), slices.Index(admissionOrder, b.Kind)), strings.Compare(a.Metadata.Name, b.Metadata.Name))
	})
	for _, o := range objects {
		literalDefaults(o)
		switch s := o.Spec.(type) {
		case *api.GitRepositorySpec:
			if s.Branch == "" {
				s.Branch = api.DefaultBranch
			}
			if s.SyncBack == nil {
				s.SyncBack = &api.SyncBack{}
			}
			if s.SyncBack.Interval == "" {
				s.SyncBack.Interval = "10m"
			}
		case *api.SecretSpec:
			if g := s.Generate; g != nil {
				switch s.Type {
				case "usernamePassword":
					if g.Username == nil {
						g.Username = new("admin")
					}
					fallthrough
				case "token":
					if g.Bytes == nil {
						g.Bytes = new(32)
					}
				case "tlsCertificate":
					if g.ValidityDays == nil {
						g.ValidityDays = new(3650)
					}
				case "sshKeyPair":
					if g.KeyType == nil {
						g.KeyType = new("ed25519")
					}
				}
			}
		}
	}
	api.ApplyDerivedDefaults(objects)
	return nil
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
			list = append(list, diagnostics.Diagnostic{Severity: "error", Code: issue.Code, Message: issue.Reason, Field: issue.Field, Source: &diagnostics.SourceLocation{Path: issue.File, Line: issue.Line}})
		}
	}
	collect(err)
	if len(list) == 0 {
		return err
	}
	diagnostics.Sort(list)
	return &diagnostics.Failure{Diagnostics: list}
}
