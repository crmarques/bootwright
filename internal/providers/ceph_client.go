package providers

import (
	"bytes"
	"encoding/base64"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
)

func (d storage) clientUnit(l cephLayout, name string, s *api.CephClientSpec) (nativeUnit, error) {
	data := []string{}
	caps := map[string]string{}
	body := object{"name": name, "access": s.Access, "pool": "", "filesystem": "", "subvolume": s.SubvolumeRef, "group": "", "caps": caps}
	if s.Access != "readOnly" && s.Access != "readWrite" {
		return nativeUnit{}, unverifiedCeph
	}
	if s.PoolRef != "" {
		pool := d.poolName(s.PoolRef)
		if pool == "" {
			return nativeUnit{}, unverifiedCeph
		}
		profile := "profile rbd"
		if s.Access == "readOnly" {
			profile += "-read-only"
		}
		for _, o := range d.index {
			image, ok := o.Spec.(*api.CephRBDImageSpec)
			if !ok || image.ClusterRef != s.ClusterRef || image.PoolRef != s.PoolRef || image.SeparateDataPool() == "" {
				continue
			}
			target := d.poolName(image.DataPoolRef)
			if target == "" || target == pool {
				return nativeUnit{}, unverifiedCeph
			}
			data = append(data, target)
		}
		slices.Sort(data)
		data = slices.Compact(data)
		body["pool"] = pool
		caps["mon"], caps["mgr"] = "profile rbd", profile+" pool="+pool
		grants := []string{caps["mgr"]}
		for _, target := range data {
			grants = append(grants, profile+" pool="+target)
		}
		caps["osd"] = strings.Join(grants, ", ")
	} else {
		fs := s.FilesystemRef
		grant := "r"
		if s.Access == "readWrite" {
			grant = "rw"
		}
		path := ""
		if s.SubvolumeRef != "" {
			id := "CephSubvolume/" + s.SubvolumeRef
			sub, ok := d.index[id].Spec.(*api.CephSubvolumeSpec)
			if !ok || sub.ClusterRef != d.cluster {
				return nativeUnit{}, unverifiedCeph
			}
			fs = sub.FilesystemRef
			body["group"] = sub.GroupRef
			var err error
			path, err = d.subvolumePath(l, id)
			if err != nil {
				return nativeUnit{}, err
			}
			body["subvolumePath"] = path
		}
		if fs == "" {
			return nativeUnit{}, unverifiedCeph
		}
		body["filesystem"] = fs
		caps["mds"] = "allow " + grant + " fsname=" + fs
		if path != "" {
			caps["mds"] += " path=" + path
		}
		caps["mon"] = "allow r fsname=" + fs
		caps["osd"] = "allow " + grant + " tag cephfs data=" + fs
	}
	body["dataPools"] = data
	u := l.unit("client", body)
	u.output = "client"
	return u, nil
}

// The credential crosses the worker boundary only through a private file.
// Verify the native principal and the complete grant before retaining it.
func (d cephInstall) clientOutput(req object, verb string, data []byte) error {
	var entries []struct {
		Caps   map[string]string `json:"caps"`
		Entity string            `json:"entity"`
		Key    string            `json:"key"`
	}
	if canonicaljson.Decode(data, &entries, canonicaljson.Bare) != nil || len(entries) != 1 {
		return unverifiedCeph
	}
	c := entries[0]
	caps, ok := pathValue(req, "client.caps").(map[string]string)
	name := textField(req, "client.name")
	if !ok || len(caps) == 0 || name == "" || c.Entity != "client."+name || !maps.Equal(c.Caps, caps) {
		return unverifiedCeph
	}
	raw, err := base64.StdEncoding.DecodeString(c.Key)
	defer clear(raw)
	if err != nil || len(raw) == 0 || base64.StdEncoding.EncodeToString(raw) != c.Key {
		return unverifiedCeph
	}
	id := "CephClient/" + name
	if verb == "apply" {
		return d.active.SaveProduced(id, d.op.SecretVersions, map[string][]byte{"key": []byte(c.Key)})
	}
	held, err := d.produced(id, "key")
	if err != nil || !bytes.Equal(held, []byte(c.Key)) {
		return unverifiedCeph
	}
	return nil
}
