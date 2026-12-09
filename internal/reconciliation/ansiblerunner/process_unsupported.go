//go:build !(linux && amd64)

package ansiblerunner

import (
	"context"
	"maps"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type Runner struct {
	playbooks map[string]string
	readOnly  map[string]bool
}

func New(playbooks map[string]string, _ prerequisites.AutomationStager) Runner {
	return Runner{playbooks: maps.Clone(playbooks)}
}

func (Runner) Sweep() error { return nil }

func (Runner) AdapterStopped(string, string) (bool, string) { return true, "" }

func (Runner) BeginInvocation(ctx context.Context) (context.Context, func()) {
	return context.WithCancel(ctx)
}

func (Runner) Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
	return lifecycle.RunResult{NotStarted: true}, runnerUnsupportedPlatform.Fail("lifecycle adapter execution requires Linux on amd64", "")
}
