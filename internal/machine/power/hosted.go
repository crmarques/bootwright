package power

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

const lentKubeconfig = "lent:host-kubeconfig"

func credentialSecret(access Access) string {
	if access.HostCluster != "" {
		return lentKubeconfig
	}
	return access.CredentialsRef
}

func credentialReferences(access Access) []string {
	var references []string
	if access.HostCluster == "" && access.CredentialsRef != "" {
		references = append(references, access.CredentialsRef)
	}
	if access.TrustBundleRef != "" {
		references = append(references, access.TrustBundleRef)
	}
	return references
}

func hostedNamespace(access Access) string {
	return substrate.KubeVirtNamespace(access.Endpoint)
}

const runOverhead = 5 * time.Minute

func powerDeadline(arm substrate.Arm, verb Verb) time.Duration {
	bounds, _ := substrate.MachineBoundsFor(arm)
	if verb == EjectMedia {
		return bounds.MediaEject + 4*bounds.StateRead + runOverhead
	}
	if verb == RestartBMC {
		return bounds.ControllerRestart + 4*bounds.StateRead + runOverhead
	}
	return bounds.Power + 2*bounds.StateRead + runOverhead
}

func readDeadline(survey ReadSurvey) time.Duration {
	total := runOverhead
	for _, target := range survey.Targets {
		bounds, _ := substrate.MachineBoundsFor(target.Arm)
		total += bounds.StateRead
	}
	return total
}

type warnings struct {
	mu       sync.Mutex
	reported []diagnostics.Diagnostic
}

func (w *warnings) notRevoked(message string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reported = append(w.reported, diagnostics.Diagnostic{Severity: "warning", Code: "substrate.lend-not-revoked", Message: message})
}

func (w *warnings) list() []diagnostics.Diagnostic {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.reported)
}

func (s Service) lend(ctx context.Context, runtime lifecycle.Runtime, access Access, object string, placement machine.Placement,
	digest string, deadline time.Duration, reported *warnings) (map[string]secrets.Material, func(), error) {
	if s.access == nil {
		return nil, func() {}, failure("access.unavailable", "the access of host cluster "+access.HostCluster+" cannot be lent by this executable", "")
	}
	lent, back, err := s.access.LendHostAccess(ctx, HostLend{
		Runtime: runtime, Cluster: access.HostCluster, Namespace: hostedNamespace(access), Machine: object,
		Placement: placement, Digest: digest, Deadline: deadline, NotRevoked: reported.notRevoked,
	})
	if err != nil {
		lent.Clear()
		return nil, func() {}, err
	}
	material := maps.Clone(runtime.Material)
	if material == nil {
		material = map[string]secrets.Material{}
	}
	material[lentKubeconfig] = lent
	return material, back, nil
}
