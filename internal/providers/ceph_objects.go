package providers

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

func objectDependencies(resource api.Object) []string {
	switch s := resource.Spec.(type) {
	case *api.CephObjectUserSpec:
		return []string{"CephObjectGateway/" + s.ObjectGatewayRef}
	case *api.CephObjectBucketSpec:
		return []string{"CephObjectGateway/" + s.ObjectGatewayRef, "CephObjectUser/" + s.OwnerRef}
	}
	return nil
}

func fitsObjectKey(data []byte) bool {
	if len(data) < 1 || len(data) > 128 {
		return false
	}
	for _, c := range data {
		if c < '!' || c > '~' || c == '&' || c == '<' || c == '>' {
			return false
		}
	}
	return true
}

func (d storage) endpointName(name string, gateway *api.CephObjectGatewaySpec) string {
	domains := d.environment().Domains
	return gateway.EndpointName(name, cmp.Or(domains.Clusters, domains.Base))
}

func objectScope(name, gateway string, g *api.CephObjectGatewaySpec) object {
	return object{"name": name, "gateway": gateway, "realm": g.Realm, "zoneGroup": g.ZoneGroup, "zone": g.Zone}
}

func (d storage) objectUser(l cephLayout, name string, s *api.CephObjectUserSpec) (nativeUnit, error) {
	g, ok := d.index["CephObjectGateway/"+s.ObjectGatewayRef].Spec.(*api.CephObjectGatewaySpec)
	if !ok || g.ClusterRef != d.cluster || s.ClusterRef != d.cluster || s.AccessKeyRef == "" {
		return nativeUnit{}, unverifiedCeph
	}
	body := objectScope(name, s.ObjectGatewayRef, g)
	body["displayName"] = cmp.Or(s.DisplayName, name)
	u := l.unit("object-user", body)
	u.bindings["objectAccessKey"] = secretLeaf{s.AccessKeyRef, "username"}
	u.bindings["objectSecretKey"] = secretLeaf{s.AccessKeyRef, "password"}
	return u, nil
}

// An ingress belongs to its backend regardless of its own service ID.
func (l cephLayout) rgwIngress(backend string) []string {
	var names []string
	for name, doc := range l.docs {
		if doc["service_type"] == "ingress" && pathValue(doc, "spec.backend_service") == backend && pathValue(doc, "spec.keepalive_only") != true {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (d storage) objectBucket(l cephLayout, name string, s *api.CephObjectBucketSpec) (nativeUnit, error) {
	g, ok := d.index["CephObjectGateway/"+s.ObjectGatewayRef].Spec.(*api.CephObjectGatewaySpec)
	owner, found := d.index["CephObjectUser/"+s.OwnerRef].Spec.(*api.CephObjectUserSpec)
	if !ok || !found || owner.ObjectGatewayRef != s.ObjectGatewayRef || owner.ClusterRef != d.cluster || g.ClusterRef != d.cluster || s.ClusterRef != d.cluster {
		return nativeUnit{}, unverifiedCeph
	}
	service, field := g.ServiceRef, "spec.rgw_frontend_port"
	fronts := l.rgwIngress(g.ServiceRef)
	if len(fronts) > 1 {
		return nativeUnit{}, unverifiedCeph
	}
	if len(fronts) == 1 {
		service, field = fronts[0], "spec.frontend_port"
	}
	port := pathValue(l.docs[service], field)
	if port == nil && service == g.ServiceRef {
		port = 443
	}
	if port == nil || pathValue(l.docs[service], "spec.ssl") != true {
		return nativeUnit{}, unverifiedCeph
	}
	body := objectScope(name, s.ObjectGatewayRef, g)
	body["backend"], body["owner"], body["port"] = g.ServiceRef, s.OwnerRef, port
	body["endpoint"], body["policy"] = d.endpointName(s.ObjectGatewayRef, g), ""
	if s.Policy != nil {
		data, err := json.Marshal(s.Policy)
		if err != nil {
			return nativeUnit{}, unverifiedCeph
		}
		body["policy"] = string(data)
	}
	u := l.unit("object-bucket", body)
	cluster := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	for _, b := range cluster.Orchestration.ServiceSecrets {
		if b.ServiceRef == service && b.Path == "/spec/ssl_cert" {
			if b.Part != "tls.crt" || body["certificateRef"] != nil {
				return nativeUnit{}, unverifiedCeph
			}
			body["certificateRef"] = b.SecretRef
			u.bindings["gatewayCertificate"] = secretLeaf{b.SecretRef, b.Part}
			u.bindings["gatewayCA"] = secretLeaf{b.SecretRef, "ca.crt"}
		}
	}
	if body["certificateRef"] == nil {
		return nativeUnit{}, unverifiedCeph
	}
	return u, nil
}

// Keep the last verified mutable field separate from native identity.
// The scope covers the entire immutable request and credential reference.
type objectChange struct {
	member string
	config engine.Receipt
}

func (j cephJob) objectChange() objectChange {
	if len(j.units) != 1 {
		return objectChange{}
	}
	unit := j.units[0]
	member, field := "objectUser", "displayName"
	switch unit.request["action"] {
	case "rbd", "subvolume":
		member, field = textField(unit.request, "action"), "sizeBytes"
	case "object-user":
	case "object-bucket":
		member, field = "objectBucket", "policy"
	default:
		return objectChange{}
	}
	scope := maps.Clone(unit.request)
	body := maps.Clone(scope[member].(object))
	value := fmt.Sprint(body[field])
	delete(body, field)
	delete(body, "previous")
	scope[member] = body
	if field == "sizeBytes" {
		return objectChange{member, engine.Receipt{Kind: "CephCapacity", Name: field, UID: value, Basis: digest(scope)}}
	}
	ref := unit.bindings["objectAccessKey"].ref
	return objectChange{member, engine.Receipt{Kind: "CephObjectConfig", Name: field, UID: fmt.Sprintf("%x", sha256.Sum256([]byte(value))), Basis: digest([]any{scope, ref})}}
}

func (c objectChange) prior(r engine.Record) bool {
	n := len(r.Receipts) - 1
	if c.member == "" || n < 1 || r.Receipts[0].Kind != "CephResource" || r.Identity != digest(r.Receipts[:n]) {
		return false
	}
	if c.member == "subvolume" {
		if n != 2 || r.Receipts[1].Kind != "CephPath" || r.Receipts[1].UID != r.Receipts[0].UID || r.Receipts[1].Basis != r.Receipts[0].Basis {
			return false
		}
	} else if n != 1 {
		return false
	}
	prev := r.Receipts[n]
	return prev.Kind == c.config.Kind && prev.Name == c.config.Name && prev.Basis == c.config.Basis && prev.UID != ""
}

func (c objectChange) pending(live object, r engine.Record, pin string) bool {
	if c.member == "" || live["objectPending"] != true || live["partial"] != true || live["exists"] != true || live["removed"] != false || live["health"] == "HEALTH_ERR" || r.ApprovedPin != pin || r.Outcome == "done" {
		return false
	}
	return len(r.Receipts) == 0 || c.prior(r) && textField(live, "resource.id") == r.Receipts[0].UID
}

func (c objectChange) previous(r engine.Record) string { return r.Receipts[len(r.Receipts)-1].UID }

var changeNotPossible = diagnostics.ErrCephChangeNotPossible

func (c objectChange) allowed(r engine.Record) error {
	if c.config.Kind != "CephCapacity" {
		return nil
	}
	old, err := strconv.ParseInt(c.previous(r), 10, 64)
	size, e := strconv.ParseInt(c.config.UID, 10, 64)
	if err != nil || e != nil || old < 0 || size < 0 {
		return unverifiedCeph
	}
	if c.member == "rbd" && size < old {
		return changeNotPossible
	}
	return nil
}

func (c objectChange) authorize(j cephJob, r engine.Record) error {
	if c.member == "" || len(r.Receipts) == 0 {
		return nil
	}
	if !c.prior(r) {
		return unverifiedCeph
	}
	if err := c.allowed(r); err != nil {
		return err
	}
	j.units[0].request[c.member].(object)["previous"] = object{"id": r.Receipts[0].UID, "config": c.previous(r)}
	return nil
}

func (c objectChange) observe(id string, live object, result engine.Observation, r engine.Record) (engine.Observation, error) {
	prior := r
	if len(r.Receipts) > 0 {
		if !c.prior(r) {
			return engine.Observation{}, unverifiedCeph
		}
		if err := c.allowed(r); err != nil {
			return engine.Observation{}, err
		}
		prior.Receipts = r.Receipts[:len(r.Receipts)-1]
	}
	obs, err := resourceEvidence(id, live, result, prior)
	if err != nil || obs.State != "present" {
		return obs, err
	}
	observed := textField(live, "objectConfig")
	if c.config.Kind == "CephCapacity" {
		observed = textField(live, "capacityBytes")
		if live["resizePending"] == true && (r.Outcome == "done" || !c.prior(r) || observed != c.previous(r) || observed == c.config.UID) {
			return engine.Observation{}, unverifiedCeph
		}
	}
	if observed != c.config.UID {
		if !c.prior(r) || observed != c.previous(r) {
			return engine.Observation{}, unverifiedCeph
		}
		if r.Outcome != "done" {
			return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: result.Pin}, nil
		}
		obs.Verified = false
		obs.LiveDrift = true
		obs.Note = "Change " + c.config.Name + " on " + id
		return obs, nil
	}
	if c.prior(r) && r.Outcome == "done" && observed != c.previous(r) {
		return engine.Observation{}, unverifiedCeph
	}
	obs.Receipts = append(obs.Receipts, c.config)
	return obs, nil
}
