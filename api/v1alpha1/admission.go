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
		// A failed prerequisite blocks its graph, but independent declaration
		// errors are still useful. Do not report a second, derived error on a
		// declaration with a stronger reference or trust failure.
		return nil, b.independentIssues(err, descriptors)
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

// Independent ownership, inventory and package checks use only decoded
// fields. Do not run graph linking, ordering or reservation policy here.
func (b *ResolvedBlueprint) independentIssues(primary error, packages []Object) error {
	blocked := map[string]bool{}
	var issues []error
	var collect func(error, bool)
	collect = func(err error, initial bool) {
		if err == nil {
			return
		}
		if group, ok := err.(interface{ Unwrap() []error }); ok {
			for _, e := range group.Unwrap() {
				collect(e, initial)
			}
			return
		}
		var issue *InputIssue
		if errors.As(err, &issue) {
			if initial {
				blocked[issue.Identity] = true
			} else if blocked[issue.Identity] {
				return
			}
		}
		issues = append(issues, err)
	}
	collect(primary, true)
	// A missing reference in an inventory can invalidate all assignments.
	// Only inspect domains whose declarations are still complete.
	inventoryOK, storageOK, bindingsOK := true, true, true
	for _, o := range b.Objects {
		if !blocked[o.Identity()] {
			continue
		}
		switch o.Kind {
		case AddonBinding, GitServer, GitRepository, GitOpsBinding, GitOpsEngine, Fleet:
			bindingsOK = false
		default:
			inventoryOK = false
			if _, ok := o.Spec.(CephMember); ok || o.Kind == CephCluster || o.Kind == Machine || o.Kind == Network || o.Kind == Secret {
				storageOK = false
			}
		}
	}
	if inventoryOK {
		collect(b.Locate(ValidateInfrastructure(b.Objects)), false)
	} else {
		collect(b.Locate(checkDNSOwners(b.Objects)), false)
	}
	if storageOK {
		collect(b.Locate(ValidateCeph(b.Objects)), false)
	}
	if bindingsOK {
		_, err := expandBindings(b.Objects, packages)
		collect(b.Locate(err), false)
	}
	return errors.Join(issues...)
}
