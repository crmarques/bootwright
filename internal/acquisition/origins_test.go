package acquisition

import "testing"

func TestEveryListedOriginIsClassedByItsHost(t *testing.T) {
	for host, want := range map[string]Class{
		"registry.redhat.io": ClassVendor, "cp.icr.io": ClassVendor, "icr.io": ClassVendor, "MIRROR.OPENSHIFT.COM": ClassVendor,
		"public.dhe.ibm.com:443": ClassVendor, "quay.io": ClassPublic, "docker.io": ClassPublic, "github.com": ClassPublic,
		"get.helm.sh": ClassPublic, "api.openshift.com": ClassVendor, "cdn.redhat.com": ClassVendor, "subscription.rhsm.redhat.com": ClassVendor,
		"access.redhat.com": ClassVendor, "dd2.icr.io": ClassVendor, "cdn01.quay.io": ClassPublic, "registry-1.docker.io": ClassPublic,
		"auth.docker.io": ClassPublic, "production.cloudfront.docker.com": ClassPublic, "storage.googleapis.com": ClassPublic,
	} {
		if got, _ := Classify(host, Declared{}); got != want {
			t.Errorf("%s is classed %s, want %s", host, got, want)
		}
	}
}

func TestClassifyPrefersVendorThenPublicThenDeclared(t *testing.T) {
	declared := NewDeclared("registry.redhat.io", "registry.example.test:5000", "QUAY.IO.")
	for host, want := range map[string]Class{
		"registry.redhat.io": ClassVendor, "registry.example.test": ClassDeclared, "registry.example.test:443": ClassDeclared,
		"quay.io": ClassPublic, "us.icr.io": ClassPublic,
	} {
		if got, _ := Classify(host, declared); got != want {
			t.Errorf("%s is classed %s, want %s", host, got, want)
		}
	}
}

func TestClassifyClassesAnUnknownHostPublic(t *testing.T) {
	for _, host := range []string{"public.ecr.aws", "quay.io.example.test", "cdn.example.test", ""} {
		if got, named := Classify(host, NewDeclared("registry.example.test")); got != ClassPublic || named {
			t.Errorf("an unlisted, undeclared %q is classed %s (named %v), want public", host, got, named)
		}
	}
}

func TestClassifyKeepsADeclaredPublicHostPublicAndSaysSo(t *testing.T) {
	declared := NewDeclared("quay.io", "ghcr.io")
	for _, host := range []string{"quay.io", "ghcr.io:443"} {
		if got, named := Classify(host, declared); got != ClassPublic || !named {
			t.Errorf("a declared public host %s is classed %s (named %v), want public and named", host, got, named)
		}
	}
	if _, named := Classify("quay.io", Declared{}); named {
		t.Error("an undeclared public host is reported as named by the desired state")
	}
	if _, named := Classify("registry.redhat.io", NewDeclared("registry.redhat.io")); named {
		t.Error("a declared vendor host is reported as classed public")
	}
}

func TestALocationIsClassedByItsHost(t *testing.T) {
	for location, want := range map[string]Class{
		"https://get.helm.sh/helm.tar.gz": ClassPublic, "quay.io/openshift-release-dev/ocp-release": ClassPublic,
		"https://mirror.example.test/x": ClassDeclared, "mirror.example.test:5000/team/image": ClassDeclared,
	} {
		if got := ClassifyLocation(location, NewDeclared("mirror.example.test")); got != want {
			t.Errorf("%s is classed %s, want %s", location, got, want)
		}
	}
}
