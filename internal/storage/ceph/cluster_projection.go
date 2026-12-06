package ceph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

const (
	clusterProjectionVersion = "1"
	maxProjectedHosts        = 256
)

type clusterProjectionReading struct {
	Version string               `json:"version"`
	Hosts   []clusterProjectHost `json:"hosts"`
	Image   string               `json:"image"`
}

type clusterProjectHost struct {
	Name     string            `json:"name"`
	Labels   []string          `json:"labels"`
	Location map[string]string `json:"location"`
}

var crushName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

func clusterFieldCoverage(rows []lifecycle.FieldCoverage) []lifecycle.FieldCoverage {
	for _, path := range []string{"spec.services", "spec.image.base", "spec.image.version",
		"spec.topology.nodes[].name", "spec.topology.nodes[].fqdn", "spec.topology.nodes[].labels", "spec.topology.nodes[].location", "spec.topology.nodes[].site"} {
		rows = append(rows, lifecycle.FieldCoverage{Kind: api.CephCluster, Path: path, Class: lifecycle.CoverageObserved})
	}
	for _, field := range []struct{ path, why string }{
		{"spec.topology.nodes[].machineRef", "the Machine reference names desired placement"},
		{"spec.topology.nodes[].fips", "the orchestrator does not report host crypto policy"},
		{"spec.topology.stretch", "placement alone does not prove the stretch configuration"},
		{"spec.release", "the running container identity does not prove the requested release alias"},
	} {
		rows = append(rows, lifecycle.FieldCoverage{Kind: api.CephCluster, Path: field.path, Class: lifecycle.CoverageUnobserved, Reason: field.why})
	}
	rows = lifecycle.AuthoredFieldCoverage(api.CephCluster, rows...)
	return slices.DeleteFunc(rows, func(field lifecycle.FieldCoverage) bool {
		return field.Kind == api.CephCluster && (field.Path == "spec.image" || field.Path == "spec.topology")
	})
}

func clusterProjectionSpec(data json.RawMessage, applied api.Value, request Request) (api.Value, error) {
	reading, err := reconciliation.DecodeEvidence[clusterProjectionReading](data, lifecycle.MaxProjectionReading, "Ceph projection reading")
	if err != nil {
		return api.Value{}, err
	}
	invalid := cephEvidenceMismatch.Fail("the cluster returned an invalid projection reading", "")
	if reading.Version != clusterProjectionVersion || reading.Hosts == nil || len(reading.Hosts) > maxProjectedHosts {
		return api.Value{}, invalid
	}
	authored, authoredNames, taken := map[string]api.Value{}, map[string]bool{}, map[string]bool{}
	for _, node := range applied.Get("topology", "nodes").Items() {
		name := node.Get("name").Text()
		authored[cephcluster.NativeHostname(node)] = node
		authoredNames[name], taken[name] = true, true
	}
	for _, host := range reading.Hosts {
		taken[host.Name] = true
	}
	frozen := map[string]Host{}
	for _, host := range request.Hosts {
		frozen[host.Name] = host
	}
	names := map[string]bool{}
	nodes := make([]api.Value, 0, len(reading.Hosts))
	for _, host := range reading.Hosts {
		if !api.ValidLexical(api.LexicalDNS, host.Name) || names[host.Name] {
			return api.Value{}, invalid
		}
		names[host.Name] = true
		node := authored[host.Name]
		name := projectedHostName(host.Name, node, authoredNames)
		if name != host.Name && name != node.Get("name").Text() && taken[name] {
			return api.Value{}, invalid
		}
		taken[name] = true
		fields, valid := projectedHostFields(name, host, node, frozen[host.Name], request)
		if !valid {
			return api.Value{}, invalid
		}
		nodes = append(nodes, api.MapValue(fields...))
	}
	fields := []api.FieldValue{{Name: "topology", Value: api.MapValue(api.FieldValue{Name: "nodes", Value: api.ListValue(nodes...)})}}
	image, valid := projectedClusterImage(reading.Image, applied.Get("image"))
	if !valid {
		return api.Value{}, invalid
	}
	if image.Present() {
		fields = append(fields, api.FieldValue{Name: "image", Value: image})
	}
	return api.MapValue(fields...), nil
}

func projectedHostName(native string, node api.Value, authoredNames map[string]bool) string {
	if name := node.Get("name").Text(); name != "" {
		return name
	}
	if api.ValidLexical(api.LexicalName, native) && !authoredNames[native] {
		return native
	}
	sum := sha256.Sum256([]byte(native))
	return label(native, 54, "host") + "-" + hex.EncodeToString(sum[:])[:8]
}

func projectedHostFields(name string, read clusterProjectHost, authored api.Value, frozen Host, request Request) ([]api.FieldValue, bool) {
	fields := []api.FieldValue{{Name: "name", Value: api.StringValue(name)}}
	if authored.Has("fqdn") || !authored.Present() && strings.Contains(read.Name, ".") {
		fields = append(fields, api.FieldValue{Name: "fqdn", Value: api.StringValue(read.Name)})
	}
	if len(read.Labels) > 256 || len(read.Location) > 32 {
		return nil, false
	}
	if read.Labels != nil {
		labels := make([]api.Value, 0, len(read.Labels))
		seen := map[string]bool{}
		for _, label := range read.Labels {
			if seen[label] || !api.ValidLexical(api.LexicalCephHostLabel, label) {
				return nil, false
			}
			seen[label] = true
			labels = append(labels, api.StringValue(label))
		}
		if len(labels) != 0 || authored.Has("labels") {
			fields = append(fields, api.FieldValue{Name: "labels", Value: api.ListValue(labels...)})
		}
	}
	var locations []api.FieldValue
	for _, key := range slices.Sorted(maps.Keys(read.Location)) {
		value := read.Location[key]
		if !crushName.MatchString(key) || !crushName.MatchString(value) {
			return nil, false
		}
		authoredLocation := authored.Has("location", key)
		if request.Stretch != nil && key == request.Stretch.FailureDomain {
			if !api.ValidLexical(api.LexicalName, value) {
				return nil, false
			}
			if authored.Has("site") || value != frozen.Location[key] {
				fields = append(fields, api.FieldValue{Name: "site", Value: api.StringValue(value)})
			}
			if !authoredLocation {
				continue
			}
		}
		if authoredLocation || value != frozen.Location[key] {
			locations = append(locations, api.FieldValue{Name: key, Value: api.StringValue(value)})
		}
	}
	if len(locations) != 0 || read.Location != nil && authored.Has("location") {
		fields = append(fields, api.FieldValue{Name: "location", Value: api.MapValue(locations...)})
	}
	return fields, true
}

func projectedClusterImage(reference string, authored api.Value) (api.Value, bool) {
	if reference == "" {
		return api.Value{}, true
	}
	base, version, digest := strings.Cut(reference, "@")
	if !digest {
		slash := strings.LastIndexByte(reference, '/')
		tag := strings.LastIndexByte(reference, ':')
		if tag > slash {
			base, version = reference[:tag], reference[tag+1:]
		}
	}
	if version == "" || !api.ValidLexical(api.LexicalRegistryBase, base) || !api.ValidLexical(api.LexicalImageVersion, version) ||
		digest && !strings.HasPrefix(version, "sha256:") {
		return api.Value{}, false
	}
	fields := []api.FieldValue{{Name: "base", Value: api.StringValue(base)}}
	if !digest || strings.HasPrefix(authored.Get("version").Text(), "sha256:") {
		fields = append(fields, api.FieldValue{Name: "version", Value: api.StringValue(version)})
	}
	return api.MapValue(fields...), true
}
