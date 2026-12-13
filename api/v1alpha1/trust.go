package v1alpha1

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// SecretSpec describes a credential and how to obtain it. Values belong to
// the keyring, so this type has no data or stringData field.
type SecretSpec struct {
	Type     string            `json:"type" enum:"token,usernamePassword,caBundle,tlsCertificate,sshKeyPair,dockerConfigJson,opaque"`
	Parts    []string          `json:"parts,omitzero"`
	Generate *SecretGeneration `json:"generate,omitempty"`
}

// SecretGeneration retains a present empty mapping, which requests generation
// with the secret type's defaults. Omitting the mapping requests operator input.
type SecretGeneration struct {
	Bytes         *int     `json:"bytes,omitempty"`
	Username      *string  `json:"username,omitempty"`
	Authority     *bool    `json:"authority,omitempty"`
	IssuerRef     *string  `json:"issuerRef,omitempty"`
	CommonName    *string  `json:"commonName,omitempty"`
	DNSNames      []string `json:"dnsNames,omitzero"`
	IPAddresses   []string `json:"ipAddresses,omitzero"`
	ValidityDays  *int     `json:"validityDays,omitempty"`
	AuthorityRefs []string `json:"authorityRefs,omitzero"`
	KeyType       *string  `json:"keyType,omitempty" enum:"ed25519,rsa,ecdsaP256,ecdsaP384,ecdsaP521"`
	Comment       *string  `json:"comment,omitempty"`
}

var secretPart = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,253}$`)

func (s SecretSpec) validate() error {
	if s.Type == "opaque" {
		if len(s.Parts) == 0 {
			return fmt.Errorf("spec.parts must name at least one opaque part")
		}
		seen := make(map[string]bool)
		for i, part := range s.Parts {
			if !secretPart.MatchString(part) || part == "." || strings.HasPrefix(part, "..") || seen[part] {
				return fmt.Errorf("spec.parts[%d] is invalid or repeated", i)
			}
			seen[part] = true
		}
	} else if s.Parts != nil {
		return fmt.Errorf("only opaque Secrets declare spec.parts")
	}

	g := s.Generate
	if g == nil {
		return nil
	}
	if s.Type == "opaque" || s.Type == "dockerConfigJson" {
		return fmt.Errorf("this Secret type cannot use spec.generate")
	}
	if g.Bytes != nil && (s.Type != "usernamePassword" && s.Type != "token" || *g.Bytes < 16 || *g.Bytes > 1024) {
		return violation{"spec.generate.bytes", "requires a token or password and a length of 16 to 1024"}
	}
	if g.Username != nil && s.Type != "usernamePassword" {
		return fmt.Errorf("spec.generate.username requires usernamePassword")
	}
	if s.Type == "caBundle" {
		if len(g.AuthorityRefs) == 0 {
			return fmt.Errorf("spec.generate.authorityRefs requires at least one authority")
		}
	} else if g.AuthorityRefs != nil {
		return fmt.Errorf("spec.generate.authorityRefs requires caBundle")
	}
	if s.Type == "tlsCertificate" {
		if g.CommonName == nil || *g.CommonName == "" {
			return fmt.Errorf("spec.generate.commonName is required for a certificate")
		}
		if !exactlyOne(g.Authority != nil && *g.Authority, g.IssuerRef != nil) ||
			g.IssuerRef != nil && !validName(*g.IssuerRef) {
			return fmt.Errorf("spec.generate requires an issuerRef or a self-signed authority")
		}
		if g.ValidityDays != nil && (*g.ValidityDays < 1 || *g.ValidityDays > 36500) {
			return fmt.Errorf("spec.generate.validityDays must be 1 to 36500")
		}
	} else if g.Authority != nil || g.IssuerRef != nil || g.CommonName != nil || g.ValidityDays != nil ||
		g.DNSNames != nil || g.IPAddresses != nil {
		return fmt.Errorf("certificate generation fields require tlsCertificate")
	}
	if (g.KeyType != nil || g.Comment != nil) && s.Type != "sshKeyPair" {
		return fmt.Errorf("spec.generate.keyType and comment require sshKeyPair")
	}
	if g.Comment != nil && strings.ContainsAny(*g.Comment, "\n\r\"'\\") {
		return fmt.Errorf("spec.generate.comment must be one line without quotes or backslashes")
	}
	return nil
}

// SessionAccessPolicySpec is a controller-local policy. Admission still needs
// fresh identity and machine resolution at the time of the request.
type SessionAccessPolicySpec struct {
	Grants []SessionGrant `json:"grants"`
}

type SessionGrant struct {
	Name       string           `json:"name"`
	Subjects   []SessionSubject `json:"subjects"`
	Targets    []TargetSet      `json:"targets"`
	RemoteUser string           `json:"remoteUser"`
	Exec       *SessionExec     `json:"exec,omitempty"`
	RSH        *struct{}        `json:"rsh,omitempty"`
}

type SessionSubject struct {
	User  string `json:"user,omitempty"`
	Group string `json:"group,omitempty"`
}

type SessionExec struct {
	Commands [][]string `json:"commands"`
}

func (s SessionAccessPolicySpec) validate() error {
	if len(s.Grants) > 128 {
		return fmt.Errorf("spec.grants exceeds the limit of 128")
	}
	names := make(map[string]bool)
	for i, grant := range s.Grants {
		if !validName(grant.Name) || names[grant.Name] {
			return fmt.Errorf("spec.grants[%d].name must be a unique DNS label", i)
		}
		names[grant.Name] = true
		if len(grant.Subjects) == 0 || len(grant.Targets) == 0 || grant.RemoteUser == "" {
			return fmt.Errorf("spec.grants[%d] requires subjects, targets and a remoteUser", i)
		}
		for j, subject := range grant.Subjects {
			if !exactlyOne(subject.User != "", subject.Group != "") {
				return fmt.Errorf("spec.grants[%d].subjects[%d] requires one user or group", i, j)
			}
		}
		for j, target := range grant.Targets {
			if target.Kind != Machine && target.Kind != OpenShiftCluster && target.Kind != CephCluster {
				return fmt.Errorf("spec.grants[%d].targets[%d] requires a machine or cluster kind", i, j)
			}
		}
		if !exactlyOne(grant.Exec != nil, grant.RSH != nil) {
			return fmt.Errorf("spec.grants[%d] requires one of exec or rsh", i)
		}
		if grant.Exec != nil {
			for j, argv := range grant.Exec.Commands {
				if len(argv) == 0 || !path.IsAbs(argv[0]) || path.Clean(argv[0]) != argv[0] || strings.ContainsRune(argv[0], 0) {
					return fmt.Errorf("spec.grants[%d].exec.commands[%d] must start with a clean absolute path", i, j)
				}
			}
		}
	}
	return nil
}
