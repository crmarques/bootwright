package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/nativeartifacts/comparisonlocal"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	secretmaterial "github.com/crmarques/bootwright/internal/secrets/material"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
	"github.com/crmarques/bootwright/internal/workspace/selectionfs"
)

func testRepository(root string) *contextfs.Store {
	return contextfs.New(contextfs.Options{
		Root: root, Owner: &contextfs.Ownership{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())},
		Operations: operationStores(systemClock{}, lifecycle.Executable{Modified: true}, nil),
	})
}

func testContextWiring(t *testing.T, root string) serviceDependencies {
	t.Helper()
	home := filepath.Dir(root)
	return serviceDependencies{
		Controller: controllerDependencies{Firewall: &firewallProbe{status: "open"}},
		Selection:  selectionfs.New(selectionfs.Options{UID: os.Getuid(), GID: os.Getgid(), Home: home}),
		Operator:   testMaterialOperator{home: home},
		Comparison: comparisonDependencies{Account: func(context.Context) (comparisonlocal.Account, error) {
			return comparisonlocal.Account{UID: os.Geteuid(), GID: os.Getegid(), Home: home}, nil
		}},
	}
}

type testMaterialOperator struct{ home string }

func (o testMaterialOperator) FileIdentity(ctx context.Context) (secretmaterial.FileIdentity, error) {
	return secretmaterial.FileIdentity{UID: os.Getuid(), Home: o.home}, ctx.Err()
}

func isolatedServices(t *testing.T) cli.Services {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	repository := testRepository(root)
	return testServices(t, repository, root)
}

// testServices binds the complete graph to an isolated store, exactly as the
// composition root does for a real invocation.
func testServices(t *testing.T, repository *contextfs.Store, root string) cli.Services {
	t.Helper()
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository,
		Host:      testLifecycleHost{}, Guard: testLifecycleGuard{}, Selection: deps.Selection,
		Presenter: testLifecyclePresenter{}, Confirmer: deps.Confirmer,
		Capabilities: testLifecycleCapabilities{},
	}
	return assembleServices(deps)
}

// The lifecycle harness binds the real context store with substituted host,
// execution and capability ports, so a journey exercises the durable boundary
// without a controller, a container runtime or a second host.
type testLifecycleHost struct{}

func (testLifecycleHost) Identity(ctx context.Context) (evidence.InstalledHostIdentity, error) {
	return evidence.NewInstalledHostIdentity(evidence.LinuxInstalledIdentityV1,
		"0123456789abcdef0123456789abcdef", "12345678-1234-5678-9abc-def012345678", "fedcba98-7654-3210-fedc-ba9876543210")
}

type testLifecycleGuard struct{}

func (testLifecycleGuard) WithPython(_ context.Context, _ prerequisites.Runtime, use func(prerequisites.PythonLaunch) error) error {
	return use(prerequisites.PythonLaunch{Program: "/runtime/bin/python", Shim: "/runtime/bootwright-python"})
}

type testLifecyclePresenter struct{}

func (testLifecyclePresenter) PresentLifecyclePlan(context.Context, lifecycle.PlanResult) error {
	return nil
}

type testLifecycleCapabilities struct{}

func (testLifecycleCapabilities) Bindings() []lifecycle.CapabilityBinding {
	return []lifecycle.CapabilityBinding{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}}
}

func (testLifecycleCapabilities) Agree() error { return nil }

func (testLifecycleCapabilities) Resolve(string, string) (lifecycle.Capability, bool) {
	return nil, false
}
