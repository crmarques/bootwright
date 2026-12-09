package installation

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// Identity names the block, context and Machine one request belongs to.
type Identity struct {
	Block       string `json:"block"`
	Context     string `json:"context"`
	Object      string `json:"object"`
	OwnershipID string `json:"ownershipId"`
	Profile     string `json:"profile"`
}

// Media names one entry of the host-wide media store. SHA256 and Size are the
// store record's, frozen at plan; each attempt proves the entry still has both
// before its first use. declared is the digest the MachineImage declares, in
// canonical form, which the plan compares with the record and never encodes.
type Media struct {
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	declared string
}

// Publication is one piece of content this block owns beneath the selected
// artifact server's served root, and the URL a consumer fetches it at.
// CertificateRef names the serving certificate an https URL is verified
// against before any machine is given the content, and nothing for http.
type Publication struct {
	CertificateRef string `json:"certificateRef,omitempty"`
	Path           string `json:"path"`
	URL            string `json:"url"`
}

// Controller is the Redfish endpoint this Machine is booted through, the
// declaration whose credential answers it, and the trust each of its two
// transport legs carries. No material is named here.
type Controller struct {
	CredentialsRef  string `json:"credentialsRef"`
	Endpoint        string `json:"endpoint"`
	TLSVerification string `json:"tlsVerification,omitempty"`
	// TLSVerify covers the controller's own transport, and TrustBundleRef,
	// when set, names the one anchor it verifies against; VirtualMedia covers
	// the separate leg on which it fetches what this block publishes.
	TLSVerify      bool         `json:"tlsVerify"`
	TrustBundleRef string       `json:"trustBundleRef,omitempty"`
	VirtualMedia   VirtualMedia `json:"virtualMedia"`
}

// VirtualMedia is how the controller is made to trust the artifact server it
// fetches published media from.
type VirtualMedia struct {
	EnableVerification  bool   `json:"enableVerification"`
	RemoveCertificate   bool   `json:"removeCertificate"`
	RestoreVerification bool   `json:"restoreVerification"`
	Trust               string `json:"trust"`
}

// Interface is one NIC a physical machine must report for it to be the machine
// this installation is aimed at.
type Interface struct {
	MACAddress string `json:"macAddress"`
	Name       string `json:"name"`
}

// Hardware is what a physical machine proves about itself before anything it
// holds is erased. A machine its substrate created carries none.
type Hardware struct {
	ClearOnInstall []ClearTarget        `json:"clearOnInstall,omitempty"`
	Interfaces     []Interface          `json:"interfaces"`
	RootDevice     string               `json:"rootDevice,omitempty"`
	RootVolumeRef  *substrate.VolumeRef `json:"rootVolumeRef,omitempty"`
	SerialNumber   string               `json:"serialNumber,omitempty"`
	SizeBytes      int64                `json:"sizeBytes,omitempty"`
	WWN            string               `json:"wwn,omitempty"`
}

type Firmware struct {
	BIOSAttributes []BIOSAttribute `json:"biosAttributes,omitempty"`
	BootMode       string          `json:"bootMode,omitempty"`
	Mode           string          `json:"mode"`
	SecureBoot     *bool           `json:"secureBoot,omitempty"`
}

func (f *Firmware) enforced() bool { return f != nil && f.Mode == substrate.FirmwareModeEnforce }

type BIOSAttribute struct {
	Boolean *bool   `json:"boolean,omitempty"`
	Integer *int64  `json:"integer,omitempty"`
	Name    string  `json:"name"`
	String  *string `json:"string,omitempty"`
}

// Target is the realized machine this installation acts on, exactly as the
// substrate derived it. Everything this contract does differently for one
// substrate follows from these fields, so the installation reads them and
// names no substrate of its own.
type Target struct {
	// Channel is how completion is proved: a bounded read through the
	// hypervisor, or a connection pinned to the key this installation
	// delivered.
	Channel    string     `json:"channel"`
	Controller Controller `json:"controller"`
	// Domain and URI address the hypervisor a guest-agent channel reaches
	// through, and are absent on every other channel.
	Domain   string    `json:"domain,omitempty"`
	Firmware *Firmware `json:"firmware,omitempty"`
	Hardware *Hardware `json:"hardware,omitempty"`
	// HostKeyRef names the key pair a delivered-key installation installs as
	// the machine's own, and is absent on every other channel.
	HostKeyRef string `json:"hostKeyRef,omitempty"`
	// HostKeyType is the generated keyType of the Secret HostKeyRef names, or
	// the key a guest-agent installation generates: ed25519, or ecdsaP256
	// when the profile enables FIPS.
	HostKeyType string                `json:"hostKeyType,omitempty"`
	MachinePort substrate.MachinePort `json:"machinePort"`
	// Physical is operator-owned hardware: what it already held is what this
	// installation erases, and its removal retains it.
	Physical  bool          `json:"physical"`
	PortMACs  []string      `json:"portMACs,omitempty"`
	Substrate substrate.Arm `json:"substrate"`
	TPM2      bool          `json:"tpm2,omitempty"`
	URI       string        `json:"uri,omitempty"`
}

// Budget is one wait the installation performs: at most Attempts retries of
// one read after the first, DelaySeconds apart.
type Budget struct {
	AttemptSeconds int `json:"attemptSeconds"`
	Attempts       int `json:"attempts"`
	DelaySeconds   int `json:"delaySeconds"`
}

func (b Budget) bound() time.Duration {
	return time.Duration(b.Attempts) * time.Duration(b.DelaySeconds+b.AttemptSeconds) * time.Second
}

// Budgets are the waits an apply performs, frozen with the request so the
// adapter waits exactly what the run's deadline was derived to allow: for the
// installer to power the machine off, for the installed machine to answer
// through its identity channel, and for its fleet account to accept the key
// that channel reported.
type Budgets struct {
	Identity         Budget   `json:"identity"`
	Installer        Budget   `json:"installer"`
	NetworkApply     Budget   `json:"networkApply"`
	NetworkReconnect Budget   `json:"networkReconnect"`
	Reachability     Budget   `json:"reachability"`
	Reboot           Budget   `json:"reboot"`
	Sessions         Sessions `json:"sessions"`
}

type Sessions struct {
	Inspection       int `json:"inspection,omitempty"`
	Registration     int `json:"registration"`
	Unregistration   int `json:"unregistration"`
	Update           int `json:"update"`
	UpdateCompletion int `json:"updateCompletion"`
}

type Requires struct {
	CloudInit      bool `json:"cloudInit,omitempty"`
	FIPS           bool `json:"fips"`
	Registration   bool `json:"registration"`
	RootEncryption bool `json:"rootEncryption"`
	RootWWN        bool `json:"rootWWN"`
	SELinux        bool `json:"selinux"`
	TPM2           bool `json:"tpm2,omitempty"`
	Update         bool `json:"update"`
}

func (b Budgets) total() time.Duration {
	return b.Installer.bound() + b.Identity.bound() + b.Reachability.bound() +
		b.NetworkApply.bound() + b.NetworkReconnect.bound() + 2*b.Reboot.bound()
}

type Network struct {
	CheckpointSeconds int            `json:"checkpointSeconds"`
	Document          map[string]any `json:"document"`
	DocumentPath      string         `json:"documentPath"`
	MarkerPath        string         `json:"markerPath"`
}

// Request freezes the public intent of an Anaconda installation or full clone seed.
type Request struct {
	Address   string `json:"address"`
	BootMedia Media  `json:"bootMedia,omitzero"`
	// Budgets are the waits the adapter performs, which the run's deadline
	// is derived from.
	Budgets        Budgets              `json:"budgets"`
	CloudInit      *CloudInit           `json:"cloudInit,omitempty"`
	DiscoveryProof *diskselection.Proof `json:"discoveryProof,omitempty"`
	// DiskEncryption names the Secret whose value is the recovery passphrase
	// of an encrypted root disk. The value reaches only the private subtree.
	DiskEncryption *DiskEncryption `json:"diskEncryption,omitempty"`
	// EraseOnRemoval freezes destructive recovery guidance with the separate
	// opt-in erase policy; omission keeps the retaining physical journey.
	EraseOnRemoval bool `json:"eraseOnRemoval,omitempty"`
	// ExpectedRelease is the guest postcondition and the update target.
	ExpectedRelease string `json:"expectedRelease"`
	// FleetKeyRef names the Secret whose public half the installation
	// authorizes for the product-owned account. Only that half ever leaves the
	// binding, and it reaches the adapter at execution rather than in the plan.
	FleetKeyRef string   `json:"fleetKeyRef"`
	HostKeyPath string   `json:"hostKeyPath"`
	Hostname    string   `json:"hostname"`
	Identity    Identity `json:"identity"`
	// Image is the publicly served installer image of a Machine proved
	// through its guest agent. Exactly one of Image and Private is set: a
	// delivered-key or encrypting Machine's image names the private URL in its
	// Kickstart, so it is published beneath Private instead.
	Image *Publication `json:"image,omitempty"`
	// InstallerArguments pin each available ethernet interface's name to its
	// MAC with dracut ifname=, in composed order, then fips=1 for FIPS.
	InstallerArguments []string             `json:"installerArguments"`
	Kickstart          string               `json:"kickstart"`
	MarkerPath         string               `json:"markerPath"`
	Network            Network              `json:"network"`
	Placement          machineref.Placement `json:"placement"`
	// Private is the subtree this block owns for material only the installing
	// machine may read: the delivered key pair, the recovery passphrase or a
	// subscription source's registration material, and the installer image. The
	// attempt mints the unguessable final segment, so this names the parent
	// it owns and never the path itself.
	Private      *Publication           `json:"private,omitempty"`
	Registration *Registration          `json:"registration,omitempty"`
	Requires     Requires               `json:"requires"`
	SELinux      string                 `json:"selinux"`
	ServedRoot   string                 `json:"servedRoot"`
	Target       Target                 `json:"target"`
	Termination  *lifecycle.Termination `json:"termination,omitempty"`
	// TLSCertificateRef names the serving certificate the installing machine
	// verifies the private fetch against. Only its public half is used, and it
	// reaches the adapter at execution rather than in the plan.
	TLSCertificateRef string       `json:"tlsCertificateRef,omitempty"`
	Tree              *Publication `json:"tree,omitempty"`
	TreeMedia         *Media       `json:"treeMedia,omitempty"`
	Update            *Update      `json:"update,omitempty"`
	User              string       `json:"user"`
	Version           string       `json:"version"`
}

// DiskEncryption names the recovery passphrase; the Kickstart freezes the rest.
type DiskEncryption struct {
	RecoveryPassphraseRef string `json:"recoveryPassphraseRef"`
}

type Registration struct {
	ActivationKeyRef string                   `json:"activationKeyRef"`
	EntitlementRef   string                   `json:"entitlementRef"`
	InstallSource    bool                     `json:"installSource,omitempty"`
	OrganizationRef  string                   `json:"organizationRef"`
	Repositories     SubscriptionRepositories `json:"repositories"`
	Satellite        *Satellite               `json:"satellite,omitempty"`
}

type Satellite struct {
	ContentBaseURL       string `json:"contentBaseURL"`
	ContentView          string `json:"contentView,omitempty"`
	Hostname             string `json:"hostname"`
	LifecycleEnvironment string `json:"lifecycleEnvironment,omitempty"`
	TrustBundleRef       string `json:"trustBundleRef"`
}

type Update struct {
	Policy string `json:"policy"`
}

type SubscriptionRepositories struct {
	Disable []string `json:"disable"`
	Enable  []string `json:"enable"`
}

const fipsArgument = "fips=1"

func (r Request) fips() bool { return r.Requires.FIPS }

func (r Request) requirements() Requires {
	return Requires{
		CloudInit: r.CloudInit != nil, TPM2: r.Target.TPM2,
		FIPS: slices.Contains(r.InstallerArguments, fipsArgument), Registration: r.Registration != nil,
		RootEncryption: r.DiskEncryption != nil, RootWWN: r.serialRoot(), Update: r.Update != nil, SELinux: r.SELinux == machineref.SELinuxManaged,
	}
}

func (r Request) sessions() Sessions {
	var sessions Sessions
	if r.Registration != nil {
		sessions.Registration, sessions.Unregistration = seconds(registrationSession), seconds(unregistrationSession)
		if r.Update != nil {
			sessions.Registration += seconds(releasePinSession)
		}
		if r.Registration.Satellite != nil {
			sessions.Registration += seconds(satelliteSession)
			if r.Registration.Satellite.ContentView != "" {
				sessions.Registration += seconds(contentViewSession)
			}
		}
	}
	if r.Update != nil {
		sessions.Update, sessions.UpdateCompletion = seconds(updateSession), seconds(updateCompletionSession)
	}
	if r.Registration != nil || r.Update != nil {
		sessions.Inspection = seconds(inspectionSession)
	}
	return sessions
}

func seconds(d time.Duration) int { return int(d / time.Second) }

func (r *Request) freezeDerived() {
	r.Requires, r.Budgets.Sessions = r.requirements(), r.sessions()
	r.Termination = nil
	if r.Target.Firmware.enforced() {
		r.Termination = &lifecycle.Termination{GraceSeconds: seconds(substrate.FirmwareStopGrace)}
	}
}

func (r Request) Deadline() time.Duration {
	deadline := r.Termination.Grace() + r.Budgets.total() + time.Duration(r.Network.CheckpointSeconds)*time.Second + networkRollbackGrace + machineMediaMargin(r.Target.Substrate, r.Target.Firmware)
	if r.Registration != nil {
		deadline += registrationBound
	}
	if r.Update != nil {
		deadline += updateBound + r.Budgets.Reboot.bound() + machineBootDisk(r.Target.Substrate)
	}
	return deadline
}

func (r Request) Bound() lifecycle.Bound {
	return lifecycle.Bound{Work: r.Deadline() - r.Termination.Grace(), Grace: r.Termination.Grace(), Ceiling: Ceiling()}
}

func Ceiling() time.Duration {
	largest := time.Duration(0)
	for _, arm := range substrate.Realized() {
		r := Request{Budgets: installationBudgets, Network: Network{CheckpointSeconds: networkCheckpointSeconds}, Registration: &Registration{}, Update: &Update{},
			Termination: &lifecycle.Termination{GraceSeconds: seconds(substrate.FirmwareStopGrace)}}
		r.Target.Substrate, r.Target.Firmware = arm, &Firmware{Mode: substrate.FirmwareModeEnforce}
		largest = max(largest, r.Deadline())
	}
	return largest
}

// Canonical encodes the request exactly as the plan digest and the adapter both
// consume it, refusing anything a later reader could interpret differently.
func (r Request) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "installation")
}

func DecodeRequest(data []byte) (Request, error) {
	r, err := reconciliation.ThawVersion[Request](data, "installation", RequestVersion)
	if err != nil {
		return Request{}, err
	}
	if !r.validExpectedRelease() {
		return Request{}, installRequestInvalid.Fail("the frozen request has no valid expected release for its update policy", "")
	}
	if substrate.DeliveryOf(r.Target.Substrate) == substrate.DeliveryPush && (!r.Placement.Local() || len(r.Target.PortMACs) == 0) {
		return Request{}, installRequestInvalid.Fail("pushed media requires a controller-local build and the realized Machine interface addresses", "")
	}
	if r.CloudInit != nil && (r.BootMedia != (Media{}) || r.Kickstart != "" || r.Image != nil || r.Private != nil || r.Tree != nil || r.TreeMedia != nil || r.Target.Channel != substrate.ChannelDeliveredKey || !r.Target.Controller.TLSVerify || !substrate.SupportsTemplateClone(r.Target.Substrate) || !substrate.PortPinned(r.Target.Substrate)) {
		return Request{}, installRequestInvalid.Fail("the clone seed has inconsistent media, identity or trust", "")
	}
	if r.SELinux != machineref.SELinuxManaged && r.SELinux != machineref.SELinuxExternal {
		return Request{}, installRequestInvalid.Fail("the frozen request does not name the Machine's SELinux management", "")
	}
	if r.Requires != r.requirements() || r.Budgets.Sessions != r.sessions() {
		return Request{}, installRequestInvalid.Fail("the frozen request's required proofs or session budgets are not those its own fields derive", "")
	}
	if strings.Contains(r.Kickstart, installerUUIDToken) != r.linuxDiscoveredWWN() {
		return Request{}, installRequestInvalid.Fail("the frozen Kickstart does not agree with the source of the root disk proof", "")
	}
	if p := r.DiscoveryProof; p != nil {
		h := r.Target.Hardware
		if !r.Target.Physical || h == nil || h.RootVolumeRef != nil || p.Validate() != nil ||
			h.WWN != p.Selected.WWN || h.SerialNumber != p.Selected.SerialNumber || h.SizeBytes != p.Selected.SizeBytes {
			return Request{}, installRequestInvalid.Fail("the frozen discovery proof does not name the exact installation root", "")
		}
	}
	return r, nil
}

// Marker is the proof a completed installation leaves on the guest. Go builds
// the exact bytes at execution, because the request digest it names is the
// digest of the request that carries everything else.
type Marker struct {
	Context     string `json:"context"`
	Image       string `json:"image"`
	Machine     string `json:"machine"`
	OwnershipID string `json:"ownershipId"`
	Profile     string `json:"profile"`
	Request     string `json:"request"`
}

// MarkerFor builds the exact bytes the guest must hold, so completion compares
// what it reads byte for byte rather than field by field.
func MarkerFor(request Request, digest string) ([]byte, error) {
	data, err := json.Marshal(Marker{
		Context: request.Identity.Context, Image: request.BootMedia.Name,
		Machine: request.Identity.Object, OwnershipID: request.Identity.OwnershipID, Profile: request.Identity.Profile, Request: digest,
	})
	if err != nil {
		return nil, installRequestInvalid.Fail("the install marker cannot be encoded", "")
	}
	return data, nil
}

// installerImage is where this request publishes its installer image and the
// URL its controller fetches it from: the public publication, or the private
// subtree whose minted segment holds it, which the plan names only as the
// parent it owns.
func (r Request) installerImage() Publication {
	if r.Image != nil {
		return *r.Image
	}
	if r.Private != nil {
		return Publication{Path: r.Private.Path, URL: r.Private.URL}
	}
	return Publication{}
}

// MediaNames lists the store entries this request uses, so the operation
// freezes a shared reservation on each before its first effect.
func (r Request) MediaNames() []string {
	if r.CloudInit != nil {
		return nil
	}
	names := []string{r.BootMedia.Name}
	if r.TreeMedia != nil {
		names = append(names, r.TreeMedia.Name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ReservationKeys are the published subtrees this block owns, the private one
// included, so a second context never publishes into them. A media claim conflicts with nothing but deletion and
// replacement of what it names.
func (r Request) ReservationKeys() []string {
	var keys []string
	if r.Target.Physical {
		keys = append(keys, infrastructureservices.ControllerMediaReservationKey(r.Target.Controller.Endpoint).String())
	}
	if r.Image != nil {
		keys = append(keys, infrastructureservices.PathReservationKey(r.Image.Path).String())
	}
	if r.Private != nil {
		keys = append(keys, infrastructureservices.PathReservationKey(r.Private.Path).String())
	}

	slices.Sort(keys)
	return slices.Compact(keys)
}

// ExclusiveKeys serializes physical-media work on shared BMC managers.
// Shared package trees have their own publication block.
func (r Request) ExclusiveKeys() []string {
	if r.Target.Physical {
		return []string{infrastructureservices.ControllerMediaReservationKey(r.Target.Controller.Endpoint).String()}
	}
	return nil
}

// SecretReferences names every declaration this request's execution needs
// bound, so the operation freezes them before it registers.
func (r Request) SecretReferences() []string {
	references := append(r.Placement.SecretReferences(), r.Target.Controller.CredentialsRef, r.Target.Controller.TrustBundleRef, r.FleetKeyRef)
	if r.Target.HostKeyRef != "" {
		references = append(references, r.Target.HostKeyRef)
	}
	if r.TLSCertificateRef != "" {
		references = append(references, r.TLSCertificateRef)
	}
	if r.DiskEncryption != nil {
		references = append(references, r.DiskEncryption.RecoveryPassphraseRef)
	}
	if r.Registration != nil {
		references = append(references, r.Registration.OrganizationRef, r.Registration.ActivationKeyRef)
		if r.Registration.Satellite != nil {
			references = append(references, r.Registration.Satellite.TrustBundleRef)
		}
	}
	if r.Image != nil {
		references = append(references, r.Image.CertificateRef)
	}
	if r.Tree != nil {
		references = append(references, r.Tree.CertificateRef)
	}
	out := make([]string, 0, len(references))
	for _, reference := range references {
		if reference != "" {
			out = append(out, reference)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
