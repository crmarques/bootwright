package v1alpha1

import "errors"

// AdmissionChecks supplies package policy without making the API read a catalog.
type AdmissionChecks struct {
	Catalog  func([]Object) error
	Bindings func(*Dependencies) error
}

// Admission contains effective intent and the exact graph for that intent.
// Deferred names checks the caller must still arrange before execution.
type Admission struct {
	*ResolvedBlueprint
	*Dependencies
	Deferred []string
}

// Admit validates a complete authored tree. Descriptors are pinned Addons.
// The caller owns stream limits, catalog trust policy and live observations.
func Admit(files map[string][]byte, descriptors []Object, checks AdmissionChecks) (*Admission, error) {
	b, err := ResolveBlueprint(files)
	if err != nil {
		return nil, err
	}
	if err = applyDefaults(b.Objects); err != nil {
		return nil, err
	}
	return b.admit(descriptors, checks, true)
}

func (b *ResolvedBlueprint) admit(descriptors []Object, checks AdmissionChecks, materialize bool) (*Admission, error) {
	deferred := []string{"rendered access", "live observations"}
	var catalogErr error
	if checks.Catalog != nil {
		catalogErr = checks.Catalog(b.Objects)
	} else {
		deferred = append(deferred, "catalog trust")
	}
	if err := errors.Join(b.CheckReferences(descriptors), b.Locate(catalogErr)); err != nil {
		return nil, err
	}
	graph, err := resolveDependencies(b.Objects, descriptors, materialize)
	if err != nil {
		return nil, b.Locate(err)
	}
	if checks.Bindings != nil {
		if err = checks.Bindings(graph); err != nil {
			return nil, b.Locate(err)
		}
	} else {
		deferred = append(deferred, "package binding policy")
	}
	return &Admission{b, graph, deferred}, nil
}
