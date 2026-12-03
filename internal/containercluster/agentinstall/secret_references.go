package agentinstall

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (c MediaCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeMediaRequest(block.Request)
	if err != nil {
		return err
	}
	if err := request.Placement.ProveHostPin(contextName, material); err != nil {
		return err
	}
	bound, found := material[request.SSHKeyRef]
	if request.InstallConfig["fips"] != true || !found || c.authorizedKey == nil {
		return nil
	}
	key, err := c.authorizedKey(bound, request.SSHKeyRef)
	if err != nil {
		return err
	}
	if secrets.FIPSRefusesAuthorizedKey([]byte(key)) {
		return secrets.Refusal("part", "a FIPS installation refuses Ed25519 keys, and the node administration key bound to Secret/"+request.SSHKeyRef+" is one", contextName, request.SSHKeyRef,
			"import an RSA or ECDSA key pair as Secret/"+request.SSHKeyRef+" with bootwright secret set, then apply again")
	}
	return nil
}

func (MediaCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeMediaRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (MediaCapability) KeyRoles(block reconciliation.Block) ([]secrets.KeyReference, error) {
	request, err := DecodeMediaRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return []secrets.KeyReference{{Name: request.SSHKeyRef, Role: api.NodeLoginKeyRole}}, nil
}

func (MediaCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeMediaRequest(block.Request)
	if err != nil {
		return nil, err
	}
	classes := request.Placement.SecretClasses().
		Add(secrets.EffectMaterial, request.PullSecretRef, request.SSHKeyRef).
		Add(secrets.TrustAnchor, request.TLSCertificateRef).
		Add(secrets.TrustAnchor, request.TrustBundleRefs...)
	if request.InstallProxy != nil {
		classes.Add(secrets.EffectMaterial, request.InstallProxy.CredentialsRef)
	}
	if request.RegistryMirror != nil {
		classes.Add(secrets.EffectMaterial, request.RegistryMirror.CredentialsRef)
	}
	for _, credential := range request.RegistryCredentials {
		classes.Add(secrets.EffectMaterial, credential.CredentialsRef)
	}
	return classes, nil
}

func (InstallCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (InstallCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (InstallCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	classes := request.Placement.SecretClasses().Add(secrets.TrustAnchor, request.TLSCertificateRef)
	for _, node := range request.Nodes {
		credential := secrets.EffectMaterial
		if substrate.ControllerCredentialIsAccess(node.Substrate) {
			credential = secrets.AccessCredential
		}
		classes.Add(credential, node.Controller.CredentialsRef).Add(secrets.TrustAnchor, node.Controller.TrustBundleRef)
	}
	return classes, nil
}
