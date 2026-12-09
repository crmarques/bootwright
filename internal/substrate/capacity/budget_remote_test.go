package capacity_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/storage/preflightlocal"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
)

type remoteAnswers map[string]string

func (r remoteAnswers) Run(_ context.Context, _, _ string, argv []string, bound int) ([]byte, int, error) {
	if answer, found := r[strings.Join(argv, " ")]; found && len(answer) <= bound {
		return []byte(answer), 0, nil
	}
	return nil, 0, errors.New("unanswered")
}

func remoteBudget(answers remoteAnswers) capacity.Budget {
	return capacity.Budget{
		Observer: preflightlocal.Observer{Remote: answers},
		Reserves: func(capacity.Target) capacity.Reserve { return capacity.Reserve{Configured: true} },
	}
}

func completeAnswers() remoteAnswers {
	return remoteAnswers{
		"/usr/bin/nproc":             "8\n",
		"/usr/bin/cat /proc/meminfo": "MemTotal: 2048 kB\nMemAvailable: 1024 kB\n",
		"/usr/bin/stat --file-system --format=%a %S %i -- /pool":                                   "10 1024 ab\n",
		"/usr/bin/find /etc/libvirt/qemu /run/libvirt/qemu -maxdepth 1 -type f -name *.xml -print": "",
		"/usr/bin/stat --format=%f -- /etc/libvirt/qemu /run/libvirt/qemu":                         "41ed\n41ed\n",
	}
}

func remoteAllocation() capacity.Allocation {
	return capacity.Allocation{Machine: "guest", Host: "host", Pool: "/pool", Context: "lab", Domain: "guest", UUID: "u1", Quantities: capacity.Quantities{CPU: 2, Memory: 1 << 20, Disk: 10 << 10}}
}

func TestASecondContextChargesTheLargerConfiguredMemoryOfAMarkedDomainOnce(t *testing.T) {
	answers := completeAnswers()
	answers["/usr/bin/cat /proc/meminfo"] = "MemTotal: 4096 kB\nMemAvailable: 4096 kB\n"
	const config = "/etc/libvirt/qemu/other.xml"
	const running = "/run/libvirt/qemu/other.xml"
	const lookup = "/usr/bin/find /etc/libvirt/qemu /run/libvirt/qemu -maxdepth 1 -type f -name *.xml -print"
	const tail = "/usr/bin/tail -v -n +1 -- " + config + " " + running
	const prefix = `<domain><name>other</name><uuid>u2</uuid><vcpu>2</vcpu>`
	const marker = `<metadata><owner xmlns="https://bootwright.io/substrate/v1"/></metadata>`
	request := remoteAllocation()
	request.Quantities.Memory = 2 << 20
	memory := func() capacity.Check {
		t.Helper()
		checks, err := remoteBudget(answers).Check(t.Context(), []capacity.Allocation{request}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, check := range checks {
			if check.Capacity.Resource == "memory" {
				return check
			}
		}
		t.Fatal("missing memory check")
		return capacity.Check{}
	}
	if row := memory(); row.Status != capacity.Passed {
		t.Fatalf("before the other context creates its domain, memory is %+v", row)
	}
	answers[lookup] = config + "\n" + running + "\n"
	answers[tail] = "==> " + config + " <==\n" + prefix + marker + `<memory unit="MiB">2</memory></domain>` + "\n\n" +
		"==> " + running + " <==\n" + `<domstatus pid="7">` + prefix + `<memory unit="KiB">3072</memory></domain></domstatus>` + "\n"
	if row := memory(); row.Status != capacity.Failed || row.Capacity.Available != 1<<20 {
		t.Fatalf("with the other domain, memory is %+v (%+v)", row, row.Capacity)
	}
}

func TestResidentMemoryCreditStaysWithinPhysicalMemory(t *testing.T) {
	owned := remoteAllocation()
	owned.Allocated = true
	fresh := remoteAllocation()
	fresh.Machine, fresh.Domain, fresh.UUID = "fresh", "fresh", "u2"
	limit := int64(1 << 20)
	budget := capacity.Budget{
		Observer: observeFunc(func(context.Context, capacity.Target) (capacity.Facts, error) {
			return capacity.Facts{
				Available: capacity.Quantities{CPU: 8, Memory: limit, Disk: 100 << 10},
				CPUKnown:  true, MemoryKnown: true, DiskKnown: true, DiskIdentity: "disk", MemoryLimit: &limit,
				Reusable: map[string]capacity.Quantities{owned.Machine: {Memory: limit}},
			}, nil
		}),
		Reserves: func(capacity.Target) capacity.Reserve { return capacity.Reserve{Configured: true} },
	}
	checks := mustCheck(t, budget, []capacity.Allocation{owned, fresh}, nil)
	for _, check := range checks {
		if check.Capacity.Resource == "memory" {
			if check.Status != capacity.Failed || check.Capacity.Available != limit {
				t.Fatalf("memory with reusable resident credit is %+v (%+v)", check, check.Capacity)
			}
			return
		}
	}
	t.Fatal("missing memory check")
}

func TestRemoteTargetWithCompleteFactsPassesAndAMissingFactStaysUnknown(t *testing.T) {
	checks, err := remoteBudget(completeAnswers()).Check(context.Background(), []capacity.Allocation{remoteAllocation()}, nil, false)
	if err != nil || len(checks) != 3 {
		t.Fatalf("%+v %v", checks, err)
	}
	for _, check := range checks {
		if check.Status != capacity.Passed {
			t.Fatalf("%+v", check)
		}
	}
	for command := range completeAnswers() {
		answers := completeAnswers()
		delete(answers, command)
		checks, err := remoteBudget(answers).Check(context.Background(), []capacity.Allocation{remoteAllocation()}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		unknown := 0
		for _, check := range checks {
			if check.Status == capacity.Passed {
				continue
			}
			if check.Status != capacity.Unknown {
				t.Fatalf("%s: %+v", command, check)
			}
			unknown++
		}
		if unknown == 0 {
			t.Fatalf("%s: every fact passed without it", command)
		}
	}
}

func TestRemoteTargetCarriesItsContextAndRefusesAMixedOne(t *testing.T) {
	var seen capacity.Target
	budget := capacity.Budget{Observer: observeFunc(func(_ context.Context, target capacity.Target) (capacity.Facts, error) {
		seen = target
		return capacity.Facts{}, nil
	})}
	other := remoteAllocation()
	other.Machine, other.UUID = "second", "u2"
	if _, err := budget.Check(context.Background(), []capacity.Allocation{remoteAllocation(), other}, nil, false); err != nil || seen.Context != "lab" || len(seen.Allocations) != 2 {
		t.Fatalf("%+v %v", seen, err)
	}
	other.Context = "elsewhere"
	if _, err := budget.Check(context.Background(), []capacity.Allocation{remoteAllocation(), other}, nil, false); err == nil {
		t.Fatal("one check spanned two contexts")
	}
}

type observeFunc func(context.Context, capacity.Target) (capacity.Facts, error)

func (f observeFunc) Observe(ctx context.Context, target capacity.Target) (capacity.Facts, error) {
	return f(ctx, target)
}

type deadlineObserver struct {
	lock    *sync.Mutex
	budgets map[bool]time.Duration
}

func (o deadlineObserver) Observe(ctx context.Context, target capacity.Target) (capacity.Facts, error) {
	deadline, _ := ctx.Deadline()
	o.lock.Lock()
	defer o.lock.Unlock()
	o.budgets[target.Local] = time.Until(deadline)
	return capacity.Facts{}, nil
}

// A host reached over its verified access opens one session per fixed command,
// so its observation has the remote budget; a local one keeps the short one.
func TestRemoteTargetObservesWithinTheRemoteProbeBudget(t *testing.T) {
	observer := deadlineObserver{lock: &sync.Mutex{}, budgets: map[bool]time.Duration{}}
	budget := capacity.Budget{Observer: observer, Reserves: func(capacity.Target) capacity.Reserve { return capacity.Reserve{Configured: true} }}
	allocations := []capacity.Allocation{
		{Machine: "local", Host: "controller", Pool: "/a", Local: true, Quantities: capacity.Quantities{CPU: 1}},
		{Machine: "remote", Host: "libvirt-host", Pool: "/b", Context: "lab", Quantities: capacity.Quantities{CPU: 1}},
	}
	if _, err := budget.Check(context.Background(), allocations, nil, false); err != nil {
		t.Fatal(err)
	}
	if local, remote := observer.budgets[true], observer.budgets[false]; local > capacity.ProbeTimeout || local <= 0 ||
		remote <= capacity.ProbeTimeout || remote > capacity.RemoteProbeTimeout {
		t.Fatalf("local %v remote %v", local, remote)
	}
}
