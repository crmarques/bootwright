package ceph

import (
	"context"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
	"github.com/crmarques/bootwright/internal/trust"
)

type Runner interface {
	Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)
}

type SignOnFirewallProofs interface {
	Planned(reconciliation.Block, machine.ListenerRestriction) bool
	Ready(lifecycle.BlockEvidence, machine.ListenerRestriction) bool
	DeclinesDashboard(context.Context, string) bool
}

const (
	PinnedTransport = "verifiedTunnel"
	PinnedPlatform  = "linux/amd64"
)

func ValidImageDigest(value string) bool {
	digits, found := strings.CutPrefix(value, "sha256:")
	if !found || len(digits) != 64 {
		return false
	}
	for _, c := range digits {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

var AuxiliaryNames = []string{"alertmanager", "alloy", "grafana", "haproxy", "keepalived", "loki", "nginx", "node_exporter", "nvmeof",
	"oauth2_proxy", "prometheus", "promtail", "samba", "samba_metrics", "snmp_gateway"}

var auxiliaryFamilies = map[string][]string{
	"alertmanager": {"alertmanager"}, "alloy": {"alloy"}, "grafana": {"grafana"}, "ingress": {"haproxy", "keepalived"}, "loki": {"loki"},
	"mgmt-gateway": {"nginx"}, "node-exporter": {"node_exporter"}, "nvmeof": {"nvmeof"}, "oauth2-proxy": {"oauth2_proxy"},
	"prometheus": {"prometheus"}, "promtail": {"promtail"}, "smb": {"samba", "samba_metrics"}, "snmp-gateway": {"snmp_gateway"},
}

func auxiliaryNeeds(service api.Value) []string {
	t := service.Get("service_type").Text()
	if t == "ingress" && service.Get("spec", "keepalive_only").Bool() {
		return []string{"keepalived"}
	}
	return slices.Clone(auxiliaryFamilies[t])
}

var ZonePoolSuffixes = cephcluster.ZonePoolSuffixes

var zonePlacementSuffixes = cephcluster.ZonePlacementSuffixes

func Supported(release, packageVersion, ansibleVersion, base, version, transport string) bool {
	return cephcluster.NativeVersion(release) && cephcluster.NativeVersion(packageVersion) && cephcluster.NativeVersion(ansibleVersion) && base != "" && cephcluster.NativeVersion(version) && transport == PinnedTransport
}

type DependencyProofs interface {
	PhysicalMachine(reconciliation.Block, []byte) (PhysicalIdentity, bool, error)
	FIPS([]lifecycle.BlockEvidence, string, string) error
	DataDisk(reconciliation.Block, []byte, string, string, int64, bool) bool
	HostKey([]lifecycle.BlockEvidence, string, string) (trust.HostKey, error)
	PackageTree([]lifecycle.BlockEvidence, string) (PackageTree, error)
}

type HostInventory interface {
	HostInventory(catalog api.Catalog, machine string) []reconciliation.ObjectRef
}

const unsupportedReason = "the selected Ceph coordinates or cluster SSH transport are incomplete or unsafe"
const unsupportedRemedy = "declare bounded version strings, an image repository and verifiedTunnel transport; native transport is refused and host-key verification cannot be disabled"

func failure(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
func unsupportedFailure() error {
	return cephUnsupportedRelease.Fail(unsupportedReason, unsupportedRemedy)
}

func ContentDigest() string {
	return reconciliation.ContentDigestOf(Implementation, Version, EvidenceVersion, PackageVersion, RetirementVersion, TiebreakerEvidenceVersion,
		ManagersEvidenceVersion, "managers-stopped-before-fsid-removal", "registered-manager-power-and-stop-receipt", "selected-tunnel-image-v1", "health-scoped-to-owned-pools-and-filesystems-v1", "gateway-dashboard-cephadm-client-tls-v1", "gateway-native-ca-endpoint-proof-v1", "gateway-monitoring-logins-v1",
		"gateway-generated-monitoring-logins-v1", "positive-pool-creation-and-typed-keys", "registry-inode-before-link", "independent-native-removal-absence", "gateway-ldap-authentication-v1", "gateway-sts-authentication-v1", "disjoint-ceph-journal-keys-v1", RegistryRefreshRule,
		"remote-run-lease-v1", "reissue-idempotent-tunnel-setters-v1", "enrollment-continues-from-receipts-v1",
		"osd-creation-window-set-difference-v1", "osd-auxiliary-one-lv-clear-v1")
}

const (
	RegistryRefreshRule  = "registry-login-refreshed-before-native-pull-v1"
	registryRefreshCalls = 1
)
