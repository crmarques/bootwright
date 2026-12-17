package runner

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/trust"
)

// update rewrites testdata/ceph-package-jobs.golden instead of comparing it:
// ./scripts/go test ./internal/runner -run TestCephPackageJobsGolden -update
var update = flag.Bool("update", false, "rewrite testdata/ceph-package-jobs.golden from the current output")

func jobGolden(t *testing.T, name string, job PackageJob, books map[string][]byte) map[string]any {
	t.Helper()
	groups := map[string]any{}
	for group, members := range job.Groups {
		hosts := map[string]any{}
		for member, host := range members {
			hosts[member] = map[string]any{"address": host.Address, "user": host.User, "port": host.Port, "sudo": host.Sudo, "hostKey": host.HostKey.Type + " " + host.HostKey.PublicKey}
		}
		groups[group] = hosts
	}
	var names []string
	for path, data := range books {
		if len(data) == 0 {
			t.Fatal("empty embedded book", path)
		}
		names = append(names, path)
	}
	slices.Sort(names)
	return map[string]any{"job": name, "book": job.Book, "groups": groups, "values": job.Values, "outputs": job.Outputs, "observe": job.Observe, "books": names}
}

func TestCephPackageJobsGolden(t *testing.T) {
	host := SSH{Address: "192.0.2.10", User: "lifecycle", Port: 22, Sudo: true, HostKey: trust.HostKey{Type: "ssh-ed25519", PublicKey: "AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLE"}}
	retire, retireBooks := cephRetireJob(host, map[string]any{"fsid": "00000000-0000-0000-0000-000000000001", "daemons": []string{"mon.a", "osd.0"}, "phase": "observe"})
	daemons, daemonBooks, err := cephDaemonsJob(host, "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = cephDaemonsJob(host, ""); err == nil {
		t.Fatal("empty Ceph identity accepted")
	}
	if retire.Book != "ansible/retire.yml" || len(retireBooks) != 2 || len(daemonBooks) != 1 {
		t.Fatal("unexpected embedded books")
	}
	got, err := json.MarshalIndent([]map[string]any{jobGolden(t, "retire", retire, retireBooks), jobGolden(t, "daemons", daemons, daemonBooks)}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "ceph-package-jobs.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != string(got) {
		t.Errorf("Ceph package jobs changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
