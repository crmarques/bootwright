package providers

import (
	"cmp"
	"context"

	"errors"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/runner"
)

type cephRunner interface {
	CephDaemons(context.Context, runner.SSH, string) ([]byte, error)
}

var unverifiedCeph = errors.New("unverified Ceph identity or layout")

type storage struct {
	*runtime
	run     cephRunner
	cluster string
}

// Each FSID belongs to at most one replication relationship. Both
// endpoints share one execution lock for the entire operation.
func (d storage) ExclusiveResource() string {
	for _, o := range d.index {
		if pair, ok := o.Spec.(*api.CephReplicationSpec); ok && pair.PeerClusterRef == d.cluster {
			return "ceph/" + pair.ClusterRef
		}
	}
	return "ceph/" + d.cluster
}

func (d storage) poolName(ref string) string {
	if ref == "" {
		return ""
	}
	s, ok := d.index["CephPool/"+ref].Spec.(*api.CephPoolSpec)
	if !ok || s.ClusterRef != d.cluster {
		return ""
	}
	return cmp.Or(s.NativeName, ref)
}

func replicated(r *api.CephReplicated) (int, int) {
	if r == nil {
		return 3, 2
	}
	return orDefault(r.Size, 3), orDefault(r.MinSize, 2)
}

func (d storage) poolUnit(l cephLayout, name string, s *api.CephPoolSpec) (nativeUnit, error) {
	rule := textField(l.core, "stretch.rule")
	size, minimum := replicated(s.Replicated)
	if rule != "" {
		size, minimum = 4, 2
	} else {
		rule = "replicated_rule"
	}
	if s.PlacementPolicyRef != "" {
		policy, ok := d.index["CephPlacementPolicy/"+s.PlacementPolicyRef].Spec.(*api.CephPlacementPolicySpec)
		if !ok || policy.ClusterRef != d.cluster {
			return nativeUnit{}, unverifiedCeph
		}
		rule = s.PlacementPolicyRef
		size, minimum = replicated(policy.Replicated)
	}
	pool := cmp.Or(s.NativeName, name)
	app, fs := s.Role, ""
	if strings.HasPrefix(s.Role, "cephfs") {
		app = "cephfs"
		for _, o := range d.index {
			spec, ok := o.Spec.(*api.CephFilesystemSpec)
			if !ok || spec.ClusterRef != d.cluster {
				continue
			}
			if spec.MetadataPoolRef == name || spec.DefaultDataPoolRef == name || slices.Contains(spec.AdditionalDataPoolRefs, name) {
				if fs != "" {
					return nativeUnit{}, unverifiedCeph
				}
				fs = o.Metadata.Name
			}
		}
	}
	a := orDefault(s.Autoscale, api.CephAutoscale{})
	q := orDefault(s.Quota, api.CephQuota{})
	compression := orDefault(s.Compression, api.CephCompression{})
	ratio := ""
	if a.TargetSizeRatio != nil {
		ratio = strconv.FormatFloat(*a.TargetSizeRatio, 'f', -1, 64)
	}
	autoscale := object{"mode": cmp.Or(a.Mode, "on"), "targetRatio": ratio, "targetBytes": 0, "minPGs": orDefault(a.PGNumMin, 0), "maxPGs": 0, "bulk": orDefault(a.Bulk, false)}
	body := object{
		"name": pool, "role": s.Role, "application": app, "filesystem": fs, "crushRule": rule, "type": "replicated", "size": size, "minSize": minimum,
		"autoscale": autoscale, "overwrites": false, "pgNum": max(1, orDefault(a.PGNumMin, 0)),
		"quota":       object{"maxBytes": orDefault(q.MaxBytes, 0), "maxObjects": orDefault(q.MaxObjects, 0)},
		"compression": object{"mode": compression.Mode, "algorithm": compression.Algorithm, "maxBlob": 0, "minBlob": 0, "requiredRatio": ""},
	}
	if pool != name {
		body["object"] = name
	}
	if ec := s.Erasure; ec != nil {
		body["crushRule"], body["type"] = pool, "erasure"
		body["size"], body["minSize"] = ec.DataChunks+ec.CodingChunks, ec.DataChunks+min(1, ec.CodingChunks-1)
		body["overwrites"] = s.Role == "rbd" || s.Role == "cephfsData"
		body["erasure"] = object{
			"dataChunks": ec.DataChunks, "codingChunks": ec.CodingChunks, "plugin": cmp.Or(ec.Plugin, "isa"), "deviceClass": ec.CrushDeviceClass,
			"profile": pool, "profileDefaults": object{}, "failureDomain": "host", "root": "default", "stripeUnit": orDefault(ec.StripeUnit, 4096), "technique": "reed_sol_van",
		}
	}
	return l.unit("pool", body), nil
}

func (d storage) resourceUnit(l cephLayout, o api.Object) (nativeUnit, error) {
	name := o.Metadata.Name
	switch s := o.Spec.(type) {
	case *api.CephSMBResourceSpec:
		return d.smbUnit(l, name, s)
	case *api.CephNFSExportSpec:
		return d.nfsExport(l, name, s)
	case *api.CephNVMeoFSubsystemSpec:
		return d.subsystem(l, name, s)
	case *api.CephClientSpec:
		return d.clientUnit(l, name, s)
	case *api.CephPoolSpec:
		return d.poolUnit(l, name, s)
	case *api.CephPlacementPolicySpec:
		size, _ := replicated(s.Replicated)
		return l.unit("policy", object{"name": name, "rule": name, "root": "default", "deviceClass": s.CrushDeviceClass, "failureDomain": "host", "size": size}), nil
	case *api.CephRBDImageSpec:
		features := []string{}
		for _, feature := range []string{"layering", "exclusive-lock", "object-map", "fast-diff", "deep-flatten", "journaling"} {
			if slices.Contains(s.Features, feature) {
				features = append(features, feature)
			}
		}
		ref := s.SeparateDataPool()
		pool, data := d.poolName(s.PoolRef), d.poolName(ref)
		if pool == "" || ref != "" && data == "" {
			return nativeUnit{}, unverifiedCeph
		}
		return l.unit("rbd", object{"name": name, "pool": pool, "dataPool": data, "sizeBytes": s.SizeBytes, "features": features}), nil
	case *api.CephFilesystemSpec:
		return d.filesystemUnit(l, name, s)
	case *api.CephSubvolumeSpec:
		return d.subvolumeUnit(l, name, s)
	case *api.CephObjectGatewaySpec:
		return d.gateway(l, name, s)
	case *api.CephObjectUserSpec:
		return d.objectUser(l, name, s)
	case *api.CephObjectBucketSpec:
		return d.objectBucket(l, name, s)
	}
	return nativeUnit{}, unverifiedCeph
}

func cephClusterRef(o api.Object) string {
	switch s := o.Spec.(type) {
	case *api.CephNFSExportSpec:
		return s.ClusterRef
	case *api.CephSMBResourceSpec:
		return s.ClusterRef
	case *api.CephNVMeoFSubsystemSpec:
		return s.ClusterRef
	case *api.CephClientSpec:
		return s.ClusterRef
	case *api.CephObjectGatewaySpec:
		return s.ClusterRef
	case *api.CephObjectUserSpec:
		return s.ClusterRef
	case *api.CephObjectBucketSpec:
		return s.ClusterRef
	case *api.CephPoolSpec:
		return s.ClusterRef
	case *api.CephFilesystemSpec:
		return s.ClusterRef
	case *api.CephRBDImageSpec:
		return s.ClusterRef
	case *api.CephSubvolumeSpec:
		return s.ClusterRef
	case *api.CephPlacementPolicySpec:
		return s.ClusterRef
	}
	return ""
}
