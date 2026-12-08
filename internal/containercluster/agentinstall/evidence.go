package agentinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxEvidenceBytes = 64 << 10

// MediaEvidence is the only result shape the boot-media adapter may return. It
// records what a later attempt needs to decide whether to build again — the
// inputs the published image was built from and the installer that built it —
// and nothing secret. The unguessable segment the image is published under is
// deliberately absent.
type MediaEvidence struct {
	Absent bool `json:"absent"`
	Image  bool `json:"image"`
	// Inputs is the request digest the published image was built from, and
	// Installer the version of the executable that built it. Together they are
	// what makes a replay able to prove that rebuilding would change nothing.
	Inputs        string `json:"inputs"`
	Installer     string `json:"installer"`
	Postcondition bool   `json:"postcondition"`
	Request       string `json:"request"`
	Work          bool   `json:"work"`
}

// ValidateMediaPresence accepts evidence only when it proves the published
// image is the image this exact request describes, built by the installer the
// declared release names.
func ValidateMediaPresence(data []byte, request MediaRequest, digest string) error {
	evidence, err := decodeMediaEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the boot-media adapter did not prove its postcondition", "")
	}
	if !evidence.Image {
		return openshiftEvidenceUnsettled.Fail("the boot media adapter published no image", "")
	}
	if evidence.Inputs != digest {
		return openshiftEvidenceMismatch.Fail("the published image was built from another request", "")
	}
	if evidence.Installer != request.Release.Version {
		return openshiftEvidenceMismatch.Fail("the published image was built by another release's installer", "")
	}
	return nil
}

// ValidateMediaAbsence accepts evidence only when it positively proves the
// published image and the work area are gone.
func ValidateMediaAbsence(data []byte, digest string) error {
	evidence, err := decodeMediaEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the boot-media adapter did not prove removal", "")
	}
	if evidence.Image || evidence.Work {
		return openshiftEvidenceUnsettled.Fail("the boot-media removal evidence still reports published content", "")
	}
	return nil
}

// ValidateMediaNoEffect accepts evidence only when it positively proves that
// nothing was published: no image and no work area.
func ValidateMediaNoEffect(data []byte, digest string) error {
	evidence, err := decodeMediaEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Image || evidence.Work {
		return openshiftEvidenceUnsettled.Fail("the served root or the work area still carries this cluster", "")
	}
	return nil
}

// ValidateMediaPartial accepts evidence only when it positively proves this
// block is part way through: something it owns exists while the completion is
// not yet true, which the next attempt converges by building again.
func ValidateMediaPartial(data []byte, digest string) error {
	evidence, err := decodeMediaEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Postcondition || evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the boot-media evidence proves a settled state, not a partial one", "")
	}
	if !evidence.Image && !evidence.Work {
		return openshiftEvidenceUnsettled.Fail("the boot-media evidence reports nothing this operation published", "")
	}
	return nil
}

func decodeMediaEvidence(data []byte, digest string) (MediaEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[MediaEvidence](data, maxEvidenceBytes, "boot-media")
	if err != nil {
		return MediaEvidence{}, err
	}
	if evidence.Request != digest {
		return MediaEvidence{}, openshiftEvidenceInvalid.Fail("the boot-media evidence names another request", "")
	}
	return evidence, nil
}

// InstallEvidence is the only result shape the installation adapter may
// return. It records what a later consumer needs — the cluster this operation
// installed and the release it reports — and nothing secret.
type InstallEvidence struct {
	Absent bool `json:"absent"`
	Booted bool `json:"booted"`
	// Identity names this build: a domain-separated SHA-256 of the admin client
	// certificate in the copy this installation keeps of the kubeconfig its
	// installer wrote with the image, a certificate the installer's later
	// rewrites of its own file keep. Cluster is that identity when the cluster
	// answers a read through the kept copy, verified and authenticated; a fixed
	// foreign marker when an API answers but rejects the read; and empty when
	// nothing answers. A foreign answer belongs to another installation.
	Cluster string `json:"cluster"`
	// Completed is the cluster's own report, read through the same kept copy,
	// that its installation finished at the declared release: ClusterVersion's
	// Available condition is True and the newest entry of its update history
	// is Completed at that version. An installer that exited, or a cluster that
	// answers while it is still installing, reports false.
	Completed bool   `json:"completed"`
	Identity  string `json:"identity"`
	Inserted  bool   `json:"inserted"`
	// Media names every node whose controller still presents boot media, by
	// its Machine, and Missing every declared node the cluster does not hold,
	// by its node name, so a refusal can say which.
	Media   []string `json:"media"`
	Missing []string `json:"missing"`
	// OwnMedia names the nodes among Media whose controller presents the image
	// this cluster's media block published: a reported URL under its reserved
	// publication path whose file has the published image's device and inode. Any other image is foreign, and no name here is outside Media.
	OwnMedia []string `json:"ownMedia"`
	// Placement is what each node declaring one carries of its declared label
	// keys and taint keys, as the cluster answered.
	Placement     []NodePlacement `json:"placement,omitempty"`
	Postcondition bool            `json:"postcondition"`
	// Powered names every node reported running, which is what tells a node
	// that was never booted from one that may be installing now.
	Powered []string `json:"powered"`
	Release string   `json:"release"`
	Request string   `json:"request"`
	// Restored records that a wait of this apply found the installer's own
	// kubeconfig no longer parsing and put back in its place the copy this
	// installation keeps, which still named this build's identity. The
	// installer's waits load that file themselves, never the kept copy.
	Restored      bool     `json:"restored"`
	VIPsNotProbed []string `json:"vipsNotProbed,omitempty"`
}

type NodePlacement struct {
	Labels map[string]string `json:"labels"`
	Name   string            `json:"name"`
	Taints []Taint           `json:"taints"`
}

// Unplaced names every node the evidence does not show carrying its declared
// labels and taints; other keys and taints are another manager's.
func Unplaced(request InstallRequest, evidence InstallEvidence) []string {
	var unplaced []string
	for _, node := range request.Nodes {
		if !placed(node) {
			continue
		}
		index := slices.IndexFunc(evidence.Placement, func(seen NodePlacement) bool { return seen.Name == node.Name })
		if index < 0 || !carries(node, evidence.Placement[index]) {
			unplaced = append(unplaced, node.Name)
		}
	}
	return unplaced
}

func carries(node Node, seen NodePlacement) bool {
	for key, value := range node.Labels {
		if observed, found := seen.Labels[key]; !found || observed != value {
			return false
		}
	}
	for _, taint := range node.Taints {
		if !slices.Contains(seen.Taints, taint) {
			return false
		}
	}
	return true
}

// ValidateInstallPresence accepts evidence only when it proves the cluster
// this operation installed is the cluster answering, at the declared release,
// reporting its installation completed, holding every declared node, with no
// node still presenting boot media.
func ValidateInstallPresence(data []byte, request InstallRequest, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the installation adapter did not prove its postcondition", "")
	}
	if evidence.Identity == "" || evidence.Cluster != evidence.Identity {
		return openshiftEvidenceMismatch.Fail("the cluster answering is not the cluster this operation installed", "")
	}
	if evidence.Release != request.Release.Version {
		return openshiftEvidenceMismatch.Fail("the cluster reports another release than the one it was installed for", "")
	}
	if !evidence.Completed {
		return openshiftEvidenceUnsettled.Fail("the cluster does not report its installation completed at the declared release", "")
	}
	if len(evidence.Missing) != 0 {
		return openshiftEvidenceUnsettled.Fail("the cluster is short of a declared node", "")
	}
	if len(evidence.Media) != 0 {
		return openshiftEvidenceUnsettled.Fail("a node still presents the media it installed from", "")
	}
	if unplaced := Unplaced(request, evidence); len(unplaced) != 0 {
		return openshiftEvidenceMismatch.Fail("node "+unplaced[0]+" does not carry the labels and taints its request declares", "")
	}
	return nil
}

// If node listing fails, report the declared node names as unconfirmed.
func installReadDetail(data []byte, request InstallRequest, digest string) string {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil || evidence.Absent || evidence.Identity == "" || evidence.Cluster != evidence.Identity {
		return ""
	}
	if evidence.Release != request.Release.Version {
		if api.ValidLexical(api.LexicalClusterRelease, evidence.Release) {
			return "reported release " + evidence.Release
		}
		return ""
	}
	return unconfirmedInstallNodes(request, evidence.Missing)
}

func unconfirmedInstallNodes(request InstallRequest, reported []string) string {
	reported = slices.Sorted(slices.Values(reported))
	var missing []string
	for _, node := range request.Nodes {
		if _, absent := slices.BinarySearch(reported, node.Name); absent && api.ValidLexical(api.LexicalName, node.Name) {
			missing = append(missing, node.Name)
		}
	}
	slices.Sort(missing)
	missing = slices.Compact(missing)
	const maxShown = 4
	if len(missing) == 0 {
		return ""
	}
	if len(missing) > maxShown {
		return "unconfirmed nodes " + strings.Join(missing[:maxShown], ", ") + ", and " + strconv.Itoa(len(missing)-maxShown) + " more"
	}
	return "unconfirmed nodes " + strings.Join(missing, ", ")
}

// ValidateInstallAbsence accepts evidence only when it positively proves no
// node still presents this operation's boot media. The installed cluster
// leaves with its nodes' own disks, so nothing here reports on the cluster.
func ValidateInstallAbsence(data []byte, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the installation adapter did not prove removal", "")
	}
	if len(evidence.Media) != 0 {
		return openshiftEvidenceUnsettled.Fail("the installation removal evidence still reports inserted media", "")
	}
	return nil
}

// ValidateInstallReleased accepts evidence only when it names this request and
// no node presents boot media, which is what the removal takes back. The
// observation never reports the absence form, and the cluster keeps running
// with its nodes' disks, so neither the flag nor what answers is read.
func ValidateInstallReleased(data []byte, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if len(evidence.Media) != 0 {
		return openshiftEvidenceUnsettled.Fail("a node still presents boot media", "")
	}
	return nil
}

// ValidateInstallReleasePartial accepts evidence only when it positively
// proves a removal part way through: at least one node presents boot media and
// every such node is one of the Machines this request declares. The removal
// ejects whatever each of those nodes presents, this cluster's image or any
// other, so repeating it converges either; a name outside them is no node this
// removal acts on.
func ValidateInstallReleasePartial(data []byte, request InstallRequest, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if len(evidence.Media) == 0 {
		return openshiftEvidenceUnsettled.Fail("no node presents boot media", "")
	}
	declared := request.Machines()
	for _, node := range evidence.Media {
		if !slices.Contains(declared, node) {
			return openshiftEvidenceMismatch.Fail("a Machine presenting boot media is not one of this cluster's nodes", "")
		}
	}
	return nil
}

// ValidateInstallKeptAbsence is ValidateInstallAbsence on kept nodes, whose other images are not the removal's.
func ValidateInstallKeptAbsence(data []byte, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the installation adapter did not prove removal", "")
	}
	if len(evidence.OwnMedia) != 0 {
		return openshiftEvidenceUnsettled.Fail("the installation removal evidence still reports this cluster's image inserted", "")
	}
	return nil
}

// ValidateInstallKeptReleased is ValidateInstallReleased on kept nodes.
func ValidateInstallKeptReleased(data []byte, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if len(evidence.OwnMedia) != 0 {
		return openshiftEvidenceUnsettled.Fail("a node still presents this cluster's image", "")
	}
	return nil
}

// ValidateInstallKeptReleasePartial is ValidateInstallReleasePartial on kept nodes.
func ValidateInstallKeptReleasePartial(data []byte, request InstallRequest, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if len(evidence.OwnMedia) == 0 {
		return openshiftEvidenceUnsettled.Fail("no node presents this cluster's image", "")
	}
	declared := request.Machines()
	for _, node := range evidence.OwnMedia {
		if !slices.Contains(declared, node) {
			return openshiftEvidenceMismatch.Fail("a Machine presenting this cluster's image is not one of its nodes", "")
		}
	}
	return nil
}

// handedOnKeptNodes names the work-area mark or running node proving a kept node was handed the image.
func handedOnKeptNodes(data []byte, digest string) (string, error) {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return "", err
	}
	switch {
	case evidence.Inserted:
		return "its work area records an insert of its image", nil
	case evidence.Booted:
		return "its work area carries the mark a boot of its nodes writes", nil
	case len(evidence.Powered) != 0:
		powered := slices.Sorted(slices.Values(evidence.Powered))
		return "Machine/" + strings.Join(slices.Compact(powered), ", Machine/") + " runs", nil
	}
	return "", nil
}

// ValidateInstallNoEffect accepts evidence only when it positively proves that
// nothing was installed: no cluster answers, no node runs, no node holds this
// operation's media, and no node was handed its image: an unmarked area with
// no recorded boot, or a marked one with no node's insert record.
func ValidateInstallNoEffect(data []byte, digest string, bootRecorded bool) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Cluster != "" {
		return openshiftEvidenceUnsettled.Fail("a cluster answers, so no effect is unproved", "")
	}
	if len(evidence.Powered) != 0 || len(evidence.Media) != 0 {
		return openshiftEvidenceUnsettled.Fail("a node is running or still holds boot media", "")
	}
	if evidence.Inserted {
		return openshiftEvidenceUnsettled.Fail("a node of this cluster was handed its image, so nodes off and no media inserted do not prove that nothing was installed", "")
	}
	if bootRecorded && !evidence.Booted {
		return openshiftEvidenceUnsettled.Fail("this operation recorded a boot of its nodes and its work area no longer carries the mark its insert records are read under, so nodes off and no media inserted do not prove that nothing was installed", "")
	}
	return nil
}

// ValidateInstallPartial accepts evidence only when it positively proves this
// installation is part way through. Either the cluster this operation
// installed answers while something the completion requires is not yet true,
// or nothing answers yet while every node presenting media presents the image
// this cluster published: an attempt stopped during boot or the bootstrap
// wait, whose nodes the next attempt waits for rather than boots again. A
// cluster answering with another identity is another installation and is
// never converged; a node presenting any other image, or a node powered on
// while nothing answers and no node presents this cluster's image, may belong
// to another installation or be installing now, so neither is partial.
func ValidateInstallPartial(data []byte, digest string) error {
	evidence, err := decodeInstallEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Postcondition || evidence.Absent {
		return openshiftEvidenceUnsettled.Fail("the installation evidence proves a settled state, not a partial one", "")
	}
	if evidence.Identity == "" {
		return openshiftEvidenceUnsettled.Fail("this operation recorded no cluster identity", "")
	}
	if evidence.Cluster == evidence.Identity {
		return nil
	}
	if evidence.Cluster != "" {
		return openshiftEvidenceMismatch.Fail("the cluster answering is not the cluster this operation installed", "")
	}
	if len(evidence.OwnMedia) == 0 {
		return openshiftEvidenceUnsettled.Fail("nothing answers and no node presents the image this cluster published", "")
	}
	for _, node := range evidence.Media {
		if !slices.Contains(evidence.OwnMedia, node) {
			return openshiftEvidenceMismatch.Fail("a node presents an image this cluster did not publish", "")
		}
	}
	return nil
}

func NoNodeHanded(data []byte, digest string) bool {
	evidence, err := decodeInstallEvidence(data, digest)
	return err == nil && !evidence.Booted && ValidateInstallNoEffect(data, digest, false) == nil
}

type namedInstallEvidence struct {
	InstallEvidence
	Booted   *bool `json:"booted"`
	Inserted *bool `json:"inserted"`
}

func decodeInstallEvidence(data []byte, digest string) (InstallEvidence, error) {
	named, err := reconciliation.DecodeEvidence[namedInstallEvidence](data, maxEvidenceBytes, "installation")
	if err != nil {
		return InstallEvidence{}, err
	}
	if named.Booted == nil || named.Inserted == nil {
		return InstallEvidence{}, openshiftEvidenceInvalid.Fail("the installation evidence does not say whether its work area was marked and whether a node was handed the image", "")
	}
	evidence := named.InstallEvidence
	evidence.Booted, evidence.Inserted = *named.Booted, *named.Inserted
	if evidence.Request != digest {
		return InstallEvidence{}, openshiftEvidenceInvalid.Fail("the installation evidence names another request", "")
	}
	for _, node := range evidence.OwnMedia {
		if !slices.Contains(evidence.Media, node) {
			return InstallEvidence{}, openshiftEvidenceInvalid.Fail("the installation evidence names own media on a node presenting none", "")
		}
	}
	return evidence, nil
}

func (MediaCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeMediaRequest(block.Request)
	if err != nil {
		return err
	}
	return settledReading(mediaEffect(verb, data, request, block.RequestDigest))
}

func (InstallCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return err
	}
	return settledReading(installEffect(verb, data, request, block.RequestDigest, false, kept(block)))
}

func settledReading(effect reconciliation.EffectState, err error) error {
	if err != nil {
		return err
	}
	if effect != reconciliation.EffectCompleted {
		return openshiftEvidenceUnsettled.Fail("the evidence proves no completed effect of this block", "")
	}
	return nil
}

const maxPreparationBytes = 4096

type bootPreparation struct {
	Identity string `json:"identity"`
}

func validBootPreparation(data json.RawMessage) error {
	preparation, err := reconciliation.DecodeEvidence[bootPreparation](data, maxPreparationBytes, "installation")
	if err != nil {
		return err
	}
	if decoded, err := hex.DecodeString(preparation.Identity); err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != preparation.Identity {
		return openshiftEvidenceInvalid.Fail("the installation's automation recorded a boot that names no identity of this build", "")
	}
	return nil
}
