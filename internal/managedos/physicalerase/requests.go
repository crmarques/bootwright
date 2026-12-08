package physicalerase

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

const EraseImplementation = "physical-erase-v1"
const EraseRequestVersion = "physical-erase-v1"
const eraseVariable = "bootwright_physical_erase"
const eraseTargetsRemedy = "correct onRemoval and the disk identity of spec.hardware.rootDisk and spec.hardware.dataDisks"

const (
	EraseLogicalOverwrite = "logicalOverwrite"
	EraseMetadataClear    = "metadataClear"
)

type EraseTarget struct {
	DeviceName   string `json:"deviceName,omitempty"`
	Method       string `json:"method"`
	SerialNumber string `json:"serialNumber"`
	SizeBytes    int64  `json:"sizeBytes"`
	WWN          string `json:"wwn,omitempty"`
}

func eraseTargetOrder(a, b EraseTarget) int {
	if order := strings.Compare(a.DeviceName, b.DeviceName); order != 0 {
		return order
	}
	return strings.Compare(a.SerialNumber, b.SerialNumber)
}

type EraseRequest struct {
	DeadlineSeconds int                      `json:"deadlineSeconds"`
	Network         installation.BootNetwork `json:"network"`
	Original        EraseOriginal            `json:"original"`
	Publication     installation.Publication `json:"publication"`
	Root            EraseRoot                `json:"root"`
	Source          EraseSource              `json:"source"`
	Targets         []EraseTarget            `json:"targets"`
	Version         string                   `json:"version"`
}

type EraseSource struct {
	Address            string                `json:"address"`
	BootMedia          installation.Media    `json:"bootMedia"`
	FleetKeyRef        string                `json:"fleetKeyRef"`
	Identity           installation.Identity `json:"identity"`
	InstallerArguments []string              `json:"installerArguments"`
	Placement          machineref.Placement  `json:"placement"`
	ServedRoot         string                `json:"servedRoot"`
	Target             installation.Target   `json:"target"`
}

const (
	OriginalAnaconda = "anaconda"
	OriginalAgent    = "agent"
)

type EraseOriginal struct {
	Block          string `json:"block"`
	Digest         string `json:"digest,omitempty"`
	Discovered     bool   `json:"discovered,omitempty"`
	Implementation string `json:"implementation,omitempty"`
	Installer      string `json:"installer"`
	RootWWN        bool   `json:"rootWWN,omitempty"`
}

func (s EraseSource) SecretReferences(publication installation.Publication) []string {
	references := append(s.Placement.SecretReferences(), s.Target.Controller.CredentialsRef, s.Target.Controller.TrustBundleRef, s.FleetKeyRef)
	if publication.CertificateRef != "" {
		references = append(references, publication.CertificateRef)
	}
	references = slices.DeleteFunc(references, func(reference string) bool { return reference == "" })
	slices.Sort(references)
	return slices.Compact(references)
}

func (s EraseSource) SecretClasses(publication installation.Publication) secrets.Classes {
	return s.Placement.SecretClasses().
		Add(installation.ControllerCredentialClass(s.Target.Substrate), s.Target.Controller.CredentialsRef).
		Add(secrets.TrustAnchor, s.Target.Controller.TrustBundleRef, publication.CertificateRef).
		Add(secrets.EffectMaterial, s.FleetKeyRef)
}

func installSource(install installation.Request) EraseSource {
	return EraseSource{Address: install.Address, BootMedia: install.BootMedia, FleetKeyRef: install.FleetKeyRef, Identity: install.Identity,
		InstallerArguments: install.InstallerArguments, Placement: install.Placement, ServedRoot: install.ServedRoot, Target: install.Target}
}

const (
	RootErased   = "erased"
	RootCleared  = "cleared"
	RootRetained = "retained"
)

type EraseRoot struct {
	Disposition string `json:"disposition"`
	Target      int    `json:"target"`
}

func eraseRootOf(targets []EraseTarget, hardware *installation.Hardware) EraseRoot {
	index := slices.IndexFunc(targets, func(target EraseTarget) bool {
		return hardware != nil && eraseRootTarget(target, hardware.RootDevice, hardware, "")
	})
	switch {
	case index < 0:
		return EraseRoot{Disposition: RootRetained, Target: -1}
	case targets[index].Method == EraseMetadataClear:
		return EraseRoot{Disposition: RootCleared, Target: index}
	}
	return EraseRoot{Disposition: RootErased, Target: index}
}

func EraseBlockID(machine string) string {
	return reconciliation.BlockIdentity("physical-erase-", machine)
}

func EraseContentDigest() string {
	digest := sha256.Sum256([]byte(EraseImplementation + ":" + EraseRequestVersion + ":descriptor-diskseq-method-regions-readback-dm-release-by-number-parallel-paced-union-scan-receipt-v1" + ":" + substrate.RedfishMediaPolicy + ":install-contract:" + installation.ContentDigest()))
	return hex.EncodeToString(digest[:])
}

func (r EraseRequest) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "physical erase") }

func (r EraseRequest) SecretReferences() []string { return r.Source.SecretReferences(r.Publication) }

func DecodeEraseRequest(data []byte) (EraseRequest, error) {
	request, err := reconciliation.ThawVersion[EraseRequest](data, "physical erase", EraseRequestVersion)
	if err != nil || len(request.Targets) == 0 && request.Root == (EraseRoot{}) {
		return request, err
	}
	if request.Root != eraseRootOf(request.Targets, request.Source.Target.Hardware) || !discoveredRootFrozen(request) {
		return EraseRequest{}, stopRecordsMissing.Fail("the frozen physical erase request names another root disposition than its targets and declared root disk", "destroy it with the build that applied it")
	}
	return request, nil
}

func discoveredRootFrozen(request EraseRequest) bool {
	hardware := request.Source.Target.Hardware
	if !request.Original.Discovered || request.Root.Target < 0 {
		return true
	}
	target := request.Targets[request.Root.Target]
	return hardware != nil && target.DeviceName == hardware.RootDevice && target.SerialNumber == hardware.SerialNumber && target.SizeBytes == hardware.SizeBytes &&
		(hardware.RootDevice == "" || target.WWN == hardware.WWN)
}

func IsErase(implementation string) bool { return implementation == EraseImplementation }

const eraseDeadlineSeconds = 14400

func eraseRequestOf(machine api.Object, install installation.Request, network installation.BootNetwork, publication installation.Publication) (EraseRequest, error) {
	digest, err := installation.RequestDigestOf(install)
	if err != nil {
		return EraseRequest{}, err
	}
	if install.Private == nil || !api.MachineInstalled(machine) || publication.Path == install.Private.Path {
		return EraseRequest{}, refusal("api.invariant", "physical erase requires a managed physical Anaconda Machine and its own private publication", "plan the destroy again with this release")
	}
	original := EraseOriginal{Block: install.Identity.Block, Digest: digest, Installer: OriginalAnaconda, Discovered: install.DiscoveryProof != nil, RootWWN: install.Requires.RootWWN}
	if substrate.MachineRootDisk(machine).Has("discover") && substrate.RootEraseSelected(machine) && (install.Target.Hardware == nil || !original.Discovered) {
		return EraseRequest{}, refusal("api.invariant", "physical erase of a discovered root requires the identity its installation froze from its discovery proof", "plan the destroy again once the installation's discovery is recorded")
	}
	return eraseRequestFrom(machine, installSource(install), original, network, publication)
}

func eraseRequestFrom(machine api.Object, source EraseSource, original EraseOriginal, network installation.BootNetwork, publication installation.Publication) (EraseRequest, error) {
	request := EraseRequest{Version: EraseRequestVersion, Source: source, Original: original, DeadlineSeconds: eraseDeadlineSeconds}
	if !source.Target.Physical || len(substrate.EraseTargets(machine)) == 0 {
		return request, refusal("api.invariant", "physical erase requires a physical Machine an installer writes and the logicalOverwrite or metadataClear onRemoval", "set onRemoval to retain, or omit it, on spec.hardware.rootDisk and every spec.hardware.dataDisks entry to retain its disks")
	}
	if network.Address != source.Address || publication.Path == "" {
		return request, refusal("api.invariant", "physical erase requires its own private publication and the boot network of its installation's address", "plan the destroy again with this release")
	}
	request.Network, request.Publication = network, publication
	root := substrate.DeclaredRootDevicePath(machine)
	hardware := source.Target.Hardware
	if original.Discovered {
		root = hardware.RootDevice
	}
	targets, err := eraseTargetsOf(machine, hardware)
	if err != nil {
		return request, err
	}
	for _, target := range targets {
		if root == "" && target.DeviceName != "" && hardware != nil && hardware.SerialNumber != "" && target.SerialNumber == hardware.SerialNumber {
			return request, refusal("api.invariant", "a serial-selected root erase target uses the original serial-only selector", "omit wwn on the disk that repeats the serial-selected root")
		}
	}
	request.Targets = targets
	if err := eraseRootRules(request.Targets, root, hardware, ""); err != nil {
		return request, err
	}
	if len(request.Targets) == 0 || len(request.Targets) > machineref.MaxEraseTargets {
		return request, refusal("api.invariant", "physical erase requires 1 to 16 explicit whole-disk targets", "set onRemoval on each disk to erase; a disk without it is retained")
	}
	slices.SortFunc(request.Targets, eraseTargetOrder)
	request.Root = eraseRootOf(request.Targets, hardware)
	return request, nil
}

func eraseRootTarget(target EraseTarget, root string, hardware *installation.Hardware, recorded string) bool {
	switch {
	case hardware == nil:
		return false
	case target.DeviceName == "":
		return hardware.SerialNumber != "" && target.SerialNumber == hardware.SerialNumber
	case root != "":
		return target.DeviceName == root || hardware.WWN != "" && eraseWWN(target.WWN) == eraseWWN(hardware.WWN)
	}
	return recorded != "" && (eraseWWN(target.WWN) == eraseWWN(recorded) || strings.HasPrefix(recorded, "naa.") && target.DeviceName == substrate.WWNDevicePath("0x"+eraseWWN(recorded)))
}

func eraseRootRules(targets []EraseTarget, root string, hardware *installation.Hardware, recorded string) error {
	for _, target := range targets {
		if !eraseRootTarget(target, root, hardware, recorded) {
			continue
		}
		if root == "" && target.DeviceName != "" {
			return refusal("api.invariant", "physical erase target "+eraseTargetName(target)+" names the WWN "+recorded+" the serial-selected root disk reported at installation, and a serial-selected root erase target uses the original serial-only selector",
				"omit wwn on the disk that repeats the serial-selected root")
		}
		if target.DeviceName != "" && hardware.WWN != "" && eraseWWN(target.WWN) != eraseWWN(hardware.WWN) || hardware.SerialNumber != "" && target.SerialNumber != hardware.SerialNumber ||
			hardware.SizeBytes != 0 && target.SizeBytes != hardware.SizeBytes {
			return refusal("api.invariant", "physical erase's root target names another wwn, serialNumber or sizeBytes than spec.hardware.rootDisk declares for the same disk",
				"declare the root disk once, in spec.hardware.rootDisk, with its wwn, serialNumber and sizeBytes")
		}
	}
	return nil
}

func eraseTargetName(target EraseTarget) string {
	if target.DeviceName == "" {
		return "serial:" + target.SerialNumber
	}
	return target.DeviceName
}

func eraseMethod(method string) bool {
	return method == EraseLogicalOverwrite || method == EraseMetadataClear
}

func eraseWWN(declared string) string {
	lowered := strings.ToLower(declared)
	if hex, found := strings.CutPrefix(lowered, "naa."); found {
		return hex
	}
	return strings.TrimPrefix(lowered, "0x")
}

type EraseCoverage struct {
	EraseTarget
	Written  int64 `json:"written"`
	Verified int64 `json:"verified"`
}

type EraseReceipt struct {
	Version         string          `json:"version"`
	State           string          `json:"state"`
	OriginalAttempt string          `json:"originalAttempt"`
	Request         string          `json:"request"`
	UUID            string          `json:"uuid"`
	MACs            []string        `json:"macs"`
	Targets         []EraseCoverage `json:"targets"`
}

type EraseEvidence struct {
	Version  string        `json:"version"`
	Request  string        `json:"request"`
	Prepared bool          `json:"prepared"`
	Removed  bool          `json:"removed"`
	Receipt  *EraseReceipt `json:"receipt,omitempty"`
	Retained bool          `json:"retained,omitempty"`
}

func validateEraseReceipt(receipt *EraseReceipt, request EraseRequest, digest string) error {
	if receipt == nil || receipt.Version != EraseImplementation || receipt.State != "complete" || receipt.Request != digest || receipt.OriginalAttempt == "" || receipt.UUID == "" || len(receipt.Targets) != len(request.Targets) {
		return stopReceiptIncomplete.Fail("physical erase has no complete original-attempt receipt", "continue the same removal to reprove the target and read back every erased byte")
	}
	if !slices.Equal(receipt.MACs, eraseMACs(request)) {
		return stopEvidenceMismatch.Fail("physical erase receipt has another complete MAC set", "")
	}
	for index, target := range request.Targets {
		result := receipt.Targets[index]
		covered := EraseCoverageBytes(target)
		if result.EraseTarget != target || covered == 0 || result.Written != covered || result.Verified != covered {
			return stopReceiptIncomplete.Fail("physical erase receipt does not prove every byte its method erases", "continue the same removal")
		}
	}
	return nil
}

func eraseEvidence(data json.RawMessage, request EraseRequest, digest string, removed bool) error {
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](data, 32768, "physical erase")
	if err != nil {
		return err
	}
	if proof.Version != EraseImplementation || proof.Request != digest || proof.Removed != removed || !proof.Prepared || proof.Retained {
		return stopReceiptIncomplete.Fail("physical erase evidence does not prove this operation", "continue the original operation")
	}
	if removed {
		return validateEraseReceipt(proof.Receipt, request, digest)
	}
	return nil
}

// PhysicalEraseProof validates the original frozen policy, inverse and claim UUID.
func PhysicalEraseProof(applied reconciliation.Block, removed lifecycle.BlockEvidence, originalUUID string) (EraseReceipt, bool, error) {
	if applied.Implementation != EraseImplementation || removed.Implementation != EraseImplementation || applied.Kind != installation.Kind || removed.Kind != installation.Kind ||
		removed.Verb != reconciliation.Destroy || removed.State != reconciliation.BlockDone || removed.Block.ID != applied.ID || removed.Object != applied.Object ||
		removed.Block.RequestDigest != applied.RequestDigest || string(removed.Block.Request) != string(applied.Request) {
		return EraseReceipt{}, false, nil
	}
	request, err := DecodeEraseRequest(applied.Request)
	if err != nil {
		return EraseReceipt{}, false, err
	}
	if removed.Block.Relaxation == lifecycle.EraseRetain {
		if !waivedRetention(removed.Evidence, applied.RequestDigest) {
			return EraseReceipt{}, false, stopEvidenceMismatch.Fail("physical erase waiver evidence does not prove this removal", "")
		}
		return waivedProof(request, applied.RequestDigest), true, nil
	}
	effective, err := relaxedRequest(request, removed.Block.Relaxation)
	if err != nil {
		return EraseReceipt{}, false, err
	}
	if err := eraseEvidence(removed.Evidence, effective, applied.RequestDigest, true); err != nil {
		return EraseReceipt{}, false, err
	}
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](removed.Evidence, 32768, "physical erase")
	if err != nil {
		return EraseReceipt{}, false, err
	}
	if strings.TrimSpace(originalUUID) == "" || !strings.EqualFold(strings.TrimSpace(proof.Receipt.UUID), strings.TrimSpace(originalUUID)) {
		return EraseReceipt{}, false, stopEvidenceMismatch.Fail("physical erase receipt has another original machine UUID", "")
	}
	return *proof.Receipt, true, nil
}

func EraseCoverageBytes(target EraseTarget) int64 {
	switch target.Method {
	case EraseLogicalOverwrite:
		return target.SizeBytes
	case EraseMetadataClear:
		total := int64(0)
		for _, region := range installation.MetadataClearRegions(target.SizeBytes) {
			total += region.Length
		}
		return total
	}
	return 0
}

func declaredEraseTargets(machine api.Object) ([]EraseTarget, error) {
	return eraseTargetsOf(machine, nil)
}

func eraseTargetsOf(machine api.Object, installed *installation.Hardware) ([]EraseTarget, error) {
	values := substrate.EraseTargets(machine)
	if root := substrate.MachineRootDisk(machine); root.Has("discover") && substrate.Erases(root) {
		values = values[1:]
		if installed != nil {
			frozen := substrate.DiskTarget{DeviceName: installed.RootDevice, SerialNumber: installed.SerialNumber, SizeBytes: installed.SizeBytes, Method: substrate.RemovalAction(root)}
			if installed.RootDevice != "" {
				frozen.WWN = installed.WWN
			}
			values = append([]substrate.DiskTarget{frozen}, values...)
		}
	}
	var targets []EraseTarget
	seen := [3]map[string]bool{{}, {}, {}}
	for _, value := range values {
		target := EraseTarget{DeviceName: value.DeviceName, Method: value.Method, WWN: value.WWN, SerialNumber: value.SerialNumber, SizeBytes: value.SizeBytes}
		if !eraseMethod(target.Method) {
			return nil, refusal("api.value", "physical erase target method must be logicalOverwrite or metadataClear", eraseTargetsRemedy)
		}
		if (target.DeviceName == "") != (target.WWN == "") {
			return nil, refusal("api.value", "physical erase target names its disk by the path its wwn derives, or by serialNumber and sizeBytes alone", eraseTargetsRemedy)
		}
		bySerial := target.DeviceName == ""
		if !bySerial && !api.ValidLexical(api.LexicalDevicePath, target.DeviceName) || !diskselection.ValidSize(target.SizeBytes) {
			return nil, refusal("api.value", "physical erase target needs a whole device path and a 4096-byte aligned exact capacity up to 64 TiB", eraseTargetsRemedy)
		}
		if target.Method == EraseLogicalOverwrite && target.SizeBytes > machineref.MaxLogicalOverwriteBytes {
			return nil, refusal("api.value", "physical erase logicalOverwrite target "+eraseTargetName(target)+" is larger than 896 GiB, so its write and readback cannot fit the four-hour erase deadline", "set onRemoval to metadataClear for this disk, or declare a disk of at most 896 GiB")
		}
		for index, identity := range []string{target.DeviceName, target.WWN, target.SerialNumber} {
			if bySerial && index < 2 {
				continue
			}
			if identity == "" || len(identity) > 256 || strings.TrimSpace(identity) != identity || strings.ContainsAny(identity, "\r\n\x00") || seen[index][identity] {
				return nil, refusal("api.value", "physical erase target identities must be nonempty, bounded and unique", eraseTargetsRemedy)
			}
			if index == 2 && !diskselection.ValidSerial(identity) {
				return nil, refusal("api.value", "physical erase target serial numbers must be 1 to 256 ASCII letters, digits and ._:+/=- characters", eraseTargetsRemedy)
			}
			seen[index][identity] = true
		}
		targets = append(targets, target)
	}
	return targets, nil
}
