package machine

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	ProvidedUpdateFamily   = "os-provided-update"
	installUpdatesToLatest = "toLatest"
)

func ProvidedUpdateRelease(object api.Object) string {
	return object.Spec().Get("os", "provided", "updates", "release").Text()
}

func ProvidedUpdatePolicy(object api.Object) string {
	return object.Spec().Get("os", "provided", "updates", "policy").Text()
}

func ProvidedUpdatesToLatest(object api.Object) bool {
	return ProvidedUpdatePolicy(object) == installUpdatesToLatest
}

func ProvidedUpdateRepositories(object api.Object) []string {
	return object.Spec().Get("os", "provided", "updates", "repositories").Strings()
}

func ProvidedUpdateSubscriptionManagerPin(object api.Object) bool {
	return object.Spec().Has("os", "provided", "updates", "pin", "subscriptionManager")
}

// ProvidedUpdatePackageTree names the MachineInstallProfile whose hosted DVD
// pins the Machine's RHEL minor, or nothing.
func ProvidedUpdatePackageTree(object api.Object) string {
	return object.Spec().Get("os", "provided", "updates", "pin", "packageTree", "profileRef").Text()
}

func validateProvidedUpdate(object api.Object, catalog api.Catalog) []api.Issue {
	if ProvidedUpdateRelease(object) == "" {
		return nil
	}
	const field = "$.spec.os.provided.updates"
	issues := providedUpdatePairing(object)
	if issue, ok := packageTreePinIssue(object, catalog); ok {
		return append(issues, issue)
	}
	controller := ControllerName(catalog)
	if object.Name() == controller {
		return append(issues, invariant(field, "provided OS updates can reboot a remote Machine but cannot reboot the controller", "remove the Machine's update policy and maintain the controller separately"))
	}
	if _, err := PlacementFor(object, controller); err != nil {
		return append(issues, invariant(field, "provided OS updates require pinned lifecycle SSH access", "author spec.access.lifecycle or a pinned root login in spec.access.ssh"))
	}
	return issues
}

func providedUpdatePairing(object api.Object) []api.Issue {
	machine, release := object.Identity(), ProvidedUpdateRelease(object)
	major, _, minor := strings.Cut(release, ".")
	switch latest := ProvidedUpdatesToLatest(object); {
	case !minor && !latest:
		return []api.Issue{invariant("$.spec.os.provided.updates.release", machine+" declares spec.os.provided.updates.release "+release+" with no minor, which only spec.os.provided.updates.policy toLatest admits",
			"set spec.os.provided.updates.policy to toLatest on "+machine+", or set spec.os.provided.updates.release on "+machine+" to the exact <major>.<minor> release such as "+release+".8")}
	case minor && latest:
		return []api.Issue{invariant("$.spec.os.provided.updates.policy", machine+" updates to the newest release of its major but declares spec.os.provided.updates.release "+release+" with a minor, which toLatest leaves to its update sources",
			"set spec.os.provided.updates.release on "+machine+" to the major alone such as "+major+", or set spec.os.provided.updates.policy to toRelease on "+machine+" to update to exactly "+release)}
	}
	return nil
}

func packageTreePinIssue(object api.Object, catalog api.Catalog) (api.Issue, bool) {
	name := ProvidedUpdatePackageTree(object)
	if name == "" {
		return api.Issue{}, false
	}
	const field = "$.spec.os.provided.updates.pin.packageTree.profileRef"
	if ProvidedUpdatesToLatest(object) {
		return invariant(field, object.Identity()+" updates to the newest release of its major, which no hosted DVD pins because a DVD fixes one minor",
			"remove spec.os.provided.updates.pin.packageTree, or select spec.os.provided.updates.pin.subscriptionManager, which clears the release lock, or set spec.os.provided.updates.policy to toRelease with the DVD's exact release"), true
	}
	profile, found := catalog.Find(api.MachineInstallProfile, name)
	if !found {
		return api.Issue{}, false
	}
	if !profile.Spec().Has("installer", "anaconda", "packageSource", "hostedTree") || profile.Spec().Get("os", "family").Text() != "rhel" {
		return invariant(field, profile.Identity()+" declares no hosted RHEL DVD, so it cannot pin the RHEL minor",
			"select a profile whose spec.os.family is rhel and that declares spec.installer.anaconda.packageSource.hostedTree"), true
	}
	if profile.Spec().Get("updates", "policy").Text() == installUpdatesToLatest {
		return invariant(field, profile.Identity()+" declares spec.updates.policy toLatest and no minor, so its hosted DVD cannot pin RHEL "+ProvidedUpdateRelease(object),
			"select a hosted DVD profile that declares spec.os.version "+ProvidedUpdateRelease(object)+" under another spec.updates.policy"), true
	}
	if version, release := profile.Spec().Get("os", "version").Text(), ProvidedUpdateRelease(object); version != release {
		return invariant(field, profile.Identity()+" declares RHEL "+version+" and spec.os.provided.updates.release is "+release,
			"select the hosted DVD profile of RHEL "+release+", or set spec.os.provided.updates.release to "+version), true
	}
	return api.Issue{}, false
}
