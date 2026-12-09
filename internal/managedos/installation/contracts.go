package installation

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Runner performs one authorized installation operation through the fixed
// Ansible entrypoint. It chooses no target, implementation or workflow, and
// returns bounded structured evidence the capability validates strictly.
type Runner interface {
	Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)
}

// Identities reads the identity a physical Machine's own block proved earlier
// in this operation, from the evidence the attempt was handed. That evidence
// is another capability's, so its owner decodes it and this capability asks
// only for the answer. A Machine with no pin reports false, never an error.
type Identities interface {
	PinnedIdentity(name string, proved []lifecycle.BlockEvidence) (machineref.HardwareIdentity, bool, error)
}

// MediaRecord is one image the host media store publishes: the size and
// SHA-256 its record names, and Observed, the size of the bytes the store
// holds now. Failure is the store's cause for an image it lists but cannot
// read; when it is set the other fields carry nothing a plan may freeze.
type MediaRecord struct {
	SHA256         string
	Size, Observed int64
	Failure        string
	Release        managedos.MediaRelease
}

// MediaRecords reads every image the host media store publishes, keyed by its
// store name, so a plan freezes each image an installation uses at its record.
type MediaRecords interface {
	MediaRecords(context.Context) (map[string]MediaRecord, error)
}

// RetirementPolicy names what retires a physical Machine's content first;
// composition binds one from every implementation that has one.
type RetirementPolicy interface {
	PhysicalRetirement(catalog api.Catalog, machine string) ([]reconciliation.ObjectRef, error)
	RetirementNeed() reconciliation.NeedClass
}

func RetirementNeeds(policies []RetirementPolicy) []reconciliation.NeedClass {
	classes := make([]reconciliation.NeedClass, 0, len(policies))
	for _, policy := range policies {
		class := policy.RetirementNeed()
		class.Kinds = []string{Kind}
		classes = append(classes, class)
	}
	return classes
}

func RetirementRequirements(policies []RetirementPolicy, catalog api.Catalog, machine string) ([]reconciliation.ObjectRef, error) {
	var found []reconciliation.ObjectRef
	for _, policy := range policies {
		references, err := policy.PhysicalRetirement(catalog, machine)
		if err != nil {
			return nil, err
		}
		found = append(found, references...)
	}
	return found, nil
}

// DiscoveredRoots resolves exact selected disks only from durable owner-validated
// discovery reports. Its result is frozen into the installation request.
type DiscoveredRoots func(context.Context, lifecycle.PlanInput) (map[string]diskselection.Proof, []string, error)

func ResolvedRequests(ctx context.Context, input lifecycle.PlanInput, roots DiscoveredRoots) ([]Request, []Requirements, []string, error) {
	var proofs map[string]diskselection.Proof
	var pending []string
	if roots != nil {
		var err error
		proofs, pending, err = roots(ctx, input)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	requests, requirements, err := plannedRequests(input, proofs, pending, true)
	return requests, requirements, pending, err
}

type derivedRequests struct {
	requests     []Request
	requirements []Requirements
}

func plannedRequests(input lifecycle.PlanInput, proofs map[string]diskselection.Proof, pending []string, complete bool) ([]Request, []Requirements, error) {
	key := "managedos/installation.requests\x00" + strconv.FormatBool(complete) + "\x00" + fmt.Sprintf("%#v", proofs) + "\x00" + strings.Join(pending, "\x00")
	derived, err := lifecycle.Derived(input, key, func() (derivedRequests, error) {
		requests, requirements, err := requestsFor(input.State.Effective(), input.Controller, input.Context, proofs, pending, complete)
		return derivedRequests{requests: requests, requirements: requirements}, err
	})
	if err != nil {
		return nil, nil, err
	}
	return slices.Clone(derived.requests), slices.Clone(derived.requirements), nil
}
