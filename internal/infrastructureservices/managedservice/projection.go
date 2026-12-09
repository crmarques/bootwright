package managedservice

import (
	"cmp"
	"encoding/json"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type serviceProjectionReading struct {
	Version  string          `json:"version"`
	Image    string          `json:"image"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

var serviceSettingPaths = map[api.Kind][]string{
	api.ArtifactServer: {"tls.minVersion"},
	api.DNSServer:      {"forwardZones", "forwarders"},
	api.NTPServer:      {"upstreamSources"},
	api.Proxy:          {"allowedDestinations"},
	api.Registry:       {"tls.minVersion"},
}

func serviceFieldCoverage(kind api.Kind) []lifecycle.FieldCoverage {
	listenerCheck := servicePostconditionUnmet.Code
	if kind == api.ArtifactServer {
		listenerCheck = "artifact.listeners-mismatch"
	}
	rows := []lifecycle.FieldCoverage{
		{Kind: kind, Path: "spec.image.local", Class: lifecycle.CoverageObserved},
		{Kind: kind, Path: "spec.image.public", Class: lifecycle.CoverageObserved},
		{Kind: kind, Path: "spec.bindAddress", Class: lifecycle.CoverageProved, ExplicitAddress: true,
			Check: listenerCheck, Reason: "the service probes its explicit bind address when one is declared"},
	}
	if kind == api.ArtifactServer {
		for _, field := range []string{"name", "port", "protocol"} {
			rows = append(rows, lifecycle.FieldCoverage{
				Kind: kind, Path: "spec.listeners[]." + field, Class: lifecycle.CoverageProved, EveryEntry: true,
				Check: listenerCheck, Reason: "each declared listener must answer on its frozen port and protocol",
			})
		}
	} else {
		rows = append(rows, lifecycle.FieldCoverage{Kind: kind, Path: "spec.port", Class: lifecycle.CoverageProved,
			Check: servicePostconditionUnmet.Code, Reason: "each required probe must answer on the declared port"})
	}
	for _, path := range serviceSettingPaths[kind] {
		rows = append(rows, lifecycle.FieldCoverage{Kind: kind, Path: "spec." + path, Class: lifecycle.CoverageObserved})
	}
	rows = lifecycle.AuthoredFieldCoverage(kind, rows...)
	if kind == api.ArtifactServer || kind == api.Registry {
		rows = append(rows, lifecycle.FieldCoverage{Kind: kind, Path: "spec.tls.secretRef", Class: lifecycle.CoverageUnobserved,
			Reason: "the certificate reference names bound Secret material"})
	}
	return slices.DeleteFunc(rows, func(row lifecycle.FieldCoverage) bool {
		return row.Path == "spec.image" || row.Path == "spec.tls" || row.Path == "spec.listeners"
	})
}

func (s Service[R, E]) Project(applied api.Catalog, block reconciliation.Block, evidence, projected json.RawMessage) ([]lifecycle.Projection, error) {
	if len(projected) == 0 {
		return nil, nil
	}
	reading, err := reconciliation.DecodeEvidence[serviceProjectionReading](projected, lifecycle.MaxProjectionReading, "managed service projection reading")
	if err != nil {
		return nil, err
	}
	proof, err := decodeEvidence[E](s.port.Noun, evidence)
	if err != nil {
		return nil, err
	}
	request, err := s.decode(block, "")
	if err != nil {
		return nil, err
	}
	kind := api.Kind(s.port.Kind)
	object, found := applied.Find(kind, block.Object)
	observed := proof.Observed()
	if reading.Version != "1" || !found || string(observed.Request) != block.RequestDigest ||
		observed.Unit != "active" || !observed.Container.Equal(reading.Image) || observed.Absent || !api.ValidLexical(api.LexicalImage, reading.Image) {
		return nil, serviceEvidenceMismatch.Fail("the live managed service reading does not match its running container", "")
	}
	fields, notes := projectedServiceImage(applied, object, request.Frame(), reading.Image)
	if len(reading.Settings) != 0 {
		if !observed.StartedAfterFiles || reading.Image != request.Frame().Image {
			return nil, serviceEvidenceMismatch.Fail("the live managed service settings do not match the container's startup files", "")
		}
		settings, err := projectedServiceSettings(kind, object.Spec(), reading.Settings)
		if err != nil {
			return nil, err
		}
		fields = append(fields, settings...)
	}
	if len(fields) == 0 && len(notes) == 0 {
		return nil, nil
	}
	return []lifecycle.Projection{{Kind: kind, Name: object.Name(), Observed: api.MapValue(fields...), Notes: notes}}, nil
}

func projectedServiceImage(catalog api.Catalog, object api.Object, frame Frame, running string) ([]api.FieldValue, []string) {
	authored := object.Spec().Get("image")
	path, value := "", running
	if local := authored.Get("local"); local.Present() {
		if local.Text() == frame.Image {
			path = "local"
		}
	} else if public := authored.Get("public").Text(); public != "" {
		selected, mirror := MirroredImage(catalog, public, ServiceConsumer(object))
		if selected == frame.Image {
			switch {
			case frame.ImageSource == nil && mirror == nil:
				path = "public"
			case frame.ImageSource != nil && mirror != nil && running == frame.Image:
				path, value = "public", public
			}
		}
	}
	if path != "" {
		return []api.FieldValue{{Name: "image", Value: api.MapValue(api.FieldValue{Name: path, Value: api.StringValue(value)})}}, nil
	}
	if running != frame.Image {
		note := "the running image is " + running
		if len(note) > 200 {
			note = "the running image differs from the frozen image"
		}
		return nil, []string{note}
	}
	return nil, nil
}

func projectedServiceSettings(kind api.Kind, authored api.Value, data json.RawMessage) ([]api.FieldValue, error) {
	switch kind {
	case api.DNSServer:
		return projectedDNSSettings(authored, data)
	case api.NTPServer:
		return projectedStringSetting(authored, data, "upstreamSources", api.LexicalHost)
	case api.Proxy:
		return projectedStringSetting(authored, data, "allowedDestinations", api.LexicalProxyDestination)
	case api.ArtifactServer, api.Registry:
		type tlsSetting struct {
			Minimum string `json:"minVersion"`
		}
		read, err := reconciliation.DecodeEvidence[tlsSetting](data, lifecycle.MaxProjectionReading, "managed TLS settings")
		if err != nil {
			return nil, err
		}
		if read.Minimum != "TLSv1.2" && read.Minimum != "TLSv1.3" {
			return nil, serviceEvidenceMismatch.Fail("the live reading names an unsupported minimum TLS version", "")
		}
		if read.Minimum == "TLSv1.2" && !authored.Has("tls", "minVersion") {
			return nil, nil
		}
		return []api.FieldValue{{Name: "tls", Value: api.MapValue(api.FieldValue{Name: "minVersion", Value: api.StringValue(read.Minimum)})}}, nil
	}
	return nil, serviceEvidenceMismatch.Fail("the live reading names settings this service does not observe", "")
}

func projectedDNSSettings(authored api.Value, data json.RawMessage) ([]api.FieldValue, error) {
	type dnsSettings struct {
		Forwarders   []string      `json:"forwarders"`
		ForwardZones []ForwardZone `json:"forwardZones"`
	}
	read, err := reconciliation.DecodeEvidence[dnsSettings](data, lifecycle.MaxProjectionReading, "managed DNS settings")
	if err != nil {
		return nil, err
	}
	forwarders, valid := projectedServiceStrings(read.Forwarders, api.LexicalIP)
	if !valid || read.ForwardZones == nil || len(read.ForwardZones) > 128 {
		return nil, serviceEvidenceMismatch.Fail("the live DNS reading names invalid forwarding settings", "")
	}
	zones := make([]api.Value, 0, len(read.ForwardZones))
	seen := map[string]bool{}
	for _, zone := range read.ForwardZones {
		targets, valid := projectedServiceStrings(zone.Forwarders, api.LexicalIP)
		if !valid || len(targets.Items()) == 0 || !api.ValidLexical(api.LexicalDNS, zone.Domain) || seen[zone.Domain] {
			return nil, serviceEvidenceMismatch.Fail("the live DNS reading names an invalid forward zone", "")
		}
		seen[zone.Domain] = true
		zones = append(zones, api.MapValue(
			api.FieldValue{Name: "domain", Value: api.StringValue(zone.Domain)},
			api.FieldValue{Name: "forwarders", Value: targets},
		))
	}
	declared := map[string]int{}
	for index, zone := range authored.Get("forwardZones").Items() {
		declared[zone.Get("domain").Text()] = index + 1
	}
	slices.SortStableFunc(zones, func(a, b api.Value) int {
		rank := func(zone api.Value) int {
			if index := declared[zone.Get("domain").Text()]; index != 0 {
				return index
			}
			return len(declared) + 1
		}
		return cmp.Compare(rank(a), rank(b))
	})
	var fields []api.FieldValue
	if len(read.Forwarders) != 0 || authored.Has("forwarders") {
		fields = append(fields, api.FieldValue{Name: "forwarders", Value: forwarders})
	}
	if len(zones) != 0 || authored.Has("forwardZones") {
		fields = append(fields, api.FieldValue{Name: "forwardZones", Value: api.ListValue(zones...)})
	}
	return fields, nil
}

func projectedStringSetting(authored api.Value, data json.RawMessage, field string, rule api.LexicalRule) ([]api.FieldValue, error) {
	read, err := reconciliation.DecodeEvidence[map[string][]string](data, lifecycle.MaxProjectionReading, "managed service settings")
	if err != nil {
		return nil, err
	}
	list, valid := projectedServiceStrings(read[field], rule)
	if len(read) != 1 || !valid {
		return nil, serviceEvidenceMismatch.Fail("the live reading names invalid service settings", "")
	}
	if list.Len() == 0 && !authored.Has(field) {
		return nil, nil
	}
	return []api.FieldValue{{Name: field, Value: list}}, nil
}

func projectedServiceStrings(values []string, rule api.LexicalRule) (api.Value, bool) {
	if values == nil || len(values) > 256 {
		return api.Value{}, false
	}
	seen := map[string]bool{}
	items := make([]api.Value, 0, len(values))
	for _, value := range values {
		if seen[value] || !api.ValidLexical(rule, value) {
			return api.Value{}, false
		}
		seen[value] = true
		items = append(items, api.StringValue(value))
	}
	return api.ListValue(items...), true
}
