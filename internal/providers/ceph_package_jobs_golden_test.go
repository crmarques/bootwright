package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
)

// -update on TestCephPackageJobsGolden rewrites testdata/ceph-package-jobs.golden.
func jobGolden(t *testing.T, name string, job runner.PackageJob) map[string]any {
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
	for path, data := range job.Books {
		if len(data) == 0 {
			t.Fatal("empty embedded book", path)
		}
		names = append(names, path)
	}
	slices.Sort(names)
	return map[string]any{"job": name, "book": job.Book, "groups": groups, "values": job.Values, "outputs": job.Outputs, "observe": job.Observe, "books": names}
}

func TestCephPackageJobsGolden(t *testing.T) {
	host := runner.SSH{Address: "192.0.2.10", User: "lifecycle", Port: 22, Sudo: true, HostKey: trust.HostKey{Type: "ssh-ed25519", PublicKey: "AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLE"}}
	retire := cephRetireJob(host, map[string]any{"fsid": "00000000-0000-0000-0000-000000000001", "daemons": []string{"mon.a", "osd.0"}, "phase": "observe"})
	daemons, err := cephDaemonsJob(host, "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cephDaemonsJob(host, ""); err == nil {
		t.Fatal("empty Ceph identity accepted")
	}
	if retire.Book != "ansible/retire.yml" || len(retire.Books) != 2 || len(daemons.Books) != 1 {
		t.Fatal("unexpected embedded books")
	}
	got, err := json.MarshalIndent([]map[string]any{jobGolden(t, "retire", retire), jobGolden(t, "daemons", daemons)}, "", "  ")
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
