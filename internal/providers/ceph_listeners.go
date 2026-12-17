package providers

import (
	"context"
	"maps"
	"net/netip"
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

const listenerReceipt = "CephListeners"

type listenerPort struct {
	ports  []string
	client bool
}

func listenerNames(fsid string) (string, string) {
	base := "bwceph-" + digest(fsid)[:12]
	return base + "-gw", base + "-in"
}

func servicePort(doc object, key string, fallback int) string {
	if n, ok := pathValue(doc, "spec."+key).(float64); ok && n > 0 && n < 65536 && n == float64(int(n)) {
		return strconv.Itoa(int(n))
	}
	return strconv.Itoa(fallback)
}

func listenerAddress(value string) (string, bool) {
	if p, err := netip.ParsePrefix(value); err == nil {
		return p.Addr().String(), true
	}
	if a, err := netip.ParseAddr(value); err == nil {
		return a.String(), true
	}
	return "", false
}

func (d cephInstall) listenerSources(refs []string, extra []string) ([]string, error) {
	prefixes, err := d.sshSources(refs)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, p := range prefixes {
		set[p.String()] = true
	}
	for _, address := range extra {
		a, err := netip.ParseAddr(address)
		if err != nil {
			return nil, layoutError
		}
		set[netip.PrefixFrom(a, a.BitLen()).String()] = true
	}
	return slices.Sorted(maps.Keys(set)), nil
}

func (d cephInstall) listenerWants(j cephJob) (map[string][]object, error) {
	spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	if len(spec.Access.AllowedSources) == 0 {
		return nil, nil
	}
	l := j.layout
	hosts := []string{}
	for _, h := range spec.Topology.Hosts {
		hosts = append(hosts, h.MachineRef)
	}
	gateway, hasGateway := l.docs["mgmt-gateway"]
	var vips []string
	for _, doc := range l.docs {
		if typ := textField(doc, "service_type"); typ != "mgmt-gateway" && typ != "ingress" {
			continue
		}
		if vip := textField(doc, "spec.virtual_ip"); vip != "" {
			address, ok := listenerAddress(vip)
			if !ok {
				return nil, layoutError
			}
			vips = append(vips, address)
		}
	}
	client, err := d.listenerSources(append(slices.Clone(spec.Access.AllowedSources), hosts...), nil)
	if err != nil {
		return nil, err
	}
	internal, err := d.listenerSources(hosts, vips)
	if err != nil {
		return nil, err
	}
	placed := map[string][]listenerPort{}
	add := func(names []string, port listenerPort) {
		for _, name := range names {
			placed[name] = append(placed[name], port)
		}
	}
	mgr, _ := pathValue(l.docs["mgr"], "placement.hosts").([]string)
	add(mgr, listenerPort{[]string{"8443/tcp", "9283/tcp"}, !hasGateway})
	defaults := map[string]int{"prometheus": 9095, "alertmanager": 9093, "grafana": 3000}
	for _, service := range []string{"prometheus", "alertmanager", "grafana"} {
		if doc, ok := l.docs[service]; ok {
			ports := []string{servicePort(doc, "port", defaults[service]) + "/tcp"}
			if service == "alertmanager" {
				ports = append(ports, "9094/tcp", "9094/udp")
			}
			add(l.delegated[service], listenerPort{ports, !hasGateway})
		}
	}
	if hasGateway {
		add(l.delegated["mgmt-gateway"], listenerPort{[]string{servicePort(gateway, "port", 443) + "/tcp"}, true})
		add(l.delegated["mgmt-gateway"], listenerPort{[]string{servicePort(gateway, "internal_port", 29443) + "/tcp"}, false})
	}
	front, back := listenerNames(textField(l.core, "fsid"))
	wants := map[string][]object{}
	for host, entries := range placed {
		sets := map[bool]map[string]bool{true: {}, false: {}}
		for _, e := range entries {
			for _, p := range e.ports {
				sets[e.client][p] = true
			}
		}
		var narrow []object
		for _, side := range []struct {
			name    string
			client  bool
			sources []string
		}{{front, true, client}, {back, false, internal}} {
			if len(sets[side.client]) > 0 {
				narrow = append(narrow, object{"name": side.name, "ports": slices.Sorted(maps.Keys(sets[side.client])), "sources": side.sources})
			}
		}
		wants[host] = narrow
	}
	return wants, nil
}

func recordedListeners(r engine.Record) map[string]string {
	out := map[string]string{}
	for _, p := range r.Receipts {
		if p.Kind == listenerReceipt && p.Basis == r.Identity {
			out[p.Name] = p.UID
		}
	}
	return out
}

func (d cephInstall) listenerPlan(j cephJob, r engine.Record, removal bool) (map[string]object, map[string][]object, error) {
	wants, err := d.listenerWants(j)
	if err != nil {
		return nil, nil, err
	}
	recorded := recordedListeners(r)
	front, back := listenerNames(textField(j.layout.core, "fsid"))
	plan := map[string]object{}
	for _, host := range j.layout.core["hosts"].([]object) {
		name := textField(host, "name")
		want, wanted := wants[name]
		if _, ok := recorded[name]; !ok && !wanted {
			continue
		}
		narrow := []object{}
		if !removal {
			narrow = append(narrow, want...)
		}
		widen := []string{}
		for _, owned := range []string{front, back} {
			if !slices.ContainsFunc(narrow, func(o object) bool { return o["name"] == owned }) {
				widen = append(widen, owned)
			}
		}
		plan[name] = object{"narrow": narrow, "widen": widen}
	}
	return plan, wants, nil
}

func listenerRequest(j cephJob, name string, plan map[string]object) object {
	req := j.layout.hostRequest(name)
	if listeners, ok := plan[name]; ok {
		req["listeners"] = listeners
	}
	return req
}

func listenerReceipts(j cephJob, r engine.Record, wants map[string][]object, narrowed map[string]bool, fsid string) ([]engine.Receipt, []string) {
	recorded := recordedListeners(r)
	var receipts []engine.Receipt
	var pending []string
	for _, host := range j.layout.core["hosts"].([]object) {
		name := textField(host, "name")
		held, observed := narrowed[name]
		if observed && !held {
			pending = append(pending, name)
			if uid, ok := recorded[name]; ok {
				receipts = append(receipts, engine.Receipt{Kind: listenerReceipt, Name: name, UID: uid, Basis: fsid})
			}
			continue
		}
		if want, ok := wants[name]; ok && observed {
			receipts = append(receipts, engine.Receipt{Kind: listenerReceipt, Name: name, UID: digest(want), Basis: fsid})
		}
	}
	return receipts, pending
}

func listenerObservation(o engine.Observation, r engine.Record, cluster string) engine.Observation {
	if r.Outcome != "done" {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: o.Pin}
	}
	note := "Narrow the listener sources of CephCluster/" + cluster
	if o.LiveDrift && o.Note != "" {
		note = o.Note + "; " + note
	}
	o.Verified, o.LiveDrift, o.Note = false, true, note
	return o
}

func (d cephInstall) narrowListeners(ctx context.Context, j cephJob, r engine.Record) error {
	listeners, _, err := d.listenerPlan(j, r, false)
	if err != nil || len(listeners) == 0 {
		return err
	}
	return d.changeListeners(ctx, j, listeners, "narrow")
}

func (d cephInstall) changeListeners(ctx context.Context, j cephJob, plan map[string]object, verb string) error {
	for _, host := range j.layout.core["hosts"].([]object) {
		name := textField(host, "name")
		if _, ok := plan[name]; !ok {
			continue
		}
		if err := d.runListeners(ctx, j, name, plan, verb); err != nil {
			return err
		}
	}
	return nil
}

func (d cephInstall) runListeners(ctx context.Context, j cephJob, name string, plan map[string]object, verb string) error {
	proof, err := d.cephRun(ctx, listenerRequest(j, name, plan), verb, j.keys, "")
	if err != nil {
		return err
	}
	if verb == "narrow" && proof["listeners"] != true || verb == "widen" && proof["removed"] != true {
		return unverifiedCeph
	}
	return nil
}
