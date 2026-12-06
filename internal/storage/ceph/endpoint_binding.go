package ceph

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func evaluateExecutionEvidence(data []byte, r Request, execution lifecycle.Execution, removal bool) (reconciliation.EffectState, error) {
	effect, refused, unavailable := evaluateBoundEvidence(data, r, execution, removal)
	if unavailable != nil {
		return effect, unavailable
	}
	return effect, refused
}

func evaluateBoundEvidence(data []byte, r Request, execution lifecycle.Execution, removal bool) (effect reconciliation.EffectState, refused, unavailable error) {
	effect, err := EvaluateEvidence(data, r, execution.Block.RequestDigest, removal)
	if err != nil || effect != reconciliation.EffectCompleted || removal || r.Action != "service" || r.Service == nil {
		return effect, err, nil
	}
	for _, binding := range r.Service.Bindings {
		if !mgmtGatewayCertificate(binding) {
			continue
		}
		material, err := lifecycle.BoundMaterial(execution, binding.SecretRef)
		if err != nil {
			return reconciliation.EffectUnknown, nil, err
		}
		leaf, ok := boundLeaf(material)
		if !ok {
			return reconciliation.EffectUnknown, nil, evidenceFailure()
		}
		evidence, err := decodeEvidence(data)
		if err != nil {
			return reconciliation.EffectUnknown, evidenceFailure(), nil
		}
		sum := sha256.Sum256(leaf.Raw)
		if evidence.Endpoint.CertificateSHA256 != hex.EncodeToString(sum[:]) {
			return reconciliation.EffectUnknown, evidenceFailure(), nil
		}
	}
	return effect, nil, nil
}

func mgmtGatewayCertificate(binding ServiceBinding) bool {
	return binding.ServiceRef == "mgmt-gateway" && binding.Path == "/spec/ssl_cert"
}
