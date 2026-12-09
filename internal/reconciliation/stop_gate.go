package reconciliation

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
)

const (
	StopGateKind          = "StopGate"
	StopGateEngine        = "engine-stop-gate"
	StopGatePrefix        = "gate-"
	StopGateContentDigest = "fb5f512cc2e20d4cf319b43928a795fe8a20ab4fabe95711bae0801e7843b2f0"
)

type StopGateRequest struct {
	Blocks   []string `json:"blocks"`
	Machines []string `json:"machines"`
}

func IsStopGate(definition BlockDefinition) bool {
	return definition.Kind == StopGateKind
}

func StopGateDefinition(name string, members []Block, dependencies []string) (BlockDefinition, error) {
	request := StopGateRequest{Blocks: []string{}, Machines: []string{}}
	for _, member := range members {
		request.Blocks = append(request.Blocks, member.ID)
		if !slices.Contains(request.Machines, member.Object) {
			request.Machines = append(request.Machines, member.Object)
		}
	}
	slices.Sort(request.Blocks)
	slices.Sort(request.Machines)
	encoded, err := json.Marshal(request)
	if err != nil {
		return BlockDefinition{}, planError("lifecycle stop gate request cannot be encoded")
	}
	return BlockDefinition{
		ID: StopGatePrefix + name, Description: stopGateDescription(name), Stage: StageMachines,
		Dependencies: slices.Sorted(slices.Values(dependencies)), Impacts: stopGateImpacts(request.Machines), Consumes: []string{}, Groups: []Group{},
		Kind: StopGateKind, Object: name, Implementation: StopGateEngine, ContentDigest: StopGateContentDigest, Request: encoded,
	}, nil
}

func stopGateDescription(name string) string {
	return "stop the Machines of the " + name + " group and prove them powered off"
}

func stopGateImpacts(machines []string) []string {
	impacts := []string{}
	for _, machine := range machines {
		impacts = append(impacts, "stop Machine/"+machine+" and prove it powered off")
	}
	return impacts
}

func stopsAMachine(definition BlockDefinition) bool {
	return !IsStopGate(definition) && (definition.Kind == string(api.Machine) || definition.HomeStage() == StageMachines)
}

func StopGateBound(plan Plan) int {
	bound := 0
	for _, block := range plan.Blocks {
		if stopsAMachine(block.BlockDefinition) {
			bound++
		}
	}
	return bound
}

func StopGateMembers(block BlockDefinition) (StopGateRequest, error) {
	var request StopGateRequest
	decoder := json.NewDecoder(bytes.NewReader(block.Request))
	decoder.DisallowUnknownFields()
	if !IsStopGate(block) || decoder.Decode(&request) != nil || len(bytes.TrimSpace(block.Request[decoder.InputOffset():])) != 0 || request.Blocks == nil || request.Machines == nil {
		return StopGateRequest{}, planError("lifecycle stop gate request is not a gate's Machine blocks")
	}
	return request, nil
}

func validateStopGates(known map[string]BlockDefinition) error {
	stoppedBy := map[string]string{}
	for _, gate := range known {
		if !IsStopGate(gate) {
			continue
		}
		if gate.ID != StopGatePrefix+gate.Object || gate.Implementation != StopGateEngine || gate.ContentDigest != StopGateContentDigest || gate.Stage != StageMachines || gate.DeclaredStage != "" ||
			gate.Inverse != nil || len(gate.Consumes) != 0 || gate.Relaxation != "" || len(gate.Prerequisites) != 0 || gate.Description != stopGateDescription(gate.Object) ||
			len(gate.Exclusive) != 0 || gate.Throttle != "" || len(gate.ClusterOwners) != 0 || len(gate.Groups) != 0 || gate.ProofWindow != nil {
			return planError("lifecycle stop gate " + gate.ID + " is not an engine stop gate")
		}
		request, err := StopGateMembers(gate)
		if err != nil {
			return err
		}
		if canonicaljson.Prove(gate.Request, request, canonicaljson.Bare) != nil {
			return planError("lifecycle stop gate " + gate.ID + " request is not canonical")
		}
		if len(request.Blocks) == 0 || len(request.Blocks) > MaxBlocks || !uniqueSorted(request.Blocks) || !uniqueSorted(request.Machines) {
			return planError("lifecycle stop gate " + gate.ID + " requires a bounded unique ordered set of Machine blocks")
		}
		var machines []string
		for _, id := range request.Blocks {
			member, found := known[id]
			if !found || !stopsAMachine(member) || strings.HasPrefix(id, StopGatePrefix) {
				return planError("lifecycle stop gate " + gate.ID + " names " + id + ", which is not a Machine block of its plan")
			}
			if other, stopped := stoppedBy[id]; stopped {
				return planError("lifecycle stop gates " + min(other, gate.ID) + " and " + max(other, gate.ID) + " both stop " + id)
			}
			stoppedBy[id] = gate.ID
			machines = append(machines, member.Object)
		}
		slices.Sort(machines)
		if !slices.Equal(slices.Compact(machines), request.Machines) {
			return planError("lifecycle stop gate " + gate.ID + " names Machines its blocks do not realize")
		}
		if !slices.Equal(gate.Impacts, stopGateImpacts(request.Machines)) {
			return planError("lifecycle stop gate " + gate.ID + " states impacts other than stopping its Machines")
		}
	}
	return nil
}
