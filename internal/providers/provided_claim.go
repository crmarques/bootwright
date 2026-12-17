package providers

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

var (
	hardwareAddress = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	hardwareUUID    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	unreadServer    = errors.New("the server behind this SSH login could not be identified by its hardware")
	unclaimedRecord = errors.New("the recorded Machine carries no hardware claim")
)

// SAFETY-58. The server behind an SSH login is claimed by the permanent
// MACs and UUID its host reports, so a BMC claim of another context meets it.
type providedMachine struct {
	remoteAccess
	check       func(context.Context) error
	run         remoteRunner
	store       workspace.Store
	owner, name string
	claim       workspace.MachineClaim
}

func newProvidedMachine(access remoteAccess, local runner.LocalRunner, store workspace.Store, owner, name string) *providedMachine {
	d := &providedMachine{remoteAccess: access, check: access.host.Check, store: store, owner: owner, name: name}
	d.run, _ = local.(remoteRunner)
	return d
}

func (d *providedMachine) read(ctx context.Context) (workspace.MachineClaim, error) {
	claim := workspace.MachineClaim{Context: d.owner, Machine: "Machine/" + d.name}
	if d.run == nil {
		return claim, unreadServer
	}
	req := object{"version": "machine-hardware-v1", "identity": object{"context": d.owner, "object": d.name}, "placement": object{"connection": "ssh", "machine": d.name}}
	hash := digest([]any{req, d.host.HostKey.Fingerprint()})
	book, err := runner.BookFor("machine/hardware_observe.yml")
	if err != nil {
		return claim, err
	}
	raw, err := d.run.Remote(ctx, d.host, book, object{"bootwright_machine_hardware_request": req, "bootwright_machine_hardware_digest": hash})
	if err != nil {
		return claim, errors.Join(unreadServer, err)
	}
	var result struct {
		Evidence struct {
			Request, Version, UUID string
			Postcondition          bool
			Addresses              []string
		}
	}
	if len(raw) > 65536 || json.Unmarshal(raw, &result) != nil {
		return claim, unreadServer
	}
	e := result.Evidence
	if e.Request != hash || e.Version != "machine-hardware-evidence-v1" || !e.Postcondition || len(e.Addresses) > 256 || !slices.IsSorted(e.Addresses) || len(slices.Compact(slices.Clone(e.Addresses))) != len(e.Addresses) {
		return claim, unreadServer
	}
	for _, addr := range e.Addresses {
		if !hardwareAddress.MatchString(addr) {
			return claim, unreadServer
		}
	}
	if e.UUID != "" && !hardwareUUID.MatchString(e.UUID) || e.UUID == "" && len(e.Addresses) == 0 {
		return claim, unreadServer
	}
	claim.UUID, claim.Addresses = e.UUID, e.Addresses
	return claim, nil
}

func (d *providedMachine) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	recorded, claimed := claimReceipt(r)
	if r.Outcome == "done" && !claimed {
		return engine.Observation{Note: "This Machine is recorded without the hardware claim of its server. Run bootwright forget for it, then bootwright apply."}, unclaimedRecord
	}
	if err := d.check(ctx); err != nil {
		return engine.Observation{}, err
	}
	c, err := d.read(ctx)
	if err != nil {
		return engine.Observation{Note: "Bootwright reads the permanent MAC addresses and system UUID of this host over its login before it claims the server. Check that the login can read the network interfaces."}, err
	}
	key := d.host.HostKey.Fingerprint()
	if claimed && recorded != c.Identity() {
		return engine.Observation{Note: "The network cards or UUID of this host changed since it was claimed."}, diagnostics.ErrIdentityMismatch
	}
	if _, err = d.store.CheckClaim(c); err != nil {
		return engine.Observation{}, err
	}
	d.claim = c
	return engine.Observation{State: "present", Identity: key, Pin: key, Verified: true, Refresh: true,
		Receipts: []engine.Receipt{{Kind: hardwareClaim, Name: d.name, UID: c.Identity(), Basis: key}}}, nil
}

func (d *providedMachine) Keep(ctx context.Context, _ plan.Step, o engine.Observation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if observed, ok := claimReceipt(engine.Record{Identity: o.Identity, Receipts: o.Receipts}); !ok || d.claim.Machine == "" || observed != d.claim.Identity() {
		return diagnostics.ErrIdentityMismatch
	}
	return d.store.TakeClaim(d.claim)
}

const hardwareClaim = "HardwareClaim"

// RecordedClaim is the claim digest a Machine record proves: its hardware
// claim receipt, or else its identity, as a physical Machine records it.
func RecordedClaim(r engine.Record) string {
	if digest, ok := claimReceipt(r); ok {
		return digest
	}
	return r.Identity
}

func claimReceipt(r engine.Record) (string, bool) {
	for _, receipt := range r.Receipts {
		if receipt.Kind == hardwareClaim && receipt.Basis == r.Identity {
			return receipt.UID, true
		}
	}
	return "", false
}
