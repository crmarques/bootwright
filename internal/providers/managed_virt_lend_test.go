package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// hostCluster answers the calls the managed host makes: get, create, label
// list, raw delete with a UID precondition, namespace listing and token.
type hostCluster struct {
	objects          map[string]object
	deleted          []string
	tokens           [][]string
	failToken        bool
	failSecretDelete bool
}

func (c *hostCluster) Command(_ context.Context, in []byte, args ...string) ([]byte, error) {
	switch {
	case args[0] == "create" && args[1] == "token":
		c.tokens = append(c.tokens, args)
		if c.failToken {
			return nil, errors.New("refused")
		}
		return []byte("synthetic-token\n"), nil
	case args[0] == "get" && slices.Contains(args, "-l"):
		out := []object{}
		for _, o := range c.objects {
			labels, _ := metadata(o)["labels"].(object)
			if textField(o, "kind") == "Secret" && labels[lendLabel] != nil {
				out = append(out, o)
			}
		}
		return json.Marshal(object{"items": out})
	case args[0] == "get" && strings.Contains(args[1], "virtualmachines.kubevirt.io"):
		out := []object{}
		for _, o := range c.objects {
			if slices.Contains([]string{"VirtualMachine", "DataVolume", "PersistentVolumeClaim"}, textField(o, "kind")) {
				out = append(out, o)
			}
		}
		return json.Marshal(object{"items": out})
	case args[0] == "delete":
		var options struct{ Preconditions struct{ UID string } }
		if err := json.Unmarshal(in, &options); err != nil {
			return nil, err
		}
		for key, o := range c.objects {
			if path, err := rawPath(resource(o)); err == nil && path == args[2] {
				if uid(o) != options.Preconditions.UID {
					return nil, errors.New("uid precondition failed")
				}
				if textField(o, "kind") == "Secret" && c.failSecretDelete {
					return nil, errors.New("forbidden")
				}
				delete(c.objects, key)
				c.deleted = append(c.deleted, textField(o, "kind")+"/"+textField(o, "metadata.name"))
				return nil, nil
			}
		}
		return nil, errors.New("not found")
	}
	var o object
	if err := json.Unmarshal(in, &o); err != nil {
		return nil, err
	}
	key := keyOf(resource(o))
	if args[0] == "get" {
		if live := c.objects[key]; live != nil {
			return json.Marshal(live)
		}
		return nil, nil
	}
	metadata(o)["uid"] = "uid-" + key
	c.objects[key] = o
	return json.Marshal(o)
}

func removalHost(existing bool) (*virtHost, *hostCluster, cluster, engine.Record) {
	k := &api.KubeVirtProvider{Namespace: "guests", HostClusterRef: "east"}
	if existing {
		k.NamespaceSource = "existing"
	}
	h := &virtHost{owner: "ctx", name: "host", provider: &api.MachineProviderSpec{KubeVirt: k}}
	store := &hostCluster{objects: map[string]object{}}
	c := cluster{store, "east-id"}
	if existing {
		ns := h.grantObjects()[0]
		metadata(ns)["uid"] = "uid-ns"
		store.objects[keyOf(resource(ns))] = ns
	}
	receipts, err := h.grants(context.Background(), c, true)
	if err != nil {
		panic(err)
	}
	return h, store, c, engine.Record{Creator: "op", Identity: "host-identity", Receipts: receipts, Outcome: "done"}
}

// Proves: PROVIDERS-57
func TestKubeVirtHostRemoval(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(false)
	if err := h.removeFrom(ctx, c, rec); err != nil {
		t.Fatal(err)
	}
	want := []string{"RoleBinding/", "Role/", "ServiceAccount/", "Namespace/guests"}
	if len(store.deleted) != 4 || store.deleted[3] != want[3] || !strings.HasPrefix(store.deleted[0], "RoleBinding/") || !strings.HasPrefix(store.deleted[1], "Role/") || !strings.HasPrefix(store.deleted[2], "ServiceAccount/") || len(store.objects) != 0 {
		t.Fatal("not every recorded object was removed in reverse order", store.deleted, store.objects)
	}
	held, err := h.recorded(ctx, c, rec)
	if err != nil || len(held) != 0 {
		t.Fatal("absence not verified", held, err)
	}
	if err = h.removeFrom(ctx, c, rec); err != nil || len(store.deleted) != 4 {
		t.Fatal("a repeated removal deleted something", err, store.deleted)
	}
}

// Proves: PROVIDERS-37, PROVIDERS-57
func TestKubeVirtHostRemovalKeepsExistingNamespace(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(true)
	store.objects["v1/VirtualMachine/guests/other"] = object{"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine", "metadata": object{"name": "other", "namespace": "guests", "uid": "vm"}}
	if err := h.removeFrom(ctx, c, rec); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(store.deleted, "Namespace/guests") || len(store.deleted) != 3 || store.objects["v1/Namespace//guests"] == nil {
		t.Fatal("the existing namespace was touched", store.deleted)
	}
}

// Proves: PROVIDERS-49
func TestKubeVirtHostRemovalRefusesInUse(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(false)
	store.objects["vm"] = object{"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine", "metadata": object{"name": "legacy", "namespace": "guests", "uid": "vm"}}
	store.objects["pvc"] = object{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": object{"name": "data", "namespace": "guests", "uid": "pvc"}}
	err := h.removeFrom(ctx, c, rec)
	if err == nil || !strings.HasPrefix(err.Error(), "destroy.in-use") || !strings.Contains(err.Error(), "VirtualMachine/legacy") || !strings.Contains(err.Error(), "PersistentVolumeClaim/data") {
		t.Fatal("namespace with a foreign guest was removed", err)
	}
	if len(store.deleted) != 0 {
		t.Fatal("deleted before refusing", store.deleted)
	}
}

// Proves: PROVIDERS-57, SAFETY-2
func TestKubeVirtHostRemovalForeignObject(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(false)
	for key, o := range store.objects {
		if textField(o, "kind") == "ServiceAccount" {
			metadata(o)["uid"] = "replacement"
			store.objects[key] = o
		}
	}
	if err := h.removeFrom(ctx, c, rec); !errors.Is(err, diagnostics.ErrIdentityMismatch) || len(store.deleted) != 0 {
		t.Fatal("a replaced object was removed", err, store.deleted)
	}
	for key, o := range store.objects {
		if textField(o, "kind") == "ServiceAccount" {
			metadata(o)["uid"] = rec.Receipts[1].UID
			delete(metadata(o), "annotations")
			store.objects[key] = o
		}
	}
	if err := h.removeFrom(ctx, c, rec); !errors.Is(err, diagnostics.ErrIdentityMismatch) || len(store.deleted) != 0 {
		t.Fatal("an object without the owner mark was removed", err, store.deleted)
	}
}

// Proves: PROVIDERS-57
func TestKubeVirtHostRemovalResumes(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(false)
	for key, o := range store.objects {
		if textField(o, "kind") == "RoleBinding" {
			delete(store.objects, key)
		}
	}
	if err := h.removeFrom(ctx, c, rec); err != nil || len(store.objects) != 0 {
		t.Fatal("a partial removal did not resume", err, store.objects)
	}
}

// Proves: PROVIDERS-40
func TestKubeVirtTokenBoundToSecret(t *testing.T) {
	ctx := t.Context()
	h, store, c, _ := removalHost(false)
	token, release, err := h.mint(ctx, c, "20m")
	if err != nil || strings.TrimSpace(string(token)) != "synthetic-token" || len(store.tokens) != 1 {
		t.Fatal(err, store.tokens)
	}
	var secret object
	for _, o := range store.objects {
		if textField(o, "kind") == "Secret" {
			secret = o
		}
	}
	name := textField(secret, "metadata.name")
	argv := store.tokens[0]
	for _, want := range []string{"--duration=20m", "--namespace=guests", "--bound-object-kind=Secret", "--bound-object-name=" + name, "--bound-object-uid=" + uid(secret)} {
		if !slices.Contains(argv, want) {
			t.Fatal("token argv lacks", want, argv)
		}
	}
	if name == "" || uid(secret) == "" || argv[2] != h.account() {
		t.Fatal("no bound secret", argv)
	}
	release()
	if len(store.objects) != 4 || !slices.Contains(store.deleted, "Secret/"+name) {
		t.Fatal("the bound secret outlived the run", store.deleted)
	}
	release()
}

// Proves: PROVIDERS-40
func TestKubeVirtTokenFailureDeletesSecret(t *testing.T) {
	h, store, c, _ := removalHost(false)
	store.failToken = true
	if _, _, err := h.mint(t.Context(), c, "4h"); err == nil || len(store.objects) != 4 || len(store.deleted) != 1 {
		t.Fatal("a refused token left its secret", err, store.deleted)
	}
}

// Proves: PROVIDERS-40
func TestKubeVirtCrashLeftoverSwept(t *testing.T) {
	ctx := t.Context()
	h, store, c, rec := removalHost(false)
	old := h.lendSecret("bootwright-lend-crashed")
	metadata(old)["annotations"].(object)[lendRunNote] = "earlier-process"
	metadata(old)["uid"] = "uid-old"
	store.objects[keyOf(resource(old))] = old
	_, release, err := h.mint(ctx, c, "20m")
	if err != nil || slices.Contains(store.deleted, "Secret/bootwright-lend-crashed") == false || len(store.objects) != 5 {
		t.Fatal("the next run did not sweep the crash leftover", err, store.deleted)
	}
	release()
	left := h.lendSecret("bootwright-lend-crashed-again")
	metadata(left)["annotations"].(object)[lendRunNote] = "earlier-process"
	metadata(left)["uid"] = "uid-left"
	store.objects[keyOf(resource(left))] = left
	store.failSecretDelete = true
	if err = h.removeFrom(ctx, c, rec); err == nil || !strings.Contains(err.Error(), "providers.lend-not-revoked") || len(store.deleted) != 2 {
		t.Fatal("removal went on past an unrevoked token", err, store.deleted)
	}
}

// Proves: PROVIDERS-57
func TestKubeVirtHostRetiringReadsAbsent(t *testing.T) {
	ctx := t.Context()
	h, _, c, rec := removalHost(false)
	if err := h.removeFrom(ctx, c, rec); err != nil {
		t.Fatal(err)
	}
	o, err := h.retiring(ctx, c, plan.Step{Action: "destroy"}, rec)
	if err != nil || o.State != "absent" || !o.Stopped {
		t.Fatal("a removed provider was not read as absent", o, err)
	}
}
