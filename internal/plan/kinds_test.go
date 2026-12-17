package plan

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	planned     = "planned"
	declaration = "declaration"
	// A declaration when external or bare metal, a planned object otherwise.
	either = "either"
)

// A new Input kind must be classified here, so it cannot reach the graph
// without either a step or an explicit statement that it has none.
var kindPlanning = map[api.Kind]string{
	api.Environment:           declaration,
	api.Secret:                planned,
	api.BareMetalHost:         declaration,
	api.EgressProfile:         declaration,
	api.MachineProvider:       either,
	api.Machine:               planned,
	api.Network:               planned,
	api.MachineNetworkConfig:  declaration,
	api.MachineImage:          planned,
	api.MachineInstallProfile: declaration,
	api.Entitlement:           declaration,
	api.Proxy:                 either,
	api.DNSServer:             either,
	api.NTPServer:             either,
	api.ArtifactServer:        planned,
	api.Registry:              either,
	api.LoadBalancer:          declaration,
	api.OIDCProvider:          declaration,
	api.LDAPServer:            declaration,
	api.OpenShiftCluster:      planned,
	api.CephCluster:           planned,
	api.CephPlacementPolicy:   planned,
	api.CephPool:              planned,
	api.CephRBDImage:          planned,
	api.CephClient:            planned,
	api.CephFilesystem:        planned,
	api.CephSubvolume:         planned,
	api.CephObjectGateway:     planned,
	api.CephObjectUser:        planned,
	api.CephObjectBucket:      planned,
	api.CephNFSExport:         planned,
	api.CephSMBResource:       planned,
	api.CephNVMeoFSubsystem:   planned,
	api.CephReplication:       planned,
	api.AddonBinding:          planned,
	api.GitServer:             planned,
	api.GitRepository:         planned,
	api.GitOpsEngine:          planned,
	api.GitOpsBinding:         planned,
	api.Fleet:                 planned,
}

func TestEveryKindIsPlannedOrDeclarationOnly(t *testing.T) {
	for _, kind := range api.Kinds() {
		if kind.Location() != api.Input {
			continue
		}
		if _, ok := kindPlanning[kind]; !ok {
			t.Errorf("%s has no planning classification", kind)
		}
	}
	for kind := range kindPlanning {
		if kind.Location() != api.Input {
			t.Errorf("%s is not an input kind", kind)
		}
	}
	for _, name := range []string{"blank-vm", "cloud-platform", "libvirt-lab", "standalone"} {
		b := example(t, name)
		p, err := Build(b, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		var objects []string
		for _, s := range p.Steps {
			objects = append(objects, s.Object)
		}
		for _, o := range b.Objects {
			has := slices.Contains(objects, o.Identity())
			switch kindPlanning[o.Kind] {
			case planned:
				if !has {
					t.Errorf("%s: %s is classified planned and has no step", name, o.Identity())
				}
			case declaration:
				if has {
					t.Errorf("%s: %s is classified declaration-only and has a step", name, o.Identity())
				}
			}
		}
	}
}

// Every Ceph kind has a lifecycle contract, and the member arm of Build gives
// each CephMember step an action: install for the cluster, configure for the rest.
func TestCephKindsAreInTheLifecycleAndBuildArms(t *testing.T) {
	for _, kind := range api.Kinds() {
		if !api.IsCephKind(kind) {
			continue
		}
		if _, ok := Contract(kind); !ok {
			t.Errorf("%s has no lifecycle contract", kind)
		}
	}
	for _, s := range mustBuild(t, example(t, "cloud-platform")).Steps {
		kind, _, _ := strings.Cut(s.Object, "/")
		if !api.IsCephKind(api.Kind(kind)) || s.ID != s.Object {
			continue
		}
		want := "configure"
		if kind == string(api.CephCluster) {
			want = "install"
		}
		if s.Action != want {
			t.Errorf("%s action = %q, want %q", s.ID, s.Action, want)
		}
	}
}
