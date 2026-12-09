package machine

import (
	"net/netip"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Exposure string

const (
	ExposureHostControl Exposure = "host-control"
	ExposureAuthBypass  Exposure = "auth-bypass"
	ExposureBearerToken Exposure = "bearer-token"
	ExposureService     Exposure = "service"
)

type OpenReason string

const (
	OpenPublicContent   OpenReason = "public-content"
	OpenBootClients     OpenReason = "boot-clients"
	OpenAnyObjectClient OpenReason = "any-object-client"
	OpenOperatorAccess  OpenReason = "operator-access"
)

func (e Exposure) Valid() bool {
	return slices.Contains([]Exposure{ExposureHostControl, ExposureAuthBypass, ExposureBearerToken, ExposureService}, e)
}

func (r OpenReason) Valid() bool {
	return slices.Contains([]OpenReason{OpenPublicContent, OpenBootClients, OpenAnyObjectClient, OpenOperatorAccess}, r)
}

// ListenerSources sorts client prefixes into the SSH source form and bound; a
// zero-length prefix admits a whole family and is refused.
func ListenerSources(sources []string) ([]string, bool) {
	if len(sources) == 0 || len(sources) > MaxSSHSources {
		return nil, false
	}
	canonical := make([]string, 0, len(sources))
	for _, source := range sources {
		prefix, err := netip.ParsePrefix(source)
		if err != nil || prefix != prefix.Masked() || prefix.Addr().Is4In6() || prefix.Addr().Zone() != "" || prefix.Bits() == 0 {
			return nil, false
		}
		canonical = append(canonical, prefix.String())
	}
	slices.Sort(canonical)
	return slices.Compact(canonical), true
}

type ListenerRestriction struct {
	Machine   string   `json:"machine"`
	Port      int      `json:"port"`
	Publisher string   `json:"publisher"`
	Sources   []string `json:"sources"`
}

func FirewallBlockID(machine string) string {
	return reconciliation.BlockIdentity("os-firewall-", machine)
}
