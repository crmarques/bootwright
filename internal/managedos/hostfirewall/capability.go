package hostfirewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

const (
	firewallOwned  = "owned"
	firewallAbsent = "absent"
)

type FirewallMembership struct {
	Interface string `json:"interface"`
	Zone      string `json:"zone"`
}

type FirewallServiceEvidence struct {
	Covered     bool                 `json:"covered"`
	Digest      string               `json:"digest"`
	Memberships []FirewallMembership `json:"memberships"`
	Name        string               `json:"name"`
	State       string               `json:"state"`
}

type FirewallRestrictionEvidence struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type FirewallEvidence struct {
	Absent        bool                          `json:"absent"`
	Ledger        string                        `json:"ledger,omitempty"`
	Packages      []FirewallPackageEvidence     `json:"packages,omitempty"`
	Postcondition bool                          `json:"postcondition"`
	Ready         bool                          `json:"ready"`
	Recorded      *bool                         `json:"recorded,omitempty"`
	Request       string                        `json:"request"`
	Restrictions  []FirewallRestrictionEvidence `json:"restrictions,omitempty"`
	Retired       bool                          `json:"retired,omitempty"`
	Services      []FirewallServiceEvidence     `json:"services"`
	Settings      []providedledger.Reported     `json:"settings,omitempty"`
	SSHPolicy     string                        `json:"sshPolicy,omitempty"`
	Version       string                        `json:"version"`
}

type Capability struct {
	runner Runner
	ports  HostPortRequirements
}

func New(runner Runner) Capability { return Capability{runner: runner} }

func (c Capability) WithHostPorts(requirements HostPortRequirements) Capability {
	c.ports = requirements
	return c
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, firewallRequestInvalid.Fail("host firewall planning requires compiled state", "")
	}
	if c.ports == nil {
		return plan, nil
	}
	catalog := input.State.Effective()
	requirements, err := c.ports(catalog)
	if err != nil {
		return plan, err
	}
	requests, err := FirewallRequests(catalog, input.Controller, input.Context.Name, requirements)
	if err != nil {
		return plan, err
	}
	for _, request := range requests {
		if input.Preparation != nil && !request.Direct {
			continue
		}
		canonical, err := request.Canonical()
		if err != nil {
			return plan, err
		}
		stage := reconciliation.StageMachines
		requires := []reconciliation.ObjectRef{{Kind: installation.Kind, Object: request.Identity.Object, Family: installation.InstallFamily}}
		var dependencies []string
		var provides []reconciliation.Provision
		if request.Direct {
			stage, requires = reconciliation.StageInfrastructureServices, nil
			if !request.Preparation {
				dependencies = []string{FirewallPreparationBlockID(request.Identity.Object)}
				requires = FirewallProviderRequirements(catalog, request)
			}
			provides = firewallProvisions(request, len(requires) == 0)
		}
		if len(request.Restrictions) != 0 {
			provides = append(provides, reconciliation.Provision{Kind: installation.Kind, Object: request.Identity.Object, Name: machineref.FirewallListenerRestrictions, Unique: true})
		}
		for _, rule := range request.Restrictions {
			if rule.Destination != "" {
				provides = append(provides, reconciliation.Provision{Kind: installation.Kind, Object: request.Identity.Object,
					Name: machineref.FirewallPortGrantPrefix + rule.Publisher, Unique: true})
			}
		}
		for _, service := range request.Services {
			provides = append(provides, reconciliation.Provision{Kind: installation.Kind, Object: request.Identity.Object,
				Name: machineref.FirewallPortGrantPrefix + service.Publisher, Unique: true})
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID: request.Identity.Block, Description: firewallDescription(input.Verb, request), Stage: stage,
			Requires: requires, Dependencies: dependencies, Provides: provides,
			Family: FirewallFamily, Kind: installation.Kind, Object: request.Identity.Object, Implementation: FirewallImplementation, ContentDigest: FirewallContentDigest(),
			Request: canonical, Impacts: firewallImpacts(input.Verb, request), Exclusive: []string{reconciliation.HostConfigKey(request.Identity.Object)},
		})
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
		reserveSSHIngress(&plan, input.Context.Name, request)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func reserveSSHIngress(plan *lifecycle.CapabilityPlan, contextName string, request FirewallRequest) {
	if len(request.SSHSources) == 0 || request.Preparation {
		return
	}
	claim := infrastructureservices.HostReservation{Context: contextName, Kind: FirewallFamily, Service: request.Identity.Object,
		ObjectKind: string(api.Machine), Keys: []string{infrastructureservices.SSHIngressReservationKey().String()}}
	if !request.Direct {
		// An installed firewall runs from the installer placement and changes the guest's SSH ingress.
		plan.SSHReservations = append(plan.SSHReservations, lifecycle.SSHReservation{
			Machine: request.Identity.Object, Address: request.Address, Port: 22, Installed: true, Reservation: claim,
		})
		return
	}
	if request.Placement.Local() {
		plan.Reservations = append(plan.Reservations, claim)
		return
	}
	plan.SSHReservations = append(plan.SSHReservations, lifecycle.SSHReservation{Machine: request.Placement.Machine, Address: request.Placement.Address,
		Port: request.Placement.Port, KnownHostsRef: request.Placement.KnownHostsRef, Installed: request.Placement.Installed(), Reservation: claim})
}

func firewallDescription(verb reconciliation.Verb, request FirewallRequest) string {
	if request.Preparation {
		if verb == reconciliation.Destroy {
			return "retain the shared host firewall daemon of " + request.Identity.Object
		}
		return "prepare the shared host firewall daemon of " + request.Identity.Object
	}
	if verb == reconciliation.Destroy {
		return "remove the host firewall services of " + request.Identity.Object
	}
	if len(request.SSHSources) > 0 {
		return "converge SSH source admission and host port requirements on " + request.Identity.Object
	}
	return "admit the host port requirements of " + request.Identity.Object + " in its firewall"
}

func firewallImpacts(verb reconciliation.Verb, request FirewallRequest) []string {
	if request.Preparation && verb == reconciliation.Destroy {
		return nil
	}
	action := "configure-host-firewall "
	if verb == reconciliation.Destroy {
		action = "remove-host-firewall "
	}
	return []string{action + request.Identity.Object}
}

func (c Capability) Claimed(catalog api.Catalog) []string {
	if c.ports == nil {
		return nil
	}
	requirements, err := c.ports(catalog)
	if err != nil {
		return nil
	}
	var claimed []string
	for _, object := range catalog.OfKind(api.Machine) {
		if object.Spec().Has("firewall", "ssh") || RealizesHostPorts(catalog, object.Name()) && (api.MachineProvided(object) && object.Spec().Get("firewall", "management").Text() == "managed" || slices.ContainsFunc(requirements, func(r HostPortRequirement) bool { return r.Machine == object.Name() })) {
			claimed = append(claimed, object.Identity())
		}
	}
	slices.Sort(claimed)
	return slices.Compact(claimed)
}

func (Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if request.Preparation {
		return preparationRemoval(request), nil
	}
	removal := lifecycle.Removal{Description: firewallDescription(reconciliation.Destroy, request), Impacts: firewallImpacts(reconciliation.Destroy, request), Reads: true}
	removal.Effects = []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectHostSetting, reconciliation.RootOf(request.Identity.Object), "the firewall rules this context opened")}
	return removal, nil
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil || !request.Direct || request.Placement.Local() {
		return nil
	}
	return []lifecycle.Locus{{Machine: request.Identity.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c Capability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, firewallRequestInvalid.Fail("the host firewall of Machine/"+request.Identity.Object+" offers no "+method+" relaxation for Machine/"+machine, "")
	}
	removal, err := c.Removal(ctx, block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	for index := range removal.Effects {
		if removal.Effects[index].Disposition.Kind == reconciliation.DispositionRemoved {
			removal.Effects[index].Disposition = reconciliation.Disposition{}
		}
	}
	if request.Preparation {
		impacts := []string{"leave the provided-host firewall record on " + machine + " unreleased; a later apply needs --authorize rollback=" + machine}
		return lifecycle.Removal{Description: "leave the firewalld daemon of " + machine + " and its record in place, contacting nothing", Impacts: impacts, Effects: removal.Effects, Reads: true}, nil
	}
	impacts := []string{"abandon the managed firewall services on " + machine + "; the next apply refuses them as another operation's (firewall.foreign-service)"}
	for _, restriction := range request.Restrictions {
		impacts = append(impacts, "abandon the firewalld policy "+restriction.Name+" on "+machine+", which keeps dropping every source but "+strings.Join(restriction.Sources, ", ")+" for "+restriction.Publisher)
	}
	if len(request.SSHSources) != 0 {
		impacts = append(impacts, "abandon the SSH source admission rules on "+machine+" ("+strings.Join(request.SSHSources, ", ")+"), which keep admitting only those sources")
	}
	return lifecycle.Removal{Description: "leave the host firewall of " + machine + " in place, contacting nothing", Impacts: impacts, Effects: removal.Effects, Reads: true}, nil
}

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.Placement.SecretClasses().Add(secrets.EffectMaterial, request.FleetKeyRef), nil
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), Bound: true, OnlineRemoval: true}.Of(lifecycle.Prepares, block.Object), err
	}
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), Hosts: lifecycle.LinkHosts(lifecycle.RunsOn, []string{request.Identity.Object}), Bound: true, OnlineRemoval: true}.Of(lifecycle.Prepares, block.Object), nil
}

func (Capability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	if probe.RetiredWithHosts {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its services leave with the Machine this removal deletes"}, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "every block that published a requirement is removed before it"}, nil
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "apply")
}

func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeCanceled}, err
	}
	if preparation(execution) {
		return c.releasePreparation(ctx, execution)
	}
	if execution.RetiredWithHosts {
		evidence, err := retiredFirewall(execution)
		if err != nil {
			return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
		}
		return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, nil
	}
	request, err := DecodeFirewallRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if request.Direct {
		return c.mutate(ctx, execution, "destroy")
	}
	return c.removeFromInstalled(ctx, execution)
}

func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, false)
}

func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	if preparation(execution) {
		return c.observePreparationRemoval(ctx, execution)
	}
	if execution.RetiredWithHosts {
		evidence, err := retiredFirewall(execution)
		if err != nil {
			return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
		}
		return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: evidence}, nil
	}
	if receipt, err := removalReceipt(execution); err != nil || receipt != nil {
		if err != nil {
			return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
		}
		return lifecycle.Observation{Effect: reconciliation.EffectPartial, Evidence: receipt}, nil
	}
	return c.observeInstalledRemoval(ctx, execution)
}

func preparation(execution lifecycle.Execution) bool {
	request, err := DecodeFirewallRequest(execution.Block.Request)
	return err == nil && request.Preparation
}

func retiredFirewall(execution lifecycle.Execution) (json.RawMessage, error) {
	request, err := DecodeFirewallRequest(execution.Block.Request)
	if err != nil {
		return nil, err
	}
	services := make([]FirewallServiceEvidence, 0, len(request.Services))
	for _, service := range request.Services {
		services = append(services, FirewallServiceEvidence{Name: service.Name, State: firewallAbsent, Memberships: []FirewallMembership{}})
	}
	var restrictions []FirewallRestrictionEvidence
	for _, restriction := range request.Restrictions {
		restrictions = append(restrictions, FirewallRestrictionEvidence{Name: restriction.Name, State: firewallAbsent})
	}
	return json.Marshal(FirewallEvidence{Ready: true, Absent: true, Postcondition: true, Request: execution.Block.RequestDigest, Retired: true, Services: services, Restrictions: restrictions, Version: FirewallEvidenceVersion})
}

func (c Capability) mutate(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.Result, error) {
	removal := operation == "destroy"
	result, request, digests, err := c.run(ctx, execution, operation, removal, "")
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	evidence, err := decodeFirewallEvidence(result.Evidence, execution.Block.RequestDigest)
	if !usable || err != nil || evidence.Absent != removal || !evidence.Postcondition || firewallEffect(evidence, request, digests, removal) != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, firewallUnproved.Fail("the host firewall adapter did not prove its postcondition on Machine/"+request.Identity.Object, "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}

func (c Capability) observe(ctx context.Context, execution lifecycle.Execution, removal bool) (lifecycle.Observation, error) {
	observation := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	result, request, digests, err := c.run(ctx, execution, "observe", removal, "")
	if err != nil {
		return observation, err
	}
	observation.Evidence = result.Evidence
	evidence, err := decodeFirewallEvidence(result.Evidence, execution.Block.RequestDigest)
	if err != nil {
		if cause := evidenceCause(request, execution.Block.RequestDigest, result.Evidence, removal); cause != nil && cause.Kind == lifecycle.UnknownUndecodable {
			observation.Unknown = cause
		}
		return observation, nil
	}
	observation.Effect = firewallEffect(evidence, request, digests, removal)
	return observation, nil
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation string, removal bool, ledger string) (lifecycle.RunResult, FirewallRequest, map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.RunResult{}, FirewallRequest{}, nil, err
	}
	request, err := DecodeFirewallRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, request, nil, err
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, request, nil, firewallUnconfigured.Fail("the host firewall adapter is not configured", "")
	}
	if execution.ApplyOperation == "" {
		return lifecycle.RunResult{}, request, nil, firewallRecordsMissing.Fail("the host firewall of Machine/"+request.Identity.Object+" has no original apply operation", "")
	}
	values := map[string]string{}
	var materials []lifecycle.MaterialFile
	if !request.Direct {
		proofs := execution.ApplyProved
		if len(proofs) == 0 {
			proofs = execution.Proved
		}
		key, err := installation.ProvedHostKey(proofs, request.Identity.Object, request.Address)
		if err != nil {
			return lifecycle.RunResult{}, request, nil, err
		}
		values["hostKey"] = key.Type + " " + key.PublicKey
		materials = []lifecycle.MaterialFile{{Name: "fleet-id", Part: secrets.PrivateKeyPart, Secret: request.FleetKeyRef, Variable: "fleetIdentity"}}
	}
	mark := FirewallMark(request.Identity.Context, request.Identity.Block, execution.ApplyOperation)
	services, digests, err := firewallContents(request, mark)
	if err != nil {
		return lifecycle.RunResult{}, request, nil, err
	}
	restrictions, err := restrictionContents(request, mark)
	if err != nil {
		return lifecycle.RunResult{}, request, nil, err
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, request, nil, err
	}
	values["mark"], values["services"], values["restrictions"] = mark, services, restrictions
	if request.Preparation {
		if values, err = providedledger.Values(execution, request.Identity.Object, ledger, values); err != nil {
			return lifecycle.RunResult{}, request, nil, firewallRequestInvalid.Fail("the firewall preparation of Machine/"+request.Identity.Object+": "+err.Error(), "")
		}
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: FirewallImplementation, Operation: operation, Variable: firewallVariable, Canonical: canonical, Placement: request.Placement,
		Materials: materials,
		Values:    values,
		Refusals:  firewallRefusals(execution.Context, request, removal), Deadline: firewallDeadline,
	}))
	return result, request, digests, err
}

func firewallContents(request FirewallRequest, mark string) (string, map[string]string, error) {
	type content struct {
		Addresses []string `json:"addresses,omitempty"`
		Content   string   `json:"content"`
		Name      string   `json:"name"`
		Networks  []string `json:"networks"`
	}
	contents := make([]content, 0, len(request.Services))
	digests := map[string]string{}
	for _, service := range request.Services {
		text := FirewallServiceContent(service, mark)
		sum := sha256.Sum256([]byte(text))
		digests[service.Name] = hex.EncodeToString(sum[:])
		contents = append(contents, content{Addresses: service.Addresses, Content: text, Name: service.Name, Networks: append([]string{}, service.Networks...)})
	}
	data, err := json.Marshal(contents)
	if err != nil {
		return "", nil, firewallRequestInvalid.Fail("the host firewall services cannot be encoded", "")
	}
	return string(data), digests, nil
}

func restrictionContents(request FirewallRequest, mark string) (string, error) {
	type content struct {
		IPv4   string `json:"ipv4"`
		IPv6   string `json:"ipv6"`
		Name   string `json:"name"`
		Policy string `json:"policy"`
	}
	contents := make([]content, 0, len(request.Restrictions))
	for _, restriction := range request.Restrictions {
		contents = append(contents, content{IPv4: FirewallIPSetContent(restriction, 4, mark), IPv6: FirewallIPSetContent(restriction, 6, mark),
			Name: restriction.Name, Policy: FirewallPolicyContent(restriction, mark)})
	}
	data, err := json.Marshal(contents)
	if err != nil {
		return "", firewallRequestInvalid.Fail("the host firewall source restrictions cannot be encoded", "")
	}
	return string(data), nil
}

func decodeFirewallEvidence(data []byte, digest string) (FirewallEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[FirewallEvidence](data, installation.MaxEvidenceBytes, "host firewall")
	if err != nil {
		return FirewallEvidence{}, err
	}
	if evidence.Request != digest || evidence.Version != FirewallEvidenceVersion || evidence.Retired {
		return FirewallEvidence{}, firewallEvidenceMismatch.Fail("host firewall evidence names another request or version", "")
	}
	return evidence, nil
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := firewallEvidenceMismatch.Fail("the host firewall evidence of Machine/"+request.Identity.Object+" names another request or version", "")
	if verb == reconciliation.Destroy && request.Preparation {
		evidence, err := decodeFirewallEvidence(data, block.RequestDigest)
		if err != nil || !validPreparationRelease(evidence) {
			return mismatch
		}
		return nil
	}
	evidence, err := reconciliation.DecodeEvidence[FirewallEvidence](data, installation.MaxEvidenceBytes, "host firewall")
	if err != nil || evidence.Request != block.RequestDigest || evidence.Version != FirewallEvidenceVersion ||
		evidence.Retired && (verb != reconciliation.Destroy || !evidence.Absent || !evidence.Postcondition) ||
		!settledFirewall(evidence, request, verb) {
		return mismatch
	}
	return nil
}

func settledFirewall(evidence FirewallEvidence, request FirewallRequest, verb reconciliation.Verb) bool {
	removal := verb == reconciliation.Destroy
	if !firewallPackageProof(evidence.Packages, request.Preparation && !removal) {
		return false
	}
	policy := ""
	switch {
	case evidence.Retired:
	case len(request.SSHSources) != 0 && removal:
		policy = firewallAbsent
	case len(request.SSHSources) != 0:
		policy = "ready"
	}
	if evidence.SSHPolicy != policy || len(evidence.Services) != len(request.Services) || len(evidence.Restrictions) != len(request.Restrictions) {
		return false
	}
	for index, restriction := range evidence.Restrictions {
		if restriction.Name != request.Restrictions[index].Name || removal && restriction.State != firewallAbsent || !removal && restriction.State != "ready" {
			return false
		}
	}
	if removal && !request.Direct && !(evidence.Absent && evidence.Postcondition) ||
		!removal && !(evidence.Ready && !evidence.Absent && evidence.Postcondition) {
		return false
	}
	for index, service := range evidence.Services {
		if service.Name != request.Services[index].Name {
			return false
		}
		if removal && (service.State != firewallAbsent || len(service.Memberships) != 0) ||
			!removal && (service.State != firewallOwned || !service.Covered || len(service.Memberships) == 0) {
			return false
		}
	}
	return true
}

func firewallEffect(evidence FirewallEvidence, request FirewallRequest, digests map[string]string, removal bool) reconciliation.EffectState {
	effect, _ := readFirewall(evidence, request, digests, removal)
	return effect
}

type unreadable struct {
	kind   lifecycle.UnknownKind
	detail string
}

func readFirewall(evidence FirewallEvidence, request FirewallRequest, digests map[string]string, removal bool) (reconciliation.EffectState, *unreadable) {
	unknown := func(kind lifecycle.UnknownKind, detail string) (reconciliation.EffectState, *unreadable) {
		return reconciliation.EffectUnknown, &unreadable{kind: kind, detail: detail}
	}
	if !evidence.Ready && !removal {
		return unknown(lifecycle.UnknownUnanswered, "the firewall did not report itself ready")
	}
	if !firewallPackageProof(evidence.Packages, request.Preparation && !removal) {
		return unknown(lifecycle.UnknownUnanswered, "the firewall packages did not report their installed versions and signer key IDs")
	}
	if len(evidence.Services) != len(request.Services) {
		return unknown(lifecycle.UnknownUnanswered, "it answered for "+strconv.Itoa(len(evidence.Services))+" of the "+strconv.Itoa(len(request.Services))+" firewalld services this block froze")
	}
	complete, clean := true, true
	if len(request.SSHSources) != 0 {
		switch evidence.SSHPolicy {
		case "ready":
			clean = false
		case "absent":
			complete = false
		case "drifted":
			complete, clean = false, false
		case "":
			return unknown(lifecycle.UnknownUnanswered, "it did not report the SSH source admission policy")
		case "foreign":
			return unknown(lifecycle.UnknownForeign, "the SSH source admission policy is held by an owner other than this block")
		default:
			return unknown(lifecycle.UnknownContradictory, "it reports the SSH source admission policy as "+strconv.Quote(evidence.SSHPolicy))
		}
	} else if evidence.SSHPolicy != "" {
		return unknown(lifecycle.UnknownContradictory, "it reports an SSH source admission policy this block froze none of")
	}
	restricted, absent, cause := readRestrictions(request.Restrictions, evidence.Restrictions)
	if cause != nil {
		return reconciliation.EffectUnknown, cause
	}
	complete, clean = complete && restricted, clean && absent
	if len(request.Services) == 0 && len(request.SSHSources) == 0 && len(request.Restrictions) == 0 {
		return reconciliation.EffectCompleted, nil
	}
	for index, service := range evidence.Services {
		if service.Name != request.Services[index].Name {
			return unknown(lifecycle.UnknownContradictory, "it answers for the firewalld service "+service.Name+" where this block froze "+request.Services[index].Name)
		}
		if !validMemberships(service.Memberships) {
			return unknown(lifecycle.UnknownContradictory, "the zone memberships it reports for the firewalld service "+service.Name+" are not a sorted unique set")
		}
		switch service.State {
		case firewallOwned:
			if len(service.Digest) != sha256.Size*2 || strings.Trim(service.Digest, "0123456789abcdef") != "" {
				return unknown(lifecycle.UnknownContradictory, "it reports no valid content digest for the firewalld service "+service.Name)
			}
			clean = false
			complete = complete && service.Digest == digests[service.Name] && service.Covered && len(service.Memberships) != 0
		case firewallAbsent:
			if service.Digest != "" || len(service.Memberships) != 0 {
				return unknown(lifecycle.UnknownContradictory, "it reports the firewalld service "+service.Name+" absent while it holds a digest or zone memberships")
			}
			complete = false
		case "foreign":
			return unknown(lifecycle.UnknownForeign, "the firewalld service "+service.Name+" is one this context did not write")
		default:
			return unknown(lifecycle.UnknownContradictory, "it reports the firewalld service "+service.Name+" in the state "+strconv.Quote(service.State))
		}
	}
	switch {
	case complete && removal:
		return reconciliation.EffectNoEffect, nil
	case complete:
		return reconciliation.EffectCompleted, nil
	case clean && removal:
		return reconciliation.EffectCompleted, nil
	case clean:
		return reconciliation.EffectNoEffect, nil
	}
	return reconciliation.EffectPartial, nil
}

func readRestrictions(expected []FirewallRestriction, observed []FirewallRestrictionEvidence) (complete, clean bool, cause *unreadable) {
	complete, clean = true, true
	if len(observed) != len(expected) {
		return false, false, &unreadable{kind: lifecycle.UnknownUnanswered, detail: "it answered for " + strconv.Itoa(len(observed)) + " of the " + strconv.Itoa(len(expected)) + " source restrictions this block froze"}
	}
	for index, restriction := range observed {
		if restriction.Name != expected[index].Name {
			return false, false, &unreadable{kind: lifecycle.UnknownContradictory, detail: "it answers for the source restriction " + restriction.Name + " where this block froze " + expected[index].Name}
		}
		switch restriction.State {
		case "ready":
			clean = false
		case firewallAbsent:
			complete = false
		case "foreign":
			return false, false, &unreadable{kind: lifecycle.UnknownForeign, detail: "the listener source restriction " + restriction.Name + " is one this context did not write"}
		case "pending", "drifted":
			complete, clean = false, false
		default:
			return false, false, &unreadable{kind: lifecycle.UnknownContradictory, detail: "it reports the source restriction " + restriction.Name + " in the state " + strconv.Quote(restriction.State)}
		}
	}
	return complete, clean, nil
}

func validMemberships(memberships []FirewallMembership) bool {
	for index, membership := range memberships {
		if membership.Zone == "" || index > 0 && strings.Compare(memberships[index-1].Zone+"\x00"+memberships[index-1].Interface, membership.Zone+"\x00"+membership.Interface) >= 0 {
			return false
		}
	}
	return true
}

func firewallRefusals(contextName string, request FirewallRequest, removal bool) map[string]error {
	machine := "Machine/" + request.Identity.Object
	refused := func(stop diagnostics.Stop, message, remediation string) error {
		return installation.MachineRefusal(installation.Request{Identity: installation.Identity{Object: request.Identity.Object}}, stop)(message, remediation)
	}
	service := func(render func(service FirewallService) error) error {
		return lifecycle.DetailRefusal{Render: func(detail string) error {
			at := slices.IndexFunc(request.Services, func(service FirewallService) bool { return service.Name == detail })
			if restriction := slices.IndexFunc(request.Restrictions, func(r FirewallRestriction) bool { return r.Name == detail }); restriction >= 0 {
				return render(FirewallService{Name: detail, Networks: []string{"its sources"}, Publisher: request.Restrictions[restriction].Publisher})
			}
			if at < 0 {
				return render(FirewallService{Name: "unknown", Networks: []string{"its required networks"}})
			}
			return render(request.Services[at])
		}}
	}
	verb := "apply"
	if removal {
		verb = "destroy"
	}
	again := "then run bootwright " + verb + " --context " + contextName + " again"
	refusals := map[string]error{}
	if request.Preparation {
		refusals = providedledger.Refusals("firewall", request.Identity.Object, func(message, remedy string) error {
			return refused(firewallRecordRefused, message, remedy)
		})
	}
	maps.Copy(refusals, map[string]error{
		"host-firewall-foreign": service(func(s FirewallService) error {
			if strings.HasPrefix(s.Name, restrictionPrefix) {
				return refused(firewallForeignService, machine+" holds a firewalld policy or ipset "+s.Name+" this context did not write, so its firewall was left unchanged",
					"remove "+FirewallPolicyRoot+"/"+s.Name+".xml and "+FirewallIPSetRoot+"/"+s.Name+"-4.xml and -6.xml from "+machine+" after confirming nothing else uses them, "+again)
			}
			return refused(firewallForeignService, machine+" holds a firewalld service "+s.Name+" this context did not write, so its firewall was left unchanged",
				"remove /etc/firewalld/services/"+s.Name+".xml and its zone memberships from "+machine+" after confirming nothing else uses it, "+again)
		}),
		"host-firewall-no-interface": service(func(s FirewallService) error {
			return refused(firewallNoInterface, machine+" has no interface whose network holds "+strings.Join(s.Networks, " or is ")+", which firewalld service "+s.Name+" admits traffic on",
				"give "+machine+" the declared listener address or required network in its network configuration, "+again)
		}),
		"host-firewall-inactive": refused(firewallInactive, "firewalld is not running on "+machine+", whose install profile enables it",
			"start firewalld on "+machine+" with systemctl enable --now firewalld, "+again),
		"host-firewall-failed": lifecycle.DetailRefusal{Render: func(detail string) error {
			cause := installation.DetailOr(detail, func(value string) bool {
				return slices.Contains([]string{"tooling", "reload", "zone", "write", "address", "runtime-drift", "enable", "ssh-admission", "restriction", "policies", "ssh-port",
					"package-proof", "package-transaction", "package-trust"}, value)
			})
			switch cause {
			case "package-proof", "package-transaction", "package-trust":
				return refused(firewallChangeRefused, "the firewall packages on "+machine+" could not be prepared: "+cause,
					"check the installed firewall packages, the host's package-signature checking repositories and their trusted RPM keys, "+again)
			case "policies":
				return refused(firewallChangeRefused, "firewalld on "+machine+" does not support policies, which its listener source restrictions need",
					"update firewalld on "+machine+" to a release with policy objects, "+again)
			case "ssh-port":
				return refused(firewallChangeRefused, "a listener source restriction on "+machine+" names a port sshd listens on, which Bootwright never restricts this way",
					"move sshd or the restricted listener to another port on "+machine+", "+again)
			case "restriction":
				return refused(firewallChangeRefused, "firewalld on "+machine+" did not load its listener source restrictions as written",
					"read the firewalld journal on "+machine+" for the policy and ipset errors, correct them, "+again)
			}
			if cause == "ssh-admission" && len(request.SSHSources) != 0 {
				return refused(firewallChangeRefused, "SSH source admission on "+machine+" could not be proved",
					"verify the connected peer is in spec.firewall.ssh.allowedSources and check the system sshd listeners and the SSH ingress unit journal on "+machine+", "+again)
			}
			return refused(firewallChangeRefused, "firewalld refused a change on "+machine+": "+cause, "read the firewalld journal on "+machine+", correct it, "+again)
		}},
	})
	return refusals
}

func (Capability) PrecedesController(reconciliation.BlockDefinition) bool { return true }

// FirewallProviderRequirements names the providers which create a listener's
// addressed bridge. Daemon preparation intentionally has no such dependency.
func firewallProvisions(request FirewallRequest, unbridged bool) []reconciliation.Provision {
	var provides []reconciliation.Provision
	if request.Preparation {
		provides = append(provides, reconciliation.Provision{Kind: installation.Kind, Object: request.Identity.Object, Name: machineref.FirewallPrepared})
	}
	if request.Preparation || unbridged {
		provides = append(provides, reconciliation.Provision{Kind: installation.Kind, Object: request.Identity.Object, Name: machineref.FirewallDirect})
	}
	return provides
}

func FirewallProviderRequirements(catalog api.Catalog, request FirewallRequest) []reconciliation.ObjectRef {
	var providers []string
	for _, rule := range request.Restrictions {
		if rule.Destination != "" {
			providers = append(providers, substrate.BridgeProviders(catalog, request.Identity.Object, rule.Destination)...)
		}
	}
	for _, service := range request.Services {
		for _, address := range service.Addresses {
			providers = append(providers, substrate.BridgeProviders(catalog, request.Identity.Object, address)...)
		}
	}
	slices.Sort(providers)
	var requires []reconciliation.ObjectRef
	for _, provider := range slices.Compact(providers) {
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.InfraProvider), Object: provider, Family: substrate.HostFamily})
	}
	return requires
}

func (c Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	facts, err := c.Facts(block)
	if err != nil {
		return nil, err
	}
	machines := facts.Machines(lifecycle.RunsOn)
	uses := make([]capability.HostUse, 0, len(machines))
	for _, machine := range machines {
		uses = append(uses, capability.HostUse{Machine: machine, Use: capability.Placed})
	}
	return uses, nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
