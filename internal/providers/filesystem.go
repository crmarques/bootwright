package providers

import (
	"cmp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func orDefault[T any](v *T, def T) T {
	if v == nil {
		return def
	}
	return *v
}

func volumeSettings(name, pool, mode string, uid, gid *int, size *int64) object {
	mode = cmp.Or(mode, "755")
	if len(mode) == 4 {
		mode = strings.TrimPrefix(mode, "0")
	}
	return object{"name": name, "pool": pool, "mode": mode, "uid": orDefault(uid, 0), "gid": orDefault(gid, 0), "sizeBytes": orDefault(size, 0)}
}

func (d storage) filesystemUnit(l cephLayout, name string, s *api.CephFilesystemSpec) (nativeUnit, error) {
	mds := orDefault(s.MDS, api.CephMDS{})
	metadata := d.poolName(s.MetadataPoolRef)
	pools := []string{d.poolName(s.DefaultDataPoolRef)}
	for _, p := range s.AdditionalDataPoolRefs {
		pools = append(pools, d.poolName(p))
	}
	if metadata == "" || slices.Contains(pools, "") || l.docs["mds."+name] == nil {
		return nativeUnit{}, unverifiedCeph
	}
	slices.Sort(pools[1:])
	groups := []object{}
	for _, g := range s.SubvolumeGroups {
		pool := d.poolName(cmp.Or(g.PoolLayoutRef, s.DefaultDataPoolRef))
		if !slices.Contains(pools, pool) {
			return nativeUnit{}, unverifiedCeph
		}
		groups = append(groups, volumeSettings(g.Name, pool, g.Mode, g.UID, g.GID, g.SizeBytes))
	}
	slices.SortFunc(groups, func(a, b object) int { return strings.Compare(textField(a, "name"), textField(b, "name")) })
	return l.unit("filesystem", object{
		"name": name, "mdsService": "mds." + name, "metadataPool": metadata, "defaultDataPool": pools[0], "dataPools": pools, "groups": groups,
		"activeCount": orDefault(mds.ActiveCount, 1), "standbyCountWanted": orDefault(mds.StandbyCountWanted, 0), "standbyReplay": orDefault(mds.StandbyReplay, false),
	}), nil
}

func (d storage) subvolumeUnit(l cephLayout, name string, s *api.CephSubvolumeSpec) (nativeUnit, error) {
	fs, ok := d.index["CephFilesystem/"+s.FilesystemRef].Spec.(*api.CephFilesystemSpec)
	if !ok || fs.ClusterRef != d.cluster {
		return nativeUnit{}, unverifiedCeph
	}
	pool := fs.GroupPool(s.GroupRef)
	if pool == "" {
		return nativeUnit{}, unverifiedCeph
	}
	pool = d.poolName(cmp.Or(s.PoolLayoutRef, pool))
	if pool == "" {
		return nativeUnit{}, unverifiedCeph
	}
	body := volumeSettings(name, pool, s.Mode, s.UID, s.GID, s.SizeBytes)
	body["filesystem"], body["group"] = s.FilesystemRef, s.GroupRef
	return l.unit("subvolume", body), nil
}
