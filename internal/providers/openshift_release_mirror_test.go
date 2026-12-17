package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

const (
	mirrorRoot    = "mirror.example.test:5000/openshift-release-dev"
	releaseDigest = "sha256:" + "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	componentSum  = "sha256:" + "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	otherSum      = "sha256:" + "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
)

type fakeMirror struct {
	mu     sync.Mutex
	events []string
	held   map[string]string
	source []runner.MirrorSource
	lose   string
}

func (f *fakeMirror) record(event string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
}

func (f *fakeMirror) Digest(_ context.Context, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sum, ok := f.held[ref]; ok {
		return sum, nil
	}
	if _, sum, pinned := strings.Cut(ref, "@"); pinned {
		if _, ok := f.held[ref]; ok {
			return sum, nil
		}
	}
	return "", errors.New("absent")
}

func (f *fakeMirror) Files(context.Context, string, func(string) bool) (map[string][]byte, error) {
	return map[string][]byte{imageReferences: fmt.Appendf(nil, `{"kind":"ImageStream","spec":{"tags":[
		{"name":"installer","from":{"kind":"DockerImage","name":"quay.io/openshift-release-dev/ocp-v4.0-art-dev@%s"}}]}}`, componentSum)}, nil
}

func (f *fakeMirror) Fill(_ context.Context, _ plan.Step, _ engine.Record, work func(services.Writer) error) error {
	f.record("open")
	err := work(services.Writer{Username: []byte("push-user"), Password: []byte("push-password")})
	f.record("close")
	return err
}

func (f *fakeMirror) run(_ context.Context, m runner.ReleaseMirror) ([]runner.MirrorSource, error) {
	f.record("copy " + m.Version + " to " + m.Destination + " by " + string(m.Username) + " from " + m.Origin + " as " + m.Channel)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held[mirrorRoot+"/ocp-release:"+m.Version+"-x86_64"] = releaseDigest
	if f.lose != "lost" {
		f.held[mirrorRoot+"/ocp-v4.0-art-dev@"+componentSum] = componentSum
	}
	return f.source, nil
}

func mirrorCluster(t *testing.T, pin string) (clusterInstall, *fakeMirror) {
	t.Helper()
	rt, _ := cloudRuntime(t)
	rt.index["Registry/mirror"] = api.Object{Kind: api.Registry, Metadata: api.Metadata{Name: "mirror"}, Spec: &api.RegistrySpec{Managed: &api.ManagedRegistry{}}}
	where := api.PullLocation{RegistryRef: "mirror", Repository: mirrorRoot, CredentialsRef: "pull", Verification: "verified"}
	rt.b.ImageSources["OpenShiftCluster/ocp-east"] = []api.ImageRoute{{Origin: "quay.io/openshift-release-dev", Attempts: []api.PullLocation{where}}}
	rt.read = func(ref, _ string) (map[string][]byte, map[string][]byte, error) {
		if ref == "pull" {
			return map[string][]byte{"username": []byte("pull"), "password": []byte("pull")}, nil, nil
		}
		return map[string][]byte{".dockerconfigjson": []byte(`{"auths":{"quay.io":{"auth":"b3JpZ2luOnRva2Vu"}}}`)}, nil, nil
	}
	spec := rt.index["OpenShiftCluster/ocp-east"].Spec.(*api.OpenShiftClusterSpec)
	fake := &fakeMirror{held: map[string]string{}, source: []runner.MirrorSource{
		{Source: api.ReleaseRepository, Mirrors: []string{mirrorRoot + "/ocp-release"}},
		{Source: api.ReleaseComponentRepository, Mirrors: []string{mirrorRoot + "/ocp-v4.0-art-dev"}},
	}}
	rt.op.ReleaseTargets = []engine.ReleaseTarget{{Cluster: "ocp-east", Input: "4.22.22", Version: "4.22.27", Image: api.ReleaseRepository + "@" + pin}}
	d := clusterInstall{runtime: rt, name: "ocp-east", spec: spec, mirror: mirrorHooks{
		tool:   func(version string) (string, error) { return "/catalog/oc-mirror-" + version, nil },
		run:    fake.run,
		reader: func(runner.RegistryLogin) mirrorReader { return fake },
		registry: func(string) (registryWriter, plan.Step, engine.Record, error) {
			return fake, plan.Step{}, engine.Record{}, nil
		},
	}}
	return d, fake
}

// Proves: SERVICES-50, SERVICES-51, SERVICES-55, SERVICES-65, SERVICES-66, SERVICES-67, CONTROLLER-18
func TestReleasesAreCopiedInsideTheWriterWindowAndProved(t *testing.T) {
	d, fake := mirrorCluster(t, releaseDigest)
	if err := d.copyReleases(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"open",
		"copy 4.22.22 to mirror.example.test:5000 by push-user from quay.io as stable-4.22",
		"copy 4.22.27 to mirror.example.test:5000 by push-user from quay.io as stable-4.22",
		"close",
	}
	if !slices.Equal(fake.events, want) {
		t.Fatalf("events %q, want %q", fake.events, want)
	}
}

// Proves: SERVICES-52, SERVICES-55
func TestAReleaseTheRegistryHoldsIsNotCopiedAgain(t *testing.T) {
	d, fake := mirrorCluster(t, releaseDigest)
	for _, version := range []string{"4.22.22", "4.22.27"} {
		fake.held[mirrorRoot+"/ocp-release:"+version+"-x86_64"] = releaseDigest
	}
	fake.held[mirrorRoot+"/ocp-v4.0-art-dev@"+componentSum] = componentSum
	if err := d.copyReleases(t.Context()); err != nil || len(fake.events) != 0 {
		t.Fatalf("copied a held release: %v %q", err, fake.events)
	}
	delete(fake.held, mirrorRoot+"/ocp-v4.0-art-dev@"+componentSum)
	if err := d.copyReleases(t.Context()); err != nil || len(fake.events) != 4 {
		t.Fatalf("did not repair a lost component: %v %q", err, fake.events)
	}
}

// Proves: SERVICES-65, SERVICES-66
func TestACopyThatReportsSuccessProvesNothingWithoutTheDigests(t *testing.T) {
	d, fake := mirrorCluster(t, releaseDigest)
	fake.lose = "lost"
	err := d.copyReleases(t.Context())
	if !errors.Is(err, mirrorIncomplete) || !strings.Contains(err.Error(), "lacks 1 of 1 components") || !strings.Contains(err.Error(), componentSum) {
		t.Fatal(err)
	}
	if fake.events[len(fake.events)-1] != "close" {
		t.Fatalf("the window stayed open: %q", fake.events)
	}
}

// Proves: SERVICES-66
func TestAReleaseServedAtAnotherDigestThanThePinIsRefused(t *testing.T) {
	d, _ := mirrorCluster(t, otherSum)
	if err := d.copyReleases(t.Context()); !errors.Is(err, mirrorMismatch) || !strings.Contains(err.Error(), otherSum) {
		t.Fatal(err)
	}
}

// Proves: SERVICES-67
func TestARouteTheCopyDoesNotReportIsRefusedBeforeTheInstall(t *testing.T) {
	d, fake := mirrorCluster(t, releaseDigest)
	fake.source = fake.source[:1]
	if err := d.copyReleases(t.Context()); !errors.Is(err, mirrorUncovered) || !strings.Contains(err.Error(), api.ReleaseComponentRepository) {
		t.Fatal(err)
	}
	d, _ = mirrorCluster(t, releaseDigest)
	d.b.ImageSources["OpenShiftCluster/ocp-east"][0].Attempts[0].Repository = "mirror.example.test:5000/layout"
	if err := d.copyReleases(t.Context()); !errors.Is(err, mirrorUncovered) || !strings.Contains(err.Error(), "origin path") {
		t.Fatalf("a layout the tool cannot write: %v", err)
	}
}

// Proves: SERVICES-54
func TestAToolFailureFailsTheCopyWithTheToolReason(t *testing.T) {
	d, fake := mirrorCluster(t, releaseDigest)
	d.mirror.run = func(context.Context, runner.ReleaseMirror) ([]runner.MirrorSource, error) {
		return nil, errors.New("oc-mirror (exit status 1): registry access denied")
	}
	err := d.copyReleases(t.Context())
	if err == nil || !strings.HasPrefix(err.Error(), "apply.step-failed: copy release 4.22.22: ") || !strings.Contains(err.Error(), "registry access denied") {
		t.Fatal(err)
	}
	if fake.events[len(fake.events)-1] != "close" {
		t.Fatalf("the window stayed open: %q", fake.events)
	}
}

// Proves: SERVICES-51, CONTROLLER-18
func TestTheMirrorToolIsRequiredOnlyForAClusterRoutedToAManagedRegistry(t *testing.T) {
	d, _ := mirrorCluster(t, releaseDigest)
	keys := map[string]bool{}
	d.openshiftToolKeys(keys, &engine.State{}, "OpenShiftCluster/ocp-east", d.spec)
	if !keys["oc-mirror/4.22.22"] || !keys["oc-mirror/4.22.27"] || len(slices.DeleteFunc(slices.Collect(maps.Keys(keys)), func(k string) bool { return !strings.HasPrefix(k, "oc-mirror/") })) != 2 {
		t.Fatalf("%v", keys)
	}
	delete(d.b.ImageSources, "OpenShiftCluster/ocp-east")
	keys = map[string]bool{}
	d.openshiftToolKeys(keys, &engine.State{}, "OpenShiftCluster/ocp-east", d.spec)
	for key := range keys {
		if strings.HasPrefix(key, "oc-mirror/") {
			t.Fatal("an external or absent mirror needs no oc-mirror", key)
		}
	}
	if tool, version := splitDownload("oc-mirror-4.22.22"); tool != "oc-mirror" || version != "4.22.22" || vendorURL(tool, version) != "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.22.22/oc-mirror.tar.gz" {
		t.Fatal("the vendor archive of oc-mirror is not approved by name")
	}
}
