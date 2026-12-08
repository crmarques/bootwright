package installation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// refusedProfile says why a profile selects what this contract cannot
// install, or nothing when it can.
func refusedProfile(catalog api.Catalog, machine, profile api.Object) (reason, remediation string) {
	spec := profile.Spec()
	if !spec.Has("installer", "anaconda") && !clonePermitted(catalog, machine, profile) {
		return "the template clone installer requires a Machine profile with a source template on a substrate that supports cloning",
			"select spec.installer.anaconda on " + profile.Identity() + ", or select a machine profile with a source template"
	}
	return "", ""
}

func fipsEnabled(profile api.Object) bool {
	return profile.Spec().Get("customizations", "security", "fips", "enabled").Bool()
}

func diskEncryption(profile api.Object) api.Value {
	return profile.Spec().Get("customizations", "security", "diskEncryption")
}

func requestEncryption(profile api.Object) *DiskEncryption {
	if selected := diskEncryption(profile); selected.Present() {
		return &DiskEncryption{RecoveryPassphraseRef: selected.Get("recoveryPassphraseRef").Text()}
	}
	return nil
}

func privateInstallation(catalog api.Catalog, machine api.Object, channel string) bool {
	if channel == substrate.ChannelDeliveredKey {
		return true
	}
	profile, ok := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	return ok && (diskEncryption(profile).Present() || subscriptionSourced(profile))
}

// refusedFIPS refuses generated fleet or delivered host keys that the installed
// FIPS policy cannot use, before publishing an installer or booting a target.
func refusedFIPS(catalog api.Catalog, machine, profile api.Object, derived substrate.Target, derivedOK bool) (reason, remediation string) {
	if !fipsEnabled(profile) {
		return "", ""
	}
	if derivedOK && derived.Identity.Channel == substrate.ChannelDeliveredKey {
		host, found := catalog.Find(api.Secret, derived.Identity.HostKeyRef)
		if found && secrets.FIPSRefusesGenerated(host) {
			return "a FIPS-mode installation refuses Ed25519 keys, and the delivered host key " + host.Identity() + " generates one",
				"declare spec.source.generated.keyType as " + secrets.FIPSKeyTypes + " on " + host.Identity()
		}
	}
	fleet, found := catalog.Find(api.Secret, fleetKeyRef(catalog))
	if !found || !secrets.FIPSRefusesGenerated(fleet) {
		return "", ""
	}
	return "a FIPS-mode installation refuses Ed25519 keys, and the fleet key " + fleet.Identity() + " generates one",
		"declare spec.source.generated.keyType as " + secrets.FIPSKeyTypes + " on " + fleet.Identity()
}

// Refusals refuses every installation this contract cannot realize. A target,
// its network, a profile arm or the servers it publishes through are refused
// in that order, and only the first refusal a Machine meets is named, through
// that Machine, because that is the object an operator removes or changes; its
// remedy names the field to change.
func Refusals(catalog api.Catalog) []lifecycle.Refusal {
	// A graph naming no controller leaves a physical target underived, and the
	// request builder refuses it for that reason instead.
	controllerMachine, _ := lifecycle.ControllerMachine(catalog)
	var found []lifecycle.Refusal
	for _, machine := range InstalledMachines(catalog) {
		// Nothing a target is refused for depends on the context, so none is
		// named here.
		derived, err := substrate.TargetFor(catalog, machine, "", controllerMachine)
		derivedOK := err == nil
		if derivedOK {
			if reason, remediation := refusedTarget(catalog, machine, derived, privateInstallation(catalog, machine, derived.Identity.Channel)); reason != "" {
				found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
				continue
			}
		}
		profile, ok := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
		if !ok {
			continue
		}
		if profile.Spec().Has("installer", "anaconda") || clonePermitted(catalog, machine, profile) {
			if reason, remediation := refusedNetwork(catalog, machine, hostOfTarget(derived, derivedOK)); reason != "" {
				found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
				continue
			}
		}
		if reason, remediation := refusedProfile(catalog, machine, profile); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
			continue
		}
		if reason, remediation := refusedFIPS(catalog, machine, profile, derived, derivedOK); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
			continue
		}
		if reason, remediation := refusedEncryption(catalog, machine, profile, derived, derivedOK); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
			continue
		}
		if reason, remediation := refusedRegistration(catalog, machine, profile, derived, derivedOK); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
			continue
		}
		if reason, remediation := refusedProxy(catalog, machine, profile); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
			continue
		}
		if profile.Spec().Has("installer", "templateClone") {
			continue
		}
		if reason, remediation := refusedPublication(catalog, machine, profile, derived, derivedOK, controllerMachine); reason != "" {
			found = append(found, lifecycle.RefusalOf(machine, reason, remediation))
		}
	}
	return lifecycle.SortRefusals(found)
}

// InstalledMachines lists the Machines whose operating system Bootwright
// installs, in canonical name order.
func InstalledMachines(catalog api.Catalog) []api.Object {
	var found []api.Object
	for _, machine := range catalog.Machines() {
		if !machine.Installed() || machine.InstallProfileRef == "" {
			continue
		}
		found = append(found, machine.Object)
	}
	slices.SortFunc(found, func(x, y api.Object) int { return strings.Compare(x.Name(), y.Name()) })
	return found
}

// PinnedTreeProfiles lists the hosted-tree profiles that pin some provided
// Machine's RHEL minor, in canonical name order. Each is published like a
// profile an installation uses.
func PinnedTreeProfiles(catalog api.Catalog) []api.Object {
	var found []api.Object
	for _, machine := range catalog.OfKind(api.Machine) {
		name := machineref.ProvidedUpdatePackageTree(machine)
		profile, ok := catalog.Find(api.MachineInstallProfile, name)
		if name == "" || !ok || !profile.Spec().Has("installer", "anaconda", "packageSource", "hostedTree") ||
			slices.ContainsFunc(found, func(other api.Object) bool { return other.Name() == name }) {
			continue
		}
		found = append(found, profile)
	}
	slices.SortFunc(found, func(x, y api.Object) int { return strings.Compare(x.Name(), y.Name()) })
	return found
}

// Requirements are the API objects one installation waits for: the Machine's
// own realization, every artifact server it publishes through and every
// managed resolver and time source the guest uses while installing. An
// external one is used at its declared address and is waited for by nothing.
type Requirements struct {
	ArtifactServers []string
	DNSServers      []string
	Machine         string
	NTPServers      []string
}

// Requests derives one frozen request per Bootwright-installed Machine, in
// canonical object order. It reads no host, endpoint or Secret material.
func Requests(catalog api.Catalog, controllerMachine, contextName string) ([]Request, []Requirements, error) {
	return requestsFor(catalog, controllerMachine, lifecycle.ContextIdentity{Name: contextName}, nil, nil, true)
}

func IntentRequests(catalog api.Catalog, controllerMachine, contextName string) ([]Request, []Requirements, error) {
	return requestsFor(catalog, controllerMachine, lifecycle.ContextIdentity{Name: contextName}, nil, nil, false)
}

func requestsFor(catalog api.Catalog, controllerMachine string, context lifecycle.ContextIdentity, proofs map[string]diskselection.Proof, pending []string, complete bool) ([]Request, []Requirements, error) {
	if !api.ValidLexical(api.LexicalName, context.Name) {
		return nil, nil, installRequestInvalid.Fail("the lifecycle context identity is invalid", "")
	}
	var requests []Request
	var requirements []Requirements
	for _, machine := range InstalledMachines(catalog) {
		var proof *diskselection.Proof
		if found, ok := proofs[machine.Name()]; ok {
			proof = &found
		}
		waits := slices.Contains(pending, machine.Name())
		request, needs, err := DeriveRequestForContext(catalog, machine, controllerMachine, context, proof, complete && !waits)
		if err != nil {
			return nil, nil, err
		}
		if waits {
			needs = sortedNeeds(needs)
		}
		requests = append(requests, request)
		requirements = append(requirements, needs)
	}
	return requests, requirements, nil
}

func DeriveRequest(catalog api.Catalog, machine api.Object, controllerMachine, contextName string, proof *diskselection.Proof, complete bool) (Request, Requirements, error) {
	return DeriveRequestForContext(catalog, machine, controllerMachine, lifecycle.ContextIdentity{Name: contextName}, proof, complete)
}

func DeriveRequestForContext(catalog api.Catalog, machine api.Object, controllerMachine string, context lifecycle.ContextIdentity, proof *diskselection.Proof, complete bool) (Request, Requirements, error) {
	if !substrate.SafeSegment(machine.Name()) {
		return Request{}, Requirements{}, installInputInvalid.Fail("the Machine name is not a safe host identifier", "rename "+machine.Identity())
	}
	profile, ok := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	if !ok {
		return Request{}, Requirements{}, refusal("api.reference", "the Machine's install profile is not in the selected graph", "declare it or correct spec.os.install.profileRef on "+machine.Identity())
	}
	if !substrate.SafeSegment(profile.Name()) {
		return Request{}, Requirements{}, installInputInvalid.Fail("the install profile name is not a safe host identifier", "rename "+profile.Identity())
	}
	if profile.Spec().Has("installer", "templateClone") {
		return cloneRequest(catalog, machine, profile, controllerMachine, context)
	}
	return anacondaRequest(catalog, machine, profile, controllerMachine, context, proof, complete)
}

func anacondaRequest(catalog api.Catalog, machine, profile api.Object, controllerMachine string, context lifecycle.ContextIdentity, proof *diskselection.Proof, complete bool) (Request, Requirements, error) {
	name, contextName := machine.Name(), context.Name
	anaconda := profile.Spec().Get("installer", "anaconda")
	boot, err := mediaFor(catalog, anaconda.Get("imageRef").Text(), profile.Identity())
	if err != nil {
		return Request{}, Requirements{}, err
	}
	target, err := targetFor(catalog, machine, context, controllerMachine)
	if err != nil {
		return Request{}, Requirements{}, err
	}
	if complete {
		if err := freezeDiscoveredTarget(machine, contextName, proof, &target); err != nil {
			return Request{}, Requirements{}, err
		}
	}
	imageServer, image, private, certificate, err := installerPublication(catalog,
		anaconda.Get("redfishVirtualMedia", "artifactServerEndpoint"), privateInstallation(catalog, machine, target.Channel), contextName, context.OwnershipID, name, profile.Identity())
	if err != nil {
		return Request{}, Requirements{}, err
	}
	if substrate.DeliveryOf(target.Substrate) == substrate.DeliveryPush && imageServer.Spec().Get("machineRef").Text() != controllerMachine {
		return Request{}, Requirements{}, installUnsupported.Fail("pushed installer media must be built on the controller",
			"select an installer artifactServerEndpoint on the controller Machine")
	}
	placement, err := artifactserver.PlacementFor(catalog, imageServer, controllerMachine)
	if err != nil {
		return Request{}, Requirements{}, err
	}
	needs := Requirements{ArtifactServers: []string{imageServer.Name()}, Machine: name}
	request := Request{
		Address:           "",
		BootMedia:         boot,
		Budgets:           installationBudgets,
		DiskEncryption:    requestEncryption(profile),
		EraseOnRemoval:    len(substrate.EraseTargets(machine)) > 0,
		FleetKeyRef:       fleetKeyRef(catalog),
		HostKeyPath:       HostKeyPath,
		Identity:          Identity{Block: BlockID(name), Context: contextName, Object: name, OwnershipID: context.OwnershipID, Profile: profile.Name()},
		Image:             image,
		MarkerPath:        MarkerPath,
		Placement:         placement,
		Private:           private,
		ServedRoot:        artifactserver.ServedRoot(contextName, imageServer.Name()),
		Target:            target,
		TLSCertificateRef: certificate,
		User:              installUser,
		Version:           RequestVersion,
	}
	if request.FleetKeyRef == "" {
		return Request{}, Requirements{}, refusal("api.required", "the Environment declares no fleet access key", "set spec.remoteMachinesAccessKey.keyRef")
	}
	if request.Registration, err = registrationFor(catalog, profile); err != nil {
		return Request{}, Requirements{}, err
	}
	if request.ExpectedRelease, request.Update, err = releaseFor(profile); err != nil {
		return Request{}, Requirements{}, err
	}
	if request.Target.HostKeyType, err = installationHostKey(catalog, machine, profile, target); err != nil {
		return Request{}, Requirements{}, err
	}
	if err := mediaTrustRefusal(machine, request); err != nil {
		return Request{}, Requirements{}, err
	}
	source := anaconda.Get("packageSource")
	if source.Has("hostedTree") {
		tree, err := treeFor(catalog, source.Get("hostedTree"), contextName, context.OwnershipID, profile, &needs)
		if err != nil {
			return Request{}, Requirements{}, err
		}
		request.Tree, request.TreeMedia = tree.publication, tree.media
	}
	install, err := InstallationFor(catalog, machine, profile, request, &needs)
	if err != nil {
		return Request{}, Requirements{}, err
	}
	request.Address, request.Hostname = install.Address, install.Hostname
	if request.InstallerArguments, err = profileArguments(catalog, machine, profile, request); err != nil {
		return Request{}, Requirements{}, err
	}
	if request.Network, err = networkFor(catalog, machine, install); err != nil {
		return Request{}, Requirements{}, err
	}
	request.freezeDerived()
	if !complete {
		return request, needs, nil
	}
	if proof != nil {
		request.DiscoveryProof = proof
		install.InventoriedSerials = slices.Clone(proof.Inventoried)
		install.LinuxDiscoveredWWN = request.linuxDiscoveredWWN()
	}
	return finishInstallationRequest(request, needs, install)
}

func profileArguments(catalog api.Catalog, machine, profile api.Object, request Request) ([]string, error) {
	arguments, err := installerArguments(catalog, machine, request)
	if err != nil || !fipsEnabled(profile) {
		return arguments, err
	}
	return append(arguments, fipsArgument), nil
}

func installationHostKey(catalog api.Catalog, machine, profile api.Object, target Target) (string, error) {
	switch target.Channel {
	case substrate.ChannelGuestAgent:
		return guestHostKeyType(fipsEnabled(profile)), nil
	case substrate.ChannelDeliveredKey:
		return hostKeyType(catalog, machine, target.HostKeyRef)
	default:
		return target.HostKeyType, nil
	}
}

func freezeDiscoveredTarget(machine api.Object, contextName string, proof *diskselection.Proof, target *Target) error {
	if !substrate.MachineDiscoveryPolicy(machine).Present() {
		return nil
	}
	if proof == nil || proof.Validate() != nil || target.Hardware == nil {
		return installInputInvalid.Fail("Machine/"+machine.Name()+" has no completed disk-discovery proof for this policy", "run bootwright machine discover --context "+contextName+" --name "+machine.Name())
	}
	target.Hardware.RootDevice = substrate.WWNDevicePath(proof.Selected.WWN)
	target.Hardware.WWN, target.Hardware.SerialNumber, target.Hardware.SizeBytes = proof.Selected.WWN, proof.Selected.SerialNumber, proof.Selected.SizeBytes
	return nil
}

func finishInstallationRequest(request Request, needs Requirements, install Installation) (Request, Requirements, error) {
	kickstart, err := RenderKickstart(install)
	if err != nil {
		return Request{}, Requirements{}, err
	}
	request.Kickstart = kickstart
	return request, sortedNeeds(needs), nil
}

func sortedNeeds(needs Requirements) Requirements {
	needs.ArtifactServers = SortedUnique(needs.ArtifactServers)
	needs.DNSServers, needs.NTPServers = SortedUnique(needs.DNSServers), SortedUnique(needs.NTPServers)
	return needs
}

// installUser is the product-owned account every installed Machine carries.
const installUser = "bootwright"

func fleetKeyRef(catalog api.Catalog) string {
	environments := catalog.OfKind(api.Environment)
	if len(environments) != 1 {
		return ""
	}
	return environments[0].Spec().Get("remoteMachinesAccessKey", "keyRef").Text()
}

// mediaFor resolves one MachineImage to the store entry it names. Only store
// media is supported here, because a lifecycle installation serves exactly what
// the operator imported and proved.
func mediaFor(catalog api.Catalog, reference, identity string) (Media, error) {
	image, ok := catalog.Find(api.MachineImage, reference)
	if !ok {
		return Media{}, refusal("api.reference", "the profile's boot image is not in the selected graph", "declare "+reference+" or correct imageRef on "+identity)
	}
	return storeMedia(image.Spec().Get("bootMedia").Text(), image.Spec().Get("checksum").Text(), "spec.bootMedia", image.Identity())
}

// storeMedia reads one media store reference, and its remedy names the field
// that holds it on the object that declares it.
func storeMedia(reference, checksum, field, identity string) (Media, error) {
	name, local := strings.CutPrefix(reference, "local-media:")
	if !local || !managedos.ValidMediaName(name) {
		return Media{}, installMediaUnusable.Fail("this installation supports only media the host store holds",
			"import the image with bootwright catalog media add --name <filename.iso> and set "+field+" to local-media:<filename.iso> on "+identity)
	}
	media := Media{Name: name}
	if checksum != "" {
		digest, ok := managedos.NormalizeMediaDigest(checksum)
		if !ok {
			return Media{}, refusal("api.value", "the declared media checksum is not a SHA-256 digest", "correct the checksum on "+identity)
		}
		media.declared = digest
	}
	return media, nil
}

// PinMedia freezes the store record of every image a request names, refusing
// one the store does not hold, one whose bytes no longer have the recorded
// size and one whose record differs from the digest its MachineImage declares.
func PinMedia(catalog api.Catalog, request Request, records map[string]MediaRecord) (Request, error) {
	if request.CloudInit != nil {
		return request, nil
	}
	profile, _ := catalog.Find(api.MachineInstallProfile, request.Identity.Profile)
	boot, err := pinBootMedia(catalog, profile, request.BootMedia, records)
	if err != nil {
		return Request{}, err
	}
	request.BootMedia = boot
	if request.TreeMedia != nil {
		tree, err := pinned(*request.TreeMedia, records, profile.Identity(), "spec.installer.anaconda.packageSource.hostedTree.fromMedia", imageIdentity(catalog, profile))
		if err != nil {
			return Request{}, err
		}
		request.TreeMedia = &tree
	}
	return request, nil
}

// PinDiscoveryBootMedia qualifies only the image the inventory boot remasters.
// Its release must agree with the profile, but only package media needs a
// release family when the catalog has none.
func PinDiscoveryBootMedia(catalog api.Catalog, request Request, records map[string]MediaRecord) (Media, error) {
	profile, _ := catalog.Find(api.MachineInstallProfile, request.Identity.Profile)
	boot, err := pinBootMedia(catalog, profile, request.BootMedia, records)
	if err != nil {
		return Media{}, err
	}
	if err := refusedRelease(boot.Name, records, profile, false); err != nil {
		return Media{}, err
	}
	return boot, nil
}

// PinInventoryImage binds the x86_64 RHEL media used by the shared RAM
// inventory boot, independent of the operating system it precedes.
func PinInventoryImage(catalog api.Catalog, reference, owner string, records map[string]MediaRecord) (Media, error) {
	media, err := mediaFor(catalog, reference, owner)
	if err != nil {
		return Media{}, err
	}
	image, _ := catalog.Find(api.MachineImage, reference)
	release := records[media.Name].Release
	if media.declared == "" || !release.Present() || release.Arch != "x86_64" || (release.Family != "" && release.Family != "Red Hat Enterprise Linux") {
		return Media{}, installMediaUnusable.Fail("Linux preflight requires a checksum-pinned x86_64 RHEL inventory image",
			"import the qualified RHEL boot ISO and set spec.bootMedia and spec.checksum on "+image.Identity())
	}
	return pinned(media, records, image.Identity(), "spec.bootMedia", image.Identity())
}

// InventoryPublication resolves the private listener used by the RAM boot.
func InventoryPublication(catalog api.Catalog, selection api.Value, controller, contextName, ownershipID, machine, owner string) (Publication, machineref.Placement, string, error) {
	consumer, object, err := publicationSubtree(consumerPrefix+"/discovery", machine, ownershipID)
	if err != nil {
		return Publication{}, machineref.Placement{}, "", err
	}
	server, private, certificate, err := privatePublication(catalog, selection, contextName, consumer, object, owner)
	if err != nil {
		return Publication{}, machineref.Placement{}, "", err
	}
	placement, err := artifactserver.PlacementFor(catalog, server, controller)
	if err != nil {
		return Publication{}, machineref.Placement{}, "", err
	}
	private.CertificateRef = certificate
	return *private, placement, server.Name(), nil
}

func ErasePublication(catalog api.Catalog, machine api.Object, contextName, ownershipID string) (Publication, error) {
	profile, ok := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	if !ok {
		return Publication{}, installRequestInvalid.Fail(machine.Identity()+" names no install profile for its erase publication", "")
	}
	consumer, object, err := publicationSubtree(erasePublications, machine.Name(), ownershipID)
	if err != nil {
		return Publication{}, err
	}
	_, private, certificate, err := privatePublication(catalog, profile.Spec().Get("installer", "anaconda", "redfishVirtualMedia", "artifactServerEndpoint"), contextName, consumer, object, profile.Identity())
	if err != nil {
		return Publication{}, err
	}
	private.CertificateRef = certificate
	return *private, nil
}

func pinBootMedia(catalog api.Catalog, profile api.Object, media Media, records map[string]MediaRecord) (Media, error) {
	image := imageIdentity(catalog, profile)
	return pinned(media, records, image, "spec.bootMedia", image)
}

func imageIdentity(catalog api.Catalog, profile api.Object) string {
	image, _ := catalog.Find(api.MachineImage, profile.Spec().Get("installer", "anaconda", "imageRef").Text())
	return image.Identity()
}

// pinned is one image frozen at its store record. owner and field name where
// the image is declared, and image the MachineImage whose checksum a declared
// digest came from.
func pinned(media Media, records map[string]MediaRecord, owner, field, image string) (Media, error) {
	record, ok := records[media.Name]
	if !ok {
		return Media{}, installMediaUnusable.Fail("the host media store holds no image "+media.Name+", which "+owner+" names in "+field,
			"import it with "+mediaAdd(media.Name, "")+", then repeat the command")
	}
	if record.Failure != "" {
		return Media{}, installMediaUnusable.Fail("the host media store cannot read its image "+media.Name+", which "+owner+" names in "+field+": "+record.Failure,
			"inspect it with bootwright catalog media list, remove it with bootwright catalog media delete --name "+media.Name+
				", import it again with "+mediaAdd(media.Name, "")+", then repeat the command")
	}
	if digest, ok := managedos.NormalizeMediaDigest(record.SHA256); !ok || digest == "" || digest != record.SHA256 || record.Size <= 0 {
		return Media{}, installMediaUnusable.Fail("the host media store's record of "+media.Name+" names no SHA-256 and size a plan can freeze",
			"inspect it with bootwright catalog media list, remove it with bootwright catalog media delete --name "+media.Name+
				", import it again with "+mediaAdd(media.Name, "")+", then repeat the command")
	}
	if record.Observed != record.Size {
		return Media{}, installMediaUnusable.Fail("the host media store's image "+media.Name+" no longer has the size its record names",
			"compare it with bootwright catalog media list --checksums and import it again with "+mediaAdd(media.Name, ""))
	}
	if media.declared != "" && media.declared != record.SHA256 {
		return Media{}, installMediaUnusable.Fail("the host media store's image "+media.Name+" has SHA-256 "+record.SHA256+", not the "+
			media.declared+" spec.checksum declares on "+image,
			"import the declared image with "+mediaAdd(media.Name, media.declared)+", or correct spec.checksum on "+image)
	}
	media.SHA256, media.Size = record.SHA256, record.Size
	return media, nil
}

func RefusedReleases(catalog api.Catalog, request Request, records map[string]MediaRecord) error {
	if request.CloudInit != nil {
		return nil
	}
	profile, _ := catalog.Find(api.MachineInstallProfile, request.Identity.Profile)
	if request.TreeMedia == nil {
		return refusedRelease(request.BootMedia.Name, records, profile, !subscriptionSourced(profile))
	}
	if records[request.BootMedia.Name].Release.Present() {
		if err := refusedRelease(request.BootMedia.Name, records, profile, false); err != nil {
			return err
		}
	}
	return refusedRelease(request.TreeMedia.Name, records, profile, true)
}

func earlierMinor(found, declared string) bool {
	have, want := updateRelease.FindStringSubmatch(found), updateRelease.FindStringSubmatch(declared)
	if have == nil || want == nil || have[1] != want[1] {
		return false
	}
	haveMinor, _ := strconv.Atoi(have[2])
	wantMinor, _ := strconv.Atoi(want[2])
	return haveMinor < wantMinor
}

func ofMajor(found, major string) bool {
	have := updateRelease.FindStringSubmatch(found)
	return have != nil && have[1] == major
}

func refusedRelease(image string, records map[string]MediaRecord, profile api.Object, packages bool) error {
	return refusedReleaseOf(image, records, profile, packages, false)
}

func refusedReleaseOf(image string, records map[string]MediaRecord, profile api.Object, packages, pins bool) error {
	release, declared := records[image].Release, profile.Spec().Get("os", "version").Text()
	earlier := earlierMinor(release.Version, declared)
	toRelease := managedos.UpdatesToRelease(profile)
	toLatest := managedos.UpdatesToLatest(profile) && !pins
	admitted := toRelease && earlier && !pins || toLatest && ofMajor(release.Version, declared)
	var message, remediation string
	switch {
	case !release.Present():
		message = "the media store holds no release for " + image + ", which this build reads from the image's .treeinfo or .discinfo when it is added"
		remediation = "bootwright catalog media delete --name " + image + ", then bootwright catalog media add --name " + image + " with this build"
	case packages && release.Family == "":
		message = image + " names no release family, as a boot image's .discinfo does, and an installation installs packages only from an image whose .treeinfo names Red Hat Enterprise Linux"
		remediation = "import the Red Hat Enterprise Linux DVD with bootwright catalog media add and select it for " + profile.Identity() + ", or select a subscription package source there"
	case release.Family != "" && release.Family != "Red Hat Enterprise Linux" || release.Arch != "x86_64":
		message = image + " holds a " + strings.TrimSpace(release.Family+" "+release.Arch) + " release, and an installation installs only Red Hat Enterprise Linux on x86_64"
		remediation = "import a Red Hat Enterprise Linux x86_64 image with bootwright catalog media add and select it for " + profile.Identity()
	case release.Version != declared && pins && toRelease && earlier:
		message = image + " holds release " + release.Version + " and " + profile.Identity() + " declares spec.os.version " + declared +
			", and a hosted DVD that pins a provided Machine's RHEL minor holds exactly that release under any spec.updates.policy"
		remediation = "import the " + declared + " DVD with bootwright catalog media add and select it in spec.installer.anaconda.packageSource.hostedTree.fromMedia on " + profile.Identity()
	case toLatest && !admitted:
		message = image + " holds release " + release.Version + " and " + profile.Identity() + " declares spec.os.version " + declared + ", and spec.updates.policy toLatest admits only a release of that major"
		remediation = "set spec.os.version on " + profile.Identity() + " to the major of " + release.Version + ", or import a " + declared + " image"
	case release.Version != declared && !admitted:
		message = image + " holds release " + release.Version + " and " + profile.Identity() + " declares spec.os.version " + declared
		remediation = "set spec.os.version on " + profile.Identity() + " to " + release.Version + ", or import the " + declared + " image"
		if earlier && !pins {
			remediation += ", or, with an update source serving " + declared + ", set spec.updates.policy to toRelease on " + profile.Identity() +
				" to update from " + release.Version + " to " + declared + " during installation"
		}
	default:
		return nil
	}
	object := diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.MachineInstallProfile), Name: profile.Name()}
	return failOn(installMediaUnusable, object, message, remediation)
}

// mediaAdd is the import command a remedy names: media add always takes one
// source, and a digest the remedy knows verifies either.
func mediaAdd(name, digest string) string {
	if digest == "" {
		return "bootwright catalog media add --name " + name + " --from-file <path>, or --from-url <url> --sha256 <digest>"
	}
	return "bootwright catalog media add --name " + name + " --from-file <path> --sha256 " + digest + ", or --from-url <url> --sha256 " + digest
}

// mediaRefusals are the diagnostics an apply names for its boot image when it
// no longer has the size and SHA-256 its operation froze, which the attempt
// proves before the image's first use. The tree image is the shared
// package-tree publication's to prove.
func mediaRefusals(contextName string, request Request) map[string]error {
	machine := diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: request.Identity.Object}
	return map[string]error{"media-changed-boot": changedMedia(contextName, request.BootMedia.Name, machine)}
}

// changedMedia is the diagnostic for a store entry that no longer has the size
// and SHA-256 its operation froze, refused for the object whose block read it.
func changedMedia(contextName, name string, object diagnostics.ObjectIdentity) error {
	return failOn(installSourceChanged, object,
		"the media store's image "+name+" no longer has the size and SHA-256 this operation froze, so nothing was published or booted",
		"take this context back with bootwright destroy --context "+contextName+", import the image again with "+
			mediaAdd(name, "")+", then run bootwright apply --context "+contextName)
}

type hostedTree struct {
	media       *Media
	publication *Publication
}

func treeFor(catalog api.Catalog, source api.Value, contextName, ownershipID string, profile api.Object, needs *Requirements) (hostedTree, error) {
	media, err := storeMedia(source.Get("fromMedia").Text(), "", "spec.installer.anaconda.packageSource.hostedTree.fromMedia", profile.Identity())
	if err != nil {
		return hostedTree{}, err
	}
	consumer, object, err := artifactserver.TreePublication(profile.Name(), ownershipID)
	if err != nil {
		return hostedTree{}, err
	}
	server, publication, err := publicationFor(catalog, source.Get("artifactServerEndpoint"), contextName, consumer, object, "tree", profile.Identity())
	if err != nil {
		return hostedTree{}, err
	}
	needs.ArtifactServers = append(needs.ArtifactServers, server.Name())
	return hostedTree{media: &media, publication: &publication}, nil
}

// publicationFor is this block's own subtree beneath the selected server's
// served root, in the shape that server's publication contract fixes.
// installerPublication is where one Machine's installer image is published:
// the server it is published through, and either the public image or the
// private subtree with the certificate its fetch verifies. A private
// installation boots an image whose Kickstart names the private URL of its
// material, so the image itself is published only beneath the private subtree
// and never publicly.
func installerPublication(catalog api.Catalog, selection api.Value, private bool, contextName, ownershipID, name, identity string) (api.Object, *Publication, *Publication, string, error) {
	consumer, object, err := publicationSubtree(machinePublications, name, ownershipID)
	if err != nil {
		return api.Object{}, nil, nil, "", err
	}
	if !private {
		server, public, err := publicationFor(catalog, selection, contextName, consumer, object, "install.iso", identity)
		if err != nil {
			return api.Object{}, nil, nil, "", err
		}
		return server, &public, nil, public.CertificateRef, nil
	}
	server, publication, certificate, err := privatePublication(catalog, selection, contextName, consumer, object, identity)
	return server, nil, publication, certificate, err
}

func privatePublication(catalog api.Catalog, selection api.Value, contextName, consumer, object, identity string) (api.Object, *Publication, string, error) {
	server, err := artifactserver.Selected(catalog, selection, identity)
	if err != nil {
		return api.Object{}, nil, "", err
	}
	published, certificate, err := artifactserver.PrivatePath(catalog, server, selection, contextName, consumer, object, identity)
	if err != nil {
		return api.Object{}, nil, "", err
	}
	return server, &Publication{Path: published.Path, URL: published.URL}, certificate, nil
}

const (
	machinePublications = consumerPrefix + "/machines"
	erasePublications   = consumerPrefix + "-erase/machines"
)

func publicationSubtree(consumer, name, ownershipID string) (string, string, error) {
	if !substrate.SafeSegment(name) || ownershipID != "" && !reconciliation.ValidContextOwnershipID(ownershipID) {
		return "", "", installRequestInvalid.Fail("the publication has no safe object or context incarnation", "")
	}
	if ownershipID == "" {
		return consumer, name, nil
	}
	return consumer + "/" + name, ownershipID, nil
}

func publicationFor(catalog api.Catalog, selection api.Value, contextName, consumer, object, leaf, identity string) (api.Object, Publication, error) {
	server, err := artifactserver.Selected(catalog, selection, identity)
	if err != nil {
		return api.Object{}, Publication{}, err
	}
	published, err := artifactserver.PublicPath(catalog, server, selection, contextName, consumer, object, leaf, identity)
	if err != nil {
		return api.Object{}, Publication{}, err
	}
	publication := Publication{Path: published.Path, URL: published.URL}
	// An https publication is fetched through its listener before any machine
	// is given it, verified against the certificate its server presents.
	if strings.HasPrefix(published.URL, "https://") {
		publication.CertificateRef = server.Spec().Get("tls", "secretRef").Text()
		if publication.CertificateRef == "" {
			return api.Object{}, Publication{}, refusal("api.required", "the selected artifact server declares no serving certificate to verify",
				"set spec.tls.secretRef on "+server.Identity())
		}
	}
	return server, publication, nil
}

// targetFor reads the realized machine this installation acts on. Everything
// substrate-specific about the installation follows from the answer, so this
// is the one place the installation asks and it never asks which substrate.
func targetFor(catalog api.Catalog, machine api.Object, context lifecycle.ContextIdentity, controllerMachine string) (Target, error) {
	derived, err := substrate.TargetForContext(catalog, machine, substrate.LibvirtIdentity{Context: context.Name, OwnershipID: context.OwnershipID}, controllerMachine)
	if err != nil {
		return Target{}, err
	}
	if reason, remediation := refusedTarget(catalog, machine, derived, privateInstallation(catalog, machine, derived.Identity.Channel)); reason != "" {
		return Target{}, installUnsupported.Fail(reason, remediation)
	}
	target := Target{
		Channel: derived.Identity.Channel,
		Controller: Controller{
			CredentialsRef:  derived.Controller.CredentialsRef,
			Endpoint:        derived.Controller.Endpoint,
			TLSVerify:       derived.Controller.TLSVerify,
			TrustBundleRef:  derived.Controller.TrustBundleRef,
			TLSVerification: derived.Controller.TLSVerification,
			VirtualMedia: VirtualMedia{
				EnableVerification:  derived.Controller.VirtualMedia.EnableVerification,
				RemoveCertificate:   derived.Controller.VirtualMedia.RemoveCertificate,
				RestoreVerification: derived.Controller.VirtualMedia.RestoreVerification,
				Trust:               derived.Controller.VirtualMedia.Trust,
			},
		},
		Domain:      derived.Identity.Domain,
		Firmware:    requestFirmware(derived.Firmware),
		HostKeyRef:  derived.Identity.HostKeyRef,
		MachinePort: derived.MachinePort(""),
		Physical:    derived.Physical,
		TPM2:        derived.TPM2,
		Substrate:   derived.Substrate,
		URI:         derived.Identity.URI,
	}
	if substrate.DeliveryOf(derived.Substrate) == substrate.DeliveryPush {
		for _, declared := range derived.Interfaces {
			target.PortMACs = append(target.PortMACs, declared.MACAddress)
		}
	}
	if derived.Physical {
		hints := rootHints(derived)
		hardware := Hardware{RootVolumeRef: hints.VolumeRef, ClearOnInstall: clearTargetsFor(machine), RootDevice: hints.DeviceName, SerialNumber: hints.SerialNumber}
		if size := hints.SizeBytes; size != "" {
			parsed, err := strconv.ParseInt(size, 10, 64)
			if err != nil {
				parsed = -1
			}
			hardware.SizeBytes = parsed
		}
		hardware.WWN = hints.WWN
		for _, declared := range derived.Interfaces {
			hardware.Interfaces = append(hardware.Interfaces, Interface{MACAddress: declared.MACAddress, Name: declared.Name})
		}
		target.Hardware = &hardware
	}
	return target, nil
}

func requestFirmware(declared *substrate.Firmware) *Firmware {
	if declared == nil {
		return nil
	}
	firmware := &Firmware{BootMode: declared.BootMode, Mode: declared.Mode, SecureBoot: declared.SecureBoot}
	for _, attribute := range declared.BIOSAttributes {
		firmware.BIOSAttributes = append(firmware.BIOSAttributes, BIOSAttribute(attribute))
	}
	return firmware
}

var durableRootPath = regexp.MustCompile(`^/dev/disk/by-id/wwn-0x[0-9a-f]{16}(?:[0-9a-f]{16})?$`)

func durableRootDevice(path string) bool { return durableRootPath.MatchString(path) }

func canonicalWWN(declared string) string {
	return strings.TrimPrefix(strings.ToLower(declared), "0x")
}

var physicalRootIdentity = []string{"serialNumber", "sizeBytes", "wwn", "volumeRef", "bootVolume", "discover"}

func rootSelectorRemedy(on string) string {
	return machineref.RootFormsRemedy(on) + "; a device path such as /dev/sda is refused"
}

// rootHints are the root-device hints an installation writes through: a
// physical root's wwn names the /dev/disk/by-id path the installer selects.
func rootHints(target substrate.Target) substrate.RootDeviceHints {
	hints := target.RootDeviceHints
	if target.Physical && hints.DeviceName == "" {
		hints.DeviceName = substrate.WWNDevicePath(hints.WWN)
	}
	return hints
}

func serialRoot(hints substrate.RootDeviceHints) bool {
	return hints.DeviceName == "" && hints.SerialNumber != "" && hints.SizeBytes != ""
}

// refusedTarget says why this contract cannot install onto a Machine's
// realized target, or nothing when it can. It is the one statement of that
// refusal, so Unsupported and the request builder never disagree about it.
func refusedTarget(catalog api.Catalog, machine api.Object, target substrate.Target, private bool) (reason, remediation string) {
	hints := rootHints(target)
	if target.Physical {
		if reason, remediation := machineref.PhysicalRootDeviceNameRefusal(catalog, machine); reason != "" {
			return reason, remediation
		}
		if hints.WWN != "" && !substrate.ValidRootWWN(hints.WWN) {
			return "a physical installation names its root disk by a wwn of 0x followed by 16 or 32 lowercase hexadecimal digits, and the wwn the Machine declares is not one",
				"set spec.hardware.rootDisk.wwn on " + machine.Identity() + " to the disk's WWN in that form"
		}
	}
	if target.Physical && !durableRootDevice(hints.DeviceName) && !serialRoot(hints) && hints.VolumeRef == nil && !hints.Discovery {
		return "a physical installation erases only a root disk named by its wwn, by its serial number and exact size, or by a volumeRef or bootVolume logical volume, and the Machine names none of them",
			rootSelectorRemedy(" on " + machine.Identity())
	}
	// The Kickstart selects its disk by name alone, so any other hint would be
	// ignored, but a physical %pre compares the wwn, serialNumber and sizeBytes it carries.
	var carried []string
	if target.Physical {
		carried = physicalRootIdentity
	}
	var uncarried []string
	for _, name := range target.RootDeviceHints.Names() {
		if !slices.Contains(carried, name) {
			uncarried = append(uncarried, substrate.RootDeviceHintPath(name))
		}
	}
	if len(uncarried) != 0 {
		return "a managed-OS installation selects its root disk by wwn, serialNumber and sizeBytes or a volumeRef or bootVolume logical volume, and cannot carry the root-disk hints the Machine declares",
			"remove " + strings.Join(uncarried, ", ") + " from " + machine.Identity()
	}
	if serial := hints.SerialNumber; serial != "" && !diskselection.ValidSerial(serial) {
		return "a physical installation compares its root disk's serial number inside the installer, and the serialNumber the Machine declares is not one it can compare",
			"set spec.hardware.rootDisk.serialNumber on " + machine.Identity() +
				" to the disk's serial number, at most 256 ASCII letters, digits and ._:+/=- characters, or remove it"
	}
	// The controller is handed the tokenized URL of the private installer
	// image, so whoever answers or reads the controller leg holds the token.
	// A trust bundle implies verification, so https with verification is the
	// whole test.
	if private &&
		(!strings.HasPrefix(target.Controller.Endpoint, "https://") || !target.Controller.TLSVerify) {
		return "a Machine whose installation delivers private material hands its BMC the private installer image URL, so the BMC must be reached over https with its certificate verified",
			"address the BMC of " + machine.Identity() + " with an https:// spec.hardware.bmc.address and remove the tls.verification: none opt-out on " +
				machine.Identity() + "; name the authority that issued its certificate in tls.trustBundleRef when the system trust store does not hold it"
	}
	return "", ""
}

// hostKeyType is the type of the key pair a delivered-key installation
// installs, which decides the path the Kickstart installs it at and the
// algorithm every connection pins. Only a generated declaration names its type
// before the material exists, so a key of any other source refuses here,
// before registration, rather than at the installer.
func hostKeyType(catalog api.Catalog, machine api.Object, reference string) (string, error) {
	if reference == "" {
		return "", refusal("api.required", "the Machine declares no SSH host key for its installation to deliver",
			"set spec.os.install.hostKeyRef on "+machine.Identity())
	}
	secret, ok := catalog.Find(api.Secret, reference)
	if !ok {
		return "", refusal("api.reference", "the Machine's SSH host key Secret is not in the selected graph",
			"declare Secret/"+reference+" or correct spec.os.install.hostKeyRef on "+machine.Identity())
	}
	generated := secret.Spec().Get("source", "generated")
	if !generated.Present() {
		return "", installUnsupported.Fail(
			"a physical installation installs its delivered SSH host key at the path of the type its generated declaration names, and Secret/"+reference+" declares no generated source",
			"declare spec.source.generated.keyType on Secret/"+reference+", or name a generated sshKeyPair Secret in spec.os.install.hostKeyRef on "+machine.Identity())
	}
	keyType := generated.Get("keyType").Text()
	if _, known := deliveredHostKeys[keyType]; !known {
		return "", refusal("api.value", "Secret/"+reference+" generates no SSH host key type an installation can deliver",
			"declare spec.source.generated.keyType as ed25519, rsa, ecdsaP256, ecdsaP384 or ecdsaP521 on Secret/"+reference)
	}
	return keyType, nil
}

// mediaTrustRefusal says why the controller cannot be made to trust the server
// it fetches the installer image from. Importing a certificate needs the image
// served over https and the certificate that server presents; there is no
// other trust to fall back to.
func mediaTrustRefusal(machine api.Object, request Request) error {
	if request.Target.Controller.VirtualMedia.Trust != substrate.TrustImportCertificate {
		return nil
	}
	if strings.HasPrefix(request.installerImage().URL, "https://") && request.TLSCertificateRef != "" {
		return nil
	}
	return installInputInvalid.Fail("importing the artifact server's certificate into the BMC of "+machine.Identity()+" needs an https installer image and the certificate its server presents",
		"select an https artifactServerEndpoint on a server declaring spec.tls.secretRef")
}

func refusal(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
