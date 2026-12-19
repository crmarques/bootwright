package plan

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/renderer"
)

func TestMetroDelivery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "input")
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "../../examples/metro-dr/assemble.py", dir, "--policy", "--protect", "--passive")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := delivery.Applications(b)
	if err != nil {
		t.Fatal(err)
	}
	helm, err := exec.LookPath("helm")
	if err != nil {
		nativegate.Missing(t, "helm or kustomize")
	}
	kustomize, err := exec.LookPath("kustomize")
	if err != nil {
		nativegate.Missing(t, "helm or kustomize")
	}
	admin := true
	profile := renderer.Profile{Access: api.ProjectAccess{Admin: &admin}, Helm: helm, Kustomize: kustomize, Release: "example", Version: "1.35.0", APIs: []string{"v1"}}
	counts := map[string]int{}
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		switch binding.BindingRef {
		case "cluster-management", "dr-hubs", "metro-storage", "hub-schedule", "hub-storage", "passive-sync", "metro", "register-members", "protect-orders":
		default:
			continue
		}
		for _, step := range run.Package.Flow {
			if step.K8s == nil {
				continue
			}
			t.Run(binding.ID()+"/"+step.Name, func(t *testing.T) {
				c, err := delivery.Prepare(b, binding, step)
				if err != nil {
					t.Fatal(err)
				}
				objects, err := renderer.Render(t.Context(), c, profile)
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range objects {
					kind := o["kind"].(string)
					counts[kind]++
					spec, _ := o["spec"].(map[string]any)
					switch kind {
					case "Restore":
						if spec["cleanupBeforeRestore"] != "None" || spec["veleroManagedClustersBackupName"] != "skip" || spec["syncRestoreWithNewBackups"] != true {
							t.Fatal("unsafe passive restore", spec)
						}
					case "MirrorPeer":
						if spec["type"] != "sync" || spec["manageS3"] != true || len(spec["items"].([]any)) != 2 {
							t.Fatal("unexpected pairing", spec)
						}
					case "DRPolicy":
						if spec["schedulingInterval"] != "0m" || !slices.Equal(spec["drClusters"].([]any), []any{"ocp-east", "ocp-west"}) {
							t.Fatal("unexpected policy", spec)
						}
					case "DRPlacementControl":
						if spec["action"] != nil || spec["failoverCluster"] != nil || spec["preferredCluster"] != "ocp-east" || spec["drPolicyRef"].(map[string]any)["name"] != "metro" {
							t.Fatal("unexpected enrollment", spec)
						}
					}
					if kind == "Secret" || kind == "ApplicationSet" || kind == "DRCluster" {
						t.Fatal("unexpected ownership", kind)
					}
				}
				if run.Target.Kind != api.Fleet {
					return
				}
				entry := apps[binding.ID()+"/"+step.Name]
				if !strings.Contains(entry.Path, "argocd/clusters/hub-east/") || !strings.Contains(c.Path, "/fleets/cloud-platform/") {
					t.Fatal(entry.Path, c.Path)
				}
				if binding.BindingRef == "protect-orders" {
					key := c.Path + "/values.yaml"
					c.Files[key] = bytes.ReplaceAll(c.Files[key], []byte("preferredCluster: ocp-east"), []byte("preferredCluster: hub-east"))
					if _, err := renderer.Render(t.Context(), c, profile); err == nil {
						t.Fatal("accepted a preferred cluster outside of the pair")
					}
				}
				if binding.BindingRef != "metro" {
					return
				}
				if _, err := c.Resolve(delivery.IndexLayer(c.Files), true); err != nil {
					t.Fatal(err)
				}
				key := c.Path + "/values.yaml"
				c.Files[key] = bytes.ReplaceAll(c.Files[key], []byte("ocp-west"), []byte("other-site"))
				if _, err := c.Resolve(delivery.IndexLayer(c.Files), true); err == nil {
					t.Fatal("accepted stale member")
				}
			})
		}
	}
	for kind, want := range map[string]int{"MultiClusterHub": 2, "BackupSchedule": 1, "Restore": 1, "DataProtectionApplication": 2, "MirrorPeer": 1, "DRPolicy": 1, "GitOpsCluster": 1, "Placement": 1, "DRPlacementControl": 1, "StorageCluster": 2} {
		if counts[kind] != want {
			t.Error(kind, counts[kind], want)
		}
	}
	actions := map[string]string{}
	for _, s := range p.Steps {
		actions[s.ID] = s.Action
	}
	if actions[b.RunID(api.BindingGoal{BindingRef: "metro-storage", TargetKind: api.OpenShiftCluster, TargetName: "ocp-east"})+"/ceph-connection/adopt"] != "adopt" || actions[b.RunID(api.BindingGoal{BindingRef: "metro-storage", TargetKind: api.OpenShiftCluster, TargetName: "ocp-west"})+"/ceph-connection"] != "reconcile" {
		t.Fatal("missing bootstrap transfer or ordinary Git path")
	}
	withoutStorage := slices.DeleteFunc(slices.Clone(files.Files), func(f desiredstate.SourceFile) bool {
		return strings.HasSuffix(f.Path(), "addonbinding-metro-storage.yaml")
	})
	var missing *diagnostics.Failure
	if _, err := blueprint.Resolve(t.Context(), withoutStorage, catalog); !errors.As(err, &missing) || !slices.ContainsFunc(missing.Diagnostics, func(d diagnostics.Diagnostic) bool {
		return d.Code == "bindings.not-delivered" && strings.Contains(d.Message, "drStorage on OpenShiftCluster/ocp-west")
	}) {
		t.Fatal("missing member storage", err)
	}
	for _, f := range files.Files {
		if !strings.HasSuffix(f.Path(), "addonbinding-passive-sync.yaml") {
			continue
		}
		altered := desiredstate.NewSourceFile(f.Path(), bytes.ReplaceAll(f.Bytes(), []byte("hub-west"), []byte("hub-east")))
		var inputs []desiredstate.SourceFile
		for _, source := range files.Files {
			if source.Path() == f.Path() {
				source = altered
			}
			inputs = append(inputs, source)
		}
		var failure *diagnostics.Failure
		if _, err := blueprint.Resolve(t.Context(), inputs, catalog); !errors.As(err, &failure) || !slices.ContainsFunc(failure.Diagnostics, func(d diagnostics.Diagnostic) bool {
			return d.Field == "spec.targets" && strings.Contains(d.Message, "passive Fleet hub")
		}) {
			t.Fatal("restore on active hub", err)
		}
		return
	}
	t.Fatal("missing passive example")
}
