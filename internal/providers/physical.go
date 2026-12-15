package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

type physical struct {
	readDisks               bool
	disks                   []Drive
	reviewedRoot            string
	reviewedClear           string
	identity                func() (controllerIdentity, error)
	store                   workspace.Store
	local                   services.LocalRunner
	read                    services.Credentials
	claim                   workspace.MachineClaim
	login, bundle, provider string
	uuid, serial            string
	interfaces              []map[string]string
	proof                   workspace.MachineClaim
	erase                   bool
	power, recoverIdentity  string
}

func newPhysical(store workspace.Store, owner, name string, machine *api.MachineHardware, h *api.BareMetalHostSpec, local services.LocalRunner, read services.Credentials) *physical {
	d := &physical{identity: localIdentity, uuid: h.UUID, serial: h.SerialNumber, provider: h.ProviderRef, store: store, local: local, read: read,
		claim: workspace.MachineClaim{Context: owner, Machine: name, Endpoint: h.BMC.Address}}
	d.login = h.BMC.CredentialsRef
	if tls := h.BMC.TLS; tls != nil && tls.TrustBundleRef != "" {
		d.bundle = tls.TrustBundleRef
	}
	d.erase = machine.ErasesOnRemoval()
	for _, nic := range h.NICs {
		addr := strings.ToLower(nic.MACAddress)
		d.interfaces = append(d.interfaces, map[string]string{"name": nic.Name, "macAddress": addr})
		d.claim.Addresses = append(d.claim.Addresses, addr)
	}
	slices.Sort(d.claim.Addresses)
	return d
}

type physicalEvidence struct {
	Drives                       []Drive
	Absent                       *bool
	Request, UUID, Serial, Power string
	Addresses                    []string
	Postcondition                bool
}

func (d *physical) inspect(ctx context.Context, s plan.Step) (workspace.MachineClaim, error) {
	c := d.claim
	auth, ca, err := d.read(d.login, d.bundle)
	if err != nil {
		return c, err
	}
	values := map[string][]byte{"controllerUser": auth["username"], "controllerPassword": auth["password"]}
	if d.bundle != "" {
		values["controllerCA"] = ca["ca.crt"]
	}
	for _, v := range values {
		if len(v) == 0 {
			return c, diagnostics.ErrUnfitValue
		}
	}
	paths, release, err := runner.Lend(values)
	if err != nil {
		return c, err
	}
	defer release()
	const prefix = "bootwright_substrate_physical_"
	data, err := d.local.Local(ctx, "substrate/baremetal_machine_observe.yml", map[string]any{
		prefix + "digest": s.Request, prefix + "material": paths,
		prefix + "request": map[string]any{
			"version": "machine-baremetal-v1", "provider": d.provider, "hardware": d.interfaces, "readDisks": d.readDisks,
			"placement":  map[string]string{"connection": "local"},
			"identity":   map[string]string{"ownershipId": c.Context, "block": s.ID, "object": c.Machine},
			"controller": map[string]any{"credentialsRef": d.login, "trustBundleRef": d.bundle, "endpoint": c.Endpoint, "tlsVerify": true, "tlsVerification": "full"}},
	})
	if err != nil {
		return c, err
	}
	var result struct{ Evidence physicalEvidence }
	unknown := errors.New("safety.unknown-state")
	if len(data) > 1<<20 || json.Unmarshal(data, &result) != nil {
		return c, unknown
	}
	e := result.Evidence
	if e.Request != s.Request || e.Absent == nil || *e.Absent || !e.Postcondition || e.Power != "On" && e.Power != "Off" || len(e.Addresses) == 0 {
		return c, unknown
	}
	for _, v := range []string{e.UUID, e.Serial} {
		if v == "" || v != strings.TrimSpace(v) || len([]rune(v)) > 128 || strings.IndexFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return c, unknown
		}
	}
	slices.Sort(e.Addresses)
	if !slices.Equal(c.Addresses, e.Addresses) || d.uuid != "" && !strings.EqualFold(d.uuid, e.UUID) || d.serial != "" && d.serial != e.Serial {
		return c, diagnostics.ErrIdentityMismatch
	}
	self, err := d.identity()
	if err != nil {
		return c, err
	}
	if err = self.exclude(e.UUID, c.Addresses); err != nil {
		return c, err
	}
	d.power = e.Power
	d.disks = e.Drives
	c.UUID, c.Serial = strings.ToLower(e.UUID), e.Serial
	return c, nil
}

func (d *physical) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if s.Action == "destroy" && d.erase {
		return engine.Observation{}, errors.New("disk erasure proof unavailable")
	}
	c, err := d.inspect(ctx, s)
	if err != nil {
		return engine.Observation{}, err
	}
	id := c.Identity()
	if r.Identity != "" && r.Identity != id {
		return engine.Observation{}, diagnostics.ErrIdentityMismatch
	}
	claimed, err := d.store.CheckClaim(c)
	if err != nil {
		return engine.Observation{}, err
	}
	d.proof = c
	if d.recoverIdentity != "" && d.recoverIdentity != id {
		return engine.Observation{}, diagnostics.ErrIdentityMismatch
	}
	if !claimed && d.recoverIdentity == "" {
		return engine.Observation{State: "absent", Stopped: true, Pin: id, Note: "claim verified physical machine"}, nil
	}
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Refresh: true}, nil
}

func (d *physical) Act(ctx context.Context, _ plan.Step, _ engine.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.proof.UUID == "" {
		return errors.New("missing hardware proof")
	}
	return d.store.TakeClaim(d.proof)
}

// Remove releases the local claim. The physical machine remains in place.
func (d *physical) Remove(ctx context.Context, _ plan.Step, r engine.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.erase || d.proof.UUID == "" || r.Identity != d.proof.Identity() {
		return diagnostics.ErrIdentityMismatch
	}
	return d.store.ReleaseClaim(d.proof)
}
