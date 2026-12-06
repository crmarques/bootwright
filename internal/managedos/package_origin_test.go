package managedos

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestPackageOriginOfEveryUpdateShape(t *testing.T) {
	catalog := api.NewCatalog([]api.Object{
		api.NewObject(api.Entitlement, "satellite", api.Value{}, m("type", "redhatRhel", "rhsm", m("management", "managed", "satellite", m("hostname", "satellite.example.test")))),
		api.NewObject(api.Entitlement, "cdn", api.Value{}, m("type", "redhatRhel", "rhsm", m("management", "managed"))),
		api.NewObject(api.Entitlement, "external", api.Value{}, m("type", "redhatRhel", "rhsm", m("management", "external"))),
	})
	os := m("family", "rhel", "version", "9.8", "architecture", "x86_64")
	tree := m("os", os, "installer", m("anaconda", m("packageSource", m("hostedTree", m("fromMedia", "local-media:synthetic.iso")))))
	subscribed := tree.WithPath(m("subscription", m()), "installer", "anaconda", "packageSource")
	installed := api.NewObject(api.Machine, "installed", api.Value{}, m("os", m("install", m("profileRef", "rhel"))))
	profile := func(spec api.Value) api.Object {
		return api.NewObject(api.MachineInstallProfile, "rhel", api.Value{}, spec)
	}

	for _, test := range []struct {
		name, entitlement string
		repository        api.Value
		within, shifted   Origin
	}{
		{name: "DVD only", within: OriginDVD, shifted: OriginNone},
		{name: "Ceph repository only", repository: m("id", "ceph-app"), within: OriginDVD, shifted: OriginNone},
		{name: "disabled OS repository", repository: m("id", "os", "enabled", false), within: OriginDVD, shifted: OriginNone},
		{name: "managed Satellite", entitlement: "satellite", within: OriginSatellite, shifted: OriginSatellite},
		{name: "Satellite with Ceph repository", entitlement: "satellite", repository: m("id", "ceph-app"), within: OriginSatellite, shifted: OriginSatellite},
		{name: "managed CDN", entitlement: "cdn", within: OriginCDN, shifted: OriginCDN},
		{name: "external registration", entitlement: "external", within: OriginExternalRegistration, shifted: OriginExternalRegistration},
		{name: "configured OS repository", repository: m("id", "os"), within: OriginConfiguredRepository, shifted: OriginConfiguredRepository},
		{name: "Satellite with OS repository", entitlement: "satellite", repository: m("id", "os"), within: OriginMixed, shifted: OriginMixed},
	} {
		for _, policy := range []struct {
			name string
			want Origin
		}{
			{UpdateNone, OriginDVD}, {UpdateWithinRelease, test.within}, {UpdateToRelease, test.shifted}, {UpdateToLatest, test.shifted},
		} {
			t.Run(test.name+"/"+policy.name, func(t *testing.T) {
				spec := tree.WithPath(api.StringValue(policy.name), "updates", "policy")
				if test.entitlement != "" {
					spec = spec.WithPath(api.StringValue(test.entitlement), "subscription", "entitlementRef")
				}
				if test.repository.Present() {
					spec = spec.WithPath(api.ListValue(test.repository), "customizations", "repositories", "configure")
				}
				if got := PackageOrigin(installed, profile(spec), catalog, []string{"ceph-app"}); got != policy.want {
					t.Fatalf("origin = %q, want %q", got, policy.want)
				}
			})
		}
	}

	for _, test := range []struct {
		entitlement string
		want        Origin
	}{
		{"satellite", OriginSatellite}, {"cdn", OriginCDN}, {"external", OriginExternalRegistration}, {"absent", OriginNone},
	} {
		spec := subscribed.WithPath(api.StringValue(test.entitlement), "subscription", "entitlementRef")
		if got := PackageOrigin(installed, profile(spec), catalog, nil); got != test.want {
			t.Fatalf("subscription %s has origin %q, want %q", test.entitlement, got, test.want)
		}
	}

	satelliteTree := tree.WithPath(api.StringValue("satellite"), "subscription", "entitlementRef")
	satelliteSubscription := subscribed.WithPath(api.StringValue("satellite"), "subscription", "entitlementRef")
	subscriptionWithMirror := subscribed.WithPath(api.StringValue("satellite"), "subscription", "entitlementRef").
		WithPath(api.ListValue(m("id", "os-mirror")), "customizations", "repositories", "configure")
	for _, test := range []struct {
		policy string
		want   Origin
	}{
		{UpdateNone, OriginSatellite}, {UpdateWithinRelease, OriginMixed}, {UpdateToRelease, OriginMixed}, {UpdateToLatest, OriginMixed},
	} {
		spec := subscriptionWithMirror.WithPath(api.StringValue(test.policy), "updates", "policy")
		if got := PackageOrigin(installed, profile(spec), catalog, nil); got != test.want {
			t.Fatalf("subscription with mirror and policy %s has origin %q, want %q", test.policy, got, test.want)
		}
	}

	for _, test := range []struct {
		name        string
		host        api.Value
		profileSpec api.Value
		want        Origin
	}{
		{"owned registration", m("subscription", m("entitlementRef", "satellite")), tree, OriginSatellite},
		{"bootstrap subscription", m(), satelliteSubscription, OriginSatellite},
		{"bootstrap DVD updated within release", m(), satelliteTree, OriginDVD},
		{"bootstrap DVD updated to a release", m(), satelliteTree.WithPath(api.StringValue(UpdateToRelease), "updates", "policy"), OriginNone},
		{"own explicit repository", m("updates", m("repositories", api.ListValue(api.StringValue("ceph-app")))), tree, OriginConfiguredRepository},
		{"own Satellite and explicit repository", m("subscription", m("entitlementRef", "satellite"),
			"updates", m("repositories", api.ListValue(api.StringValue("ceph-app")))), tree, OriginMixed},
		{"own toLatest without a source", m("updates", m("policy", UpdateToLatest, "release", "9")), tree, OriginNone},
		{"own exact release without an origin pin", m("updates", m("policy", UpdateToRelease, "release", "9.8")), tree, OriginNone},
		{"own exact release with subscription-manager pin", m("updates", m("policy", UpdateToRelease, "release", "9.8",
			"pin", m("subscriptionManager", m()))), tree, OriginNone},
		{"own exact release with the bootstrap DVD pin", m("updates", m("policy", UpdateToRelease, "release", "9.8",
			"pin", m("packageTree", m("profileRef", "rhel")))), tree, OriginDVD},
		{"explicit DVD pin and owned Satellite", m("subscription", m("entitlementRef", "satellite"),
			"updates", m("policy", UpdateToRelease, "release", "9.8", "pin", m("packageTree", m("profileRef", "rhel")))), tree, OriginMixed},
		{"explicit DVD pin and bootstrap Satellite", m("updates", m("policy", UpdateToRelease, "release", "9.8",
			"pin", m("packageTree", m("profileRef", "other")))), satelliteSubscription, OriginNone},
		{"own different release", m("updates", m("policy", UpdateToRelease, "release", "9.9")), tree, OriginNone},
		{"own differently pinned DVD", m("updates", m("policy", UpdateToRelease, "release", "9.8", "pin", m("packageTree", m("profileRef", "other")))), tree, OriginNone},
	} {
		t.Run("provided/"+test.name, func(t *testing.T) {
			host := api.NewObject(api.Machine, "provided", api.Value{}, m("os", m("provided", test.host)))
			if got := PackageOrigin(host, profile(test.profileSpec), catalog, []string{"ceph-app"}); got != test.want {
				t.Fatalf("origin = %q, want %q", got, test.want)
			}
		})
	}
}
