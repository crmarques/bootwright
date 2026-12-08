package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type proofWindows struct {
	groups    map[string][]string
	members   map[string]string
	positions map[string]int
	spans     map[string]string
}

func newProofWindows(plan reconciliation.Plan) proofWindows {
	w := proofWindows{groups: map[string][]string{}, members: map[string]string{}, positions: map[string]int{}, spans: map[string]string{}}
	if plan.Verb != reconciliation.Apply {
		return w
	}
	for index, block := range plan.Blocks {
		w.positions[block.ID] = index
		if block.ProofWindow != nil {
			w.groups[block.ProofWindow.Dependent] = append(w.groups[block.ProofWindow.Dependent], block.ID)
			w.members[block.ID] = block.ProofWindow.Dependent
		}
	}
	return w
}

func (c *scheduler) spanOpen(dependent string) bool {
	for _, holder := range c.windows.spans {
		if holder == dependent {
			return true
		}
	}
	return false
}

func (c *scheduler) spanned(dependent string) []string {
	block := c.plan.Blocks[c.windows.positions[dependent]]
	return reconciliation.SpannedClaims(block.BlockDefinition)
}

func (c *scheduler) windowFree(block reconciliation.Block) bool {
	if unproved(c.states.Of(block.ID)) {
		return true
	}
	owner := block.ID
	if dependent, member := c.windows.members[block.ID]; member {
		owner = dependent
	}
	for _, key := range block.Exclusive {
		if holder, spanned := c.windows.spans[key]; spanned && holder != owner {
			return false
		}
	}
	dependent, member := c.windows.members[block.ID]
	if !member || c.observeOnly || c.spanOpen(dependent) {
		return true
	}
	return c.groupAdmits(dependent)
}

func (c *scheduler) groupAdmits(dependent string) bool {
	at := c.windows.positions[dependent]
	consumer := c.plan.Blocks[at]
	if c.states.Of(dependent) == reconciliation.BlockDone {
		return true
	}
	if !c.selection.Admits(consumer) || c.running[dependent] || c.worked[dependent] {
		return false
	}
	group := c.windows.groups[dependent]
	keys := slices.Clone(c.spanned(dependent))
	for _, member := range group {
		index := c.windows.positions[member]
		if c.states.Of(member) == reconciliation.BlockDone {
			continue
		}
		if c.running[member] || c.worked[member] || !c.memberReady(index, c.plan.Blocks[index]) {
			return false
		}
		keys = append(keys, c.plan.Blocks[index].Exclusive...)
	}
	for _, dependency := range consumer.Dependencies {
		if !slices.Contains(group, dependency) && c.states.Of(dependency) != reconciliation.BlockDone {
			return false
		}
	}
	for _, key := range keys {
		_, held := c.held[key]
		holder, spanned := c.windows.spans[key]
		if held || spanned && holder != dependent {
			return false
		}
	}
	return true
}

func (c *scheduler) memberReady(index int, block reconciliation.Block) bool {
	if c.states.Of(block.ID) != reconciliation.BlockFailed {
		return c.startable(index, block)
	}
	return c.deferredSource[block.ID] == nil && c.readiness.waiting[index] == 0 && c.selection.Admits(block)
}

func (c *scheduler) openSpan(dependent string) {
	for _, key := range c.spanned(dependent) {
		c.windows.spans[key] = dependent
	}
}

func (c *scheduler) closeSpan(dependent string) {
	for key, holder := range c.windows.spans {
		if holder == dependent {
			delete(c.windows.spans, key)
		}
	}
}

func (c *scheduler) takeSpan(block reconciliation.Block) {
	if dependent, member := c.windows.members[block.ID]; member && !c.observeOnly && !c.spanOpen(dependent) && c.states.Of(dependent) != reconciliation.BlockDone {
		c.openSpan(dependent)
	}
}

func (c *scheduler) reserveContinuations() {
	if c.observeOnly || c.anyState(unproved) {
		return
	}
	for _, consumer := range c.plan.Blocks {
		dependent := consumer.ID
		if _, windowed := c.windows.groups[dependent]; !windowed {
			continue
		}
		state := c.states.Of(dependent)
		if state != reconciliation.BlockPending && state != reconciliation.BlockFailed || c.running[dependent] || c.worked[dependent] ||
			!c.selection.Admits(consumer) || c.spanOpen(dependent) ||
			slices.ContainsFunc(consumer.Dependencies, func(id string) bool { return c.states.Of(id) != reconciliation.BlockDone }) {
			continue
		}
		if slices.ContainsFunc(c.spanned(dependent), func(key string) bool { holder, spanned := c.windows.spans[key]; return spanned && holder != dependent }) {
			continue
		}
		c.openSpan(dependent)
	}
}

func (c *scheduler) settleWindow(finished step) {
	if _, dependent := c.windows.groups[finished.block]; dependent && !finished.renewed {
		c.closeSpan(finished.block)
	}
	if dependent, member := c.windows.members[finished.block]; member && finished.state != reconciliation.BlockDone {
		c.closeSpan(dependent)
	}
	for member, state := range finished.members {
		c.readiness.moved(member, c.states.Of(member), state)
		c.states[member] = state
	}
	if finished.renewed {
		delete(c.worked, finished.block)
		for member := range finished.members {
			delete(c.worked, member)
		}
	}
}

func (c *scheduler) memberStates(ctx context.Context, block string, state reconciliation.BlockState) map[string]reconciliation.BlockState {
	group, dependent := c.windows.groups[block]
	if !dependent || state != reconciliation.BlockPending {
		return nil
	}
	states := map[string]reconciliation.BlockState{}
	for _, member := range group {
		record, err := c.store.Block(recordingContext(ctx), c.operation.ID, member)
		if err == nil {
			states[member] = reconciliation.BlockStates{member: record.State}.Of(member)
		}
	}
	return states
}

type proofsRenewed struct{ proofs []string }

func (r proofsRenewed) Error() string {
	return "the expired proofs " + strings.Join(r.proofs, ", ") + " returned to pending"
}

func renewableProofs(plan reconciliation.Plan, states func(string) reconciliation.BlockState, dependent string, objects []string) []string {
	var group []string
	for _, block := range plan.Blocks {
		if block.ProofWindow != nil && block.ProofWindow.Dependent == dependent {
			group = append(group, block.ID)
		}
	}
	for _, object := range objects {
		named := 0
		for _, block := range plan.Blocks {
			if block.ProofWindow != nil && block.ProofWindow.Dependent == dependent && block.Object == object {
				named++
			}
		}
		if named != 1 {
			return nil
		}
	}
	if len(objects) == 0 || slices.ContainsFunc(group, func(id string) bool { return states(id) != reconciliation.BlockDone }) {
		return nil
	}
	slices.Sort(group)
	return group
}

func (s engine) renewal(ctx context.Context, run invocation, block reconciliation.Block, number int, log *operationstore.Log, runErr error) (bool, reconciliation.BlockState, error) {
	expired := ProofExpired{}
	if run.operation.Verb != reconciliation.Apply || !errors.As(runErr, &expired) {
		return false, "", runErr
	}
	recording := recordingContext(ctx)
	proofs := renewableProofs(run.plan, func(id string) reconciliation.BlockState {
		record, err := run.store.Block(recording, run.operation.ID, id)
		if err != nil {
			return ""
		}
		return record.State
	}, block.ID, expired.Objects)
	if len(proofs) == 0 {
		return false, "", runErr
	}
	renewed, err := run.store.RenewProofWindow(recording, run.operation.ID, block.ID, number, proofs)
	if err != nil {
		return true, reconciliation.BlockUnknown, err
	}
	if !renewed {
		return false, "", proofWindowExhausted.Fail("the proofs "+strings.Join(proofs, ", ")+" that the block "+block.ID+" uses expired unused after this apply renewed its proof windows twice", "")
	}
	_ = run.boundary.append(ctx, log, operationstore.LogRecord{Event: "renewal", Block: block.ID, Detail: strings.Join(proofs, ", ")})
	return true, reconciliation.BlockPending, proofsRenewed{proofs: proofs}
}

func (s engine) reported(ctx context.Context, block reconciliation.Block, state reconciliation.BlockState, position, total int) reconciliation.BlockState {
	if state == reconciliation.BlockPending {
		s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total})
	}
	return state
}
