package providers

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Configure manager modules and pin all auxiliary images before starting
// a service that can cause cephadm to pull an image.
func (d storage) settings(l cephLayout) []nativeUnit {
	modules := []string{}
	for name := range l.delegated {
		if strings.HasPrefix(name, "nfs.") {
			modules = append(modules, "nfs")
			break
		}
	}
	for _, o := range d.index {
		if s, ok := o.Spec.(*api.CephSMBResourceSpec); ok && s.ClusterRef == d.cluster {
			modules = append(modules, "smb")
			break
		}
	}
	if len(modules) == 0 && l.core["auxiliary"] == nil {
		return nil
	}
	return []nativeUnit{l.unit("settings", object{"modules": modules})}
}

func (d storage) smbUnit(l cephLayout, name string, s *api.CephSMBResourceSpec) (nativeUnit, error) {
	if l.core["stretch"] != nil || s.ClusterRef != d.cluster {
		return nativeUnit{}, changeNotPossible
	}
	native := maps.Clone(s.Native)
	kind := textField(native, "resource_type")
	field := map[string]string{"ceph.smb.cluster": "cluster_id", "ceph.smb.share": "share_id", "ceph.smb.join.auth": "auth_id", "ceph.smb.usersgroups": "users_groups_id"}[kind]
	id := textField(native, field)
	if field == "" || id == "" {
		return nativeUnit{}, changeNotPossible
	}
	scope := maps.Clone(l.core)
	delete(scope, "action")
	delete(scope, "delegated")
	refs := map[string]bool{}
	machines := []string{}
	for _, host := range scope["hosts"].([]object) {
		machines = append(machines, textField(host, "machine"))
		for _, key := range []string{"sshKeyRef", "hostKeyRef", "knownHostsRef"} {
			if ref := textField(host, key); ref != "" {
				refs[ref] = true
			}
		}
	}
	slices.Sort(machines)
	request := object{"version": "ceph-smb-v1", "scope": scope, "cluster": d.cluster, "controller": scope["controller"], "registryRef": scope["registryRef"], "object": name, "native": native, "resourceType": kind, "id": id, "machines": machines, "hostSecretRefs": slices.Sorted(maps.Keys(refs))}
	u := nativeUnit{request: request, bindings: map[string]secretLeaf{}}
	secrets := slices.Clone(s.Secrets)
	slices.SortFunc(secrets, func(a, b api.CephSMBSecret) int { return strings.Compare(a.Path, b.Path) })
	bindings := []object{}
	for i, b := range secrets {
		bindings = append(bindings, object{"path": b.Path, "secretRef": b.SecretRef})
		u.bindings["smbSecret"+strconv.Itoa(i)] = secretLeaf{b.SecretRef, b.Part}
	}
	request["bindings"] = bindings
	if kind == "ceph.smb.join.auth" || kind == "ceph.smb.usersgroups" {
		return u, nil
	}
	cluster := textField(native, "cluster_id")
	ids := []string{}
	var parent object
	for _, o := range d.index {
		v, ok := o.Spec.(*api.CephSMBResourceSpec)
		if !ok || v.ClusterRef != d.cluster || v.Native["resource_type"] != "ceph.smb.cluster" {
			continue
		}
		key := textField(v.Native, "cluster_id")
		ids = append(ids, key)
		if key == cluster {
			parent = v.Native
		}
	}
	if parent == nil {
		return nativeUnit{}, changeNotPossible
	}
	slices.Sort(ids)
	placed, hosts, err := l.place(parent)
	if err != nil {
		return nativeUnit{}, err
	}
	slices.Sort(hosts)
	if kind == "ceph.smb.cluster" {
		request["native"] = placed
	} else if err = d.smbBacking(l, s, native); err != nil {
		return nativeUnit{}, err
	}
	images := []object{}
	auxiliary, _ := scope["auxiliary"].([]object)
	for _, im := range auxiliary {
		if im["name"] == "samba" || im["name"] == "samba_metrics" {
			images = append(images, im)
		}
	}
	if len(images) != 2 {
		return nativeUnit{}, missingSource
	}
	mode := textField(parent, "clustering")
	if mode == "never" && len(hosts) > 1 {
		return nativeUnit{}, changeNotPossible
	}
	request["clusterIDs"], request["images"] = ids, images
	request["service"] = object{"clustered": mode == "always" || len(hosts) > 1, "hosts": hosts, "name": "smb." + cluster}
	return u, nil
}

func (d storage) smbBacking(l cephLayout, s *api.CephSMBResourceSpec, native object) error {
	backing, ok := native["cephfs"].(object)
	if !ok {
		return changeNotPossible
	}
	backing = maps.Clone(backing)
	native["cephfs"] = backing
	if s.SubvolumeRef == "" {
		if backing["volume"] != s.FilesystemRef || textField(backing, "subvolume") != "" || textField(backing, "subvolumegroup") != "" {
			return changeNotPossible
		}
		return nil
	}
	key := "CephSubvolume/" + s.SubvolumeRef
	sub, ok := d.index[key].Spec.(*api.CephSubvolumeSpec)
	if !ok || sub.ClusterRef != d.cluster || backing["volume"] != sub.FilesystemRef {
		return changeNotPossible
	}
	if _, err := d.subvolumePath(l, key); err != nil {
		return err
	}
	for k, v := range map[string]string{"subvolume": s.SubvolumeRef, "subvolumegroup": sub.GroupRef} {
		if actual, set := backing[k]; set && actual != v {
			return changeNotPossible
		}
		if v != "" {
			backing[k] = v
		}
	}
	return nil
}
