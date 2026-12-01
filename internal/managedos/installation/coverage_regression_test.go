package installation

import (
	"context"
	"errors"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
)

func TestCapacityWritesSeparateUnfinishedInstallAndSharedTree(t *testing.T) {
	catalog := labCatalog()
	request := pinnedRequest(t, catalog)
	allocation := capacity.Allocation{Machine: request.Identity.Object, Staging: "/fixture/staging", Host: "controller", Context: testContext, Local: true}
	project := CapacityWrites(func(context.Context) (map[string]int64, error) {
		return map[string]int64{request.TreeMedia.Name: 100, request.BootMedia.Name: 200}, nil
	})
	for _, tc := range []struct {
		name   string
		active string
		labels []string
		bytes  int64
	}{
		{"settled install and tree", "", nil, 0},
		{"only tree unfinished", TreeKind, []string{TreeWrite + " " + request.Identity.Profile}, 100 + TreeAllowance},
		{"only install unfinished", Kind, []string{PublishedWrite, StagedWrite}, 200 + InstallerAllowance},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []string
			writes, err := project(context.Background(), catalog, testContext, []capacity.Allocation{allocation}, func(kind, implementation, object string) (bool, error) {
				seen = append(seen, kind+"/"+implementation+"/"+object)
				return kind == tc.active, nil
			})
			want := []string{TreeKind + "/" + TreeImplementation + "/" + request.Identity.Profile, Kind + "/" + Implementation + "/" + request.Identity.Object}
			if err != nil || !slices.Equal(seen, want) {
				t.Fatalf("capacity dependencies = %v (%v), want %v", seen, err, want)
			}
			var labels []string
			for _, write := range writes {
				labels = append(labels, write.Label)
				if write.Bytes != tc.bytes || write.Host != "controller" || !write.Local {
					t.Errorf("write = %+v, want %d bytes on the local controller", write, tc.bytes)
				}
			}
			if !slices.Equal(labels, tc.labels) {
				t.Fatalf("write labels = %v, want %v", labels, tc.labels)
			}
		})
	}
	for _, failedKind := range []string{TreeKind, Kind} {
		t.Run("cannot read "+failedKind, func(t *testing.T) {
			missing := errors.New("completion state unavailable")
			writes, err := project(context.Background(), catalog, testContext, []capacity.Allocation{allocation}, func(kind, _, _ string) (bool, error) {
				if kind == failedKind {
					return false, missing
				}
				return true, nil
			})
			if len(writes) != 0 || !errors.Is(err, missing) {
				t.Fatalf("unknown completion yielded writes %+v and error %v", writes, err)
			}
		})
	}
}

func TestCapacityWritesCountAPinnedTreeOnce(t *testing.T) {
	updates := api.MapValue(text("policy", "toRelease"), text("release", "9.8"),
		field("pin", api.MapValue(field("packageTree", api.MapValue(text("profileRef", "rhel-9-8"))))))
	pinned := func(name string) api.Object {
		return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(field("os", api.MapValue(field("provided", api.MapValue(field("updates", updates)))))))
	}
	project := CapacityWrites(func(context.Context) (map[string]int64, error) {
		return map[string]int64{dvdImageName: 100, bootImageName: 200}, nil
	})
	allocation := capacity.Allocation{Machine: "rhel-01", Host: "controller", Context: testContext, Local: true}
	for name, catalog := range map[string]api.Catalog{
		"installed and pinned": labCatalog(pinned("provided-01")),
		"only pinned":          labCatalog(pinned("rhel-01"), pinned("provided-01")),
	} {
		t.Run(name, func(t *testing.T) {
			writes, err := project(context.Background(), catalog, testContext, []capacity.Allocation{allocation}, func(kind, _, _ string) (bool, error) {
				return kind == TreeKind, nil
			})
			if err != nil || len(writes) != 1 || writes[0].Label != TreeWrite+" rhel-9-8" || writes[0].Bytes != 100+TreeAllowance {
				t.Fatalf("writes = %+v, %v", writes, err)
			}
		})
	}
}
