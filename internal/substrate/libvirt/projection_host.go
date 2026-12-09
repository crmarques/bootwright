package libvirt

import (
	"encoding/json"
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (HostCapability) FieldCoverage() []lifecycle.FieldCoverage {
	observed := []lifecycle.FieldCoverage{
		{Kind: api.Network, Path: "spec.vlan", Class: lifecycle.CoverageObserved},
		{Kind: api.Network, Path: "spec.libvirt.bridge", Class: lifecycle.CoverageObserved},
	}
	for _, field := range []string{"providerRef", "forward", "hostAddressing", "hostAddress", "taggedNetworkRefs", "routedNetworkRefs"} {
		observed = append(observed, lifecycle.FieldCoverage{Kind: api.Network, Path: "spec.libvirt." + field, Class: lifecycle.CoverageUnobserved, Reason: "projector not built"})
	}
	network := slices.DeleteFunc(lifecycle.AuthoredFieldCoverage(api.Network, observed...), func(row lifecycle.FieldCoverage) bool { return row.Path == "spec.libvirt" })
	return lifecycle.AuthoredFieldCoverage(api.InfraProvider, network...)
}

// Project names the observed VLAN and trunk of each owned drifted leg.
func (HostCapability) Project(_ api.Catalog, block reconciliation.Block, evidence json.RawMessage, _ json.RawMessage) ([]lifecycle.Projection, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return nil, err
	}
	observed, err := decodeHostEvidence(evidence, block.RequestDigest)
	if err != nil {
		return nil, err
	}
	var projections []lifecycle.Projection
	for _, entry := range observed.Connections {
		if entry.Role != roleLeg || len(entry.Drift) == 0 {
			continue
		}
		index := slices.IndexFunc(request.Legs, func(leg Leg) bool { return leg.Name == entry.Name })
		if index < 0 {
			return nil, libvirtEvidenceMismatch.Fail("the provider host evidence names a VLAN leg its request does not freeze", "")
		}
		leg := request.Legs[index]
		if !slices.Equal(entry.Drift, shapeDrift(entry, frozenConnection{name: leg.Name, role: roleLeg, device: leg.Device, parent: leg.Trunk, vlan: leg.VLAN})) {
			return nil, libvirtEvidenceMismatch.Fail("the provider host evidence names a drift its observed VLAN leg does not show", "")
		}
		var fields []api.FieldValue
		if slices.Contains(entry.Drift, driftParent) {
			fields = append(fields, api.FieldValue{Name: "libvirt", Value: api.MapValue(api.FieldValue{Name: "bridge", Value: api.StringValue(entry.ObservedParent)})})
		}
		if slices.Contains(entry.Drift, driftVLAN) {
			fields = append(fields, api.FieldValue{Name: "vlan", Value: api.IntegerValue(strconv.Itoa(entry.ObservedVLAN))})
		}
		held := "is held on device " + entry.ObservedDevice + ", not " + leg.Device
		if entry.ObservedDevice == "" {
			held = "is held on a device the host did not report, not " + leg.Device
		}
		projections = append(projections, lifecycle.Projection{
			Kind: api.Network, Name: leg.Network, Observed: api.MapValue(fields...),
			Notes: []string{"network-" + leg.Network + ": its VLAN leg " + leg.Name + " " + held},
		})
	}
	return projections, nil
}
