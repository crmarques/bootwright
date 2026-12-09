package ceph

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

const HostImplementation = "storage-ceph-host-v1"
const HostVersion = "ceph-host-v1"
const HostEvidenceVersion = "ceph-host-evidence-v1"
const SharedLabel = "system_u:object_r:container_file_t:s0"
const maxHostEvidence = 24576

type ClusterScope struct {
	AnsiblePackageVersion    string                       `json:"ansiblePackageVersion"`
	Auxiliary                []AuxiliaryReference         `json:"auxiliary,omitempty"`
	Bootstrap                string                       `json:"bootstrap"`
	Budgets                  Budgets                      `json:"budgets"`
	CallHome                 string                       `json:"callHome"`
	CallHomeProxy            string                       `json:"callHomeProxy,omitempty"`
	Cephadm                  Tool                         `json:"cephadm"`
	Cluster                  string                       `json:"cluster"`
	ClusterKeyRef            string                       `json:"clusterKeyRef"`
	ClusterNetworks          []string                     `json:"clusterNetworks"`
	ClusterSSHTransport      string                       `json:"clusterSSHTransport"`
	ClusterSSHUser           string                       `json:"clusterSSHUser"`
	Config                   map[string]map[string]string `json:"config,omitempty"`
	Controller               string                       `json:"controller"`
	Delegated                []DelegatedService           `json:"delegated,omitempty"`
	FSID                     string                       `json:"fsid,omitempty"`
	Hosts                    []Host                       `json:"hosts"`
	Image                    string                       `json:"image"`
	MonIP                    string                       `json:"monIP"`
	NFSGaneshaPackageVersion string                       `json:"nfsGaneshaPackageVersion,omitempty"`
	Owner                    string                       `json:"owner,omitempty"`
	PackageRepository        string                       `json:"packageRepository"`
	Packages                 *PackageRequest              `json:"packages,omitempty"`
	PublicNetworks           []string                     `json:"publicNetworks"`
	Registry                 string                       `json:"registry"`
	RegistryProxy            string                       `json:"registryProxy,omitempty"`
	RegistryRef              string                       `json:"registryRef"`
	RegistryTrustBundleRef   string                       `json:"registryTrustBundleRef,omitempty"`
	Release                  string                       `json:"release"`
	Security                 *Security                    `json:"security,omitempty"`
	Services                 []json.RawMessage            `json:"services"`
	SingleHostDefaults       bool                         `json:"singleHostDefaults,omitempty"`
	Stretch                  *Stretch                     `json:"stretch,omitempty"`
	Version                  string                       `json:"version"`
}

type HostRequest struct {
	Cluster       ClusterScope `json:"cluster"`
	Host          string       `json:"host"`
	ImagesSeconds int          `json:"imagesSeconds"`
	Pulls         []ImagePull  `json:"pulls"`
	Version       string       `json:"version"`
}

func (r HostRequest) canonical() ([]byte, error) { return reconciliation.Freeze(r, "Ceph host") }

func (HostCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Cluster.proveProvidedPins(contextName, material)
}

func (r HostRequest) SecretReferences() []string { return r.Cluster.secretReferences() }

func (s ClusterScope) secretReferences() []string {
	references := []string{s.ClusterKeyRef, s.RegistryRef, s.RegistryTrustBundleRef}
	for _, host := range s.Hosts {
		references = append(references, host.SSHKeyRef, host.HostKeyRef, host.KnownHostsRef)
	}
	return lifecycle.SecretNames(append(references, s.Packages.secretReferences()...)...)
}

func hostSecretRefs(hosts []Host) []string {
	references := []string{}
	for _, host := range hosts {
		references = append(references, host.SSHKeyRef, host.HostKeyRef, host.KnownHostsRef)
	}
	return lifecycle.SecretNames(references...)
}

func DecodeHostRequest(data []byte) (HostRequest, error) {
	r, err := reconciliation.ThawVersion[HostRequest](data, "Ceph host", HostVersion)
	if err != nil {
		return HostRequest{}, err
	}
	if r.Cluster.Version != Version || r.Cluster.Packages == nil {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request does not carry its cluster's package-bearing scope", "")
	}
	if !r.Cluster.Packages.Signers.valid() {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request does not bind a declared OpenPGP signer set for each package role", "")
	}
	if _, ok := r.target(); !ok {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request names a host outside its cluster", "")
	}
	if _, ok := r.source(); !ok {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request has no package source for its host", "")
	}
	if !validPulls(r) {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request's image pulls are not its cluster's auxiliary images in bounded name-ordered batches", "")
	}
	if r.ImagesSeconds != hostImagesBudget {
		return HostRequest{}, cephRequestInvalid.Fail("the frozen Ceph host request's image pull budget is not the one this build derives", "")
	}
	return r, nil
}

func (r HostRequest) target() (Host, bool) {
	for _, h := range r.Cluster.Hosts {
		if h.Name == r.Host {
			return h, true
		}
	}
	return Host{}, false
}

func (r HostRequest) source() (int, bool) {
	if r.Cluster.Packages == nil {
		return 0, false
	}
	for i, source := range r.Cluster.Packages.Sources {
		if source.Host == r.Host {
			return i, true
		}
	}
	return 0, false
}

func HostContentDigest() string {
	return reconciliation.ContentDigestOf(HostImplementation, HostVersion, HostEvidenceVersion, "selected-packages-repository-proxy-runtime-placement-pulls-profile-route-devices-v1",
		"pull-registration-and-joined-cancellation-v1", "exclusive-podman-proxy-default", "registered-retained-root-removal", "disjoint-ceph-journal-keys-v1", "owned-tree-publication", "vendor-preflight-remaining-budget", "remote-run-lease-v1")
}

func HostBlockID(cluster, machineName string) string {
	return reconciliation.BlockIdentity("ceph-host-", cluster+"-"+machineName)
}

type HostDevice struct {
	Alias      string `json:"alias,omitempty"`
	DeviceID   string `json:"deviceID"`
	KernelPath string `json:"kernelPath,omitempty"`
	Path       string `json:"path"`
	Rotational bool   `json:"rotational,omitempty"`
	Serial     string `json:"serial"`
	SizeBytes  int64  `json:"sizeBytes,omitempty"`
	WWN        string `json:"wwn,omitempty"`
}

type HostEvidence struct {
	CephadmSHA256   string       `json:"cephadmSHA256"`
	NativeRemoved   bool         `json:"nativeRemoved,omitempty"`
	Devices         []HostDevice `json:"devices"`
	FIPS            *HostFIPS    `json:"fips,omitempty"`
	FSID            string       `json:"fsid"`
	GID             int          `json:"gid"`
	Host            string       `json:"host"`
	Image           string       `json:"image"`
	ImageID         string       `json:"imageID"`
	Label           string       `json:"label"`
	Owner           string       `json:"owner"`
	PlanDigest      string       `json:"planDigest"`
	PolicySHA256    string       `json:"policySHA256"`
	Ready           bool         `json:"ready"`
	Removed         bool         `json:"removed"`
	Request         string       `json:"request"`
	Route           bool         `json:"route"`
	Specializations []string     `json:"specializations,omitempty"`
	UID             int          `json:"uid"`
	Version         string       `json:"version"`
}

func hex64(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}

func validDeviceID(value string) bool {
	if value == "" || len(value) > 512 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_.:+/-", c)) {
			return false
		}
	}
	return true
}

func decodeHostEvidence(data []byte, digest string) (HostEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[HostEvidence](data, maxHostEvidence, "Ceph host")
	if err != nil {
		return HostEvidence{}, err
	}
	if evidence.Version != HostEvidenceVersion || digest == "" || evidence.Request != digest {
		return HostEvidence{}, cephEvidenceMismatch.Fail("Ceph host evidence names another request", "")
	}
	members, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, maxHostEvidence, "Ceph host members")
	if raw, present := members["specializations"]; err != nil || present && (string(raw) == "null" || !validSpecializations(evidence.Specializations)) {
		return HostEvidence{}, cephEvidenceMismatch.Fail("Ceph host evidence names malformed specialization ids", "")
	}
	return evidence, nil
}

func (e HostEvidence) identifies(r HostRequest) bool {
	return e.Host == r.Host && e.Owner == r.Cluster.Owner && e.FSID == r.Cluster.FSID && e.Image == r.Cluster.Image
}

func (e HostEvidence) empty() bool {
	return !e.Ready && !e.Removed && !e.Route && e.FIPS == nil && e.ImageID == "" && e.UID == 0 && e.GID == 0 && e.Label == "" && e.PolicySHA256 == "" && e.CephadmSHA256 == "" && e.PlanDigest == "" && len(e.Devices) == 0
}

func (e HostEvidence) prepared(r HostRequest) bool { return e.preparedRefusal(r) == "" }

func (e HostEvidence) preparedRefusal(r HostRequest) string {
	host, ok := r.target()
	switch {
	case !ok:
		return "the frozen request names no such host"
	case !e.Ready:
		return "it does not report the preparation ready"
	case e.Removed:
		return "it reports the preparation released"
	case !e.Route:
		return "the native SSH route inside the image is not proved"
	case !hex64(e.ImageID):
		return "the pulled image reports no image identity"
	case e.UID <= 0 || e.UID != e.GID || e.UID >= 65536:
		return "the image's runtime user and group are not one unprivileged identity"
	case e.Label != SharedLabel:
		return "the shared SELinux label is " + strconv.Quote(e.Label) + ", not " + SharedLabel
	case !hex64(e.PolicySHA256):
		return "it reports no digest of the runtime policy"
	case !hex64(e.CephadmSHA256):
		return "it reports no digest of the cephadm executable"
	case !hex64(e.PlanDigest):
		return "it reports no digest of the package plan"
	case len(e.Devices) != len(host.Devices):
		return "it reports " + strconv.Itoa(len(e.Devices)) + " devices where the request froze " + strconv.Itoa(len(host.Devices))
	}
	if observed := host.Provided && r.Cluster.Security != nil && r.Cluster.Security.FIPS; observed != (e.FIPS != nil) || observed && !e.FIPS.proved(host.FIPSSubpolicies) {
		return "its FIPS proof does not match the frozen security policy"
	}
	for i, device := range host.Devices {
		if host.Physical {
			if !physicalBinding(e.Devices[i], device) {
				return "device " + device.Path + " is not bound to the physical identity the request froze"
			}
			continue
		}
		if e.Devices[i].Path != device.Path || e.Devices[i].Serial != device.Serial || !validDeviceID(e.Devices[i].DeviceID) {
			return "device " + device.Path + " does not report the frozen path and serial " + device.Serial + " with a native identity"
		}
	}
	return ""
}

func physicalBinding(observed HostDevice, device Device) bool {
	if observed.Path != device.Path || !physicalSerial.MatchString(observed.Serial) || observed.SizeBytes <= 0 || !validDeviceID(observed.DeviceID) || !physicalKernelPath.MatchString(observed.KernelPath) {
		return false
	}
	if _, serial := substrate.SerialDevicePath(device.Path); !serial {
		return observed.WWN == device.WWN && observed.Alias == ""
	}
	return observed.Serial == device.Serial && observed.SizeBytes == device.SizeBytes && device.WWN == "" &&
		(observed.WWN == "" || physicalObservedWWN.MatchString(observed.WWN)) && physicalAlias.MatchString(observed.Alias)
}

func hostEffect(e HostEvidence, r HostRequest) reconciliation.EffectState {
	switch {
	case !e.identifies(r) || e.Removed:
		return reconciliation.EffectUnknown
	case e.empty():
		return reconciliation.EffectNoEffect
	case e.prepared(r):
		return reconciliation.EffectCompleted
	case e.Ready:
		return reconciliation.EffectUnknown
	}
	return reconciliation.EffectPartial
}

type HostCapability struct {
	runner Runner
	proofs DependencyProofs
}

func NewHost(runner Runner) HostCapability { return HostCapability{runner: runner} }

func (c HostCapability) WithProofs(proofs DependencyProofs) HostCapability {
	c.proofs = proofs
	return c
}

func hostDescription(verb reconciliation.Verb, cluster, host string) (string, []string) {
	if verb == reconciliation.Destroy {
		return "release Ceph host preparation " + host + " of " + cluster, []string{"release-host " + host + " (packages, image and the Bootwright host runtime and package records retained)"}
	}
	return "prepare Ceph host " + host + " of " + cluster, []string{"prepare-host " + host + " packages, image, runtime, route and devices"}
}

func hostGroups(verb reconciliation.Verb, machineName string, pulls []ImagePull) []reconciliation.Group {
	if verb == reconciliation.Destroy {
		return nil
	}
	groups := []reconciliation.Group{{ID: "install-packages", Description: "install the frozen Ceph packages from the declared package sources", Machines: []string{machineName}}}
	groups = append(groups, pullGroups(pulls, machineName)...)
	for _, step := range [][2]string{
		{"prove-runtime", "prove the image's runtime profile in contained probes"},
		{"prove-route", "prove the native SSH route inside the image"},
		{"identify-devices", "bind each declared device to its native identity"},
	} {
		groups = append(groups, reconciliation.Group{ID: step[0], Description: step[1], Machines: []string{machineName}})
	}
	return groups
}

func (c HostCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("Ceph planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.CephCluster) {
		cluster, err := planDerivation(input).base(catalog, object)
		if err != nil {
			return plan, err
		}
		cluster.Controller = input.Controller
		cluster.Packages, err = packageSources(catalog, cluster, input.Context.Name, input.Context.OwnershipID)
		if err != nil {
			return plan, err
		}
		candidates := pullCandidates(catalog, object, cluster.Auxiliary)
		for _, host := range cluster.Hosts {
			request := HostRequest{Version: HostVersion, Cluster: scopeOf(cluster), Host: host.Name, ImagesSeconds: hostImagesBudget,
				Pulls: hostPulls(candidates, cluster.Auxiliary, host.Name)}
			index, _ := request.source()
			source := cluster.Packages.Sources[index]
			canonical, err := request.canonical()
			if err != nil {
				return plan, err
			}
			description, impacts := hostDescription(input.Verb, cluster.Cluster, host.Name)
			if input.Verb == reconciliation.Apply && cluster.RegistryProxy != "" {
				impacts = append(impacts, "set host-wide Podman proxy defaults on "+host.Machine)
			}
			requires := hostRequirements(cluster.Controller, host)
			if target, _ := catalog.Find(api.Machine, host.Machine); host.Provided && target.Spec().Has("firewall", "ssh") {
				requires = append(requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: host.Machine, Family: machine.FirewallFamily})
			}
			for _, peer := range cluster.Hosts {
				if peer.Machine != host.Machine && (peer.Physical || peer.Provided && peer.Machine != cluster.Controller) {
					requires = append(requires, reconciliation.ObjectRef{
						Kind: string(api.Machine), Object: peer.Machine, Family: machine.HostPresentPrefix + peer.Machine,
					})
				}
				if peer.Machine != host.Machine && peer.Physical {
					peerMachine, _ := catalog.Find(api.Machine, peer.Machine)
					if machine.Installed(peerMachine) {
						requires = append(requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: peer.Machine, Family: machine.InstallFamily})
					}
				}
			}
			for _, lent := range cluster.Packages.Sources {
				if profile, _ := catalog.Find(api.MachineInstallProfile, lent.Profile); profile.Spec().Has("installer", "anaconda", "packageSource", "hostedTree") {
					requires = append(requires, reconciliation.ObjectRef{Kind: string(api.MachineInstallProfile), Object: lent.Profile, Family: machine.TreeFamily})
				}
			}
			slices.SortFunc(requires, func(a, b reconciliation.ObjectRef) int {
				return strings.Compare(a.Kind+"/"+a.Object, b.Kind+"/"+b.Object)
			})
			requires = slices.Compact(requires)
			requires = append(requires, clusterNeed(cluster.Cluster, ImageFamily))
			if physicalHosts(cluster.Hosts) {
				requires = append(requires, clusterNeed(cluster.Cluster, PhysicalRetirementFamily))
			}
			plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: HostBlockID(cluster.Cluster, host.Machine), Description: description, Stage: reconciliation.StageClusters,
				Requires: requires, Dependencies: []string{}, Impacts: impacts,
				Groups: hostGroups(input.Verb, host.Machine, request.Pulls), Kind: string(api.CephCluster), Object: cluster.Cluster, Implementation: HostImplementation, ContentDigest: HostContentDigest(), Request: canonical})
			if cluster.Security != nil && cluster.Security.FIPS {
				plan.Secrets = append(plan.Secrets, cluster.ClusterKeyRef)
			}
			plan.Secrets = append(plan.Secrets, cluster.RegistryRef, host.SSHKeyRef, source.CertificateRef)
			for _, ref := range []string{host.HostKeyRef, host.KnownHostsRef} {
				if ref != "" {
					plan.Secrets = append(plan.Secrets, ref)
				}
			}
			if cluster.RegistryTrustBundleRef != "" {
				plan.Secrets = append(plan.Secrets, cluster.RegistryTrustBundleRef)
			}
			if ref := cluster.Packages.PackageRepositoryTrustBundleRef; ref != "" {
				plan.Secrets = append(plan.Secrets, ref)
			}
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (HostCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	description, impacts := hostDescription(reconciliation.Destroy, r.Cluster.Cluster, r.Host)
	host, _ := r.target()
	location := hostLocation(host)
	effects := []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location, "the Ceph packages, image, host runtime and package records", reconciliation.RetainedSharedSoftware)}
	kept := host.RetainRoot || waivedRoot(host, ownRelaxations(block))
	if kept {
		description = "remove the owned Ceph FSID from " + host.Machine
		impacts = append(impacts, "remove-owned-ceph-native-state "+host.Machine)
		effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectData, location, "the owned Ceph FSID state of "+r.Cluster.Cluster),
			leaseFootprint(r.Cluster.Cluster, location))
	}
	if host.Provided {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location, "Bootwright's own Ceph host records of "+r.Cluster.Cluster+" under /var/lib/bootwright/ceph-host", reconciliation.RetainedOperatorHost))
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return lifecycle.Removal{Reads: host.Physical && kept, Description: description, Impacts: impacts, Effects: effects}, nil
}

func (c HostCapability) prepare(ctx context.Context, e lifecycle.Execution) (HostRequest, error) {
	if err := ctx.Err(); err != nil {
		return HostRequest{}, err
	}
	r, err := DecodeHostRequest(e.Block.Request)
	if err != nil {
		return HostRequest{}, err
	}
	if e.Block.Kind != string(api.CephCluster) || e.Block.Object != r.Cluster.Cluster {
		return HostRequest{}, cephRequestInvalid.Fail("Ceph host request does not match its frozen resource identity", "")
	}
	if r.Cluster.Owner != "" || r.Cluster.FSID != "" || e.ApplyOperation == "" {
		return HostRequest{}, cephRecordsMissing.Fail("Ceph host preparation requires the immutable original apply identity", "")
	}
	if err := bindPhysicalHosts(r.Cluster.Hosts, e, c.proofs); err != nil {
		return HostRequest{}, err
	}
	r.Cluster.Owner = e.ApplyOperation
	r.Cluster.FSID = FSIDFor(e.ApplyOperation, r.Cluster.Cluster)
	image, err := ProvedImage(provedFor(e), r.Cluster.Cluster, r.Cluster.Image)
	if err != nil {
		return HostRequest{}, err
	}
	r.Cluster.Image = image
	if r.Cluster.Auxiliary, err = ProvedAuxiliaryImages(provedFor(e), r.Cluster.Cluster, r.Cluster.Auxiliary); err != nil {
		return HostRequest{}, err
	}
	return r, nil
}

func provedFor(e lifecycle.Execution) []lifecycle.BlockEvidence {
	if len(e.ApplyProved) == 0 {
		return e.Proved
	}
	return e.ApplyProved
}

func hostRefusals() map[string]error {
	out := map[string]error{"unsupported-release": unsupportedFailure(), "fips-policy": adapterRefusals()["fips-policy"], "fips-not-enabled": fipsNotEnabled("", nil), "stretch-intent": stretchRefusals()["stretch-intent"]}
	for reason, message := range map[string]string{
		"image-pull":               "the frozen Ceph image or an auxiliary image digest could not be pulled within its three bounded attempts",
		"image-platform":           "a pulled image is not its frozen linux/amd64 digest",
		"image-profile":            "the contained probe of the frozen Ceph image did not prove its runtime profile",
		"route-probe":              "the native SSH class inside the frozen Ceph image did not prove the verified tunnel route",
		"tiebreaker-foreign":       "the retained-root host contains foreign or unproved Ceph state",
		"native-option-undeclared": "the selected cephadm does not declare an option required for cleanup",
		"device-identity":          "the Ceph host could not derive its devices' native identities through the image SDK",
		"runtime-profile":          "the Ceph host's retained runtime profile is missing or contradicts the image it holds",
		"not-ready":                "the Ceph host preparation did not prove every phase",
	} {
		out[reason] = cephBoundaryUnproved.Fail(message, "inspect the attempt's adapter output, then apply again; host preparation resumes from its journal")
	}
	out["cephadm-payload-size"] = cephadmPayloadBound.Fail(cephadmPayloadBound.Meaning, "")
	out["cryptsetup-absent"] = cryptsetupAbsent("")
	out["selinux-not-enforcing"] = selinuxNotEnforcing("", "")
	out["not-removed"] = cephBoundaryUnproved.Fail("the selected FSID host state remains after cleanup",
		"inspect the remaining checks on the named Machine, then continue the same destroy with its original authorizations; do not apply over an unfinished removal")
	for reason, refusal := range packageRefusals() {
		out[reason] = refusal
	}
	maps.Copy(out, sshPolicyRefusals())
	maps.Copy(out, boundaryRefusals("the Ceph host preparation", "inspect the retained operation evidence before continuing"))
	maps.Copy(out, leaseRefusals())
	return out
}

func cryptsetupAbsent(machine string) error {
	host := "a Ceph host"
	if machine != "" {
		host = "Ceph host Machine/" + machine
	}
	return cephCryptsetupMissing.Fail(host+" runs an encrypted OSD service but holds no root-owned executable /usr/sbin/cryptsetup, which its OSD readiness reads each LUKS header with; Bootwright does not install the cryptsetup package yet, so the preparation stopped before any package or OSD effect",
		"install the cryptsetup package on "+host+" by hand from its own repositories, then continue the apply or apply again")
}

func serialDeviceRefusals(host Host) map[string]error {
	serials := []string{}
	for _, device := range host.Devices {
		if serial, ok := substrate.SerialDevicePath(device.Path); ok && host.Physical {
			serials = append(serials, serial)
		}
	}
	if len(serials) == 0 {
		return nil
	}
	selected, of := strings.Join(serials, ", "), "Ceph host "+host.Name+" of Machine "+host.Machine
	return map[string]error{
		"device-serial-absent": cephDeviceRefused.Fail(of+" presents no whole disk whose serial number is one its OSD services select by serial ("+selected+")",
			"compare each selected serial number with the disk's sysfs serial attribute or VPD page 0x80 on Machine "+host.Machine+", and its exact size with the sizeBytes of its hardware.dataDisks entry"),
		"device-serial-ambiguous": cephDeviceRefused.Fail(of+" presents more than one whole disk with a serial number its OSD services select ("+selected+"), such as two paths of one multipath disk, two namespaces of one NVMe controller or a cloned serial",
			"select that disk by its /dev/disk/by-id/wwn-0x path, or detach the duplicate path; Bootwright never chooses between disks that share a serial number"),
		"device-serial-mismatch": cephDeviceRefused.Fail("the disk with a serial number that "+of+" selects ("+selected+") is not a fixed, writable sd or nvme disk of the size its hardware.dataDisks entry declares",
			"correct that entry's sizeBytes on Machine "+host.Machine+" to the disk's exact capacity, as blockdev --getsize64 reports it, or select another disk"),
		"device-alias": cephDeviceRefused.Fail("the disk with a serial number that "+of+" selects ("+selected+") has no stable /dev/disk/by-id link to give cephadm",
			"select that disk by its /dev/disk/by-id/wwn-0x path if it has one"),
	}
}

func rootDeviceRefusals(host Host) map[string]error {
	if !host.Physical || host.RootSerial == "" && host.RootWWN == "" {
		return nil
	}
	identity := "serial number " + host.RootSerial
	if host.RootSerial == "" {
		identity = "WWN " + host.RootWWN
	}
	return map[string]error{
		"device-root": cephDeviceRefused.Fail("Ceph host "+host.Name+" of Machine "+host.Machine+" selects a data, DB or WAL disk that reports the "+identity+", which Machine "+host.Machine+" declares for its root disk",
			"select another disk for the OSD services on Machine "+host.Machine+"; the root disk, whatever path names it, is never an OSD, DB or WAL device"),
	}
}

func packageRefusals() map[string]error {
	return map[string]error{
		"package-source-moved":    cephPackageSourceMoved.Fail(cephPackageSourceMoved.Meaning, ""),
		"packages":                cephPackageUnproved.Fail("the Ceph host package preparation refused its request, source or result", "the adapter detail names the refusing step; check that the declared hosted RHEL DVD tree or Satellite and the IBM Ceph repository serve the authored package selection to the host, then apply again"),
		"package-artifact":        cephPackageUnproved.Fail("an installed Ceph package header does not match its authenticated payload", "inspect the host's RPM database for the frozen packages; a replaced package is never adopted"),
		"package-drift":           cephPackageUnproved.Fail("the Ceph host's installed packages no longer match its completed package decision", "inspect the host's installed packages against the retained package decision; Bootwright never installs over a foreign inventory"),
		"package-host":            cephPackageUnproved.Fail("the Ceph host's /var/lib/ceph tree is not owned and protected as its packages create it", "inspect the owner and mode of /var/lib/ceph and its directories on the host; a foreign or writable tree is never adopted"),
		"package-journal":         cephPackageUnproved.Fail("the Ceph host's package journal is foreign, locked or contradicts the frozen decision", "inspect the host's package journal under /var/lib/ceph's owned markers; a foreign journal is never adopted"),
		"package-license":         cephLicenseUnaccepted.Fail("the IBM Ceph package transaction requires the provider license acceptance", "review the provider license and declare Entitlement.spec.license.accept"),
		"package-limit":           cephPackageUnproved.Fail("a Ceph package source served more than its bounded acquisition admits", "check that the declared package source serves the pinned repository metadata and payloads, not a larger tree"),
		"package-platform":        cephPackageSourceUnsupported.Fail("the Ceph host does not provide the required RHEL x86_64 native package tooling", "install the Machine with an owned RHEL x86_64 hosted DVD or subscription profile"),
		"package-acquisition":     cephPackageUnproved.Fail("the connection to a Ceph package source was lost while acquiring the selected artifact, after its bounded attempts", "check the host's network path to the declared hosted RHEL DVD tree or Satellite and the IBM Ceph repository for the artifact the detail names, then apply again; nothing was installed and the package journal resumes from its frozen decision"),
		"package-timeout":         cephPackageUnproved.Fail("the Ceph package acquisition did not finish within its bounded time", "check the host's reach to the declared package source and the IBM Ceph repository, then apply again; the package journal resumes"),
		"package-resolution":      cephPackageUnproved.Fail("the frozen Ceph package set could not be resolved from the declared package sources", "check that the declared hosted RHEL DVD tree or Satellite and the IBM Ceph repository serve the authored package selection to the host; the adapter detail names the refusing step"),
		"package-signature":       cephPackageUnproved.Fail("a Ceph package did not prove a signature from a declared publisher key", "check the publisher keys in the declared TrustedSigners and their package signer roles, then check the signed payloads from the selected sources"),
		"package-transaction":     cephPackageUnproved.Fail("the native Ceph package transaction did not complete", "inspect the host's dnf log for the frozen transaction, then apply again; the package journal resumes only from the exact authenticated state"),
		"ceph-host-packages-busy": cephHostPackagesBusy.Fail(cephHostPackagesBusy.Meaning, ""),
		"preflight-host":          cephPackageUnproved.Fail("the pinned Ceph preflight does not support this host", "use a host with the supported RHEL package tooling"),
		"preflight-unsupported":   cephPackageUnproved.Fail("the pinned Ceph preflight does not prove its files or required interface", "check the signed cephadm-ansible and runtime packages against the frozen package decision"),
		"preflight-firewall":      cephPackageUnproved.Fail("the pinned Ceph preflight requires firewalld already enabled and active", "enable and start firewalld through the host's owner before applying again"),
		"preflight-keys":          cephPackageUnproved.Fail("the host does not hold the exact declared Ceph RPM keys", "restore the declared publisher keys selected by the frozen package transaction and apply again"),
		"preflight-repository":    cephPackageUnproved.Fail("the Ceph preflight could not confine or clean up its local repository", "inspect the repository path named in the native error and resolve the conflict before applying again"),
		"preflight-failed":        cephPackageUnproved.Fail("the pinned Ceph preflight did not complete within its bound", "inspect the host's preflight attempt and the native error, then apply again"),
		"preflight-state":         cephPackageUnproved.Fail("the pinned Ceph preflight did not preserve the required host settings", "compare the host settings named in the native error with the retained preflight attempt before applying again"),
	}
}

func hostMaterial(e lifecycle.Execution, r HostRequest, operation string, readers DependencyProofs) (lifecycle.Execution, []lifecycle.MaterialFile, func(), error) {
	host, _ := r.target()
	var known knownHostsLines
	if err := known.add(e, []Host{host}, r.Cluster.Security, readers); err != nil {
		return e, nil, func() {}, err
	}
	boundExecution, knownFile, clearKnown := known.bind(e)
	bound := boundExecution.Material
	cleanup := func() { clearKnown(); bound[registryMaterial].Clear() }
	files := []lifecycle.MaterialFile{fleetKeyFile(host.SSHKeyRef), knownFile}
	if operation == "apply" {
		index, _ := r.source()
		files = append(files, lifecycle.MaterialFile{Name: "package-ca-" + host.Name, Secret: r.Cluster.Packages.Sources[index].CertificateRef, Part: secrets.CertificatePart, Variable: packageCertificateVariable(index)})
		repository, err := packageRepositoryTrustFile(e, r.Cluster.Packages.PackageRepositoryTrustBundleRef)
		if err != nil {
			cleanup()
			return e, nil, func() {}, err
		}
		files = append(files, repository...)
		registry, err := imageRegistryMaterial(e, r.Cluster.RegistryRef, r.Cluster.Registry)
		if err != nil {
			cleanup()
			return e, nil, func() {}, err
		}
		bound[registryMaterial] = registry
		files = append(files, lifecycle.MaterialFile{Name: "registry", Secret: registryMaterial, Part: secrets.ValuePart, Variable: "registryJSON"})
		trust, err := registryTrustFile(e, r.Cluster.RegistryTrustBundleRef)
		if err != nil {
			cleanup()
			return e, nil, func() {}, err
		}
		files = append(files, trust...)
	}
	e.Material = bound
	return e, files, cleanup, nil
}

func (c HostCapability) run(ctx context.Context, e lifecycle.Execution, operation string, r HostRequest, removal ...bool) (lifecycle.RunResult, error) {
	if c.runner == nil {
		return lifecycle.RunResult{}, cephUnconfigured.Fail("the Ceph host adapter is not configured", "")
	}
	if r.Cluster.Controller == "" {
		return lifecycle.RunResult{}, cephRecordsMissing.Fail("Ceph host preparation requires its frozen controller identity", "")
	}
	canonical, err := r.canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	execution, files, cleanup := e, []lifecycle.MaterialFile(nil), func() {}
	hostForRemoval, _ := r.target()
	waived := waivedRoot(hostForRemoval, e.Relaxations)
	if operation != "destroy" || hostForRemoval.RetainRoot || waived || keptBlock(e.Block) {
		execution, files, cleanup, err = hostMaterial(e, r, operation, c.proofs)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
	}
	defer cleanup()
	refusals := hostRefusals()
	host, _ := r.target()
	if host.Provided {
		refusals["fips-not-enabled"] = fipsNotEnabled(host.Machine, host.FIPSSubpolicies)
		refusals["transport"] = providedTransport(host)
		if index, ok := r.source(); ok && r.Cluster.Packages.Sources[index].Subscription != nil {
			refusals["packages"] = providedRegistration(host, *r.Cluster.Packages.Sources[index].Subscription)
		}
	}
	refusals["cryptsetup-absent"] = cryptsetupAbsent(host.Machine)
	refusals["selinux-not-enforcing"] = selinuxNotEnforcing(host.Machine, host.SELinux)
	maps.Copy(refusals, serialDeviceRefusals(host))
	maps.Copy(refusals, rootDeviceRefusals(host))
	values := map[string]string{}
	if len(removal) != 0 && removal[0] {
		values["removal"] = "true"
	}
	if keptBlock(e.Block) && (operation == "destroy" || values["removal"] == "true") {
		values["kept"] = "true"
	}
	if waived && !keptBlock(e.Block) && (operation == "destroy" || values["removal"] == "true") {
		values["waivedRoot"] = "true"
	}
	bound, err := hostBound(r, operation, host.RetainRoot || waived)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: HostImplementation, Operation: operation, Variable: "bootwright_ceph_host", Canonical: canonical,
		Placement: machine.Placement{Connection: machine.ConnectionLocal, Machine: r.Cluster.Controller}, Materials: files, Values: values, Refusals: refusals, NativeErrors: true, Deadline: bound.Deadline()}))
}

func (c HostCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	r, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if r.Cluster.Packages, err = bindPackageSources(e, r.Cluster.Packages, c.proofs); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	host, _ := r.target()
	if err := proveClusterKey(e, r.Cluster.Security, r.Cluster.ClusterKeyRef); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if err := proveFIPS(e, Request{Security: r.Cluster.Security, Hosts: []Host{host}}, c.proofs); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if err := proveDisks(e, Request{Hosts: []Host{host}}, c.proofs); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	result, err := c.run(ctx, e, "apply", r)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	evidence, err := decodeHostEvidence(result.Evidence, e.Block.RequestDigest)
	if !usable || err != nil || hostEffect(evidence, r) != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("the Ceph host preparation did not prove its postcondition", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}

func (c HostCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, frozenHost(e.Block))(c.observeApplied(ctx, e))
}

func (c HostCapability) observeApplied(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	r, err := c.prepare(ctx, e)
	if err != nil {
		return unknown, err
	}
	result, err := c.run(ctx, e, "observe", r)
	if err != nil {
		return unknown, err
	}
	evidence, err := decodeHostEvidence(result.Evidence, e.Block.RequestDigest)
	if err != nil {
		return hostUnknown(r, result.Evidence), nil
	}
	return lifecycle.Observation{Effect: hostEffect(evidence, r), Evidence: result.Evidence}, nil
}

func (c HostCapability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	frozen, decodeErr := DecodeHostRequest(e.Block.Request)
	if decodeErr != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, decodeErr
	}
	host, _ := frozen.target()
	if keptBlock(e.Block) {
		_, evidence, err := c.releaseKept(ctx, e, "destroy")
		if err != nil {
			return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
		}
		return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, nil
	}
	if host.Physical {
		evidence, err := physicalHostRelease(e, frozen)
		if err != nil {
			return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
		}
		if !keptRoot(host, e.Relaxations) {
			return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: evidence}, nil
		}
		return c.removeFromRetainedHost(ctx, e)
	}
	r, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	result, err := c.run(ctx, e, "destroy", r)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	evidence, err := decodeHostEvidence(result.Evidence, e.Block.RequestDigest)
	if err != nil || result.Outcome != reconciliation.OutcomeUnchanged || !retained(evidence, r) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("the Ceph host release did not prove that it made no effect", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: result.Evidence}, nil
}

func retained(e HostEvidence, r HostRequest) bool {
	released := e
	released.Removed = false
	return e.Removed && e.identifies(r) && released.empty()
}

func (c HostCapability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, frozenHost(e.Block))(c.observeRemoved(ctx, e))
}

func (c HostCapability) observeRemoved(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	frozen, decodeErr := DecodeHostRequest(e.Block.Request)
	if decodeErr != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, decodeErr
	}
	host, _ := frozen.target()
	if keptBlock(e.Block) {
		prepared, result, err := c.runKept(ctx, e, "observe")
		if err != nil {
			return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
		}
		observed, err := decodeHostEvidence(result.Evidence, e.Block.RequestDigest)
		if err != nil || !observed.identifies(prepared) {
			return hostUnknown(prepared, result.Evidence), nil
		}
		if observed.Removed {
			return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: result.Evidence}, nil
		}
		return lifecycle.Observation{Effect: reconciliation.EffectNoEffect}, nil
	}
	if host.Physical {
		evidence, err := physicalHostRelease(e, frozen)
		if err != nil {
			return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
		}
		if !keptRoot(host, e.Relaxations) {
			return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeUnchanged, Evidence: evidence}, nil
		}
		return c.observeRetainedHostRemoval(ctx, e, host.Machine)
	}
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	r, err := c.prepare(ctx, e)
	if err != nil {
		return unknown, err
	}
	evidence, err := json.Marshal(HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: r.Cluster.Owner, FSID: r.Cluster.FSID, Image: r.Cluster.Image, Removed: true, Devices: []HostDevice{}})
	if err != nil {
		return unknown, cephRequestInvalid.Fail("the Ceph host removal evidence cannot be encoded", "")
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: evidence}, nil
}

func (HostCapability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	if len(probe.Block.Request) != 0 {
		r, err := DecodeHostRequest(probe.Block.Request)
		if err != nil {
			return lifecycle.Quiescence{State: lifecycle.Unproved}, err
		}
		target, _ := r.target()
		waived := waivedRoot(target, probe.Relaxations)
		if (target.RetainRoot || waived) && !probe.RetiredWithHosts {
			return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: survivingReason, Remedy: survivingRemedy, Refused: true, Refusal: cephHostsSurvive}, nil
		}
		if target.RetainRoot {
			return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the complete physical host retirement authorizes FSID-scoped native cleanup and explicit disk erasure"}, nil
		}
		if waived {
			return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the destroy waives this host's root erase, so its cluster's retirement authorizes FSID-scoped native cleanup of the kept root"}, nil
		}
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "host packages and the pulled image are retained shared host state; releasing them changes nothing"}, nil
}

func ProvedHost(proofs []lifecycle.BlockEvidence, cluster, machineName, image string) (HostEvidence, error) {
	r, evidence, err := preparedHostProof(proofs, cluster, machineName)
	if err != nil {
		return HostEvidence{}, err
	}
	r.Cluster.Owner, r.Cluster.FSID, r.Cluster.Image = evidence.Owner, evidence.FSID, image
	if evidence.Image != image || evidence.FSID != FSIDFor(evidence.Owner, cluster) || !evidence.prepared(r) {
		return HostEvidence{}, cephEvidenceMismatch.Fail("the Ceph host preparation proof does not prove the frozen image's runtime", "")
	}
	return evidence, nil
}

func preparedHostProof(proofs []lifecycle.BlockEvidence, cluster, machineName string) (HostRequest, HostEvidence, error) {
	var found *HostEvidence
	var request HostRequest
	for _, proof := range proofs {
		if !completedApply(proof, string(api.CephCluster), cluster, HostImplementation) {
			continue
		}
		r, err := DecodeHostRequest(proof.Block.Request)
		if err != nil || r.Cluster.Cluster != cluster {
			return HostRequest{}, HostEvidence{}, cephProofMismatch.Fail("a Ceph host preparation proof names another request", "")
		}
		host, _ := r.target()
		if host.Machine != machineName {
			continue
		}
		if found != nil {
			return HostRequest{}, HostEvidence{}, cephRecordsMissing.Fail("the Ceph host has ambiguous preparation proofs", "")
		}
		evidence, err := decodeHostEvidence(proof.Evidence, proof.Block.RequestDigest)
		if err != nil {
			return HostRequest{}, HostEvidence{}, cephRecordsMissing.Fail("the Ceph host preparation proof is unreadable", "")
		}
		found, request = &evidence, r
	}
	if found == nil {
		return HostRequest{}, HostEvidence{}, cephRecordsMissing.Fail("Ceph lacks its original apply's host preparation proof", "")
	}
	return request, *found, nil
}

func (HostCapability) ReleasesRetainedRoots(block reconciliation.Block) (bool, error) {
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return false, err
	}
	host, _ := r.target()
	return !erasedRoot(host) || waivedRoot(host, ownRelaxations(block)), nil
}

func (HostCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts := lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Bound: true, KeptOnline: true}
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return facts, err
	}
	host, _ := r.target()
	if host.RetainRoot || waivedRoot(host, ownRelaxations(block)) {
		facts.Hosts = lifecycle.LinkHosts(lifecycle.RunsOn, installedMachines(Request{Hosts: r.Cluster.Hosts}))
	}
	facts.OnlineKept = []string{host.Machine}
	return facts, nil
}

func (HostCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return nil, err
	}
	host, _ := r.target()
	return hostListUses([]Host{host}, capability.Placed), nil
}

func (HostCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (HostCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeHostRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	return largestBound(func(operation string) (lifecycle.Bound, error) { return hostBound(r, operation, true) }, "apply", "observe", "destroy")
}
