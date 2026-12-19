package addons

import (
	"errors"
	"fmt"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Admit applies the same descriptor, trust and package checks as the CLI
// to regular files already read under the caller's input limits.
func Admit(tree map[string][]byte, packages []Package) (*api.Admission, error) {
	catalog := map[api.AddonRef]Package{}
	var descriptors []api.Object
	for _, p := range packages {
		catalog[p.Ref] = p
		descriptors = append(descriptors, p.Descriptor)
	}
	admission, err := api.Admit(tree, descriptors, api.AdmissionChecks{
		Catalog:  func(objects []api.Object) error { return CheckTrust(objects, catalog) },
		Bindings: CheckBindings,
	})
	if err != nil {
		return nil, err
	}
	b, bindings := admission.ResolvedBlueprint, admission.Dependencies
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
				return nil, b.Locate(&api.ObjectProblem{Identity: o.Identity(), Field: "spec.managed.addonBindingRef", Code: "git.invalid", Cause: errors.New("no trusted Git server adapter for this package")})
			}
		}
	}

	return admission, nil
}

// TRUST-46: first-run consent cannot stand in for the shipped digest here.
func CheckTrust(objects []api.Object, catalog map[api.AddonRef]Package) error {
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
