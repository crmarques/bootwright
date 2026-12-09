package ceph

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const GatewayUpdateEvidenceVersion = "ceph-gateway-update-evidence-v1"

const (
	updateOperation        = "update"
	observeUpdateOperation = "observe_update"
	updateKeyMaterial      = "ceph.internal/rgw-update-key"
)

const (
	updateCompleted = "completed"
	updatePinned    = "pinned"
	updatePartial   = "partial"
)

type GatewayUpdateEvidence struct {
	Daemons int    `json:"daemons"`
	FSID    string `json:"fsid"`
	Gateway string `json:"gateway"`
	Owner   string `json:"owner"`
	Request string `json:"request"`
	State   string `json:"state"`
	Version string `json:"version"`
}

type KeySource func([]byte) (int, error)

func (c Capability) WithKeys(keys KeySource) Capability { c.keys = keys; return c }

func updatedLeaves(r Request) []string {
	if r.Action != "gateway" {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(r.Gateway.authSecrets())))
}

func (Capability) SecretLeaves(block reconciliation.Block) ([]string, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return updatedLeaves(r), nil
}

func (Capability) RemovalLeaves(reconciliation.Block) ([]string, error) {
	return nil, nil
}

func (Capability) UpdateReads(block reconciliation.Block, effect bool) (map[string][]secrets.Part, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil || len(updatedLeaves(r)) == 0 {
		return nil, err
	}
	reads := map[string][]secrets.Part{}
	for _, host := range r.Hosts {
		reads[host.SSHKeyRef] = []secrets.Part{secrets.PrivateKeyPart}
		reads[host.HostKeyRef] = []secrets.Part{secrets.PublicKeyPart}
		reads[host.KnownHostsRef] = []secrets.Part{secrets.ValuePart}
	}
	tls := gatewayTLSSecret(r.Gateway)
	reads[tls] = []secrets.Part{secrets.CertificatePart}
	if effect {
		reads[tls] = append(reads[tls], secrets.PrivateKeyPart)
		reads[r.RegistryRef] = []secrets.Part{secrets.UsernamePart, secrets.PasswordPart}
	}
	delete(reads, "")
	return reads, nil
}

func (c Capability) Update(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	r, update, result, err := c.runUpdate(ctx, e, updateOperation)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if update.State != updateCompleted || !result.Outcome.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("CephObjectGateway "+r.Gateway.Name+" did not prove that every placed rgw daemon runs with the current authentication material", "")
	}
	return lifecycle.Result{Outcome: result.Outcome, Evidence: result.Evidence}, nil
}

func (c Capability) ObserveUpdate(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	_, update, result, err := c.runUpdate(ctx, e, observeUpdateOperation)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	effect := map[string]reconciliation.EffectState{updateCompleted: reconciliation.EffectCompleted, updatePinned: reconciliation.EffectNoEffect, updatePartial: reconciliation.EffectPartial}[update.State]
	return lifecycle.Observation{Effect: effect, Outcome: reconciliation.OutcomeUnchanged, Evidence: result.Evidence}, nil
}

func (c Capability) runUpdate(ctx context.Context, e lifecycle.Execution, operation string) (Request, GatewayUpdateEvidence, lifecycle.RunResult, error) {
	r, err := c.prepare(ctx, e)
	if err != nil {
		return r, GatewayUpdateEvidence{}, lifecycle.RunResult{}, err
	}
	if len(updatedLeaves(r)) == 0 {
		return r, GatewayUpdateEvidence{}, lifecycle.RunResult{}, cephRequestInvalid.Fail("only a CephObjectGateway with managed authentication updates a Secret leaf in place", "")
	}
	result, err := c.run(ctx, e, operation, r)
	if err != nil {
		return r, GatewayUpdateEvidence{}, result, err
	}
	update, err := decodeGatewayUpdate(result.Evidence, r, e.Block.RequestDigest)
	if err != nil {
		return r, GatewayUpdateEvidence{}, result, err
	}
	return r, update, result, nil
}

func decodeGatewayUpdate(data []byte, r Request, digest string) (GatewayUpdateEvidence, error) {
	e, err := reconciliation.DecodeEvidence[GatewayUpdateEvidence](data, 4096, "Ceph gateway update")
	if err != nil {
		return GatewayUpdateEvidence{}, evidenceFailure()
	}
	members, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, 4096, "Ceph gateway update members")
	if err != nil || !closedMembers(members, "daemons", "fsid", "gateway", "owner", "request", "state", "version") || canonicaljson.ProveObject(data) != nil {
		return GatewayUpdateEvidence{}, evidenceFailure()
	}
	known := e.State == updateCompleted || e.State == updatePinned || e.State == updatePartial
	owned := r.Owner == "" || e.Owner == r.Owner && e.FSID == r.FSID
	if e.Version != GatewayUpdateEvidenceVersion || digest == "" || e.Request != digest || r.Gateway == nil || e.Gateway != r.Gateway.Name || !known || !owned || e.Daemons < 0 || e.Daemons > 1024 {
		return GatewayUpdateEvidence{}, evidenceFailure()
	}
	return e, nil
}

func validGatewayUpdate(block reconciliation.Block, r Request, evidence json.RawMessage) error {
	update, err := decodeGatewayUpdate(evidence, r, block.RequestDigest)
	if err != nil || len(updatedLeaves(r)) == 0 || update.State != updateCompleted || update.Owner == "" || update.FSID == "" {
		return evidenceFailure()
	}
	return nil
}

func updateOperationOf(operation string) bool {
	return operation == updateOperation || operation == observeUpdateOperation
}

func hexMaterial(raw []byte) secrets.Material {
	encoded := make([]byte, hex.EncodedLen(len(raw)))
	defer clear(encoded)
	hex.Encode(encoded, raw)
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: encoded})
}

func pinnedLeafDigests(e lifecycle.Execution, r Request, bound map[string]secrets.Material, keys KeySource) ([]lifecycle.MaterialFile, func(), error) {
	leaves := gatewayAuthFiles(r)
	if len(leaves) == 0 {
		return nil, func() {}, cephRequestInvalid.Fail("only a CephObjectGateway with managed authentication updates a Secret leaf in place", "")
	}
	key := make([]byte, sha256.Size)
	defer clear(key)
	if keys == nil {
		return nil, func() {}, cephUnconfigured.Fail("no key source is bound to compare the pinned gateway authentication material", "")
	}
	if read, err := keys(key); err != nil || read != len(key) {
		return nil, func() {}, cephUnconfigured.Fail("the per-attempt key that compares the pinned gateway authentication material could not be drawn", "")
	}
	files := []lifecycle.MaterialFile{{Name: "rgw-update-key", Secret: updateKeyMaterial, Part: secrets.ValuePart, Variable: "rgwUpdateKey"}}
	cleanup := func() {
		for _, file := range files {
			bound[file.Secret].Clear()
		}
	}
	bound[updateKeyMaterial] = hexMaterial(key)
	for _, leaf := range leaves {
		pinned, err := materialPart(e.Pinned, leaf.Secret, leaf.Part)
		if err != nil {
			cleanup()
			return nil, func() {}, err
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(pinned)
		clear(pinned)
		digest := mac.Sum(nil)
		name := leaf.Name + "-pinned"
		secret := "ceph.internal/" + name
		bound[secret] = hexMaterial(digest)
		clear(digest)
		files = append(files, lifecycle.MaterialFile{Name: name, Secret: secret, Part: secrets.ValuePart, Variable: leaf.Variable + "Pinned"})
	}
	return files, cleanup, nil
}
