package installation

import (
	"bytes"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

var registrationPackages = []string{"subscription-manager"}

const (
	subscriptionField        = "spec.subscription"
	subscriptionReposField   = "spec.customizations.repositories.subscription"
	maxRegistrationValue     = 255
	maxSatelliteBundle       = 64 << 10
	maxSatelliteCertificates = 32
)

func subscriptionEntitlement(catalog api.Catalog, profile api.Object) (string, api.Object, bool) {
	reference := profile.Spec().Get("subscription", "entitlementRef").Text()
	if reference == "" {
		return "", api.Object{}, false
	}
	entitlement, found := catalog.Find(api.Entitlement, reference)
	return reference, entitlement, found
}

func externalRHSM(entitlement api.Object) bool {
	return entitlement.Spec().Get("rhsm", "management").Text() == "external"
}

func registrationFor(catalog api.Catalog, profile api.Object) (*Registration, error) {
	registration, err := declaredRegistration(catalog, profile)
	if err != nil || !subscriptionSourced(profile) {
		return registration, err
	}
	if registration == nil || registration.Satellite == nil || registration.Satellite.ContentView != "" {
		return nil, installUnsupported.Fail("a subscription package source installs from the Satellite a managed registration declares, in the content view its activation key selects, and "+profile.Identity()+" declares no such registration",
			"name a managed redhatRhel Entitlement that declares spec.rhsm.satellite without contentView in spec.subscription.entitlementRef on "+profile.Identity()+", or select another package source than "+subscriptionSourceField)
	}
	registration.InstallSource = true
	return registration, nil
}

func declaredRegistration(catalog api.Catalog, profile api.Object) (*Registration, error) {
	reference, entitlement, found := subscriptionEntitlement(catalog, profile)
	if reference == "" {
		return nil, nil
	}
	if !found {
		return nil, refusal("api.reference", "the install profile's subscription Entitlement is not in the selected graph",
			"declare Entitlement/"+reference+" or correct spec.subscription.entitlementRef on "+profile.Identity())
	}
	if externalRHSM(entitlement) {
		return nil, nil
	}
	rhsm := entitlement.Spec().Get("rhsm")
	registration := Registration{
		ActivationKeyRef: rhsm.Get("activationKeyRef").Text(),
		EntitlementRef:   reference,
		OrganizationRef:  rhsm.Get("organizationRef").Text(),
		Repositories:     subscriptionRepositories(profile),
	}
	if registration.OrganizationRef == "" || registration.ActivationKeyRef == "" {
		return nil, refusal("api.required", "managed RHSM requires organization and activation-key references",
			"set spec.rhsm.organizationRef and spec.rhsm.activationKeyRef on Entitlement/"+reference)
	}
	if satellite := rhsm.Get("satellite"); satellite.Present() {
		registration.Satellite = &Satellite{
			ContentBaseURL:       satellite.Get("contentBaseURL").Text(),
			ContentView:          satellite.Get("contentView").Text(),
			LifecycleEnvironment: satellite.Get("lifecycleEnvironment").Text(),
			Hostname:             satellite.Get("hostname").Text(),
			TrustBundleRef:       satellite.Get("trustBundleRef").Text(),
		}
		if registration.Satellite.Hostname == "" || registration.Satellite.ContentBaseURL == "" || registration.Satellite.TrustBundleRef == "" {
			return nil, refusal("api.required", "a registration with a Satellite requires its hostname, content root and CA bundle",
				"set spec.rhsm.satellite.hostname and spec.rhsm.satellite.trustBundleRef on Entitlement/"+reference)
		}
	}
	return &registration, nil
}

func satelliteRegistration(request Request) bool {
	return request.Registration != nil && request.Registration.Satellite != nil
}

func subscriptionRepositories(profile api.Object) SubscriptionRepositories {
	selected := profile.Spec().Get("customizations", "repositories", "subscription")
	listed := func(name string) []string {
		if values := SortedUnique(selected.Get(name).Strings()); values != nil {
			return values
		}
		return []string{}
	}
	return SubscriptionRepositories{Disable: listed("disable"), Enable: listed("enable")}
}

func refusedRegistration(catalog api.Catalog, machine, profile api.Object, derived substrate.Target, derivedOK bool) (reason, remediation string) {
	reference, entitlement, found := subscriptionEntitlement(catalog, profile)
	if reference == "" {
		return "", ""
	}
	withoutSubscription := "remove " + subscriptionField + " from " + profile.Identity()

	if !found {
		return "", ""
	}
	if externalRHSM(entitlement) {
		if !profile.Spec().Has("customizations", "repositories", "subscription") {
			return "", ""
		}
		return "subscription repositories are enabled on a registration this executable performs, and " + entitlement.Identity() + " sets spec.rhsm.management to external",
			"remove " + subscriptionReposField + " from " + profile.Identity() + ", or set spec.rhsm.management to managed on " + entitlement.Identity()
	}
	choice := effectiveProxy(machine, profile)
	if proxy, found := catalog.Find(api.Proxy, choice.Get("proxyRef").Text()); found && !choice.Has("direct") {
		return "this executable registers only over a direct route to the hosted subscription service or the declared Satellite, and " + machine.Identity() + " reaches the network through " + proxy.Identity(),
			"select direct: {} in spec.proxy of " + machine.Identity() + " or of " + profile.Identity() + ", or " + withoutSubscription
	}
	return refusedSubscriptionSource(catalog, profile)
}

func registrationMaterial(operation string, request Request) []lifecycle.MaterialFile {
	if operation != "apply" || request.Registration == nil {
		return nil
	}
	materials := []lifecycle.MaterialFile{
		{Name: "rhsm-organization", Part: secrets.ValuePart, Secret: request.Registration.OrganizationRef, Variable: "rhsmOrganization"},
		{Name: "rhsm-activation-key", Part: secrets.ValuePart, Secret: request.Registration.ActivationKeyRef, Variable: "rhsmActivationKey"},
	}
	if request.Registration.Satellite != nil {
		materials = append(materials, lifecycle.MaterialFile{Name: "rhsm-satellite-ca", Part: secrets.CertificatePart,
			Secret: request.Registration.Satellite.TrustBundleRef, Variable: "rhsmSatelliteCA"})
	}
	return materials
}

func satelliteBundleCarried(value []byte) bool {
	if len(value) > maxSatelliteBundle {
		return false
	}
	certificates, problem := secrets.CertificateBundle(value)
	return problem == "" && len(certificates) >= 1 && len(certificates) <= maxSatelliteCertificates
}

func satelliteBundle(execution lifecycle.Execution, request Request) error {
	satellite := request.Registration.Satellite
	entitlement := "Entitlement/" + request.Registration.EntitlementRef
	material, ok := execution.Material[satellite.TrustBundleRef]
	var value []byte
	if ok {
		value, ok = material.Part(secrets.CertificatePart)
	}
	if !ok {
		return refusal("secret.store", "the bound Satellite CA bundle of "+entitlement+" is not available to this attempt",
			lifecycle.ReopenBindings(execution.Context, execution.Continuation))
	}
	if !satelliteBundleCarried(value) {
		secret := "Secret/" + satellite.TrustBundleRef
		return refusal("api.value", secret+" holds a Satellite CA bundle for "+entitlement+
			" that is not 1 to 32 PEM CERTIFICATE blocks of X.509 certificates and nothing else within 64 KiB, so this attempt changed nothing",
			"replace "+secret+" with the PEM certificates of the CA that signs the certificate of "+satellite.Hostname+
				", such as the Satellite's katello-server-ca.crt, then run bootwright apply --context "+execution.Context+" again")
	}
	certificates, _ := secrets.CertificateBundle(value)
	for _, certificate := range certificates {
		if !certificate.IsCA {
			return refusal("api.value", "Satellite registration requires CA anchors; directly trusted server certificates are not supported by its native registration client",
				"set Secret/"+satellite.TrustBundleRef+" to the CA signing certificates of "+satellite.Hostname+" before repeating apply")
		}
	}

	return nil
}

func registrationCarried(value []byte) bool {
	value = bytes.TrimSuffix(value, []byte("\n"))
	if len(value) == 0 || len(value) > maxRegistrationValue {
		return false
	}
	for _, b := range value {
		if b < 0x21 || b > 0x7e {
			return false
		}
	}
	return true
}

func registrationValues(execution lifecycle.Execution, request Request) error {
	if request.Registration == nil {
		return nil
	}
	entitlement := "Entitlement/" + request.Registration.EntitlementRef
	for _, bound := range []struct{ reference, subject string }{
		{request.Registration.OrganizationRef, "organization"},
		{request.Registration.ActivationKeyRef, "activation key"},
	} {
		material, ok := execution.Material[bound.reference]
		var value []byte
		if ok {
			value, ok = material.Part(secrets.ValuePart)
		}
		if !ok {
			return refusal("secret.store", "the bound "+bound.subject+" of "+entitlement+" is not available to this attempt",
				lifecycle.ReopenBindings(execution.Context, execution.Continuation))
		}
		if !registrationCarried(value) {
			secret := "Secret/" + bound.reference
			return refusal("api.value", secret+" holds an "+bound.subject+" for "+entitlement+
				" that is not one line of 1 to 255 printable ASCII characters without whitespace, so this attempt changed nothing",
				"replace "+secret+" with one line of 1 to 255 printable ASCII characters without whitespace, then run bootwright apply --context "+execution.Context+" again")
		}
		if request.Registration.InstallSource && !installerCarried(value) {
			secret := "Secret/" + bound.reference
			return refusal("api.value", secret+" holds an "+bound.subject+" for "+entitlement+
				" with a quote, a backslash or '#', which the registration command of an installer that installs from its subscription cannot carry, so this attempt changed nothing",
				"replace "+secret+" with a value free of double quotes, single quotes, backslashes and '#', or select another package source than "+subscriptionSourceField+
					" on MachineInstallProfile/"+request.Identity.Profile+", then run bootwright apply --context "+execution.Context+" again")
		}
	}
	if request.Registration.Satellite != nil {
		return satelliteBundle(execution, request)
	}
	return nil
}

func registrationRefusals(contextName string, request Request) map[string]error {
	if request.Registration == nil {
		return nil
	}
	machine := "Machine/" + request.Identity.Object
	entitlement := "Entitlement/" + request.Registration.EntitlementRef
	profile := "MachineInstallProfile/" + request.Identity.Profile
	organization, key := "Secret/"+request.Registration.OrganizationRef, "Secret/"+request.Registration.ActivationKeyRef
	again := "then run bootwright apply --context " + contextName + " again"
	input := "the registration worker on " + machine + " refused the organization or activation key of " + entitlement + " as not one line of printable ASCII without whitespace"
	selection := request.Registration.Satellite != nil && request.Registration.Satellite.ContentView != ""
	inputRemedy := "replace " + organization + " or " + key + " with one line of 1 to 255 printable ASCII characters without whitespace, "
	if satellite := request.Registration.Satellite; satellite != nil {
		input += ", or the Satellite CA bundle or content root of " + entitlement
		inputRemedy += "or Secret/" + satellite.TrustBundleRef + " with the PEM certificates of the CA that signs the certificate of " + satellite.Hostname + ", "
	}
	if selection {
		input += ", or its content view or lifecycle environment labels"
		inputRemedy += "or set spec.rhsm.satellite.contentView and spec.rhsm.satellite.lifecycleEnvironment to valid Satellite labels, "
	}
	refusals := map[string]error{
		"registration-input": machineRefusal(request, installRegistrationRejected)(input, inputRemedy+again),
		"registration-foreign": machineRefusal(request, installForeignRecord)(machine+" is registered with a subscription consumer this installation cannot prove it created, and it was left registered",
			"unregister "+machine+" from its subscription service yourself, "+again+", or take this context back with bootwright destroy --context "+contextName+", which leaves it registered"),
		"registration-refused": machineRefusal(request, installRegistrationRejected)("the subscription service refused to register "+machine+" with the organization and activation key of "+entitlement,
			"check the values of "+organization+" and "+key+", which "+entitlement+" names, "+again),
		"registration-identity-collision": machineRefusal(request, installRegistrationRejected)("the subscription service reports another registered host with the hardware identity of "+machine,
			"remove the subscription service's stale consumer for "+machine+", left by an earlier installation that was not unregistered, "+again),
		"registration-unavailable": machineRefusal(request, installServiceUnavailable)("the subscription service, or the registration tooling on "+machine+", did not answer",
			"restore the route from "+machine+" to the subscription service, "+again),
		"registration-repositories": machineRefusal(request, installRegistrationRejected)("the subscription service did not accept "+subscriptionReposField+" of "+profile+" on "+machine,
			"correct the repository IDs in "+subscriptionReposField+" of "+profile+", then take this context back with bootwright destroy --context "+contextName+
				" and run bootwright apply --context "+contextName+"; a repository edit is another installation"),
	}
	if selection {
		refusals["registration-refused"] = machineRefusal(request, installRegistrationRejected)("the Satellite did not accept or prove the registration of "+machine+" with the organization, activation key and content selection of "+entitlement,
			"check the values of "+organization+" and "+key+", the published view and environment labels in spec.rhsm.satellite.contentView and spec.rhsm.satellite.lifecycleEnvironment of "+entitlement+
				", and that the Machine's RHSM registration service supports environment_names, "+again)
	}
	if satellite := request.Registration.Satellite; satellite != nil {
		bundle := "Secret/" + satellite.TrustBundleRef
		refusals["registration-trust"] = machineRefusal(request, installRegistrationRejected)("the Satellite "+satellite.Hostname+" presented a certificate that the CA bundle of "+bundle+" does not verify",
			"set "+bundle+" to the CA that signs the certificate of "+satellite.Hostname+", such as the Satellite's katello-server-ca.crt, "+again)
		refusals["registration-trust-path"] = lifecycle.DetailRefusal{Render: func(detail string) error {
			return machineRefusal(request, installRegistrationTrustPath)("the CA trust path of "+machine+" is not safe: "+managedos.TrustPathFinding(detail),
				managedos.TrustPathRemedy+", "+again)
		}}
	}
	return refusals
}

func machineRefusal(request Request, stop diagnostics.Stop) func(message, remediation string) error {
	return func(message, remediation string) error {
		return failOn(stop, diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: request.Identity.Object}, message, remediation)
	}
}

func MachineRefusal(request Request, stop diagnostics.Stop) func(message, remediation string) error {
	return machineRefusal(request, stop)
}

func unregistrationRefusals(contextName string, request Request) map[string]error {
	if request.Registration == nil {
		return nil
	}
	machine := "Machine/" + request.Identity.Object
	again := "then run bootwright destroy --context " + contextName + " again"
	return map[string]error{
		"registration-unreachable": machineRefusal(request, installServiceUnavailable)("the apply of "+machine+" proved its install marker before it registered, and "+machine+
			" did not answer through its identity channel or its pinned connection, so its subscription registration cannot be read and was not removed",
			"restore the installed guest's identity channel and pinned SSH access on "+machine+", "+again+
				"; if "+machine+" cannot answer again, remove its consumer with the subscription service's own tools, then run bootwright destroy --context "+
				contextName+" --unregistered "+request.Identity.Object),
		"registration-unavailable": machineRefusal(request, installServiceUnavailable)("the subscription service, or the registration tooling on "+machine+", did not complete the removal of the subscription consumer its installation created",
			"restore the route from "+machine+" to the subscription service, "+again),
	}
}
