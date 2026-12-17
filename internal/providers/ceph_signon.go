package providers

import (
	"context"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/engine"
)

const signOnReceipt = "CephSignOn"

func unitType(u nativeUnit) string {
	service, _ := u.request["service"].(object)
	return textField(service, "type")
}

func (j cephJob) unitOf(kind string) int {
	return slices.IndexFunc(j.units, func(u nativeUnit) bool { return unitType(u) == kind })
}

func recordedSignOn(r engine.Record) (engine.Receipt, bool) {
	at := slices.IndexFunc(r.Receipts, func(p engine.Receipt) bool { return p.Kind == signOnReceipt })
	if at < 0 {
		return engine.Receipt{}, false
	}
	return r.Receipts[at], true
}

// CEPH-95: the units of the same job without its sign-on, one candidate per
// value the gateway document may have held for enable_auth before.
func (j cephJob) unsigned(pin string) ([]nativeUnit, bool) {
	sign, gateway := j.unitOf("oauth2-proxy"), j.unitOf("mgmt-gateway")
	if sign < 0 || gateway < 0 {
		return nil, false
	}
	for _, auth := range []any{nil, false, true} {
		units := slices.Clone(j.units)
		units = slices.Delete(units, sign, sign+1)
		at := slices.IndexFunc(units, func(u nativeUnit) bool { return unitType(u) == "mgmt-gateway" })
		units[at] = withoutSignOn(units[at], auth)
		pinned := []any{withoutSlot(j.layout.core)}
		for i, u := range units {
			units[i].request = withoutSlot(u.request)
			pinned = append(pinned, units[i].request)
		}
		if digest(pinned) == pin {
			return units, true
		}
	}
	return nil, false
}

// CEPH-95: a declared sign-on lists oauth2-proxy among the delegated
// services of every request that carries the cluster; a request frozen
// before the sign-on lacks only that entry.
func withoutSlot(req object) object {
	req = maps.Clone(req)
	for _, key := range []string{"", "scope", "cluster"} {
		holder := req
		if key != "" {
			inner, ok := req[key].(object)
			if !ok {
				continue
			}
			holder = maps.Clone(inner)
			req[key] = holder
		}
		listed, ok := holder["delegated"].([]object)
		if !ok {
			continue
		}
		listed = slices.DeleteFunc(slices.Clone(listed), func(e object) bool { return e["name"] == "oauth2-proxy" })
		if len(listed) == 0 {
			delete(holder, "delegated")
		} else {
			holder["delegated"] = listed
		}
	}
	return req
}

// The pin a dependent object recorded before the cluster's sign-on was
// added, when nothing else of it moved.
func (j cephJob) slotless() string {
	if _, ok := j.layout.delegated["oauth2-proxy"]; !ok {
		return ""
	}
	pinned := []any{withoutSlot(j.layout.core)}
	for _, u := range j.units {
		pinned = append(pinned, withoutSlot(u.request))
	}
	return digest(pinned)
}

func withoutSignOn(u nativeUnit, auth any) nativeUnit {
	req := maps.Clone(u.request)
	body := maps.Clone(req["service"].(object))
	delete(body, "endpoint")
	docs := slices.Clone(body["documents"].([]object))
	for i, doc := range docs {
		if doc["service_type"] != "mgmt-gateway" {
			continue
		}
		doc = maps.Clone(doc)
		spec, _ := doc["spec"].(object)
		spec = maps.Clone(spec)
		if spec == nil {
			spec = object{}
		}
		if auth == nil {
			delete(spec, "enable_auth")
		} else {
			spec["enable_auth"] = auth
		}
		if len(spec) == 0 {
			delete(doc, "spec")
		} else {
			doc["spec"] = spec
		}
		docs[i] = doc
	}
	body["documents"] = docs
	req["service"] = body
	return nativeUnit{request: req, bindings: u.bindings, output: u.output}
}

// A cluster that applied before its sign-on was declared applies the
// gateway again, then the sign-on. Each repeat applies the same requests.
func (d cephInstall) addSignOn(ctx context.Context, j cephJob) error {
	for _, kind := range []string{"mgmt-gateway", "oauth2-proxy"} {
		if _, err := d.runUnit(ctx, j, j.units[j.unitOf(kind)], "apply"); err != nil {
			return err
		}
	}
	return nil
}
