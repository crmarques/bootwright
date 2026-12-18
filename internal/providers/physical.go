package providers

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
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
	active                       workspace.Context
	hardware                     *api.MachineHardware
	commit, linuxProof           string
	linuxUndeclared              int
	readDisks, pinnedCertificate bool
	disks                        []Drive
	discovery                    bool
	// inventoryPlanned: the plan holds this Machine's inventory step, so a
	// missing or expired Linux report leaves the disks pending (MACHINES-33).
	inventoryPlanned, linuxPending, reviewedDeclared bool
	// admittedLinux: the report this run's inventory step booted stays valid
	// until the run ends.
	admittedLinux           string
	booted                  func(string) string
	diskIssue               string
	driveStatus             driveStatus
	driveEvidence           []string
	reviewedRoot            string
	inspectionHash          string
	reviewedClear           string
	identity                func() (controllerIdentity, error)
	store                   workspace.Store
	local                   runner.LocalRunner
	read                    services.Credentials
	claim                   workspace.MachineClaim
	login, bundle, provider string
	uuid, serial            string
	interfaces              []map[string]string
	proof                   workspace.MachineClaim
	erase, mediaUnverified  bool
	mediaRestore            bool
	eraser                  *clusterErase
	power, recoverIdentity  string
}

func newPhysical(store workspace.Store, owner, name string, machine *api.MachineHardware, h *api.BareMetalHostSpec, local runner.LocalRunner, read services.Credentials) *physical {
	d := &physical{identity: localIdentity, uuid: h.UUID, serial: h.SerialNumber, provider: h.ProviderRef, store: store, local: local, read: read,
		claim: workspace.MachineClaim{Context: owner, Machine: name}}
	d.configureBMC(h.BMC)
	d.erase = machine.ErasesOnRemoval()
	for _, nic := range h.NICs {
		addr := strings.ToLower(nic.MACAddress)
		d.interfaces = append(d.interfaces, map[string]string{"name": nic.Name, "macAddress": addr})
		d.claim.Addresses = append(d.claim.Addresses, addr)
	}
	slices.Sort(d.claim.Addresses)
	return d
}

// Multiple ComputerSystem paths can share one management controller.
func BMCResource(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "bmc/unknown"
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	return "bmc/" + host
}

func (d *physical) ExclusiveResource() string { return BMCResource(d.claim.Endpoint) }

func (d *physical) configureBMC(bmc api.MachineBMC) {
	d.claim.Endpoint = bmc.Address
	d.login = bmc.CredentialsRef
	if tls := bmc.TLS; tls != nil {
		d.pinnedCertificate = tls.Verification == "certificate"
		d.bundle = tls.TrustBundleRef
	}
	if m := bmc.VirtualMedia; m != nil && m.Verification == "unverified" {
		d.mediaUnverified = true
		d.mediaRestore = m.RestoreVerification != nil && *m.RestoreVerification
	}
}

// MACHINES-67: the install identity keeps this value; the boot reads mediaTrust from the values.
var installedMediaTrust = object{"trust": "established", "enableVerification": false, "restoreVerification": false, "removeCertificate": false}

// MACHINES-66: the module picks the BMC's import route from what it publishes.
// MACHINES-18: the exception turns the BMC's verification off and writes no certificate.
func (d *physical) mediaTrust() object {
	if d.mediaUnverified {
		return object{"trust": "disableVerification", "enableVerification": false, "restoreVerification": d.mediaRestore, "removeCertificate": false}
	}
	return object{"trust": "importCertificate", "enableVerification": true, "restoreVerification": false, "removeCertificate": true}
}

const mediaExceptionWarning = "the BMC fetches its boot media without verifying the artifact server (spec.bmc.virtualMedia.verification: unverified), so the media path can read or replace the secrets the image carries"

type mediaExempt interface{ mediaException() bool }

func (d *physical) mediaException() bool { return d.mediaUnverified }

// MACHINES-18: the plan shows the media exception on each Machine it affects.
func (d *physical) TrustSource() string {
	if !d.mediaUnverified {
		return ""
	}
	return "Media exception: " + mediaExceptionWarning
}

// MACHINES-66: a security-service import trusts the authority that ends the chain.
func servingChain(parts map[string][]byte) []byte {
	chain := bytes.Clone(parts["tls.crt"])
	held := map[string]bool{}
	for rest := chain; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		held[string(block.Bytes)] = true
	}
	for rest := parts["ca.crt"]; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" || held[string(block.Bytes)] {
			continue
		}
		held[string(block.Bytes)] = true
		if len(chain) > 0 && chain[len(chain)-1] != '\n' {
			chain = append(chain, '\n')
		}
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})...)
	}
	return chain
}

func (d *physical) verification() string {
	if d.pinnedCertificate {
		return "certificate"
	}
	return "full"
}

func (d *physical) pin(engine.Record) (portPin, error) {
	return portPin{Arm: "baremetal", ControllerKind: "redfish", Endpoint: d.claim.Endpoint, Login: d.login, Bundle: d.bundle, UUID: d.proof.UUID, Serial: d.proof.Serial, Verification: d.verification()}, nil
}

// Every purpose lends the same BMC login.
func (d *physical) credentials(context.Context, portPurpose, bool) (portSecret, error) {
	auth, ca, err := d.bmcRead(d.login, d.bundle)
	if err != nil {
		return portSecret{}, err
	}
	s := portSecret{User: auth["username"], Password: auth["password"]}
	if d.bundle != "" {
		s.CA = ca["ca.crt"]
	}
	return s, nil
}

// Check the public pin before lending credentials. The Redfish transport
// compares the peer's DER certificate before sending any HTTP request.
func (d *physical) bmcRead(login, bundle string) (map[string][]byte, map[string][]byte, error) {
	auth, ca, err := d.read(login, bundle)
	if err != nil || !d.pinnedCertificate {
		return auth, ca, err
	}
	data := bytes.TrimSpace(ca["ca.crt"])
	block, rest := pem.Decode(data)
	if bundle == "" || !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) ||
		bytes.Count(data, []byte("-----BEGIN ")) != 1 || block == nil ||
		block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, nil, diagnostics.ErrUnfitValue
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	now := time.Now()
	if err != nil || cert.IsCA || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
		return nil, nil, diagnostics.ErrUnfitValue
	}
	return auth, ca, nil
}

type physicalEvidence struct {
	Drives                       []Drive
	DiskIssue                    string
	DriveStatus                  driveStatus
	DriveEvidence                []string
	Absent                       *bool
	Request, UUID, Serial, Power string
	Addresses                    []string
	Postcondition                bool
}

func (d *physical) lendBMC() (map[string]string, func(), error) {
	auth, ca, err := d.bmcRead(d.login, d.bundle)
	if errors.Is(err, services.PendingCredential) {
		return nil, nil, diagnostics.ErrMissingValue
	}
	if err != nil {
		return nil, nil, err
	}
	values := map[string][]byte{"controllerUser": auth["username"], "controllerPassword": auth["password"]}
	if d.bundle != "" {
		values["controllerCA"] = ca["ca.crt"]
	}
	for _, v := range values {
		if len(v) == 0 {
			return nil, nil, diagnostics.ErrUnfitValue
		}
	}
	return runner.Lend(values)
}

func (d *physical) inspect(ctx context.Context, s plan.Step) (workspace.MachineClaim, error) {
	c := d.claim
	paths, release, err := d.lendBMC()
	if err != nil {
		return c, err
	}
	defer release()
	const prefix = "bootwright_substrate_physical_"
	book, err := runner.BookFor("substrate/baremetal_machine_observe.yml")
	if err != nil {
		return c, err
	}
	data, err := d.local.Local(ctx, book, map[string]any{
		prefix + "digest": s.Request, prefix + "material": paths,
		prefix + "request": map[string]any{
			"version": "machine-baremetal-v1", "provider": d.provider, "hardware": d.interfaces, "readDisks": d.readDisks,
			"placement":  map[string]string{"connection": "local"},
			"identity":   map[string]string{"ownershipId": c.Context, "block": s.ID, "object": c.Machine},
			"controller": map[string]any{"credentialsRef": d.login, "trustBundleRef": d.bundle, "endpoint": c.Endpoint, "tlsVerify": true, "tlsVerification": d.verification()}},
	})
	if err != nil {
		if _, known := diagnostics.RefusalCode(err); known || diagnostics.CheckHint(err) != "" || ctx.Err() != nil {
			return c, err
		}
		return c, diagnostics.ErrHardwareRead
	}
	var result struct{ Evidence physicalEvidence }
	unknown := diagnostics.ErrHardwareRead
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
		return c, diagnostics.ErrControllerIdentity
	}
	if err = self.exclude(e.UUID, c.Addresses); err != nil {
		if errors.Is(err, controllerTarget) {
			return c, err
		}
		return c, diagnostics.ErrControllerIdentity
	}
	// A contradiction carries no drives.
	if !validDiskIssue(e.DiskIssue) || !validDriveEvidence(e.DiskIssue, e.DriveEvidence) || e.DiskIssue != "" && e.DiskIssue != linuxRequired && len(e.Drives) != 0 {
		return c, diagnostics.ErrHardwareRead
	}
	d.linuxProof, d.linuxUndeclared = "", 0
	d.diskIssue, d.driveStatus, d.driveEvidence = e.DiskIssue, e.DriveStatus, e.DriveEvidence
	d.power = e.Power
	d.disks = e.Drives
	c.UUID, c.Serial = strings.ToLower(e.UUID), e.Serial
	return c, nil
}

func (d *physical) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if s.Action == "destroy" && d.erase {
		if d.eraser == nil {
			return engine.Observation{}, errors.New("disk erasure proof unavailable")
		}
		return d.eraser.observe(ctx, d, s, r)
	}
	c, err := d.inspect(ctx, s)
	if err != nil {
		if d.pinnedCertificate && errors.Is(err, diagnostics.ErrUnfitValue) {
			return engine.Observation{Note: "Verify the BMC login and provide exactly one valid non-CA server certificate for this host."}, err
		}
		return engine.Observation{Note: inspectionNote(err)}, err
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
	d.linuxPending = false
	if !d.discovery && d.readDisks && d.active.ID != "" && d.needsLinux(d.hardware) {
		if err := d.admitLinux(); err != nil {
			d.proof = workspace.MachineClaim{}
			return engine.Observation{Note: inspectionNote(err)}, err
		}
	} else if !d.discovery && (d.diskIssue != "" || d.readDisks && len(d.disks) == 0) {
		d.proof = workspace.MachineClaim{}
		err := inspectionProblem(d.inventoryProblem())
		return engine.Observation{Note: inspectionNote(err)}, err
	}
	if !claimed && d.recoverIdentity == "" {
		return engine.Observation{State: "absent", Stopped: true, Pin: id, Note: "claim verified physical machine"}, nil
	}
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Refresh: true, Claimed: true}, nil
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

// Remove releases the local claim, after the erase of declared disks. The physical machine remains in place.
func (d *physical) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.erase && d.eraser != nil {
		return d.eraser.remove(ctx, d, s, r)
	}
	if d.erase || d.proof.UUID == "" || r.Identity != d.proof.Identity() {
		return diagnostics.ErrIdentityMismatch
	}
	return d.store.ReleaseClaim(d.proof)
}
