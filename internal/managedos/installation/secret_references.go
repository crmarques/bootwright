package installation

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return referencedSecrets(request), nil
}

func (Capability) KeyRoles(block reconciliation.Block) ([]secrets.KeyReference, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return []secrets.KeyReference{{Name: request.FleetKeyRef, Role: api.FleetKeyRole}, {Name: request.Target.HostKeyRef, Role: api.HostKeyRole}}, nil
}

func referencedSecrets(request Request) []string {
	if request.Private != nil {
		return lifecycle.SecretNames(append(request.SecretReferences(), request.Private.CertificateRef)...)
	}
	return request.SecretReferences()
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretClasses(), nil
}

func (r Request) SecretClasses() secrets.Classes {
	classes := r.Placement.SecretClasses().
		Add(controllerCredentialClass(r.Target.Substrate), r.Target.Controller.CredentialsRef).
		Add(secrets.TrustAnchor, r.Target.Controller.TrustBundleRef, r.TLSCertificateRef).
		Add(secrets.EffectMaterial, r.FleetKeyRef, r.Target.HostKeyRef)
	if r.DiskEncryption != nil {
		classes.Add(secrets.EffectMaterial, r.DiskEncryption.RecoveryPassphraseRef)
	}
	if r.Registration != nil {
		classes.Add(secrets.EffectMaterial, r.Registration.OrganizationRef, r.Registration.ActivationKeyRef)
		if r.Registration.Satellite != nil {
			classes.Add(secrets.TrustAnchor, r.Registration.Satellite.TrustBundleRef)
		}
	}
	for _, publication := range []*Publication{r.Image, r.Tree, r.Private} {
		if publication != nil {
			classes.Add(secrets.TrustAnchor, publication.CertificateRef)
		}
	}
	return classes
}

func controllerCredentialClass(target substrate.Arm) secrets.Class {
	if substrate.ControllerCredentialIsAccess(target) {
		return secrets.AccessCredential
	}
	return secrets.EffectMaterial
}

func (TreeCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (TreeCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (TreeCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.Placement.SecretClasses().Add(secrets.TrustAnchor, request.Publication.CertificateRef), nil
}
