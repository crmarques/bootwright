package providers

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

const fixedReceipt = "CephDeclared"

const signOnGroup = "spec.access.dashboard.oidc"

// CEPH-96: the groups of fields that the driver cannot change in place, as
// digests that order does not move. The enable_auth of a mgmt-gateway
// document stays out: only a sign-on addition sets it (CEPH-95).
func fixedGroups(s *api.CephClusterSpec) map[string]string {
	hosts := slices.Clone(s.Topology.Hosts)
	for i := range hosts {
		hosts[i].Hostname = ""
		hosts[i].Labels = slices.Sorted(slices.Values(hosts[i].Labels))
	}
	slices.SortFunc(hosts, func(a, b api.CephHost) int { return strings.Compare(a.MachineRef, b.MachineRef) })
	secrets := slices.Clone(s.Orchestration.ServiceSecrets)
	slices.SortFunc(secrets, func(a, b api.CephServiceSecret) int {
		return strings.Compare(a.ServiceRef+" "+a.Path, b.ServiceRef+" "+b.Path)
	})
	services := map[string]any{}
	for i, doc := range s.Orchestration.Services {
		typ, _ := doc["service_type"].(string)
		key := typ
		if id, _ := doc["service_id"].(string); id != "" {
			key += "." + id
		}
		if _, held := services[key]; held {
			key = fmt.Sprintf("%s#%d", key, i)
		}
		if spec, ok := doc["spec"].(map[string]any); ok && typ == "mgmt-gateway" {
			doc = maps.Clone(doc)
			spec = maps.Clone(spec)
			delete(spec, "enable_auth")
			doc["spec"] = spec
		}
		services[key] = doc
	}
	var signOn *api.CephOIDC
	if o := s.Access.Dashboard.OIDC; o != nil {
		held := *o
		held.Suspended = nil
		signOn = &held
	}
	return map[string]string{
		"spec.sources":                      digest(s.Sources),
		"spec.auxiliaryImages":              digest(s.AuxiliaryImages),
		"spec.networking.egressProfileRef":  digest(s.Networking.EgressProfileRef),
		"spec.access.ssh":                   digest(s.Access.SSH),
		"spec.access.grafanaRef":            digest(s.Access.GrafanaRef),
		"spec.topology.hosts":               digest(hosts),
		"spec.orchestration.services":       digest(services),
		"spec.orchestration.serviceSecrets": digest(secrets),
		signOnGroup:                         digest(signOn),
	}
}

func (d cephInstall) fixedSpec() *api.CephClusterSpec {
	return d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
}

func (d cephInstall) fixedReceipts(fsid string) []engine.Receipt {
	groups := fixedGroups(d.fixedSpec())
	var out []engine.Receipt
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		out = append(out, engine.Receipt{Kind: fixedReceipt, Name: name, UID: groups[name], Basis: fsid})
	}
	return out
}

// CEPH-52, CEPH-96: a record without the digests takes the declaration as
// its baseline; a sign-on may be added where none was recorded.
func (d cephInstall) fixedChange(r engine.Record) (engine.Observation, error) {
	groups := fixedGroups(d.fixedSpec())
	_, signed := recordedSignOn(r)
	absent := digest((*api.CephOIDC)(nil))
	for _, p := range r.Receipts {
		declared, ok := groups[p.Name]
		if p.Kind != fixedReceipt || !ok || declared == p.UID {
			continue
		}
		if p.Name == signOnGroup && p.UID == absent && !signed {
			continue
		}
		note := p.Name + " of CephCluster/" + d.cluster + " changed after the build and cannot change in place"
		return engine.Observation{Note: note}, diagnostics.ErrCephChangeUnsupported
	}
	return engine.Observation{}, nil
}
