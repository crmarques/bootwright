package hostfirewall

import (
	"regexp"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/machine"
)

type FirewallPackageEvidence struct {
	Name    PackageName    `json:"name"`
	Version PackageVersion `json:"version"`
	Signer  RPMSignerKeyID `json:"signer"`
}

type PackageName string

func (p *PackageName) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(p, text, machine.FirewallPackages())
}

type PackageVersion string

func (v *PackageVersion) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(v, text, packageVersion.MatchString)
}

type RPMSignerKeyID string

func (k *RPMSignerKeyID) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(k, text, packageSigner.MatchString)
}

var (
	packageVersion = regexp.MustCompile(`^[0-9]{1,10}:[A-Za-z0-9._+~^-]{1,160}$`)
	packageSigner  = regexp.MustCompile(`^(?:[0-9a-f]{8}|[0-9a-f]{16})$`)
)

func firewallPackageProof(packages []FirewallPackageEvidence, required bool) bool {
	if !required {
		return len(packages) == 0
	}
	wanted := machine.FirewallPackages()
	if len(packages) != len(wanted) {
		return false
	}
	for i, pkg := range packages {
		if string(pkg.Name) != wanted[i] || !packageVersion.MatchString(string(pkg.Version)) || !packageSigner.MatchString(string(pkg.Signer)) {
			return false
		}
	}
	return true
}
