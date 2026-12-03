package firewalllocal

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/firewall"
)

func sharedInspector(reads *Reads, read func(context.Context, []string) ([]byte, error)) Inspector {
	return Inspector{
		Interfaces: func() ([]Interface, error) {
			return []Interface{{Name: "synthetic0", Addresses: []netip.Addr{netip.MustParseAddr("192.0.2.1")}}}, nil
		},
		Read: read, Shared: reads,
	}
}

var sharedAnswers = map[string]string{
	"--state": "running", "--query-panic": "no", "--get-active-zones": "public\n  interfaces: synthetic0",
	"--get-active-policies": "", "--direct --get-all-rules": "", "--direct --get-all-passthroughs": "",
	"--get-zone-of-interface=synthetic0": "public", "--zone=public --list-rich-rules": "",
	"--zone=public --list-all":                "public\n  target: default\n  sources:\n  services: bootwright-lab-artifacts\n  ports:\n  protocols:\n  forward-ports:\n  source-ports:\n  rich rules:",
	"--info-service=bootwright-lab-artifacts": "bootwright-lab-artifacts\n  ports: 8443/tcp\n  protocols:\n  source-ports:\n  modules:\n  destination:\n  includes:\n  helpers:",
}

func TestConcurrentChecksShareOneFirewalldReadThatBeganAfterThem(t *testing.T) {
	const checks = 16
	var mu sync.Mutex
	counts := map[string]int{}
	reads := NewReads()
	inspector := sharedInspector(reads, func(_ context.Context, args []string) ([]byte, error) {
		time.Sleep(5 * time.Millisecond)
		key := strings.Join(args, " ")
		mu.Lock()
		counts[key]++
		mu.Unlock()
		return []byte(sharedAnswers[key]), nil
	})
	socket := []firewall.Socket{{Object: "ArtifactServer/artifact-server", Address: "192.0.2.1", Protocol: "tcp", Port: 8443}}
	start := make(chan struct{})
	results := make(chan firewall.Check, checks)
	var group sync.WaitGroup
	for range checks {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			observed, err := firewall.CheckSockets(context.Background(), inspector, socket)
			if err != nil || len(observed) != 1 {
				t.Errorf("check = %+v, %v", observed, err)
				return
			}
			results <- observed[0]
		}()
	}
	close(start)
	group.Wait()
	close(results)
	for check := range results {
		if check.Observation.Status != "open" {
			t.Fatalf("a concurrent check observed %+v", check.Observation)
		}
	}
	for key, count := range counts {
		if count >= checks/2 {
			t.Fatalf("%q read %d times by %d concurrent checks; they did not share", key, count, checks)
		}
	}
}

func TestASharedCheckNeverReusesAReadThatBeganBeforeIt(t *testing.T) {
	calls := 0
	inspector := sharedInspector(NewReads(), func(_ context.Context, args []string) ([]byte, error) {
		calls++
		return []byte(sharedAnswers[strings.Join(args, " ")]), nil
	})
	socket := []firewall.Socket{{Address: "192.0.2.1", Protocol: "tcp", Port: 8443}}
	for range 2 {
		time.Sleep(time.Millisecond)
		if _, err := firewall.CheckSockets(context.Background(), inspector, socket); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2*len(sharedAnswers) {
		t.Fatalf("two successive checks started %d reads, want %d", calls, 2*len(sharedAnswers))
	}
}

func TestAReadWhoseCallerExpiredIsNeverShared(t *testing.T) {
	reads := NewReads()
	began := time.Now()
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reads.read(expired, []string{"--state"}, began, func(context.Context, []string) ([]byte, error) {
		t.Fatal("an expired caller started a read")
		return nil, nil
	}); err == nil {
		t.Fatal("an expired caller got an answer")
	}
	during, stop := context.WithCancel(context.Background())
	if _, err := reads.read(during, []string{"--state"}, began, func(ctx context.Context, _ []string) ([]byte, error) {
		stop()
		return []byte("partial"), ctx.Err()
	}); err == nil {
		t.Fatal("a read whose caller expired returned no error")
	}
	calls := 0
	data, err := reads.read(context.Background(), []string{"--state"}, began, func(context.Context, []string) ([]byte, error) {
		calls++
		return []byte("running"), nil
	})
	if err != nil || string(data) != "running" || calls != 1 {
		t.Fatalf("read = %q, %v after %d fresh calls", data, err, calls)
	}
}
