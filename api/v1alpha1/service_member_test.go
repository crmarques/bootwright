package v1alpha1

import (
	"reflect"
	"testing"
)

// deployable reports whether a spec type carries a Machine deployment binding:
// a ManagedService reached through fields, or the artifact server's own fields.
func deployable(t reflect.Type, depth int) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || depth > 2 {
		return false
	}
	if t == reflect.TypeFor[ManagedService]() {
		return true
	}
	if _, ok := t.FieldByName("MachineRef"); ok {
		if e, ok := t.FieldByName("Endpoints"); ok && e.Type == reflect.TypeFor[[]ServiceEndpoint]() {
			return true
		}
	}
	for i := range t.NumField() {
		if deployable(t.Field(i).Type, depth+1) {
			return true
		}
	}
	return false
}

// A service kind that Bootwright deploys must implement ServiceMember and
// have a default port; any other kind must do neither.
func TestServiceMemberGuard(t *testing.T) {
	member := reflect.TypeFor[ServiceMember]()
	found := 0
	for kind, doc := range documents {
		want := deployable(doc.spec, 0)
		if want {
			found++
		}
		if got := reflect.PointerTo(doc.spec).Implements(member); got != want {
			t.Errorf("%s: deploys on a Machine %v, implements ServiceMember %v", kind, want, got)
		}
		if got := DefaultPort(kind) != 0; got != want {
			t.Errorf("%s: deploys on a Machine %v, has a default port %v", kind, want, got)
		}
	}
	if found != len(defaultPorts) {
		t.Errorf("guard found %d deployable kinds, want %d", found, len(defaultPorts))
	}
	for _, o := range []Object{
		{Kind: Proxy, Spec: &ProxySpec{External: &ExternalProxy{}}},
		{Kind: DNSServer, Spec: &DNSServerSpec{External: &ExternalServer{}}},
		{Kind: NTPServer, Spec: &NTPServerSpec{External: &ExternalServer{}}},
		{Kind: Registry, Spec: &RegistrySpec{External: &ExternalRegistry{}}},
	} {
		if serviceBinding(o) != nil {
			t.Errorf("%s: external declaration has a managed binding", o.Kind)
		}
	}
	managed := &RegistrySpec{Managed: &ManagedRegistry{}}
	managed.ManagedBinding().BindAddress = "192.0.2.1"
	if managed.Managed.BindAddress != "192.0.2.1" {
		t.Error("managed binding does not point into the spec")
	}
}

func TestServiceImageMaterialNeedsAnImage(t *testing.T) {
	// Proves: SERVICES-68
	base := ManagedService{MachineRef: "controller", BindAddress: "192.0.2.5"}
	for _, s := range []ManagedService{
		{MachineRef: base.MachineRef, BindAddress: base.BindAddress, ImageCredentialsRef: "login"},
		{MachineRef: base.MachineRef, BindAddress: base.BindAddress, ImageTrustBundleRef: "anchor"},
	} {
		if err := s.validateBinding(nil); err == nil {
			t.Errorf("accepted image material without an image: %+v", s)
		}
	}
	ok := base
	ok.Image, ok.ImageCredentialsRef, ok.ImageTrustBundleRef = "registry.example.test/squid:1", "login", "anchor"
	if err := ok.validateBinding(nil); err != nil {
		t.Error(err)
	}
}
