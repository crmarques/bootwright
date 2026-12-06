package prerequisites

import (
	"context"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

type fipsProbe struct {
	enabled bool
	err     error
	calls   int
}

func (p *fipsProbe) FIPSMode(context.Context) (bool, error) { p.calls++; return p.enabled, p.err }
func fipsCatalog() api.Catalog {
	return api.NewCatalog([]api.Object{api.NewObject(api.OpenShiftCluster, "fixture", api.Value{}, api.MapValue().WithPath(api.BoolValue(true), "security", "fips", "enabled"))})
}
func TestSelectedFIPSClusterRequiresPositiveKernelObservation(t *testing.T) {
	for _, p := range []*fipsProbe{nil, {}, {enabled: true, err: errors.New("unreadable")}, {enabled: true}} {
		var inspector FIPSInspector
		if p != nil {
			inspector = p
		}
		err := CheckClusterFIPS(t.Context(), inspector, fipsCatalog())
		if p != nil && p.enabled && p.err == nil {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		got := diagnostics.Of(err)
		if len(got) != 1 || got[0].Code != "controller.unsupported" {
			t.Fatal(err)
		}
	}
	p := &fipsProbe{}
	if err := CheckClusterFIPS(t.Context(), p, api.NewCatalog(nil)); err != nil || p.calls != 0 {
		t.Fatal("ordinary graph read FIPS mode", err, p.calls)
	}
}
func TestPreflightFIPSFailurePrecedesFurtherHostEffects(t *testing.T) {
	f := newSetupFixture(t)
	current := inspection{catalog: fipsCatalog()}
	err := f.service.settleHost(t.Context(), &current, func(Check) {}, func(string, string) {})
	if got := diagnostics.Of(err); len(got) != 1 || got[0].Code != "controller.unsupported" {
		t.Fatal(err)
	}
}

type fipsHost struct {
	*releaseHost
	probe *fipsProbe
}

func (h fipsHost) FIPSMode(ctx context.Context) (bool, error) { return h.probe.FIPSMode(ctx) }

func settledFIPS(t *testing.T, ctx context.Context, probe *fipsProbe) (Check, error) {
	t.Helper()
	f := newSetupFixture(t)
	f.service.host = fipsHost{releaseHost: f.host, probe: probe}
	var settled []Check
	current := inspection{catalog: api.NewCatalog(nil)}
	err := f.service.settleHost(ctx, &current, func(check Check) {
		if check.ID == "fips-mode" {
			settled = append(settled, check)
		}
	}, func(string, string) {})
	if err != nil || len(settled) != 1 {
		return Check{}, err
	}
	return settled[0], nil
}

func TestAnUnreadableFIPSFlagWithNoFIPSClusterIsNotVerifiedAndNotAStop(t *testing.T) {
	unreadable := diagnostics.NewFailure("controller.unsupported", "the kernel's FIPS mode flag /proc/sys/crypto/fips_enabled cannot be read as 0 or 1", "")
	check, err := settledFIPS(t, t.Context(), &fipsProbe{err: unreadable})
	if err != nil {
		t.Fatal(err)
	}
	if check.Status != "ready" || check.Scope != HostScope || check.Observed != "not verified: the kernel's FIPS mode flag /proc/sys/crypto/fips_enabled cannot be read as 0 or 1" {
		t.Fatalf("%+v", check)
	}
}

func TestAnUnreadableFIPSFlagNamesOnlyBootwrightsOwnBoundedReason(t *testing.T) {
	check, err := settledFIPS(t, t.Context(), &fipsProbe{err: errors.New("contents of the flag file")})
	if err != nil || check.Observed != "not verified: the value could not be read" {
		t.Fatalf("%+v %v", check, err)
	}
	long := diagnostics.NewFailure("controller.unsupported", strings.Repeat("é", informationalReasonBound*3), "")
	check, err = settledFIPS(t, t.Context(), &fipsProbe{err: long})
	if err != nil || check.Observed != "not verified: "+strings.Repeat("é", informationalReasonBound) {
		t.Fatalf("%+v %v", check, err)
	}
}

func TestAReadableFIPSFlagWithNoFIPSClusterStaysInformational(t *testing.T) {
	for _, tc := range []struct {
		probe *fipsProbe
		want  string
	}{{&fipsProbe{}, "disabled"}, {&fipsProbe{enabled: true}, fipsEnabled}} {
		check, err := settledFIPS(t, t.Context(), tc.probe)
		if err != nil || check.Required != tc.want || check.Observed != tc.want || check.Status != "ready" {
			t.Fatalf("%+v %v", check, err)
		}
	}
}

func TestACancelledFIPSReadStillStopsInsteadOfReadingNotVerified(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := settledFIPS(t, ctx, &fipsProbe{err: ctx.Err()}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
