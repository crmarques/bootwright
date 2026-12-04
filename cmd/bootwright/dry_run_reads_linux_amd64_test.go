//go:build linux && amd64

package main

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

type credentialReads struct {
	lifecycle.SecretBinder
	calls *[]string
}

func (r credentialReads) Bind(ctx context.Context, request custody.BindRequest) (secretstore.Binding, error) {
	*r.calls = append(*r.calls, "bind")
	return r.SecretBinder.Bind(ctx, request)
}

func (r credentialReads) Reopen(ctx context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	*r.calls = append(*r.calls, "reopen")
	return r.SecretBinder.Reopen(ctx, request)
}

func (r credentialReads) ReadCurrent(ctx context.Context, request custody.ReadCurrentRequest) ([]secretstore.BoundMaterial, error) {
	*r.calls = append(*r.calls, "read current")
	return r.SecretBinder.ReadCurrent(ctx, request)
}

func (r credentialReads) ReadProduced(ctx context.Context, request custody.ReadProducedRequest) (secretstore.ProducedMaterial, bool, error) {
	*r.calls = append(*r.calls, "read produced")
	return r.SecretBinder.ReadProduced(ctx, request)
}

func (r credentialReads) ReadProducedInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (secretstore.ProducedMaterial, bool, error) {
	*r.calls = append(*r.calls, "read produced in area")
	return r.SecretBinder.ReadProducedInArea(ctx, selected, area, block, name)
}

type remoteObservations struct{ calls *[]string }

func (r remoteObservations) Check(_ context.Context, allocations []capacity.Allocation, _ []capacity.Write, _ bool) ([]capacity.Check, error) {
	for _, allocation := range allocations {
		*r.calls = append(*r.calls, "observe "+allocation.Host)
	}
	return nil, nil
}

func remoteAllocations(catalog api.Catalog, contextName string) ([]capacity.Allocation, error) {
	allocations, err := libvirt.CapacityAllocations(catalog, contextName)
	for index := range allocations {
		allocations[index].Local, allocations[index].Host = false, "provider-"+allocations[index].Host
	}
	return allocations, err
}

// A dry run binds no credential and reads no remote host (OD26): over a
// libvirt example whose guests sit on a remote provider host, apply
// --dry-run through this build's composition and admission list reads no
// Secret material and observes no host, and shows the capacity row deferred.
func TestADryRunReadsNoCredentialAndNoRemoteHost(t *testing.T) {
	t.Parallel()
	const name = "libvirt-3-nodes-ceph"
	_, _, deps := productionSourcesWiring(t, name, name, exampleDirectory(t, name))
	compiler := wireCompiler()
	secrets := wireSecrets(deps, compiler)
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, compiler, secrets.binder)
	var calls []string
	options.Admissions = lifecycleAdmissions(deps.Controller, remoteObservations{calls: &calls}, nil)
	for index, admission := range options.Admissions {
		if admission.ID == capacityAdmissionID {
			options.Admissions[index].Check = capacityAdmission{checker: remoteObservations{calls: &calls}, project: remoteAllocations}
		}
	}
	binder := credentialReads{SecretBinder: secrets.binder, calls: &calls}
	service := lifecycle.New(deps.Lifecycle.Workspace, compiler, binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
	result, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply})
	if err != nil {
		t.Fatalf("the dry run refused: %v", refusalCodes(err))
	}
	if len(calls) != 0 {
		t.Fatalf("the dry run made credentialed or remote reads: %v", calls)
	}
	deferred := false
	for _, check := range result.Checks {
		deferred = deferred || check.ID == capacityAdmissionID && check.Status == lifecycle.CheckDeferred
	}
	if !deferred {
		t.Fatalf("the dry run shows no deferred capacity row: %+v", result.Checks)
	}
}
