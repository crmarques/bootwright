package installation

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const MaxEvidenceBytes = 64 << 10

const (
	registrationOwned        = "owned"
	registrationPending      = "pending"
	registrationAbsent       = "absent"
	registrationForeign      = "foreign"
	registrationUnregistered = "unregistered"
	registrationRetained     = "retained"
)

type RegistrationEvidence struct {
	Consumer ConsumerID       `json:"consumer"`
	State    RegistrationKind `json:"state"`
}

type UpdateEvidence struct {
	Kernel      KernelVersion  `json:"kernel"`
	Packages    int64          `json:"packages"`
	Pin         UpdatePin      `json:"pin"`
	Rebooted    bool           `json:"rebooted"`
	Release     ReleaseVersion `json:"release"`
	State       UpdateKind     `json:"state"`
	Transaction int64          `json:"transaction"`
}

type OSEvidence struct {
	ID        OSToken       `json:"id"`
	Kernel    KernelVersion `json:"kernel"`
	VersionID OSToken       `json:"versionId"`
}

// Evidence is the only result shape the installation adapter may return. It
// records what a later consumer needs — the marker digest, the guest's host key
// and the address it answered on — and nothing secret.
type Evidence struct {
	Absent    bool        `json:"absent"`
	Address   AddressText `json:"address"`
	CloudInit bool        `json:"cloudInit,omitempty"`
	FIPS      bool        `json:"fips"`
	HostKey   GuestText   `json:"hostKey"`
	// Image is the installer image still published, publicly or beneath the
	// private subtree. A completed private installation has withdrawn it.
	Image              bool                `json:"image"`
	Marker             GuestText           `json:"marker"`
	Media              MediaText           `json:"media"`
	RetiredMedia       MediaRetirement     `json:"retiredMedia,omitempty"`
	MediaOrigin        MediaOrigin         `json:"mediaOrigin,omitempty"`
	Network            bool                `json:"network"`
	NetworkDifferences []NetworkDifference `json:"networkDifferences"`
	NetworkReading     NetworkReading      `json:"networkReading"`
	NetworkReboot      bool                `json:"networkReboot"`
	OS                 OSEvidence          `json:"os"`
	Postcondition      bool                `json:"postcondition"`
	Power              PowerState          `json:"power"`
	// Private is material only the installing machine may read. A completed
	// installation has already withdrawn it, so evidence still reporting it is
	// unfinished work rather than a settled state.
	Private bool `json:"private"`
	// Reachable is the fleet account answering on the host key the machine
	// reported. An installation whose machine cannot be logged in to is not a
	// finished installation, and an observation proves it the same way an apply
	// does, so one rule governs both paths.
	Reachable    bool                   `json:"reachable"`
	Registration RegistrationEvidence   `json:"registration"`
	Request      adapterprotocol.Digest `json:"request"`
	// RootEncryption is the root filesystem on a LUKS device bound to the TPM.
	RootEncryption bool        `json:"rootEncryption"`
	RootWWN        RootWWNText `json:"rootWWN"`
	// SELinux is the installed machine enforcing the targeted policy, proved on every apply and observation of a managed Machine.
	SELinux bool `json:"selinux"`
	TPM2    bool `json:"tpm2,omitempty"`
	// Tree fields observe the immutable profile dependency, never owned effects.
	Tree        bool `json:"tree"`
	TreeContent bool `json:"treeContent"`
	// TreeIdentity is the digest of the image the published tree was
	// extracted from, empty when none.
	TreeIdentity adapterprotocol.Digest `json:"treeIdentity"`
	// TreeStaging belongs to the shared publisher; Work belongs to this machine.
	TreeStaging bool           `json:"treeStaging"`
	Update      UpdateEvidence `json:"update"`
	Work        bool           `json:"work"`
}

// published reports whether anything this installation leaves beneath the
// served root is there.
func (e Evidence) published() bool {
	return e.Image || e.Private
}

// left reports whether anything a removal takes back is there: the served
// content, and the work area, which is never served and so never proves an
// apply's effect but is still this installation's to remove.
func (e Evidence) left() bool {
	return e.published() || e.Work
}

// ValidatePresence accepts evidence only when it proves the guest holds exactly
// the frozen marker, answered on its own host key at the selected address, has
// its media ejected and is running, and that its package tree was extracted
// from the image this operation froze.
func ValidatePresence(data []byte, request Request, digest, marker string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || evidence.Absent {
		return installPostconditionUnmet.Fail("the installation adapter did not prove its postcondition", "")
	}
	if !evidence.Marker.Equal(marker) {
		return installEvidenceInvalid.Fail("the guest does not hold the marker this operation froze", "")
	}
	if !evidence.Address.Equal(request.Address) {
		return installEvidenceInvalid.Fail("the installation evidence names another address", "")
	}
	if !evidence.hostKeyProved() {
		return installPostconditionUnmet.Fail("the installation captured no guest host key", "")
	}
	if !evidence.Reachable {
		return installPostconditionUnmet.Fail("the installed machine did not answer as its fleet account", "")
	}
	if evidence.NetworkReading != NetworkCompared || !evidence.Network || !evidence.NetworkReboot || len(evidence.NetworkDifferences) != 0 {
		return installPostconditionUnmet.Fail("the installed machine's network does not match its declaration after a reboot", "")
	}
	if request.Target.TPM2 && !evidence.TPM2 {
		return installPostconditionUnmet.Fail("the installed Machine did not report its declared TPM 2.0 device", "")
	}
	if err := guestPolicyProved(request, evidence); err != nil {
		return err
	}
	if !evidence.RootWWN.Empty() && !request.Requires.RootWWN {
		return installEvidenceInvalid.Fail("the installation evidence records a root disk WWN for a root not declared by serial number", "")
	}
	if request.Requires.Registration && evidence.Registration.State != registrationOwned {
		return installPostconditionUnmet.Fail("the installed machine is not registered with a subscription consumer this installation created", "")
	}
	if err := releasePresence(evidence, request); err != nil {
		return err
	}
	if !evidence.Media.Empty() || evidence.RetiredMedia != "" {
		return installPostconditionUnmet.Fail("the installation left its virtual media inserted", "")
	}
	if evidence.Private {
		return installPostconditionUnmet.Fail("the installation left material only its machine may read published", "")
	}
	// A private installer image names the private URL in its Kickstart, so a
	// completed private installation has withdrawn it with the key.
	if (request.Private != nil || request.CloudInit != nil) && evidence.Image {
		return installPostconditionUnmet.Fail("the installation left its private installer image published", "")
	}
	if evidence.Power != "On" {
		return installPostconditionUnmet.Fail("the installed machine is not running", "")
	}
	if request.CloudInit != nil && !evidence.CloudInit {
		return installPostconditionUnmet.Fail("the clone has no completed cloud-init proof on its declared RHEL release", "")
	}
	if (request.Image != nil && !evidence.Image) || (request.Tree != nil && !evidence.Tree) {
		return installPostconditionUnmet.Fail("the installation did not publish everything its boot needs", "")
	}
	if request.TreeMedia != nil && string(evidence.TreeIdentity) != request.TreeMedia.SHA256 {
		return installEvidenceInvalid.Fail("the published package tree was extracted from another image than the one this operation froze", "")
	}
	return nil
}

func releasePresence(evidence Evidence, request Request) error {
	if evidence.OS.ID != "rhel" {
		return installPostconditionUnmet.Fail("the installation did not prove the guest is RHEL", "")
	}
	if err := updatePresence(evidence.Update, request); err != nil {
		return err
	}
	if !installedReleaseMatches(request.ExpectedRelease, string(evidence.OS.VersionID)) {
		return releaseMismatchRefusal(request.Identity.Context, request, string(evidence.OS.VersionID))
	}
	if request.Requires.Update && string(evidence.Update.Release) != string(evidence.OS.VersionID) {
		return installEvidenceInvalid.Fail("the installed release contradicts the completed update", "")
	}
	return nil
}

// HostKeyEvidence reports the address an installation proved and the host key
// the installed system presents there. A consumer outside the lifecycle reads
// it to pin a session against a key this context already proved, so it decodes
// without the request digest a running operation compares.
func HostKeyEvidence(data []byte) (address, hostKey string, err error) {
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, MaxEvidenceBytes, "installation")
	if err != nil {
		return "", "", err
	}
	if err := checkedNetwork(evidence); err != nil {
		return "", "", err
	}
	address, addressKept := evidence.Address.Text()
	if evidence.Absent || !evidence.hostKeyProved() || !addressKept || address == "" {
		return "", "", installPostconditionUnmet.Fail("the installation evidence proves no host key", "")
	}
	return address, evidence.HostKey.Render(), nil
}

// ValidateAbsence accepts evidence only when it positively proves the published
// content and the work area are gone. The installed system stays with the
// Machine's disks, so this block never reports anything about the guest.
func ValidateAbsence(data []byte, digest string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return installPostconditionUnmet.Fail("the installation adapter did not prove removal", "")
	}
	if evidence.left() {
		return installPostconditionUnmet.Fail("the installation removal evidence still reports content it takes back", "")
	}
	return nil
}

// ValidateReleased accepts evidence only when it proves the machine holds no registration this installation created, or, unread, when the removal does not read its guest; a probe accepts either.
func ValidateReleased(data []byte, request Request, digest string, shape string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil || request.Registration == nil {
		return err
	}
	if shape == reconciliation.RecordedProbe && evidence.Registration.State == "" {
		return nil
	}
	if !powersGuest(shape) {
		if evidence.Registration.State == "" {
			return nil
		}
		return installEvidenceInvalid.Fail("the installation removal read a subscription registration on a Machine it was not to read", "")
	}
	switch evidence.Registration.State {
	case registrationUnregistered, registrationAbsent, registrationRetained, registrationForeign:
		return nil
	}
	return installPostconditionUnmet.Fail("the installation removal did not prove its machine holds no subscription registration it created", "")
}

func ownRegistration(evidence Evidence) bool {
	return evidence.Registration.State == registrationOwned || evidence.Registration.State == registrationPending
}

// ValidateWithdrawn accepts evidence only when it names this request and
// reports nothing left of what the removal takes back. The installed system
// stays with the Machine's disks, so neither the marker nor the power state is
// read.
func ValidateWithdrawn(data []byte, digest string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.left() {
		return installPostconditionUnmet.Fail("the artifact server's host still carries this installation's content", "")
	}
	return nil
}

// ValidateWithdrawalUnfinished accepts evidence only when it names this request
// and reports something left of what the removal takes back, which it
// withdraws whatever the guest holds, so the next attempt converges it.
func ValidateWithdrawalUnfinished(data []byte, digest string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.left() {
		return installPostconditionUnmet.Fail("the artifact server's host carries none of this installation's content", "")
	}
	return nil
}

// ValidateNoEffect accepts evidence only when it positively proves that nothing
// was installed: a powered-off machine holding no marker, with no content
// published. Anything else stays unknown.
func ValidateNoEffect(data []byte, digest string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Marker.Empty() || evidence.published() {
		return installPostconditionUnmet.Fail("the machine or the served root still carries this installation", "")
	}
	if evidence.Power != "Off" {
		return installPostconditionUnmet.Fail("the machine is not powered off, so no effect is unproved", "")
	}
	return nil
}

// ValidatePartial accepts evidence only when it positively proves this
// installation is part way through: content it published is present on a guest
// that never installed, or the guest holds exactly the frozen marker while
// something the completion requires is not yet true. A guest that answers with
// another marker is another installation and is never converged; a powered-on
// guest with no marker may be installing right now, so neither is partial and
// both leave the effect unknown.
func ValidatePartial(data []byte, digest, marker string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Postcondition || evidence.Absent {
		return installPostconditionUnmet.Fail("the installation evidence proves a settled state, not a partial one", "")
	}
	if evidence.NetworkReading == NetworkUnreadable {
		return installPostconditionUnmet.Fail("the installed machine's running network could not be read, so its installation is unproved", "")
	}
	if evidence.Marker.Withheld() {
		return installPostconditionUnmet.Fail("the guest's marker could not be read, so its installation is unproved", "")
	}
	if !evidence.Marker.Empty() && !evidence.Marker.Equal(marker) {
		return installForeignState.Fail("the guest holds an installation this operation did not perform", "")
	}
	if evidence.Marker.Empty() {
		if evidence.Power != "Off" {
			return installPostconditionUnmet.Fail("the machine is not powered off, so its installation is unproved", "")
		}
		if !evidence.published() {
			return installPostconditionUnmet.Fail("the installation evidence reports nothing this operation published", "")
		}
	}
	if err := foreignRegistration(evidence); err != nil {
		return err
	}
	return foreignUpdate(evidence)
}

func updatePresence(update UpdateEvidence, request Request) error {
	if !request.Requires.Update {
		if update.State != updateNone {
			return installEvidenceInvalid.Fail("the installation evidence reports an update its request does not perform", "")
		}
		return nil
	}
	if update.State != updateComplete || !installedReleaseMatches(request.ExpectedRelease, string(update.Release)) {
		return installPostconditionUnmet.Fail("the installed machine has not completed its update "+request.Update.wording(request.ExpectedRelease), "")
	}
	if !slices.Contains(updatePins(request), string(update.Pin)) {
		return installPostconditionUnmet.Fail("the installed machine's update "+request.Update.wording(request.ExpectedRelease)+" names a pin its registration does not hold", "")
	}
	return nil
}

func updatePins(request Request) []string {
	switch {
	case request.Update.toLatest():
		return []string{pinMajor}
	case request.Registration == nil:
		return []string{pinVariable}
	case request.Registration.Satellite == nil:
		return []string{pinRelease}
	}
	return []string{pinRelease, pinContentView}
}

func foreignUpdate(evidence Evidence) error {
	if evidence.Update.State == updateForeign {
		return installForeignState.Fail("the installed machine holds an update record of another installation", "")
	}
	return nil
}

func foreignRegistration(evidence Evidence) error {
	if evidence.Registration.State == registrationForeign {
		return installForeignState.Fail("the installed machine is registered with a subscription consumer this installation did not create", "")
	}
	return nil
}

func decodeEvidence(data []byte, digest string) (Evidence, error) {
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, MaxEvidenceBytes, "installation")
	if err != nil {
		return Evidence{}, err
	}
	if err := checkedNetwork(evidence); err != nil {
		return Evidence{}, err
	}
	if !wellFormedRegistration(evidence.Registration) {
		return Evidence{}, installEvidenceInvalid.Fail("the installation evidence reports a malformed registration", "")
	}
	if !wellFormedUpdate(evidence.Update) {
		return Evidence{}, installEvidenceInvalid.Fail("the installation evidence reports a malformed update", "")
	}
	if !wellFormedRootWWN(evidence.RootWWN) {
		return Evidence{}, installEvidenceInvalid.Fail("the installation evidence reports a malformed root disk WWN", "")
	}
	if evidence.MediaOrigin != "" && evidence.RetiredMedia != "foreign" {
		return Evidence{}, installEvidenceInvalid.Fail("the installation evidence reports an invalid foreign media origin", "")
	}
	if string(evidence.Request) != digest {
		return Evidence{}, installEvidenceInvalid.Fail("the installation evidence names another request", "")
	}
	return evidence, nil
}

func checkedNetwork(evidence Evidence) error {
	if !wellFormedDifferences(evidence.NetworkDifferences) || evidence.NetworkReading == NetworkUnreadable && len(evidence.NetworkDifferences) != 0 {
		return installEvidenceInvalid.Fail("the installation evidence reports malformed network differences", "")
	}
	return nil
}

func (e Evidence) hostKeyProved() bool {
	text, kept := e.HostKey.Text()
	return kept && text != ""
}

func wellFormedRegistration(registration RegistrationEvidence) bool {
	switch registration.State {
	case registrationOwned, registrationPending, registrationUnregistered:
		return registration.Consumer != ""
	case "", registrationAbsent, registrationForeign, registrationRetained:
		return registration.Consumer == ""
	}
	return false
}

func wellFormedUpdate(update UpdateEvidence) bool {
	switch update.State {
	case updatePending, updateUpgraded, updateComplete:
		return update.Release != "" && update.Pin != "" && update.Transaction >= 0 && update.Packages >= 0 &&
			update.Rebooted == (update.State == updateComplete && update.Transaction != 0) && update.Kernel != ""
	case "", updateNone, updateAbsent, updateForeign:
		return update == UpdateEvidence{State: update.State}
	}
	return false
}

func wellFormedRootWWN(wwn RootWWNText) bool {
	text, kept := wwn.Text()
	return kept && strings.TrimSpace(text) == text
}

func (r Request) serialRoot() bool {
	hardware := r.Target.Hardware
	return r.Target.Physical && hardware != nil && hardware.SerialNumber != "" && hardware.RootDevice == "" && hardware.RootVolumeRef == nil
}

func ProveDiscoveredRootRecord(dependents []lifecycle.BlockEvidence, machine, digest string, discovered bool) error {
	if !discovered {
		return nil
	}
	for _, original := range dependents {
		if original.Block.ID != BlockID(machine) {
			continue
		}
		if !OriginalInstall(original, machine) || original.Block.RequestDigest != digest {
			break
		}
		if original.State != reconciliation.BlockDone {
			return nil
		}
		if evidence, err := decodeEvidence(original.Evidence, digest); err != nil || !evidence.Postcondition || evidence.Absent {
			return installRecordsMissing.Fail("the completed installation of Machine/"+machine+" proves no installation on the root disk it discovered, so that disk is not erased", "")
		}
		return nil
	}
	return installRecordsMissing.Fail("Machine/"+machine+" has no original installation apply record under the request whose discovered root disk this erase froze, so that disk is not erased", "")
}

func RecordedRootWWN(proof lifecycle.BlockEvidence, requiresRootWWN bool, digest string) (string, error) {
	if !requiresRootWWN || proof.State != reconciliation.BlockDone {
		return "", nil
	}
	evidence, err := decodeEvidence(proof.Evidence, digest)
	if err != nil {
		return "", err
	}
	if !evidence.Postcondition || evidence.Absent {
		return "", installRecordsMissing.Fail("the installation's apply record proves no completed installation", "")
	}
	return evidence.RootWWN.Render(), nil
}

func guestPolicyProved(request Request, evidence Evidence) error {
	if request.Requires.FIPS && !evidence.FIPS {
		return installGuestPolicyUnmet.Fail("the installed machine does not report the FIPS mode its installation enabled", "")
	}
	if request.Requires.SELinux && !evidence.SELinux {
		return installGuestPolicyUnmet.Fail("the installed Machine does not prove SELinux enforcing the targeted policy its management requires", "")
	}
	if request.Requires.RootEncryption && !evidence.RootEncryption {
		return installGuestPolicyUnmet.Fail("the installed machine's root filesystem is not on the LUKS device with a TPM2 binding its installation encrypted", "")
	}
	return nil
}
