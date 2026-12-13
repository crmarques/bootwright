package providers

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type virtFixture struct {
	namespace, disk string
	vm              bool
	writes          int
}

func (f *virtFixture) Local(_ context.Context, book string, vars any) ([]byte, error) {
	v := vars.(map[string]any)
	host := book == "substrate/kubevirt_host_observe.yml"
	prefix := "bootwright_substrate_kubevirt_machine_"
	if host {
		prefix = "bootwright_substrate_kubevirt_host_"
	}
	if _, err := os.Stat(v[prefix+"material"].(map[string]string)["kubeconfig"]); err != nil {
		return nil, err
	}
	e := map[string]any{"server": "https://example.test", "kubeSystemUID": "cluster", "namespaceUID": f.namespace, "postcondition": true, "request": v[prefix+"digest"], "absent": false}
	if host {
		e["schedulableNodes"] = 1
		e["storageClass"] = "shared"
		e["readWriteMany"] = true
		e["rootAccessModes"] = []string{"ReadWriteMany"}
	} else {
		if book == "substrate/kubevirt_machine_apply.yml" {
			f.vm = true
			f.writes++
		}
		e["answered"] = true
		e["absent"] = !f.vm
		e["owned"] = f.vm
		r := v[prefix+"request"].(map[string]any)
		if f.vm {
			e["virtualMachine"] = r["name"]
			e["receipts"] = []map[string]any{{"kind": "VirtualMachine", "uid": "machine", "name": r["name"]}, {"kind": "DataVolume", "uid": f.disk, "name": r["rootVolume"]}}
			e["volumes"] = []map[string]any{{"kind": "DataVolume", "present": true, "name": r["rootVolume"]}, {"kind": "PersistentVolumeClaim", "present": true, "name": r["rootVolume"], "uid": "claim"}}
		}
	}
	return json.Marshal(map[string]any{"evidence": e})
}

func TestKubeVirtBlank(t *testing.T) {
	f := &virtFixture{namespace: "original", disk: "root"}
	p := &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{KubeconfigRef: "external", Namespace: "guests", MachineProfiles: []api.MachineProfile{{Name: "small", CPU: 2, MemoryMiB: 4096, DiskGiB: 30}}}}
	host := newVirtHost(f, func(_, _ string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"kubeconfig": []byte("test")}, nil, nil
	}, "test", "ctx-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "host", p, nil)
	guest, err := host.machine("worker", &api.MachineHardware{ProfileRef: "small"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []plan.Step{{ID: "host", Object: "MachineProvider/host", Request: "host-request"}, {ID: "vm", Object: "Machine/worker", Request: "guest", Needs: []string{"host"}}}
	run := engine.Execution{Drivers: map[string]engine.Driver{"host": host, "vm": guest}, State: &engine.State{}, Operation: &engine.Operation{ID: "op", Started: time.Now(), Plan: &plan.Plan{Steps: steps}}, Save: func(*engine.State) error { return nil }}
	ctx := t.Context()
	preview := run.Preview(ctx, true)
	if preview[1].Decision != "create" || f.writes != 0 {
		t.Fatal(preview)
	}
	if err = run.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	if d := run.Preview(ctx, true)[1]; d.Decision != "unchanged" || f.writes != 1 {
		t.Fatal(d)
	}
	rec := run.State.Records["vm"]
	cluster, serial, err := guest.portIdentities(rec)
	var proof map[string]string
	if err != nil || cluster != "cluster" || json.Unmarshal([]byte(serial), &proof) != nil || proof["vm"] != "machine" || proof["rootVolume"] != "root" || proof["rootClaim"] != "claim" {
		t.Fatal("missing allocation proof", err)
	}
	for i := range rec.Receipts {
		old := rec.Receipts[i]
		rec.Receipts[i].UID = "replacement"
		if _, _, err = guest.portIdentities(rec); err == nil {
			t.Fatal("accepted different allocation", i)
		}
		rec.Receipts[i] = old
	}
	for _, field := range []*string{&rec.Request, &rec.Creator, &rec.ApprovedPin} {
		old := *field
		*field = "replacement"
		if _, _, err = guest.portIdentities(rec); err == nil {
			t.Fatal("accepted different creation request")
		}
		*field = old
	}
	f.disk = "new"
	if d := run.Preview(ctx, true)[1]; d.Decision != "blocked" {
		t.Fatal(d)
	}
	f.namespace = "new"
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal(d)
	}
}
