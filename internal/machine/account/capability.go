package account

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const (
	Kind           = string(api.Machine)
	Implementation = "machine-enrollment-v1"
)

type Request struct {
	Bootstrap     machine.Bootstrap `json:"bootstrap"`
	ClusterKeyRef string            `json:"clusterKeyRef,omitempty"`
	FleetKeyRef   string            `json:"fleetKeyRef,omitempty"`
	Placement     machine.Placement `json:"placement"`
	Version       string            `json:"version"`
}

func (r Request) keys() []string {
	keys := []string{r.Placement.PrivateKeyRef}
	if r.FleetKeyRef != "" {
		keys = append(keys, r.FleetKeyRef)
	}
	return keys
}

func (r Request) classes() secrets.Classes {
	return r.Bootstrap.Classes().Add(secrets.EffectMaterial, r.keys()...).Add(secrets.TrustAnchor, r.Placement.KnownHostsRef, r.ClusterKeyRef)
}

func (r Request) references() []string {
	return lifecycle.SecretNames(r.Placement.KnownHostsRef, r.Placement.PrivateKeyRef, r.FleetKeyRef, r.ClusterKeyRef, r.Bootstrap.AuthRef, r.Bootstrap.SudoRef)
}

func decode(block reconciliation.Block) (Request, error) {
	r, err := reconciliation.ThawVersion[Request](block.Request, "machine enrollment", Implementation)
	if err != nil {
		return r, err
	}
	if !r.Placement.PinnedSSH() || !r.Placement.Sudo() || !r.Bootstrap.Valid(r.Placement.User) ||
		block.Object != r.Placement.Machine || block.ID != reconciliation.BlockIdentity("machine-enrollment-", block.Object) ||
		r.FleetKeyRef == r.Placement.PrivateKeyRef || r.ClusterKeyRef == r.Placement.PrivateKeyRef || (r.ClusterKeyRef == "") != (r.FleetKeyRef == "") {
		return r, refused(r.Placement, "the enrollment request", "review the selected Machine")
	}
	return r, nil
}

type Capability struct {
	Remote     remoteAccount
	ClusterKey func(api.Catalog, string) string
}

func (Capability) Claimed(api.Catalog) []string                                { return nil }
func (Capability) PrecedesController(reconciliation.BlockDefinition) bool      { return true }
func (Capability) IndependentOfController(reconciliation.BlockDefinition) bool { return true }

func WorkerDigest() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(worker))) }

func ContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.machine.enrollment-v1", Implementation, WorkerDigest())
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	var plan lifecycle.CapabilityPlan
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.Machine) {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		if input.Preparation != nil && input.Preparation.Kind == machine.EnrollmentFamily && !slices.Contains(input.Preparation.Targets, object.Name()) {
			continue
		}
		bootstrap, enabled := machine.BootstrapOf(object)
		if !enabled {
			continue
		}
		place, err := machine.PlacementFor(object, input.Controller)
		if err != nil {
			return plan, err
		}
		request := Request{Version: Implementation, Placement: place, Bootstrap: bootstrap}
		if c.ClusterKey != nil {
			request.ClusterKeyRef = c.ClusterKey(catalog, object.Name())
		}
		if request.ClusterKeyRef != "" {
			request.FleetKeyRef, _ = machine.FleetKey(catalog)
			if request.FleetKeyRef == "" || request.FleetKeyRef == place.PrivateKeyRef || request.ClusterKeyRef == place.PrivateKeyRef {
				return plan, refused(place, "distinct lifecycle, fleet and native cluster keys", "declare three distinct SSH key pairs")
			}
		}
		canonical, err := reconciliation.Freeze(request, "machine enrollment")
		if err != nil {
			return plan, err
		}
		block := enrollmentBlock(request, canonical)
		if input.Verb == reconciliation.Destroy {
			reverse := removal(request)
			block.Description, block.Impacts, block.Groups = reverse.Description, reverse.Impacts, reverse.Groups
		}
		plan.Definitions = append(plan.Definitions, block)
		plan.Secrets = append(plan.Secrets, request.references()...)
		plan.SSHReservations = append(plan.SSHReservations, lifecycle.SSHReservation{
			Machine: place.Machine, Address: place.Address, Port: place.Port, KnownHostsRef: place.KnownHostsRef,
			Reservation: infrastructureservices.HostReservation{Context: input.Context.Name, Kind: machine.EnrollmentFamily, Service: place.Machine,
				Keys: []string{"login:" + place.User}},
		})
	}
	plan.Secrets = lifecycle.SecretNames(plan.Secrets...)
	return plan, nil
}

func enrollmentBlock(request Request, canonical []byte) reconciliation.BlockDefinition {
	place := request.Placement
	caller := request.Bootstrap.User
	if caller == "" {
		caller = "the invoking operator"
	}
	return reconciliation.BlockDefinition{
		ID: reconciliation.BlockIdentity("machine-enrollment-", place.Machine), Kind: Kind, Object: place.Machine,
		Family: machine.EnrollmentFamily, Implementation: Implementation, Request: canonical, ContentDigest: ContentDigest(),
		Stage:       reconciliation.StageInfrastructureServices,
		Description: "connect as " + caller + ", create " + place.User + " and verify its passwordless root sudo",
		Impacts:     []string{"create root-equivalent SSH access for " + place.User},
		Groups:      []reconciliation.Group{{ID: "enroll", Description: "establish the managed SSH login", Machines: []string{place.Machine}}},
		Requires:    []reconciliation.ObjectRef{{Kind: Kind, Object: place.Machine, Family: machine.HardwareFamily}},
	}
}

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := decode(block)
	if err != nil {
		return err
	}
	if err := request.Placement.ProveHostPin(contextName, material); err != nil {
		return err
	}
	_, err = publicKeys(request, material)
	return err
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := decode(block)
	return request.references(), err
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := decode(block)
	return request.classes(), err
}

func (Capability) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := decode(block)
	return removal(request), err
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}.Of(lifecycle.Prepares, block.Object), nil
}

func removal(request Request) lifecycle.Removal {
	return lifecycle.Removal{Reads: true, Description: "remove the owned login " + request.Placement.User + " and keep its home data",
		Impacts: []string{"withdraw the managed SSH and sudo grants"},
		Groups:  []reconciliation.Group{{ID: "withdraw", Description: "remove and verify the managed SSH login", Machines: []string{request.Placement.Machine}}},
		Effects: []reconciliation.LocatedEffect{
			reconciliation.RemovedEffect(reconciliation.EffectCredential, reconciliation.RootOf(request.Placement.Machine), "the account "+request.Placement.User+" and its managed SSH and sudo grants, deleted with userdel"),
			reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.RootOf(request.Placement.Machine), "the home data of "+request.Placement.User+", archived as /home/.bootwright-retired/"+request.Placement.User+"-<the last 16 hex of the login's GECOS mark>", reconciliation.RetainedOperatorHost),
		}}
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	if _, err := decode(block); err != nil {
		return nil
	}
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c Capability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	request, err := decode(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, fmt.Errorf("the enrollment of Machine/%s offers no %s relaxation for Machine/%s", block.Object, method, machine)
	}
	place := request.Placement
	return lifecycle.Removal{Reads: true, Description: "leave the owned login " + place.User + " on " + place.Machine + " in place, contacting nothing",
		Impacts: []string{"abandon root-equivalent SSH access for " + place.User},
		Effects: []reconciliation.LocatedEffect{
			reconciliation.LeftEffect(reconciliation.EffectCredential, reconciliation.RootOf(place.Machine), "the account "+place.User+" and its managed SSH and sudo grants"),
			reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(place.Machine), "the home data of "+place.User),
		}}, nil
}

func (Capability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the owned access is removed after dependent effects"}, nil
}

func (c Capability) PromptApplyStart(ctx context.Context, p lifecycle.Probe) error {
	request, err := decode(p.Block)
	if err != nil {
		return err
	}
	return c.Remote.collect(ctx, p.Context, request, p.Material)
}

func (c Capability) PromptDestroyStart(ctx context.Context, p lifecycle.Probe) error {
	return c.PromptApplyStart(ctx, p)
}

func (Capability) ApplyStartCheck(block reconciliation.Block) string {
	return "prove first access to Machine/" + block.Object + ", changing nothing"
}

func (c Capability) StartAccount(ctx context.Context, block reconciliation.Block) string {
	request, err := decode(block)
	if err != nil || request.Bootstrap.User != "" {
		return ""
	}
	if remote, ok := c.Remote.(Remote); ok && remote.Caller != nil {
		if user, err := remote.Caller(ctx); err == nil && validUser(user) {
			return "the invoking operator's account (" + user + ")"
		}
	}
	return "the invoking operator's account"
}

func (c Capability) CheckStart(ctx context.Context, p lifecycle.Probe) error {
	_, err := c.run(ctx, p.Execution(), "observe", false)
	return err
}

func (c Capability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.effect(ctx, e, "apply")
}

func (c Capability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.effect(ctx, e, "destroy")
}

var effectOutcomes = map[string]struct {
	outcome reconciliation.Outcome
	state   State
}{
	"created":  {reconciliation.OutcomeChanged, StateCreated},
	"complete": {reconciliation.OutcomeUnchanged, StateFound},
	"removed":  {reconciliation.OutcomeChanged, StateRemoved},
	"absent":   {reconciliation.OutcomeUnchanged, StateAbsent},
}

func (c Capability) effect(ctx context.Context, e lifecycle.Execution, mode string) (lifecycle.Result, error) {
	reply, err := c.run(ctx, e, mode, mode == "apply")
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	known, ok := effectOutcomes[reply.State]
	if !ok || !slices.Contains(workerReplies[mode], reply.State) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, fmt.Errorf("enrollment postcondition was not proved")
	}
	return lifecycle.Result{Outcome: known.outcome, Evidence: evidence(e, reply, known.state)}, nil
}

func (c Capability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, e, false)
}

func (c Capability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, e, true)
}

func (c Capability) observe(ctx context.Context, e lifecycle.Execution, removal bool) (lifecycle.Observation, error) {
	mode := "observe"
	if !removal && e.ReadOnly && !lifecycle.Recorded(e) {
		mode = "inspect"
	}
	reply, err := c.run(ctx, e, mode, !removal)
	out := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	if err != nil && reply.State != "partial" {
		return out, err
	}
	switch {
	case reply.State == "ready" && !removal, reply.State == "absent" && removal:
		out.Effect = reconciliation.EffectCompleted
	case reply.State == "partial":
		out.Effect = reconciliation.EffectPartial
	default:
		out.Effect = reconciliation.EffectNoEffect
	}
	out.Evidence = evidence(e, reply, State(reply.State))
	return out, nil
}

func (c Capability) run(ctx context.Context, e lifecycle.Execution, mode string, prove bool) (workerReply, error) {
	r, err := decode(e.Block)
	if err != nil {
		return workerReply{}, err
	}
	if !reconciliation.ValidOperationID(e.ApplyOperation) {
		return workerReply{}, refused(r.Placement, "the enrollment owner", "report the refusal as a defect: the lifecycle engine passed no recorded apply operation")
	}
	reply, err := c.Remote.manage(ctx, e.Context, r, EnrollmentMark(e.ApplyOperation, e.Block.RequestDigest), mode, e.Material)
	if err != nil || !prove || !slices.Contains([]string{"ready", "created", "complete"}, reply.State) {
		return reply, err
	}
	if err := c.Remote.prove(ctx, e.Context, r, e.Material); err != nil {
		reply.State = "partial"
		return reply, err
	}
	return reply, nil
}

func EnrollmentMark(applyOperation, requestDigest string) string {
	return fmt.Sprintf("bootwright-%x", sha256.Sum256([]byte(applyOperation+"\x00"+requestDigest)))
}

type State string

const (
	StateCreated State = "created"
	StateFound   State = "found"
	StateReady   State = "ready"
	StatePartial State = "partial"
	StateRemoved State = "removed"
	StateAbsent  State = "absent"
)

var errEvidenceGrammar = errors.New("outside the enrollment evidence grammar")

func (s State) MarshalText() ([]byte, error) { return []byte(s), nil }

func (s *State) UnmarshalText(text []byte) error {
	if !slices.Contains([]State{StateCreated, StateFound, StateReady, StatePartial, StateRemoved, StateAbsent}, State(text)) {
		return errEvidenceGrammar
	}
	*s = State(text)
	return nil
}

type Mark string

var markGrammar = regexp.MustCompile(`^bootwright-[0-9a-f]{64}$`)

func (m Mark) MarshalText() ([]byte, error) { return []byte(m), nil }

func (m *Mark) UnmarshalText(text []byte) error {
	if !markGrammar.Match(text) {
		return errEvidenceGrammar
	}
	*m = Mark(text)
	return nil
}

type Evidence struct {
	Request adapterprotocol.Digest `json:"request"`
	Mark    Mark                   `json:"mark"`
	UID     int64                  `json:"uid,omitempty"`
	Keys    adapterprotocol.Digest `json:"keys"`
	State   State                  `json:"state"`
}

func evidence(e lifecycle.Execution, reply workerReply, state State) json.RawMessage {
	recorded := Evidence{Request: adapterprotocol.Digest(e.Block.RequestDigest), Mark: Mark(EnrollmentMark(e.ApplyOperation, e.Block.RequestDigest)), Keys: adapterprotocol.Digest(reply.keys), State: state}
	if reply.UID != nil {
		recorded.UID = *reply.UID
	}
	data, _ := json.Marshal(recorded)
	return data
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := decode(block)
	if err != nil {
		return err
	}
	recorded, err := reconciliation.DecodeEvidence[Evidence](data, 1<<10, "machine enrollment")
	if err != nil {
		return err
	}
	states := []State{StateCreated, StateFound, StateReady}
	if verb == reconciliation.Destroy {
		states = []State{StateRemoved, StateAbsent}
	}
	if string(recorded.Request) != block.RequestDigest || !slices.Contains(states, recorded.State) || recorded.Keys == "" || !markGrammar.MatchString(string(recorded.Mark)) ||
		(recorded.State == StateAbsent) != (recorded.UID == 0) || recorded.UID < 0 || recorded.UID >= 1<<32-1 {
		return refused(request.Placement, "its recorded enrollment evidence", "report the refusal as a defect: the evidence names another request or a state its "+string(verb)+" never records")
	}
	return nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Placed}}, nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
