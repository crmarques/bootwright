package runner

import (
	"testing"

	"github.com/crmarques/bootwright/addons"
)

func TestPackagePrivateOutputs(t *testing.T) {
	a := &Ansible{}
	defer a.Close()
	var pkg addons.Package
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog {
		if p.Ref.Name == "gitlab-services" {
			pkg = p
		}
	}
	objects := map[string]any{}
	for _, name := range []string{"artifacts", "lfs", "uploads", "packages", "diffs", "state", "proxy", "files", "agent", "bundles", "sessions", "backups", "restore"} {
		objects[name] = map[string]string{"name": "test-" + name}
	}
	payload := PackageJob{Package: pkg, Book: "ansible/connect.yaml", Values: map[string]any{"bucketPrefix": "test", "gateway": "example.test"}, Objects: objects, Secrets: map[string]map[string][]byte{
		"database": {"password": []byte("test")}, "storage": {"username": []byte("fake"), "password": []byte("test")},
		"redis": {"token": []byte("{{ 7 * 7 }}")}, "clientTLS": {"tls.crt": []byte("fake"), "tls.key": []byte("fake")}, "trust": {"ca.crt": []byte("fake")},
	}, Outputs: []string{"databasePassword", "redisPassword", "objectStorageConnection", "backupStorageConfig"}}
	result, err := a.Package(t.Context(), payload)
	if err != nil || string(result["redisPassword"]) != "{{ 7 * 7 }}" {
		t.Fatal("action did not export literal inputs", err)
	}
	payload.Book = "ansible/observe.yaml"
	payload.Recorded = result
	payload.Observe = true
	result, err = a.Package(t.Context(), payload)
	if err != nil || string(result["observation"]) != "present" {
		t.Fatal("missing verified outputs", err)
	}
	payload.Recorded = nil
	result, err = a.Package(t.Context(), payload)
	if err != nil || string(result["observation"]) != "absent" {
		t.Fatal("lost output mistaken for present", err)
	}
}
