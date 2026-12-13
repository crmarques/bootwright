package providers

import (
	"maps"
	"net/netip"
	"path"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

func (d storage) subvolumePath(l cephLayout, id string) (string, error) {
	state, err := d.active.Records()
	if err != nil {
		return "", err
	}
	rec := state.Records[id]
	if rec.Outcome != "done" {
		return "", engine.AwaitingInput
	}
	if rec.Request != d.steps[id].Request || len(rec.Receipts) != 3 || rec.Receipts[2].Kind != "CephCapacity" || rec.Receipts[0].Name != id || rec.Receipts[1].Kind != "CephPath" || rec.Receipts[1].Basis != l.core["fsid"] || rec.Identity != digest(rec.Receipts[:2]) {
		return "", unverifiedCeph
	}
	return rec.Receipts[1].Name, nil
}

func (d storage) nfsExport(l cephLayout, name string, s *api.CephNFSExportSpec) (nativeUnit, error) {
	service, ok := strings.CutPrefix(s.ServiceRef, "nfs.")
	if !ok || l.core["stretch"] != nil || l.docs[s.ServiceRef] == nil {
		return nativeUnit{}, changeNotPossible
	}
	native := maps.Clone(s.Native)
	if native == nil {
		return nativeUnit{}, changeNotPossible
	}
	fs := s.FilesystemRef
	body := object{"name": name, "group": "", "service": service, "subvolume": s.SubvolumeRef, "native": native}
	export := textField(native, "path")
	if !path.IsAbs(export) || path.Clean(export) != export {
		return nativeUnit{}, changeNotPossible
	}
	if s.SubvolumeRef != "" {
		id := "CephSubvolume/" + s.SubvolumeRef
		sub, ok := d.index[id].Spec.(*api.CephSubvolumeSpec)
		if !ok || sub.ClusterRef != d.cluster {
			return nativeUnit{}, changeNotPossible
		}
		root, err := d.subvolumePath(l, id)
		if err != nil {
			return nativeUnit{}, err
		}
		if root == "" || export != root && !strings.HasPrefix(export, root+"/") {
			return nativeUnit{}, changeNotPossible
		}
		body["subvolumePath"], body["group"] = root, sub.GroupRef
		fs = sub.FilesystemRef
	}
	system, ok := d.index["CephFilesystem/"+fs].Spec.(*api.CephFilesystemSpec)
	if !ok || system.ClusterRef != d.cluster {
		return nativeUnit{}, changeNotPossible
	}
	body["filesystem"] = fs
	defaults := object{"access_type": "RO", "squash": "root_squash", "security_label": false, "clients": []object{}}
	for k, v := range defaults {
		if _, ok := native[k]; !ok {
			native[k] = v
		}
	}
	if raw, ok := native["sectype"]; ok {
		sec, ok := raw.([]any)
		if !ok || len(sec) != 1 || sec[0] != "sys" && sec[0] != "SYS" {
			return nativeUnit{}, changeNotPossible
		}
	}
	native["sectype"] = []string{"sys"}
	fsal := object{"name": "CEPH", "fs_name": fs, "cmount_path": "/"}
	if value, ok := native["fsal"]; ok {
		supplied, ok := value.(object)
		if !ok {
			return nativeUnit{}, changeNotPossible
		}
		for k, v := range supplied {
			if k != "cmount_path" && (k != "name" && k != "fs_name" || v != fsal[k]) {
				return nativeUnit{}, changeNotPossible
			}
			fsal[k] = v
		}
	}
	mount := textField(fsal, "cmount_path")
	if !path.IsAbs(mount) || path.Clean(mount) != mount || mount != "/" && export != mount && !strings.HasPrefix(export, mount+"/") {
		return nativeUnit{}, changeNotPossible
	}
	native["fsal"] = fsal
	u := l.unit("nfsExport", body)
	u.request["action"] = "nfs-export"
	return u, nil
}

func (d storage) nvmeService(l cephLayout, ref string) (nativeUnit, error) {
	id, ok := strings.CutPrefix(ref, "nvmeof.")
	doc := l.docs[ref]
	if !ok || l.core["stretch"] != nil || doc == nil {
		return nativeUnit{}, unverifiedCeph
	}
	unit := l.unit("service", object{"type": "nvmeof", "id": id, "documents": []object{doc}, "observeBudget": 900})
	fields := map[string]string{"root_ca_cert": "ca.crt", "server_cert": "tls.crt", "server_key": "tls.key", "client_cert": "tls.crt", "client_key": "tls.key"}
	spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	auth, mtls := pathValue(doc, "spec.enable_auth") == true, pathValue(doc, "spec.enable_mtls") == true
	if auth == mtls {
		return nativeUnit{}, unverifiedCeph
	}
	for _, b := range spec.Orchestration.ServiceSecrets {
		if b.ServiceRef != ref {
			continue
		}
		field, ok := strings.CutPrefix(b.Path, "/spec/")
		if !ok || !auth || fields[field] == "" || fields[field] != b.Part {
			return nativeUnit{}, unverifiedCeph
		}
		unit.bind(ref, b.Path, b.SecretRef, b.Part, "nvmeof_"+field)
	}
	if auth && len(unit.bindings) != len(fields) {
		return nativeUnit{}, unverifiedCeph
	}
	return unit, nil
}

func (d storage) subsystem(l cephLayout, name string, s *api.CephNVMeoFSubsystemSpec) (nativeUnit, error) {
	service, err := d.nvmeService(l, s.ServiceRef)
	if err != nil {
		return nativeUnit{}, err
	}
	doc := l.docs[s.ServiceRef]
	pool := textField(doc, "spec.pool")
	mode := "enable_mtls"
	if pathValue(doc, "spec.enable_auth") == true {
		mode = "enable_auth"
	}
	allowed := slices.Clone(s.Hosts)
	slices.Sort(allowed)
	var gateways, listeners, namespaces []object
	for _, host := range l.delegated[s.ServiceRef] {
		var addr string
		for _, entry := range l.core["hosts"].([]object) {
			if entry["name"] == host {
				addr = textField(entry, "address")
			}
		}
		address, err := netip.ParseAddr(addr)
		if err != nil || address.Zone() != "" {
			return nativeUnit{}, unverifiedCeph
		}
		gateways = append(gateways, object{"host": host, "address": address.String(), "port": pathValue(doc, "spec.port")})
		listeners = append(listeners, object{"host": host, "address": address.String(), "port": orDefault(s.ListenerPort, 4420)})
	}
	backed := false
	for _, ns := range s.Namespaces {
		obj := d.index["CephRBDImage/"+ns.ImageRef]
		image, ok := obj.Spec.(*api.CephRBDImageSpec)
		if !ok || image.ClusterRef != d.cluster {
			return nativeUnit{}, unverifiedCeph
		}
		u, err := d.resourceUnit(l, obj)
		if err != nil {
			return nativeUnit{}, err
		}
		backed = backed || textField(u.request, "rbd.pool") == pool
		namespaces = append(namespaces, object{"id": ns.NSID, "image": u.request["rbd"]})
	}
	// The gateway must only use an owned pool on the selected dependency path.
	if !backed || len(gateways) == 0 {
		return nativeUnit{}, unverifiedCeph
	}
	budgets := object{"apply": 5400, "nvmeof": 2700, "nvmeofObserve": 900, "observation": 1800}
	return l.unit("nvmeof", object{"name": name, "service": textField(service.request, "service.id"), "group": textField(doc, "spec.group"), "pool": pool, "mtls": mode, "nqn": s.NQN, "hosts": allowed, "gateways": gateways, "listeners": listeners, "namespaces": namespaces, "budgets": budgets}), nil
}
