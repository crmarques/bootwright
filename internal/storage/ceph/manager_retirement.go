package ceph

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const ManagersEvidenceVersion = "ceph-managers-evidence-v1"

const managersRetirement = "managers"

type ManagersEvidence struct {
	FSID    string `json:"fsid"`
	Owner   string `json:"owner"`
	Request string `json:"request"`
	Stopped bool   `json:"stopped"`
	Version string `json:"version"`
}

func retiresManagers(r Request) bool {
	return retiresManagersOf(r, false, nil)
}

func retiresManagersOf(r Request, abandoned bool, relaxations map[string][]string) bool {
	if r.Action != "cluster" {
		return false
	}
	physical, retained := false, false
	for _, host := range r.Hosts {
		physical = physical || host.Physical
		retained = retained || keptRoot(host, relaxations)
	}
	_, removes := removesTiebreaker(r)
	return physical && (retained || removes && !abandoned)
}

func managerRetirementMachines(r Request) []string {
	var machines []string
	for _, host := range r.Hosts {
		if host.Physical && !host.Provided {
			machines = append(machines, host.Machine)
		}
	}
	slices.Sort(machines)
	return slices.Compact(machines)
}

func countsPoweredOff(r Request, machine string, own, roots map[string][]string) bool {
	return retiresManagersOf(r, tiebreakerAbandoned(r, own), roots) && slices.Contains(managerRetirementMachines(r), machine) && !keptOrAbandoned(own[machine]) &&
		!slices.ContainsFunc(r.Hosts, func(host Host) bool { return host.Machine == machine && !erasedRoot(host) })
}

func keptOrAbandoned(methods []string) bool {
	return slices.Contains(methods, lifecycle.EraseRetain) || slices.Contains(methods, lifecycle.Abandon)
}

func poweredOffMachines(r Request, own, held map[string][]string) []string {
	var machines []string
	for _, machine := range managerRetirementMachines(r) {
		if slices.Contains(own[machine], lifecycle.PoweredOff) && countsPoweredOff(r, machine, own, held) && !keptOrAbandoned(held[machine]) {
			machines = append(machines, machine)
		}
	}
	return machines
}

func provePoweredOff(ctx context.Context, e lifecycle.Execution, machines []string) error {
	if len(machines) != 0 && e.MachineStopped == nil {
		return managerRetirementPowerError()
	}
	for _, machine := range machines {
		stopped, err := e.MachineStopped(ctx, machine)
		if err != nil {
			return err
		}
		if !stopped {
			return poweredOffHostOn(machine)
		}
	}
	return nil
}

func savedManagerRetirement(e lifecycle.Execution, r Request) (bool, error) {
	for _, data := range e.RemovalPreparations {
		proof, err := decodeManagersEvidence(data, r, e.Block.RequestDigest)
		if err != nil || !proof.Stopped {
			return false, evidenceFailure()
		}
	}
	return len(e.RemovalPreparations) != 0, nil
}

func managerRetirementPowerError() error {
	return cephUnconfigured.Fail("physical Ceph manager retirement needs the original Machines' registered power control and proof custody",
		"continue the destroy on its controller with the original Machine and apply records")
}

func (c Capability) retireManagers(ctx context.Context, e lifecycle.Execution) error {
	r, err := c.prepare(ctx, e)
	if err != nil {
		return err
	}
	if c.runner == nil || e.ReleaseHosts == nil || e.PrepareRemoval == nil || lifecycle.ReadOnlyRun(e) {
		return managerRetirementPowerError()
	}
	own := ownRelaxations(e.Block)
	for _, machine := range managerRetirementMachines(r) {
		if slices.Contains(own[machine], lifecycle.Abandon) || slices.Contains(e.Relaxations[machine], lifecycle.Abandon) {
			return cephRequestInvalid.Fail("the destroy plan abandons Machine/"+machine+", whose Ceph managers this cluster's retirement must stop, and a manager host is never abandoned", "")
		}
	}
	saved, err := savedManagerRetirement(e, r)
	if err != nil {
		return err
	}
	skipped := poweredOffMachines(r, own, e.Relaxations)
	if !saved {
		if err := provePoweredOff(ctx, e, skipped); err != nil {
			return err
		}
		stopped, err := c.managerRound(ctx, e, r, "destroy", skipped)
		if err != nil {
			return err
		}
		data, err := json.Marshal(stopped)
		if err != nil {
			return evidenceFailure()
		}
		if err := provePoweredOff(ctx, e, skipped); err != nil {
			return err
		}
		if err := e.PrepareRemoval(ctx, data); err != nil {
			return err
		}
	}
	started := slices.DeleteFunc(managerRetirementMachines(r), func(machine string) bool { return slices.Contains(skipped, machine) })
	if err := e.ReleaseHosts(ctx, started); err != nil {
		return err
	}
	if len(started) != 0 && e.MachineStopped == nil {
		return managerRetirementPowerError()
	}
	for _, machine := range started {
		stopped, err := e.MachineStopped(ctx, machine)
		if err != nil {
			return err
		}
		if !stopped {
			return managerHostOn(machine)
		}
	}
	return nil
}

type managerPower struct {
	allOn  bool
	allOff bool
}

func observeManagerPower(ctx context.Context, e lifecycle.Execution, r Request) (managerPower, error) {
	if e.MachineStopped == nil {
		return managerPower{}, managerRetirementPowerError()
	}
	skipped := poweredOffMachines(r, ownRelaxations(e.Block), e.Relaxations)
	if err := provePoweredOff(ctx, e, skipped); err != nil {
		return managerPower{}, err
	}
	state := managerPower{allOn: true, allOff: true}
	for _, machine := range managerRetirementMachines(r) {
		if slices.Contains(skipped, machine) {
			continue
		}
		stopped, err := e.MachineStopped(ctx, machine)
		if err != nil {
			return managerPower{}, err
		}
		state.allOn = state.allOn && !stopped
		state.allOff = state.allOff && stopped
	}
	return state, nil
}

func (c Capability) managers(ctx context.Context, e lifecycle.Execution, operation string) (ManagersEvidence, error) {
	r, err := c.prepare(ctx, e)
	if err != nil {
		return ManagersEvidence{}, err
	}
	return c.managerRound(ctx, e, r, operation, poweredOffMachines(r, ownRelaxations(e.Block), e.Relaxations))
}

func (c Capability) managerRound(ctx context.Context, e lifecycle.Execution, r Request, operation string, skipped []string) (ManagersEvidence, error) {
	if !retiresManagersOf(r, false, e.Relaxations) {
		return ManagersEvidence{}, cephRequestInvalid.Fail("only a cluster block on physical hosts whose retirement removes an FSID from a host stops its managers", "")
	}
	refusals := map[string]error{"managers-running": managersRunning(), "transport": managersUnreachable()}
	values := map[string]string{"retirement": managersRetirement}
	if len(skipped) != 0 {
		names, err := json.Marshal(skipped)
		if err != nil {
			return ManagersEvidence{}, evidenceFailure()
		}
		values["skipped"] = base64.StdEncoding.EncodeToString(names)
	}
	result, err := c.invoke(ctx, e, operation, r, values, refusals)
	if err != nil {
		return ManagersEvidence{}, err
	}
	evidence, err := decodeManagersEvidence(result.Evidence, r, e.Block.RequestDigest)
	if err != nil {
		return ManagersEvidence{}, err
	}
	if operation == "destroy" && (!result.Outcome.Settled() || !evidence.Stopped) {
		return ManagersEvidence{}, managersRunning()
	}
	return evidence, nil
}

func decodeManagersEvidence(data []byte, r Request, digest string) (ManagersEvidence, error) {
	e, err := reconciliation.DecodeEvidence[ManagersEvidence](data, 4096, "Ceph managers retirement")
	if err != nil {
		return ManagersEvidence{}, evidenceFailure()
	}
	members, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, 4096, "Ceph managers retirement members")
	if err != nil || !closedMembers(members, "fsid", "owner", "request", "stopped", "version") || canonicaljson.ProveObject(data) != nil {
		return ManagersEvidence{}, evidenceFailure()
	}
	if e.Version != ManagersEvidenceVersion || e.Request != digest || e.Owner != r.Owner || e.FSID != r.FSID {
		return ManagersEvidence{}, evidenceFailure()
	}
	return e, nil
}

func managersRunning() error {
	return cephBoundaryUnproved.Fail("a manager of this cluster still runs or stays enabled on a physical host after every stop round, so no host's FSID removal starts",
		"read the adapter output, which names each Machine and the manager unit or container still present there, then destroy again; the stop rounds repeat before the tiebreaker or any host is cleaned")
}

func managersUnreachable() error {
	return cephBoundaryUnproved.Fail("a physical host of this cluster did not answer, so whether its managers still run is unknown and no host's FSID removal starts",
		"check that every physical Ceph host Machine is powered on and answers SSH with its fleet key and pinned host key, then destroy again; a host that does not answer is never taken as stopped. "+
			"If a host whose root this destroy erases cannot answer again, power it off through its management controller, review bootwright destroy --dry-run --authorize powered-off=<machine>, and destroy with that token: "+
			"its managers count stopped while its power control proves it off, and its erase still runs. A host whose root this destroy keeps must answer, or be restored, for its own cleanup")
}

func managerHostOn(machine string) error {
	return cephBoundaryUnproved.Fail("Machine/"+machine+" does not read powered off after the manager retirement returned it to the power it was found at, so the tiebreaker is not reached",
		"stop Machine/"+machine+" with bootwright machine stop, then destroy again")
}

func poweredOffHostOn(machine string) error {
	return cephBoundaryUnproved.Fail("Machine/"+machine+" counts as running no manager only while its registered power control proves it off, and it reads powered on, so its managers may run and no host's FSID removal starts",
		"power Machine/"+machine+" off through its management controller, then destroy again with the same --authorize powered-off="+machine)
}
