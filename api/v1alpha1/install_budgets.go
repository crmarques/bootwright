package v1alpha1

import "time"

// InstallBounds are what one provider arm needs of the agent install: Round
// for one round of node boots and Margin for the controller calls of one round.
type InstallBounds struct {
	Round, Margin time.Duration
}

const (
	// InstallBootWidth is the number of nodes booted at once, before a run lends less.
	InstallBootWidth = 4

	installReadiness     = 10 * time.Minute
	installBootstrap     = 5400 * time.Second
	installComplete      = 5400 * time.Second
	installFixedMargin   = 30 * time.Minute
	installCeilingMargin = time.Hour
)

// InstallBudgets bound each phase of an agent install, in seconds.
type InstallBudgets struct {
	BootSeconds        int `json:"bootSeconds"`
	BootstrapSeconds   int `json:"bootstrapSeconds"`
	InstallSeconds     int `json:"installSeconds"`
	RoundMarginSeconds int `json:"roundMarginSeconds"`
	FanOut             int `json:"fanOut"`
}

func rounds(nodes, width int) int {
	width = max(width, 1)
	return (max(nodes, 1) + width - 1) / width
}

// NewInstallBudgets derives the budgets of nodes booted width at a time.
// Every round takes the longest allowance among the arms of the nodes.
func NewInstallBudgets(arms []InstallBounds, width int) InstallBudgets {
	var round, margin time.Duration
	for _, arm := range arms {
		round, margin = max(round, arm.Round), max(margin, arm.Margin)
	}
	n := rounds(len(arms), width)
	return InstallBudgets{
		BootSeconds:        int((time.Duration(n)*round + installReadiness) / time.Second),
		BootstrapSeconds:   int(installBootstrap / time.Second),
		InstallSeconds:     int(installComplete / time.Second),
		RoundMarginSeconds: int(margin / time.Second),
		FanOut:             max(width, 1),
	}
}

// Limit bounds one run of the install: its phases, one margin per round and
// a fixed margin.
func (b InstallBudgets) Limit(nodes int) time.Duration {
	phases := time.Duration(b.BootSeconds+b.BootstrapSeconds+b.InstallSeconds) * time.Second
	return phases + installFixedMargin + time.Duration(rounds(nodes, b.FanOut)*b.RoundMarginSeconds)*time.Second
}

// InstallCeiling bounds the step of an install under any boot width, so that
// the plan never ends a run before its own limit.
func InstallCeiling(arms []InstallBounds) time.Duration {
	return NewInstallBudgets(arms, 1).Limit(len(arms)) + installCeilingMargin
}

// InstallBoundsOf returns the bounds of the arm named name.
func InstallBoundsOf(name string) (InstallBounds, bool) {
	for _, b := range []ProviderBackend{
		(&BaremetalProvider{}).backend(), (&LibvirtProvider{}).backend(),
		(&VSphereProvider{}).backend(), (&KubeVirtProvider{}).backend(),
	} {
		if b.Name == name {
			return b.Install, true
		}
	}
	return InstallBounds{}, false
}
