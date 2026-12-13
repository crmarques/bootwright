package v1alpha1

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Secret values are never needed to prove a reference's declared type.
// Required fields are checked at decode. Omitted optional references use
// provider defaults or system trust as defined by the consumer.
func (g *infrastructure) validateSecrets(o Object) error {
	var problem error
	g.checkSecrets(o, func(path, ref string, types []string) {
		if problem == nil {
			problem = fmt.Errorf("spec.%s requires a Secret of type %s", path, strings.Join(types, " or "))
		}
	})
	return problem
}

func (g *infrastructure) checkSecrets(o Object, reject func(string, string, []string)) {
	check := func(path, ref string, types ...string) {
		if ref == "" {
			return
		}
		g.secrets[o.Identity()] = append(g.secrets[o.Identity()], "Secret/"+ref)
		if s, ok := lookup[SecretSpec](g.index, Secret, ref); !ok || isAuthority(s) || !slices.Contains(types, s.Type) {
			reject(path, ref, types)
		}
	}
	switch s := o.Spec.(type) {
	case *EnvironmentSpec:
		if k := s.RemoteMachinesAccessKey; k != nil {
			check("remoteMachinesAccessKey.keyPairRef", k.KeyPairRef, "sshKeyPair")
		}
	case *MachineSpec:
		if s.Access != nil && s.Access.SSH != nil {
			check("access.ssh.keyPairRef", s.Access.SSH.KeyPairRef, "sshKeyPair")
		}
	case *BareMetalHostSpec:
		check("bmc.credentialsRef", s.BMC.CredentialsRef, "usernamePassword")
		if t := s.BMC.TLS; t != nil {
			check("bmc.tls.trustBundleRef", t.TrustBundleRef, "caBundle")
		}
	case *MachineProviderSpec:
		if b := s.Baremetal; b != nil && b.Defaults != nil && b.Defaults.BMC != nil {
			check("baremetal.defaults.bmc.credentialsRef", b.Defaults.BMC.CredentialsRef, "usernamePassword")
			if t := b.Defaults.BMC.TLS; t != nil {
				check("baremetal.defaults.bmc.tls.trustBundleRef", t.TrustBundleRef, "caBundle")
			}
		}
		if s.VSphere != nil {
			for i, vc := range s.VSphere.VCenters {
				check(fmt.Sprintf("vsphere.vcenters[%d].credentialsRef", i), vc.CredentialsRef, "usernamePassword")
				check(fmt.Sprintf("vsphere.vcenters[%d].trustBundleRef", i), vc.TrustBundleRef, "caBundle")
			}
		}
	case *MachineImageSpec:
		check("trustBundleRef", s.TrustBundleRef, "caBundle")
	case *MachineInstallProfileSpec:
		if c := s.Customizations; c != nil && c.Security != nil && c.Security.DiskEncryption != nil {
			check("customizations.security.diskEncryption.recoveryPassphraseRef", c.Security.DiskEncryption.RecoveryPassphraseRef, "token")
		}
	case *EntitlementSpec:
		check("rhsm.organizationRef", s.RHSM.OrganizationRef, "token")
		check("rhsm.activationKeyRef", s.RHSM.ActivationKeyRef, "token")
		if sat := s.RHSM.Satellite; sat != nil {
			check("rhsm.satellite.trustBundleRef", sat.TrustBundleRef, "caBundle")
		}
	case *ProxySpec:
		if e := s.External; e != nil {
			check("external.credentialsRef", e.CredentialsRef, "usernamePassword")
			if e.TLS != nil {
				check("external.tls.trustBundleRef", e.TLS.TrustBundleRef, "caBundle")
			}
		}
	case *ArtifactServerSpec:
		check("tls.secretRef", s.TLS.SecretRef, "tlsCertificate")
	case *RegistrySpec:
		if m := s.Managed; m != nil {
			check("managed.pullCredentialsRef", m.PullCredentialsRef, "usernamePassword")
			check("managed.credentialsRef", m.CredentialsRef, "usernamePassword")
			check("managed.tls.secretRef", m.TLS.SecretRef, "tlsCertificate")
			check("managed.trustBundleRef", m.TrustBundleRef, "caBundle")
		}
		if e := s.External; e != nil {
			check("external.credentialsRef", e.CredentialsRef, "usernamePassword", "dockerConfigJson")
			if e.TLS != nil {
				check("external.tls.trustBundleRef", e.TLS.TrustBundleRef, "caBundle")
			}
		}
	case *OIDCProviderSpec:
		check("trustBundleRef", s.TrustBundleRef, "caBundle")
	case *LDAPServerSpec:
		check("trustBundleRef", s.TrustBundleRef, "caBundle")
	case *CephClusterSpec:
		if r := s.Sources.PackageRepository; r != nil {
			check("sources.packageRepository.trustBundleRef", r.TrustBundleRef, "caBundle")
		}
	case *CephObjectGatewaySpec:
		if a := s.Authentication; a != nil && a.LDAP != nil {
			check("authentication.ldap.bindPasswordRef", a.LDAP.BindPasswordRef, "token")
		}
	case *OpenShiftClusterSpec:
		check("install.pullSecretRef", s.Install.PullSecretRef, "dockerConfigJson")
		check("install.nodeSSH.keyPairRef", s.Install.NodeSSH.KeyPairRef, "sshKeyPair")
		for i, ref := range s.Install.AdditionalTrustBundleRefs {
			check(fmt.Sprintf("install.additionalTrustBundleRefs[%d]", i), ref, "caBundle")
		}
		if s.Access != nil {
			for i, c := range s.Access.VCenterCredentials {
				check(fmt.Sprintf("access.vCenterCredentials[%d].credentialsRef", i), c.CredentialsRef, "usernamePassword")
			}
		}
	}
}

// A writer can be used for isolated fills only. Check resolved edges so
// an alias through a second registry, an add-on override, or a separate
// consumer cannot lend it to a pull client.
func (g *bindingGraph) checkMirrorWriters() error {
	writers := map[string]bool{}
	for _, o := range g.objects {
		if reg, ok := o.Spec.(*RegistrySpec); ok && reg.Managed != nil {
			writers["Secret/"+reg.Managed.CredentialsRef] = true
		}
	}
	if len(writers) == 0 {
		return nil
	}
	var problems []error
	for _, consumer := range slices.Sorted(maps.Keys(g.edges)) {
		for _, dep := range g.edges[consumer] {
			if !writers[dep] {
				continue
			}
			reg, ok := g.index[consumer].Spec.(*RegistrySpec)
			if ok && reg.Managed != nil && dep == "Secret/"+reg.Managed.CredentialsRef {
				continue
			}
			id, _, _ := strings.Cut(consumer, " on ")
			problems = append(problems, &ObjectProblem{Identity: id, Cause: errors.New("mirror writer credentials are reserved for isolated registry fills")})
			break
		}
	}
	return errors.Join(problems...)
}
