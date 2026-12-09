package ceph

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// refusingRunner answers as the lifecycle runner does when the adapter
// publishes a refused record: with the failure its caller gave that reason,
// and a reason its caller did not name is an invalid protocol.
type refusingRunner struct {
	reason  string
	request lifecycle.RunRequest
}

func (r *refusingRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.request = request
	if named := request.Refusals[r.reason]; named != nil {
		return lifecycle.RunResult{}, named
	}
	return lifecycle.RunResult{}, failure("lifecycle.unknown", "the adapter capability protocol was invalid", "")
}

func TestAHostRefusalReachesTheOperatorWithItsRemedy(t *testing.T) {
	e, _, proofs := hostExecution(t, "node-2")
	runner := &refusingRunner{reason: "image-pull"}
	result, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e)
	d := diagnostics.Of(err)
	if result.Outcome == reconciliation.OutcomeChanged || len(d) != 1 || d[0].Code != cephBoundaryUnproved.Code ||
		d[0].Message != "the frozen Ceph image or an auxiliary image digest could not be pulled within its three bounded attempts" ||
		d[0].Remediation != "inspect the attempt's adapter output, then apply again; host preparation resumes from its journal" {
		t.Fatalf("an image-pull refusal reached the operator as %+v %+v", result, d)
	}
}

func TestRetainedRootResidueNamesDestroyAsTheRemedy(t *testing.T) {
	d := diagnostics.Of(hostRefusals()["not-removed"])
	if len(d) != 1 || d[0].Code != cephBoundaryUnproved.Code || !strings.Contains(d[0].Remediation, "continue the same destroy") {
		t.Fatalf("a retained-root removal refusal reached the operator as %+v", d)
	}
}

func TestAPackageRefusalReachesTheOperatorWithWhatToCheck(t *testing.T) {
	for reason, want := range map[string]string{
		"package-license": "Entitlement.spec.license.accept", "package-signature": "publisher keys", "package-resolution": "IBM Ceph repository",
		"package-transaction": "dnf log", "package-acquisition": "network path", "ceph-host-packages-busy": "current preflight finishes",
		"preflight-host": "supported RHEL package tooling", "preflight-unsupported": "frozen package decision",
		"preflight-firewall": "enable and start firewalld", "preflight-keys": "declared publisher keys",
		"preflight-repository": "repository path", "preflight-failed": "native error", "preflight-state": "retained preflight attempt",
	} {
		t.Run(reason, func(t *testing.T) {
			e, _, proofs := hostExecution(t, "node-1")
			_, err := NewHost(&refusingRunner{reason: reason}).WithProofs(proofs).Apply(context.Background(), e)
			if d := diagnostics.Of(err); len(d) != 1 || d[0].Message == "the adapter capability protocol was invalid" || !strings.Contains(d[0].Remediation, want) {
				t.Fatalf("a %s refusal reached the operator as %+v", reason, d)
			}
		})
	}
}

// A named refusal ends the attempt with its entry's code: an unknown-coded one
// leaves the block's effect unknown, for the next apply to observe first, and
// an unsupported-coded one fails it.
func TestANamedHostRefusalsCodeDecidesTheAttemptOutcome(t *testing.T) {
	for reason, want := range map[string]reconciliation.Outcome{"image-pull": reconciliation.OutcomeUnknown, "package-license": reconciliation.OutcomeFailed} {
		t.Run(reason, func(t *testing.T) {
			e, _, proofs := hostExecution(t, "node-1")
			result, err := NewHost(&refusingRunner{reason: reason}).WithProofs(proofs).Apply(context.Background(), e)
			if err == nil || result.Outcome != want || lifecycle.AttemptOutcome(err) != want {
				t.Fatalf("a %s refusal ended the attempt %q (%v), want %q", reason, result.Outcome, diagnostics.Of(err), want)
			}
		})
	}
}

func TestAClusterRefusalReachesTheOperatorWithItsRemedy(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	runner := &refusingRunner{reason: "dashboard-drift"}
	observation, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 ||
		d[0].Message != "the Ceph dashboard user admin no longer matches the password this context's custody holds" ||
		!strings.Contains(d[0].Remediation, "bootwright cluster info --secrets --name <cluster>") {
		t.Fatalf("a dashboard-drift refusal reached the operator as %+v %+v", observation, d)
	}
}

func TestAForeignClientRefusalNamesTheClientAndFrozenInputRecovery(t *testing.T) {
	e := clientExecution(t)
	var r Request
	if err := json.Unmarshal(e.Block.Request, &r); err != nil {
		t.Fatal(err)
	}
	e = withMaterial(e, r)
	_, err := New(api.CephClient, &refusingRunner{reason: "foreign-client"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if len(d) != 1 || d[0].Code != cephForeign.Code ||
		d[0].Message != "Ceph client client.consumer exists that this operation did not create" ||
		!strings.Contains(d[0].Remediation, "outside Bootwright") ||
		!strings.Contains(d[0].Remediation, "bootwright destroy --context <context>") ||
		!strings.Contains(d[0].Remediation, "bootwright context update") ||
		!strings.Contains(d[0].Remediation, "never adopts") {
		t.Fatalf("a foreign-client refusal reached the operator as %+v", d)
	}
}

func TestADashboardManagerRefusalNamesTheManagerContainerNotTheAdminUser(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	runner := &refusingRunner{reason: "dashboard-manager"}
	observation, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephDrifted.Code ||
		d[0].Message != "a Ceph MGR's container or dashboard port no longer matches the deployment this operation recorded" ||
		!strings.Contains(d[0].Remediation, "ceph orch ps --daemon_type mgr") || strings.Contains(d[0].Message, "admin") {
		t.Fatalf("a dashboard-manager refusal reached the operator as %+v %+v", observation, d)
	}
}

func TestACallHomeUnqualifiedRefusalReachesTheOperatorAsUnsupportedWithItsRemedy(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	runner := &refusingRunner{reason: "call-home-unqualified"}
	_, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if len(d) != 1 || d[0].Code != cephUnqualified.Code || d[0].Message != "IBM Call Home intent has no qualified path on the selected Ceph build" ||
		d[0].Remediation != "the apply froze this input, so take back what it owns with bootwright destroy --context <context>, "+
			"correct spec.distribution.ibm.callHome for the selected build with bootwright context update, then apply; see .agents/knowledge/version-specializations.md" {
		t.Fatalf("a call-home-unqualified refusal reached the operator as %+v", d)
	}
}

func TestANativeOptionUndeclaredRefusalNamesTheDestroyItsInputChangeNeeds(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	runner := &refusingRunner{reason: "native-option-undeclared"}
	_, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if len(d) != 1 || d[0].Code != cephUnqualified.Code ||
		!strings.HasPrefix(d[0].Remediation, "the apply froze this input, so take back what it owns with bootwright destroy --context <context>, ") ||
		!strings.Contains(d[0].Remediation, "with bootwright context update, then apply") {
		t.Fatalf("a native-option-undeclared refusal reached the operator as %+v", d)
	}
}

func TestADirtyOSDDiskRefusesByItsOwnNameAndLeavesTheAttemptFailed(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	generic := diagnostics.Of(adapterRefusals()["remote-refusal"])[0]
	messages := map[string]string{
		"device-not-empty": "an OSD disk on a Ceph host holds a partition table, filesystem, LVM or other signature whose owned allocation this operation cannot prove",
		"foreign-osd":      "an OSD disk on a Ceph host, or the Ceph cluster itself, holds a Ceph OSD of another cluster or one this operation did not create",
	}
	for reason, message := range messages {
		_, err := New(api.CephCluster, &refusingRunner{reason: reason}).Observe(context.Background(), e)
		d := diagnostics.Of(err)
		if len(d) != 1 || d[0].Code != cephDeviceRefused.Code || d[0].Message != message || d[0].Message == generic.Message ||
			!strings.HasPrefix(d[0].Remediation, osdDiskRemedy) || lifecycle.AttemptOutcome(err) != reconciliation.OutcomeFailed {
			t.Fatalf("a %s refusal reached the operator as %+v", reason, d)
		}
		for _, step := range []string{"wipefs --no-act <disk>", "spec.hardware.dataDisks", "clear it yourself on the host after confirming it is that disk", "Bootwright never clears a disk it cannot prove its own"} {
			if !strings.Contains(d[0].Remediation, step) {
				t.Fatalf("the %s remedy omits %q: %q", reason, step, d[0].Remediation)
			}
		}
	}
	orphan := diagnostics.Of(adapterRefusals()["foreign-osd"])[0].Remediation
	for _, step := range []string{"purged by the next apply when this operation cleared its disk", "ceph osd purge-new osd.<id> --yes-i-really-mean-it after ceph osd dump shows it never booted"} {
		if !strings.Contains(orphan, step) {
			t.Fatalf("the foreign-osd remedy omits %q: %q", step, orphan)
		}
	}
}

func TestAPartialOSDDiskRefusesUnknownAndNamesOnlyTheOwnedClear(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	for reason, step := range map[string]string{
		"osd-partial":         "clears a data disk only when it holds exactly one ceph-volume volume group with one untagged block volume of this cluster",
		"osd-clear-failed":    "the clear's intent record admits the partly cleared disk",
		"osd-clear-unproved":  "its replay finishes the clear",
		"osd-orphan-booted":   "Bootwright purges only an OSD that never booted",
		"osd-orphan-unproved": "an OSD already gone is not purged again",
	} {
		_, err := New(api.CephCluster, &refusingRunner{reason: reason}).Observe(context.Background(), e)
		d := diagnostics.Of(err)
		if len(d) != 1 || d[0].Code != cephOSDUnproved.Code || strings.Contains(d[0].Message, "could not prove its") ||
			!strings.Contains(d[0].Remediation, step) || lifecycle.AttemptOutcome(err) != reconciliation.OutcomeUnknown {
			t.Fatalf("a %s refusal reached the operator as %+v", reason, d)
		}
	}
	if d := diagnostics.Of(adapterRefusals()["osd-partial"]); !strings.Contains(d[0].Message, "an interrupted OSD creation cannot be told apart from a foreign write") ||
		!strings.Contains(d[0].Remediation, "Bootwright never clears a disk it cannot prove its own") {
		t.Fatalf("an osd-partial refusal reached the operator as %+v", d)
	}
}

func TestAForeignImageRefusalNamesTheSettingAndNeverOverwrites(t *testing.T) {
	r := coreRequest()
	r.Action, r.Settings = "settings", &Settings{Modules: []string{"nfs"}}
	e := withMaterial(executionFor(t, r), r)
	observation, err := New(api.CephCluster, &refusingRunner{reason: "foreign-image"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephForeign.Code ||
		d[0].Message != "a cephadm container_image setting of the Ceph cluster holds an image this operation did not freeze, is set outside the mgr section, or no longer holds the frozen image a declared service needs" ||
		d[0].Remediation != "find the setting the native error names in ceph config dump, then remove it with ceph config rm or set it to the frozen image outside Bootwright and apply again; "+
			"Bootwright never overwrites a container_image setting it did not write" {
		t.Fatalf("a foreign-image refusal reached the operator as %+v %+v", observation, d)
	}
}

func nfsUnitRequest() Request {
	r := coreRequest()
	document := json.RawMessage(`{"placement":{"count":1,"hosts":["node-1"]},"service_id":"files","service_type":"nfs"}`)
	r.Action, r.Service = "service", &ServiceUnit{Documents: []json.RawMessage{document}, ID: "files", Type: "nfs"}
	return r
}

func TestANFSModuleDisabledRefusalNamesTheSettingsBlock(t *testing.T) {
	r := nfsUnitRequest()
	e := withMaterial(executionFor(t, r), r)
	observation, err := New(api.CephCluster, &refusingRunner{reason: "nfs-module-disabled"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephPrerequisite.Code ||
		d[0].Message != "the Ceph cluster's nfs manager module is disabled, although the cluster's settings block enabled it for the declared NFS service" ||
		d[0].Remediation != "enable it again outside Bootwright with ceph mgr module enable nfs, then apply again; the settings block does not run again once it completed, "+
			"and an NFS service block never enables a manager module" {
		t.Fatalf("an nfs-module-disabled refusal reached the operator as %+v %+v", observation, d)
	}
}

func TestANFSPoolForeignRefusalNamesThePool(t *testing.T) {
	r := nfsUnitRequest()
	e := withMaterial(executionFor(t, r), r)
	observation, err := New(api.CephCluster, &refusingRunner{reason: "nfs-pool-foreign"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephForeign.Code ||
		d[0].Message != "a Ceph pool named .nfs exists that this operation's NFS services did not create, or it is not the pool they recorded" ||
		d[0].Remediation != "find the .nfs pool with ceph osd pool ls detail; if nothing uses it, remove it outside Bootwright and apply again, "+
			"or take back what this context owns with bootwright destroy --context <context>, then apply; Bootwright never adopts a .nfs pool it did not create" {
		t.Fatalf("an nfs-pool-foreign refusal reached the operator as %+v %+v", observation, d)
	}
}

func gatewayRefusal(t *testing.T, reason string) (reconciliation.EffectState, []diagnostics.Diagnostic) {
	t.Helper()
	r := coreRequest()
	r.Action, r.Gateway = "gateway", gatewayRuntimeRequest().Gateway
	e := withMaterial(executionFor(t, r), r)
	e.Block.ID, e.Block.Kind, e.Block.Object = GatewayBlockID("objects"), string(api.CephObjectGateway), "objects"
	observation, err := New(api.CephObjectGateway, &refusingRunner{reason: reason}).Observe(context.Background(), e)
	return observation.Effect, diagnostics.Of(err)
}

func TestAnObjectRealmForeignRefusalNamesItsNextStep(t *testing.T) {
	effect, d := gatewayRefusal(t, "object-realm-foreign")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephForeign.Code ||
		d[0].Message != "the cluster holds RGW configuration this operation did not create: a .rgw.root pool without this operation's claim, "+
			"or a realm, zone group or zone of the CephObjectGateway's names without its creation record, or one it created that is gone or changed" ||
		d[0].Remediation != "find what the native error names with ceph osd pool ls and radosgw-admin realm list, zonegroup list and zone list; "+
			"for a foreign name, rename spec.realm, spec.zoneGroup or spec.zone of the CephObjectGateway, or remove the foreign configuration outside Bootwright, "+
			"then apply again; when the native error says one this operation created is gone or changed, take back what this context owns with "+
			"bootwright destroy --context <context>, then apply; "+
			"Bootwright never adopts RGW configuration it did not create" {
		t.Fatalf("an object-realm-foreign refusal reached the operator as %s %+v", effect, d)
	}
}

func TestAnObjectZonePoolsRefusalNamesItsNextStep(t *testing.T) {
	effect, d := gatewayRefusal(t, "object-zone-pools")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephDrifted.Code ||
		d[0].Message != "the zone a CephObjectGateway created names a pool Bootwright did not plan, or its default placement does not hold the pools the gateway froze" ||
		d[0].Remediation != "inspect the zone with radosgw-admin zone get --rgw-realm <realm> --rgw-zone <zone>; the native error names the pool; "+
			"take back what this context owns with bootwright destroy --context <context>, then apply; "+
			"Bootwright creates every zone pool before RGW starts and never lets RGW create a pool it did not plan" {
		t.Fatalf("an object-zone-pools refusal reached the operator as %s %+v", effect, d)
	}
}

func TestAnObjectEndpointCertificateRefusalNamesItsNextStep(t *testing.T) {
	effect, d := gatewayRefusal(t, "object-endpoint-certificate")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephDrifted.Code ||
		d[0].Message != "a TLS service of a CephObjectGateway holds a certificate or private key other than the one its bound Secret holds" ||
		d[0].Remediation != "find the service the native error names with ceph orch ls; Bootwright never replaces the certificate of a deployed gateway service: "+
			"store the deployed certificate and key in the Secret again with bootwright secret set --name <secret> --certificate-file <path> --private-key-file <path>, "+
			"or take back what this context owns with bootwright destroy --context <context>, then apply" {
		t.Fatalf("an object-endpoint-certificate refusal reached the operator as %s %+v", effect, d)
	}
}

func nfsExportRefusal(t *testing.T, reason string) (reconciliation.EffectState, []diagnostics.Diagnostic) {
	t.Helper()
	r := coreRequest()
	r.Action, r.NFSExport = "nfs-export", &NFSExport{Filesystem: "files", Name: "docs", Service: "shares", Native: NFSExportNative{AccessType: "RW", Clients: []NFSExportClient{},
		FSAL: NFSExportFSAL{CmountPath: "/", FSName: "files", Name: "CEPH"}, Path: "/", Protocols: []int{4}, Pseudo: "/docs", SecurityLabel: true, Squash: "root_squash", Transports: []string{"TCP"}}}
	observation, err := New(api.CephNFSExport, &refusingRunner{reason: reason}).Observe(context.Background(), withMaterial(exportExecution(t, r), r))
	return observation.Effect, diagnostics.Of(err)
}

func TestANFSExportForeignRefusalNamesItsNextStep(t *testing.T) {
	effect, d := nfsExportRefusal(t, "nfs-export-foreign")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephForeign.Code ||
		d[0].Message != "an NFS export exists at the CephNFSExport's pseudo path on its NFS service that this operation did not create, "+
			"or the export this operation created is gone or now has another export ID, CephFS principal or S3 key" ||
		d[0].Remediation != "find the export the native error names with ceph nfs export info <service> <pseudo>; for an export this operation did not create, "+
			"set another spec.native.pseudo on the CephNFSExport or remove the foreign export outside Bootwright, then apply again; "+
			"when the native error says the export this operation created is gone or changed, take back what this context owns with "+
			"bootwright destroy --context <context>, then apply; Bootwright never adopts or overwrites an NFS export it did not create" {
		t.Fatalf("an nfs-export-foreign refusal reached the operator as %s %+v", effect, d)
	}
}

func TestANFSExportApplyRefusalNamesItsNextStep(t *testing.T) {
	effect, d := nfsExportRefusal(t, "nfs-export-apply")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephNotReady.Code ||
		d[0].Message != "the NFS manager did not apply the CephNFSExport's export cleanly: its NFS service is not listed, the apply failed or reported a warning, "+
			"or the stored export differs from the one applied" ||
		d[0].Remediation != "read the native error, which holds the NFS manager's answer; check the service with ceph nfs cluster ls and the export with "+
			"ceph nfs export info <service> <pseudo>, correct what the error names outside Bootwright (a missing directory, a path another protocol claims, "+
			"or NFS daemons that need ceph orch restart nfs.<service>), then apply again" {
		t.Fatalf("an nfs-export-apply refusal reached the operator as %s %+v", effect, d)
	}
}

func TestANFSExportPathEscapeRefusalNamesItsNextStep(t *testing.T) {
	effect, d := nfsExportRefusal(t, "nfs-export-path-escape")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephPrerequisite.Code ||
		d[0].Message != "the CephNFSExport's spec.native.path does not lie within the CephSubvolume it binds, "+
			"or its spec.native.fsal.cmount_path is neither / nor the export path or a directory above it" ||
		d[0].Remediation != "omit spec.native.path so the export serves the subvolume's own path, or set it to the path ceph fs subvolume getpath reports "+
			"for the subvolume or a directory below it, and set spec.native.fsal.cmount_path to / or a directory that contains the export path, "+
			"then apply again; Bootwright wrote nothing for this export" {
		t.Fatalf("an nfs-export-path-escape refusal reached the operator as %s %+v", effect, d)
	}
}

func TestANFSExportRealmDefaultRefusalNamesItsNextStep(t *testing.T) {
	effect, d := nfsExportRefusal(t, "nfs-export-realm-default")
	if effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephPrerequisite.Code ||
		d[0].Message != "an export of an RGW user needs its CephObjectGateway's realm as the cluster's default realm, through which the NFS manager "+
			"and NFS-Ganesha find the user, and another realm is the default realm" ||
		d[0].Remediation != "find the default realm with radosgw-admin realm list on the bootstrap host; when nothing else relies on it, clear it with "+
			"radosgw-admin realm default rm outside Bootwright, then apply again; Bootwright wrote nothing for this export and never moves a default "+
			"realm another tool set" {
		t.Fatalf("an nfs-export-realm-default refusal reached the operator as %s %+v", effect, d)
	}
}

func TestAnIngressFirewallRefusalNamesItsNextStep(t *testing.T) {
	const message = "a host that runs the ingress of a Ceph NFS service, management gateway or CephObjectGateway has an active firewalld that does not permit " +
		"VRRP (IP protocol 112) or a port the ingress serves on the interface that carries its virtual IP"
	const remedy = "either permit what the native error names in the firewalld zone it names on the host it names, " +
		"for example with firewall-cmd --permanent --zone=<zone> --add-protocol=vrrp --add-port=<port>/tcp and firewall-cmd --reload, " +
		"or let Bootwright realize them by installing that host's Machine with customizations.security.firewall.enabled: true, then apply again; this apply changed nothing before the check"
	r := nfsUnitRequest()
	observation, err := New(api.CephCluster, &refusingRunner{reason: "ingress-firewall"}).Observe(context.Background(), withMaterial(executionFor(t, r), r))
	unit := diagnostics.Of(err)
	effect, gateway := gatewayRefusal(t, "ingress-firewall")
	for _, d := range [][]diagnostics.Diagnostic{unit, gateway} {
		if len(d) != 1 || d[0].Code != cephPreconditionUnmet.Code || d[0].Message != message || d[0].Remediation != remedy {
			t.Fatalf("an ingress-firewall refusal reached the operator as %+v", d)
		}
	}
	if observation.Effect != reconciliation.EffectUnknown || effect != reconciliation.EffectUnknown {
		t.Fatalf("an ingress-firewall refusal left the unit %s and the gateway %s", observation.Effect, effect)
	}
}

// The module publishes only a reason its block names, and a token the block
// does not name as unknown with the token in its detail, so each table names
// exactly what ceph_core.py may publish for its block, unknown among them.
func TestEachCephBlockNamesExactlyTheRefusalsItsModuleMayPublish(t *testing.T) {
	const path = "collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_core.py"
	source := string(ansible.Assets()[path])
	token := regexp.MustCompile(`"([a-z0-9-]+)"`)
	// A physical host selecting a disk by serial number and declaring a root serial adds the refusals only it can raise.
	physical := Host{Name: "ceph-1", Machine: "node-1", Physical: true, RootSerial: "ROOT-1", Devices: []Device{{Path: "/dev/disk/by-serial/SER-1", Serial: "SER-1", SizeBytes: 1 << 40}}}
	host := hostRefusals()
	maps.Copy(host, serialDeviceRefusals(physical))
	maps.Copy(host, rootDeviceRefusals(physical))
	for name, refusals := range map[string]map[string]error{"HOST_REASONS": host, "CLUSTER_REASONS": adapterRefusals()} {
		_, tuple, found := strings.Cut(source, "\n"+name+" = (\n")
		tuple, _, closed := strings.Cut(tuple, "\n)\n")
		if !found || !closed {
			t.Fatalf("%s declares no %s tuple", path, name)
		}
		published := []string{}
		for _, match := range token.FindAllStringSubmatch(tuple, -1) {
			published = append(published, match[1])
		}
		if slices.Sort(published); !slices.Equal(published, slices.Sorted(maps.Keys(refusals))) || !slices.Contains(published, "unknown") {
			t.Fatalf("%s publishes %q, its block names %q", name, published, slices.Sorted(maps.Keys(refusals)))
		}
		for reason, named := range refusals {
			if d := diagnostics.Of(named); len(d) != 1 || d[0].Remediation == "" {
				t.Fatalf("%s names %q with no remedy: %+v", name, reason, d)
			}
		}
	}
}

func TestEachSMBBlockNamesExactlyTheRefusalsItsModuleMayPublish(t *testing.T) {
	const root = "collections/ansible_collections/bootwright/core/plugins/"
	source := string(ansible.Assets()[root+"module_utils/ceph_core.py"])
	_, tuple, found := strings.Cut(source, "\nSMB_REASONS = (\n")
	tuple, _, closed := strings.Cut(tuple, "\n)\n")
	if !found || !closed {
		t.Fatal("ceph_core.py declares no SMB_REASONS tuple")
	}
	published := []string{}
	for _, match := range regexp.MustCompile(`"([a-z0-9-]+)"`).FindAllStringSubmatch(tuple, -1) {
		published = append(published, match[1])
	}
	named := slices.Sorted(maps.Keys(smbRefusals()))
	if slices.Sort(published); !slices.Equal(published, named) || !slices.Contains(published, "unknown") {
		t.Fatalf("SMB_REASONS publishes %q, the SMB block names %q", published, named)
	}
	for reason, refusal := range smbRefusals() {
		if d := diagnostics.Of(refusal); len(d) != 1 || d[0].Remediation == "" {
			t.Fatalf("the SMB block names %q with no remedy: %+v", reason, d)
		}
	}
	var documentation struct {
		Options struct {
			Reason struct {
				Choices []string `yaml:"choices"`
			} `yaml:"reason"`
		} `yaml:"options"`
	}
	_, text, _ := strings.Cut(string(ansible.Assets()[root+"modules/ceph_smb_protocol.py"]), `DOCUMENTATION = r"""`)
	text, _, _ = strings.Cut(text, `"""`)
	if err := yaml.Unmarshal([]byte(text), &documentation); err != nil || !slices.Equal(slices.Sorted(slices.Values(documentation.Options.Reason.Choices)), named) {
		t.Fatalf("ceph_smb_protocol documents the reasons %q (%v), the SMB block names %q", documentation.Options.Reason.Choices, err, named)
	}
}

func TestResourceRefusalsNameTheirNextStep(t *testing.T) {
	refusals := adapterRefusals()
	generic := diagnostics.Of(refusals["native-output"])[0].Remediation
	for reason, code := range map[string]string{"foreign-pool": "ceph.identity-foreign", "foreign-profile": "ceph.identity-foreign", "foreign-rule": "ceph.identity-foreign", "crush-capacity": "ceph.prerequisite", "pg-budget": "ceph.prerequisite", "foreign-rbd-image": "ceph.identity-foreign", "rbd-image-identity": "ceph.identity-drifted", "foreign-subvolume": "ceph.identity-foreign", "subvolume-identity": "ceph.identity-drifted", "pool-drift": "ceph.identity-drifted", "nfs-module-disabled": "ceph.prerequisite", "nfs-pool-foreign": "ceph.identity-foreign", "object-realm-foreign": "ceph.identity-foreign", "object-zone-pools": "ceph.identity-drifted", "object-endpoint-certificate": "ceph.identity-drifted", "nfs-export-foreign": "ceph.identity-foreign", "nfs-export-apply": "ceph.not-ready", "nfs-export-path-escape": "ceph.prerequisite", "nfs-export-realm-default": "ceph.prerequisite", "ingress-firewall": "ceph.precondition-unmet", "sso-unverified": "ceph.prerequisite", "sign-on-provider-unreachable": "ceph.prerequisite", "sign-on-unenforced": "ceph.not-ready", "sign-on-unprotected": "ceph.prerequisite"} {
		d := diagnostics.Of(refusals[reason])
		if len(d) != 1 || d[0].Code != code || diagnostics.Unproved(refusals[reason]) != (code != cephPreconditionUnmet.Code) || d[0].Remediation == generic || strings.Contains(d[0].Message, "could not prove its") {
			t.Fatalf("%s reaches the operator as %+v", reason, d)
		}
	}
}

func TestAnUnverifiedSSORefusalNamesTheSkipAndItsRemedies(t *testing.T) {
	d := diagnostics.Of(adapterRefusals()["sso-unverified"])
	const message = "an oauth2-proxy daemon of a CephSignOn runs with a configuration that skips the identity provider's certificate verification, so Bootwright did not enable the dashboard's single sign-on"
	const remedy = "the native error names the host, the daemon and where the skip was found; take back what this context owns with bootwright destroy --context <context>, then with bootwright context update select a Ceph image whose cephadm renders oauth2-proxy without that skip, or remove the CephSignOn, then apply"
	if len(d) != 1 || d[0].Code != cephPrerequisite.Code || d[0].Message != message || d[0].Remediation != remedy {
		t.Fatalf("an sso-unverified refusal reached the operator as %+v", d)
	}
}

func TestAHostnameMismatchNamesTheHostnameToSet(t *testing.T) {
	refused := adapterRefusals()["hostname-mismatch"]
	d := diagnostics.Of(refused)
	const message = "a Ceph host reports a hostname other than the name the cluster registers it as, its topology node's fqdn, which defaults to its Machine's fqdn address, and cephadm admits a host only under its own hostname"
	const remedy = "the native error names the Machine, the hostname it reports and the registered name; set that host's hostname to the registered name, for example with sudo hostnamectl set-hostname <registered name> on it, then apply again; the block changed nothing on any Ceph host before the check"
	if len(d) != 1 || d[0].Code != cephPreconditionUnmet.Code || d[0].Message != message || d[0].Remediation != remedy || diagnostics.Unproved(refused) ||
		lifecycle.AttemptOutcome(refused) != reconciliation.OutcomeFailed {
		t.Fatalf("a hostname-mismatch refusal reached the operator as %+v", d)
	}
}

func TestAnUnsynchronizedClockNamesTheTimeSourceToCheck(t *testing.T) {
	refused := adapterRefusals()["time-unsynchronized"]
	d := diagnostics.Of(refused)
	const message = "a Ceph host's clock is not synchronized to a time source: timedatectl does not report NTPSynchronized=yes there, and Ceph monitors need clocks that agree"
	const remedy = "the native error names the Machine and what timedatectl reported; on that host, chronyc sources must show a reachable source selected with *; a Bootwright-installed Machine takes its servers from its install profile's ntp selections, a provided Machine from spec.os.provided.ntp, or from its own chrony configuration when it declares none; once timedatectl reports NTPSynchronized=yes there, apply again; the block changed nothing on any Ceph host before the check"
	if len(d) != 1 || d[0].Code != cephPreconditionUnmet.Code || d[0].Message != message || d[0].Remediation != remedy || diagnostics.Unproved(refused) ||
		lifecycle.AttemptOutcome(refused) != reconciliation.OutcomeFailed {
		t.Fatalf("a time-unsynchronized refusal reached the operator as %+v", d)
	}
}

// A refusal the adapter raises before the block's first effect is split onto
// its own code of certainty none, so its attempt records failed and the next
// apply retries it without an observation round.
func TestEveryPreEffectRefusalHasCertaintyNone(t *testing.T) {
	refusals := adapterRefusals()
	for _, reason := range []string{"hostname-mismatch", "time-unsynchronized", "ingress-firewall"} {
		refused := refusals[reason]
		d := diagnostics.Of(refused)
		if len(d) != 1 || d[0].Code != cephPreconditionUnmet.Code || d[0].Certainty != diagnostics.CertaintyNone ||
			lifecycle.AttemptOutcome(refused) != reconciliation.OutcomeFailed {
			t.Errorf("the pre-effect refusal %s reached the operator as %+v", reason, d)
		}
	}
	for reason, refused := range refusals {
		if found := diagnostics.Of(refused); len(found) == 1 && found[0].Code == cephPreconditionUnmet.Code &&
			(!strings.Contains(found[0].Remediation, "changed nothing") || !strings.Contains(found[0].Remediation, "before the check")) {
			t.Errorf("%s is filed as a pre-effect refusal without saying the block changed nothing", reason)
		}
	}
	if cephPreconditionUnmet.Certainty != diagnostics.CertaintyNone {
		t.Fatalf("the split pre-effect code has certainty %s", cephPreconditionUnmet.Certainty)
	}
}

func TestAPoolDriftRefusalNamesTheSettingsAndBothRemedies(t *testing.T) {
	d := diagnostics.Of(adapterRefusals()["pool-drift"])
	const message = "a setting this operation completed on the Ceph pool (size, min_size, a quota, a compression option, erasure-coded overwrites or its application) no longer has the value its CephPool or CephObjectGateway froze"
	if len(d) != 1 || d[0].Code != cephDrifted.Code || d[0].Message != message ||
		!strings.Contains(d[0].Remediation, "outside Bootwright") || !strings.Contains(d[0].Remediation, "bootwright destroy --context <context>") {
		t.Fatalf("a pool-drift refusal reached the operator as %+v", d)
	}
}

func smbRefusal(t *testing.T, reason string) []diagnostics.Diagnostic {
	t.Helper()
	catalog := smbGraph(t)
	r := builtSMB(t, catalog, sambaBase(t, catalog), "smb-docs")
	_, err := NewSMB(&refusingRunner{reason: reason}).Apply(context.Background(), smbExecution(t, r, "pw"))
	return diagnostics.Of(err)
}

func TestSMBRefusalsNameOnlyNextStepsAFailedApplyCanTake(t *testing.T) {
	for reason, want := range map[string][2]string{
		"smb-identity": {"an SMB resource of the CephSMBResource's type and ID exists that this operation did not create, or the one it created is gone or no longer matches its frozen document",
			"find the resource the native error names with ceph smb show <name> --password-filter hidden; for a resource this operation did not create, remove it outside Bootwright, " +
				"then apply again with the same input; when the one this operation created is gone or changed, or the CephSMBResource must change, take back what this context owns with " +
				"bootwright destroy --context <context>, which retires the cluster with its Machines, then apply; Bootwright never adopts an SMB resource it did not create"},
		"smb-result": {"the SMB manager did not apply the CephSMBResource's resource: its answer was not one successful result for that resource",
			"check the SMB manager's state with ceph smb show --password-filter hidden, correct what blocks the resource (an unknown cluster, a share name in use, a path that is not a " +
				"directory in the volume, or a resource still in use) outside Bootwright, then apply again with the same input; when the CephSMBResource itself must change, take back " +
				"what this context owns with bootwright destroy --context <context>, which retires the cluster with its Machines, then apply"},
		"foreign-service": {"an SMB cluster or smb service exists on the Ceph cluster that no CephSMBResource of this cluster declares, or a daemon of a declared smb service runs on a host outside its placement",
			"find it with ceph smb cluster ls, ceph orch ls --service_type smb and ceph orch ps --daemon_type smb; remove it outside Bootwright, then apply again with the same input; " +
				"Bootwright never adopts an SMB cluster, service or daemon it did not create"},
	} {
		d := smbRefusal(t, reason)
		if len(d) != 1 || d[0].Code != map[string]diagnostics.Stop{"smb-identity": cephDrifted, "smb-result": cephNotReady, "foreign-service": cephForeign}[reason].Code || d[0].Message != want[0] || d[0].Remediation != want[1] {
			t.Errorf("a %s refusal reached the operator as %+v", reason, d)
		}
	}
	for reason, refusal := range smbRefusals() {
		remedy := diagnostics.Of(refusal)[0].Remediation
		for _, edit := range []string{"in the CephSMBResource", "another ID", "declare it"} {
			if strings.Contains(remedy, edit) {
				t.Errorf("the %s remedy asks for an input edit a failed apply refuses: %q", reason, remedy)
			}
		}
	}
}

func TestAnExcludedHostKeyRemedyNamesTheGuestKeyLeverAndDestroyFirst(t *testing.T) {
	refusals := adapterRefusals()
	for _, reason := range []string{"ssh-policy-host-excluded", "tunnel-host-key-excluded"} {
		remedy := diagnostics.Of(refusals[reason])[0].Remediation
		lever := strings.Index(remedy, "spec.customizations.security.fips on that host's MachineInstallProfile")
		destroy := strings.Index(remedy, "bootwright destroy --context <context>")
		if lever < 0 || destroy < 0 || destroy > lever || strings.Contains(remedy, "hostKeyRef") || strings.Contains(remedy, "reinstall") {
			t.Errorf("the %s remedy does not name the guest host key lever after a destroy: %q", reason, remedy)
		}
	}
}

var sshPolicyStops = map[string]diagnostics.Stop{"ssh-policy-host-excluded": cephSSHPolicyExcluded, "ssh-policy-unavailable": cephSSHPolicyUnreadable, "tunnel-host-key-excluded": cephSSHPolicyExcluded}

func TestAnSSHPolicyRefusalReachesTheOperatorWithItsRemedy(t *testing.T) {
	const excluded = "a Ceph host's pinned SSH host key is of a type this controller's SSH crypto policy excludes, so Bootwright opened no session to it"
	const unavailable = "this controller's SSH crypto policy could not be read or evaluated, so Bootwright opened no Ceph session"
	const tunnel = "the SSH crypto policy inside the selected Ceph image admits none of the algorithms of a Ceph host's pinned host key, so cephadm's tunnel could not reach that host; the cluster block refused before this apply claimed or authorized any Ceph host"
	for reason, message := range map[string]string{"ssh-policy-host-excluded": excluded, "ssh-policy-unavailable": unavailable, "tunnel-host-key-excluded": tunnel} {
		t.Run(reason, func(t *testing.T) {
			r := coreRequest()
			_, err := New(api.CephCluster, &refusingRunner{reason: reason}).Observe(context.Background(), withMaterial(executionFor(t, r), r))
			if d := diagnostics.Of(err); len(d) != 1 || d[0].Code != sshPolicyStops[reason].Code || d[0].Message != message || d[0].Remediation == "" {
				t.Fatalf("a cluster %s refusal reached the operator as %+v", reason, d)
			}
			if reason == "tunnel-host-key-excluded" {
				return
			}
			e, _, proofs := hostExecution(t, "node-1")
			result, err := NewHost(&refusingRunner{reason: reason}).WithProofs(proofs).Apply(context.Background(), e)
			if d := diagnostics.Of(err); len(d) != 1 || d[0].Code != sshPolicyStops[reason].Code || d[0].Message != message || result.Outcome != reconciliation.OutcomeFailed {
				t.Fatalf("a host %s refusal reached the operator as %+v %+v", reason, result, d)
			}
			if d := smbRefusal(t, reason); len(d) != 1 || d[0].Code != sshPolicyStops[reason].Code || d[0].Message != message {
				t.Fatalf("an SMB %s refusal reached the operator as %+v", reason, d)
			}
		})
	}
}

func TestAnOSDClassDriftRefusalNamesTheNativeRepair(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	_, err := New(api.CephCluster, &refusingRunner{reason: "osd-class-drift"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if len(d) != 1 || d[0].Code != cephDrifted.Code || !strings.Contains(d[0].Message, "carries a CRUSH device class other than the crush_device_class its OSD service declares") ||
		!strings.Contains(d[0].Remediation, "ceph osd crush set-device-class <class> osd.<id>") || lifecycle.AttemptOutcome(err) != reconciliation.OutcomeUnknown {
		t.Fatalf("an osd-class-drift refusal reached the operator as %+v", d)
	}
}

func TestADashboardTLSRefusalNamesTheRetainedPairAndRefusesReset(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	observation, err := New(api.CephCluster, &refusingRunner{reason: "dashboard-tls-identity"}).Observe(context.Background(), e)
	d := diagnostics.Of(err)
	if observation.Effect != reconciliation.EffectUnknown || len(d) != 1 || d[0].Code != cephDrifted.Code ||
		!strings.Contains(d[0].Message, "dashboard TLS pair") ||
		!strings.Contains(d[0].Remediation, "never adopts or resets") || strings.Contains(d[0].Message, "admin") {
		t.Fatalf("a dashboard TLS refusal reached the operator as %+v %+v", observation, d)
	}
}

// A readiness wait that ends at its bound may have run a remedy inside its
// window, so its attempt records unknown and the next apply observes the
// block before it retries it; its remedy is that apply, never an inspection
// of retained evidence.
func TestAReadinessTimeoutIsObservedBeforeItsRetry(t *testing.T) {
	refused := adapterRefusals()["readiness-timeout"]
	d := diagnostics.Of(refused)
	if len(d) != 1 || d[0].Code != cephReadinessTimeout.Code || d[0].Certainty != diagnostics.CertaintyUnproved || cephReadinessTimeout.RetryBoundary != "" ||
		diagnostics.OnlyRetryBoundaries(refused) || lifecycle.AttemptOutcome(refused) != reconciliation.OutcomeUnknown ||
		!strings.HasPrefix(d[0].Remediation, "apply again") {
		t.Fatalf("a readiness timeout reached the operator as %+v", d)
	}
	if notReady := diagnostics.Of(adapterRefusals()["not-ready"]); len(notReady) != 1 || notReady[0].Code != cephNotReady.Code {
		t.Fatalf("a native not-ready refusal reached the operator as %+v", notReady)
	}
}
