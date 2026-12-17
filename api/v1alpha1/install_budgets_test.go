package v1alpha1

import (
	"testing"
	"time"
)

func armBounds(t *testing.T, name string, count int) []InstallBounds {
	t.Helper()
	bounds, ok := InstallBoundsOf(name)
	if !ok || bounds.Round <= 0 || bounds.Margin <= 0 {
		t.Fatalf("arm %s has no install bounds: %+v", name, bounds)
	}
	out := make([]InstallBounds, count)
	for i := range out {
		out[i] = bounds
	}
	return out
}

func TestInstallBootBudgetCoversEveryRound(t *testing.T) {
	// Proves: OPENSHIFT-62
	round := armBounds(t, "baremetal", 1)[0].Round
	for _, test := range []struct{ nodes, rounds int }{{3, 1}, {4, 1}, {5, 2}, {6, 2}, {8, 2}, {9, 3}, {12, 3}} {
		budgets := NewInstallBudgets(armBounds(t, "baremetal", test.nodes), InstallBootWidth)
		want := int((time.Duration(test.rounds)*round + installReadiness) / time.Second)
		if budgets.BootSeconds != want || budgets.FanOut != InstallBootWidth {
			t.Errorf("%d physical nodes: boot %d fanOut %d, want %d rounds = %d s", test.nodes, budgets.BootSeconds, budgets.FanOut, test.rounds, want)
		}
		if budgets.BootSeconds <= 1800 && test.rounds > 1 {
			t.Errorf("%d physical nodes keep the old flat 1800 s", test.nodes)
		}
	}
}

func TestInstallBudgetsFollowTheSlowestArm(t *testing.T) {
	// Proves: OPENSHIFT-62
	guests := NewInstallBudgets(armBounds(t, "kubevirt", 6), InstallBootWidth)
	servers := NewInstallBudgets(armBounds(t, "baremetal", 6), InstallBootWidth)
	if guests.BootSeconds == servers.BootSeconds {
		t.Fatalf("guests and servers share the boot budget %d", guests.BootSeconds)
	}
	mixed := append(armBounds(t, "kubevirt", 3), armBounds(t, "baremetal", 3)...)
	if got := NewInstallBudgets(mixed, InstallBootWidth); got.BootSeconds != servers.BootSeconds || got.RoundMarginSeconds != servers.RoundMarginSeconds {
		t.Fatalf("mixed cluster %+v, want the servers' %+v", got, servers)
	}
}

func TestNarrowerBootWidthAddsRoundsAndLimit(t *testing.T) {
	// Proves: OPENSHIFT-62
	arms := armBounds(t, "baremetal", 6)
	pinned := NewInstallBudgets(arms, InstallBootWidth)
	lent := NewInstallBudgets(arms, 2)
	if lent.BootSeconds <= pinned.BootSeconds || lent.Limit(6) <= pinned.Limit(6) {
		t.Fatalf("width 2 gives boot %d limit %s, width 4 gives %d and %s", lent.BootSeconds, lent.Limit(6), pinned.BootSeconds, pinned.Limit(6))
	}
	for width := 1; width <= 6; width++ {
		if got := NewInstallBudgets(arms, width).Limit(6); got > InstallCeiling(arms) {
			t.Errorf("width %d limit %s exceeds the plan ceiling %s", width, got, InstallCeiling(arms))
		}
	}
}

func TestInstallLimitGrowsPastTheOldFlatCeiling(t *testing.T) {
	// Proves: OPENSHIFT-62
	budgets := NewInstallBudgets(armBounds(t, "baremetal", 12), InstallBootWidth)
	want := time.Duration(budgets.BootSeconds+budgets.BootstrapSeconds+budgets.InstallSeconds)*time.Second + installFixedMargin + 3*time.Duration(budgets.RoundMarginSeconds)*time.Second
	if got := budgets.Limit(12); got != want || got <= 4*time.Hour {
		t.Fatalf("limit %s, want %s above 4h", got, want)
	}
}

func TestEveryProviderArmStatesInstallBounds(t *testing.T) {
	// Proves: OPENSHIFT-62
	for _, name := range []string{"baremetal", "libvirt", "vsphere", "kubevirt"} {
		armBounds(t, name, 1)
	}
	if _, ok := InstallBoundsOf("unknown"); ok {
		t.Fatal("an unknown arm has install bounds")
	}
}
