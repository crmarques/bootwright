package providers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

func TestInstallerSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "auth"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{".openshift_install_state.json": `{"status":"created"}`, "auth/kubeconfig": "config", "auth/kubeadmin-password": "password"}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := installSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(got["installer-state"]))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var restored map[string][]byte
	if err = json.NewDecoder(z).Decode(&restored); err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		if string(restored[k]) != v {
			t.Fatal(k)
		}
	}
	target := filepath.Join(dir, "auth/kubeconfig")
	if err = os.Rename(target, target+".real"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("kubeconfig.real", target); err != nil {
		t.Fatal(err)
	}
	if _, err = installSnapshot(dir); err == nil {
		t.Fatal("followed auth link")
	}
}

type installFixture struct{ owner, cluster, node, version, image string }

func (c *installFixture) Command(_ context.Context, in []byte, args ...string) ([]byte, error) {
	if len(args) > 0 {
		switch args[0] {
		case "api-versions":
			return []byte("v1\napps/v1\n"), nil
		case "version":
			return []byte(`{"serverVersion":{"gitVersion":"v1.35.0"}}`), nil
		}
	}
	var v object
	if err := json.Unmarshal(in, &v); err != nil {
		return nil, err
	}
	metadata(v)["uid"] = "uid"
	switch v["kind"] {
	case "ClusterVersion":
		v["spec"] = object{"clusterID": c.cluster, "channel": "stable-4.22", "desiredUpdate": object{"version": c.version}}
		v["status"] = object{"history": []object{{"version": c.version, "state": "Completed", "image": c.image, "verified": true}}, "conditions": []object{{"type": "Available", "status": "True"}}}
	case "Node":
		metadata(v)["uid"] = c.node
		v["status"] = object{"conditions": []object{{"type": "Ready", "status": "True"}}}
	case "ConfigMap":
		v["data"] = object{"owner": c.owner}
	}
	return json.Marshal(v)
}
func TestInstallerVerification(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ocp-east"
	spec := rt.index["OpenShiftCluster/"+name].Spec.(*api.OpenShiftClusterSpec)
	d := clusterInstall{runtime: rt, name: name, spec: spec}
	fixture := &installFixture{digest([]string{rt.active.ID, name}), "cluster-id", "node-id", spec.Release.Version, "example.test/release@sha256:" + strings.Repeat("a", 64)}
	client := cluster{clusterCommand: fixture}
	o, err := d.verify(t.Context(), client, engine.Record{})
	if err != nil || !o.Verified || len(o.Receipts) != len(spec.Nodes)+5 {
		t.Fatal(o, err)
	}
	rec := engine.Record{Identity: o.Identity, Receipts: o.Receipts, Outcome: "done"}
	v, apis, err := recordedCapabilities(rec, spec.Release.Version)
	if err != nil || v != "v1.35.0" || len(apis) != 2 {
		t.Fatal("missing offline rendering inputs", err)
	}
	if _, _, err = recordedCapabilities(rec, "changed"); err == nil {
		t.Fatal("accepted capabilities from another release")
	}
	for _, field := range []*string{&fixture.cluster, &fixture.owner, &fixture.node, &fixture.version, &fixture.image} {
		old := *field
		*field = "other"
		obs, err := d.verify(t.Context(), client, rec)
		if err == nil && obs.State != "foreign" {
			t.Fatal("accepted different identity or release")
		}
		*field = old
	}
	rt.op.ReleaseTargets = []engine.ReleaseTarget{{Input: spec.Release.Version, Version: "4.22.27", Channel: "stable-4.22", Cluster: name, Commit: "test"}}
	fixture.version, fixture.image = "4.22.27", "example.test/release@sha256:"+strings.Repeat("b", 64)
	updated, err := d.verify(t.Context(), client, rec)
	if err != nil || !updated.Advanced || !updated.Verified || updated.Identity != rec.Identity {
		t.Fatal(updated, err)
	}
	fixture.node = "replacement"
	if got, err := d.verify(t.Context(), client, rec); err == nil && got.State != "foreign" {
		t.Fatal("release change concealed node replacement")
	}
	fixture.node = "node-id"
	rt.op.ReleaseTargets[0].Image = "example.test/release@sha256:" + strings.Repeat("c", 64)
	rec.Receipts = updated.Receipts
	if _, err = d.verify(t.Context(), client, rec); err == nil {
		t.Fatal("mismatched payload")
	}
}

func TestInstallerPullLocations(t *testing.T) {
	locations := []api.ImageRoute{{Origin: "origin.example.test/system", Attempts: []api.PullLocation{
		{Repository: "mirror.example.test:5000/images", TrustBundleRef: "ca", Verification: "verified", CredentialsRef: "pull"},
		{Repository: "backup.example.test/images", Verification: "verified", CredentialsRef: "alt"},
	}}}
	read := func(ref string) (map[string][]byte, error) {
		if ref == "pull" {
			return map[string][]byte{".dockerconfigjson": []byte(`{"auths":{"mirror.example.test:5000":{"auth":"dTpw"}}}`)}, nil
		}
		if ref != "alt" {
			t.Fatal("accessed an unselected credential")
		}
		return map[string][]byte{"username": []byte("fixture"), "password": []byte("private")}, nil
	}
	parts := map[string][]byte{}
	sources, bindings, trust, err := installerRoutes(locations, true, "base", nil, parts, read)
	if err != nil || len(sources) != 1 || sources[0]["sourcePolicy"] != "NeverContactSource" || len(trust) != 1 || trust[0] != "ca" || len(bindings) != 2 || bindings[0]["host"] != "mirror.example.test:5000" || bindings[0]["credentialsType"] != "dockerConfigJson" || len(parts["registryCredential0Auth"]) == 0 || string(parts["registryCredential1Password"]) != "private" {
		t.Fatal("mirror selection", err)
	}
	if _, _, _, err = installerRoutes(locations, false, "base", nil, parts, read); !errors.Is(err, sourcePolicyUnsupported) {
		t.Fatal("unrepresentable source fallback allowed", err)
	}
	locations[0].Attempts = append(locations[0].Attempts, api.PullLocation{Repository: locations[0].Origin, CredentialsRef: "base", Verification: "verified"})
	sources, _, _, err = installerRoutes(locations, false, "base", nil, parts, read)
	if err != nil || sources[0]["sourcePolicy"] != nil {
		t.Fatal("explicit fallback lost", err)
	}
}

// Proves: OPENSHIFT-56
func TestInstallerExplainedSourcePolicy(t *testing.T) {
	for _, c := range []struct {
		file   string
		listed bool
	}{
		{"explain-image-digest-sources.txt", true},
		{"explain-image-digest-sources-without-policy.synthetic.txt", false},
	} {
		out, err := os.ReadFile(filepath.Join("testdata", "install-config", c.file))
		if err != nil {
			t.Fatal(err)
		}
		listed, err := explainedSourcePolicy(out)
		if err != nil || listed != c.listed {
			t.Fatal(c.file, listed, err)
		}
	}
	for _, out := range []string{"", "error: unknown command \"explain\"\n", "KIND: InstallConfig\nFIELDS:\n    sourcePolicy <string>\n"} {
		if _, err := explainedSourcePolicy([]byte(out)); err == nil {
			t.Fatalf("read unparsable output %q", out)
		}
	}
}

// Proves: OPENSHIFT-56, OPENSHIFT-S14
func TestInstallerSourcePolicyProbe(t *testing.T) {
	present, err := os.ReadFile(filepath.Join("testdata", "install-config", "explain-image-digest-sources.txt"))
	if err != nil {
		t.Fatal(err)
	}
	absent, err := os.ReadFile(filepath.Join("testdata", "install-config", "explain-image-digest-sources-without-policy.synthetic.txt"))
	if err != nil {
		t.Fatal(err)
	}
	isolated := []api.ImageRoute{{Origin: "origin.example.test/system", Attempts: []api.PullLocation{{Repository: "mirror.example.test/system", Verification: "verified"}}}}
	open := []api.ImageRoute{{Origin: "origin.example.test/system", Attempts: []api.PullLocation{{Repository: "mirror.example.test/system", Verification: "verified"}, {Repository: "origin.example.test/system", Verification: "verified"}}}}
	read := func(string) (map[string][]byte, error) { t.Fatal("read a credential"); return nil, nil }
	for _, c := range []struct {
		name   string
		routes []api.ImageRoute
		out    []byte
		fail   bool
		calls  int
		policy any
		err    error
	}{
		{"present", isolated, present, false, 1, "NeverContactSource", nil},
		{"absent", isolated, absent, false, 1, nil, sourcePolicyUnsupported},
		{"probe error", isolated, nil, true, 1, nil, installerUnexplained},
		{"unparsable", isolated, []byte("Usage: openshift-install\n"), false, 1, nil, installerUnexplained},
		{"not needed", open, nil, true, 0, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			d := clusterInstall{runtime: &runtime{}, explain: func(_ context.Context, binary string, args ...string) ([]byte, error) {
				calls++
				if binary != "/catalog/openshift-install" || strings.Join(args, " ") != "explain installconfig.imageDigestSources" {
					t.Fatal(binary, args)
				}
				if c.fail {
					return nil, errors.New("exit 1")
				}
				return c.out, nil
			}}
			pin := engine.ToolPin{ArtifactSHA256: strings.Repeat("d", 64)}
			var sources []object
			for range 2 {
				var listed bool
				listed, err = d.sourcePolicySupport(t.Context(), c.routes, "/catalog/openshift-install", pin)
				if err == nil {
					sources, _, _, err = installerRoutes(c.routes, listed, "base", nil, map[string][]byte{}, read)
				}
			}
			if !errors.Is(err, c.err) || err == nil && sources[0]["sourcePolicy"] != c.policy {
				t.Fatal(sources, err)
			}
			want := c.calls
			if c.err != nil && c.err != sourcePolicyUnsupported {
				want = 2
			}
			if calls != want {
				t.Fatalf("probed %d times, want %d (answers are cached by artifact digest, failures are not)", calls, want)
			}
		})
	}
}

// Rewrite: ./scripts/go test ./internal/providers -run InstallConfigImageSourcesGolden -update
// Proves: OPENSHIFT-13, OPENSHIFT-56
func TestInstallConfigImageSourcesGolden(t *testing.T) {
	routes := []api.ImageRoute{
		{Origin: "origin.example.test/isolated", Attempts: []api.PullLocation{
			{Repository: "mirror.example.test:5000/isolated", TrustBundleRef: "ca", Verification: "verified", CredentialsRef: "pull"},
			{Repository: "backup.example.test/isolated", Verification: "verified", CredentialsRef: "alt"},
		}},
		{Origin: "origin.example.test/fallback", Attempts: []api.PullLocation{
			{Repository: "mirror.example.test:5000/fallback", Verification: "verified"},
			{Repository: "origin.example.test/fallback", Verification: "verified", CredentialsRef: "base"},
		}},
	}
	read := func(ref string) (map[string][]byte, error) {
		if ref == "pull" {
			return map[string][]byte{".dockerconfigjson": []byte(`{"auths":{}}`)}, nil
		}
		return map[string][]byte{"username": []byte("fixture"), "password": []byte("synthetic")}, nil
	}
	sources, bindings, trust, err := installerRoutes(routes, true, "base", []string{"extra"}, map[string][]byte{}, read)
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.MarshalIndent(object{"imageDigestSources": sources, "registryCredentials": bindings, "trustBundleRefs": trust}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	text = append(text, '\n')
	path := filepath.Join("testdata", "install-config", "image-digest-sources.golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, text, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(want, text) {
		t.Fatalf("%s differs (%v)\n%s", path, err, text)
	}
}
