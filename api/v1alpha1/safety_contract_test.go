package v1alpha1

import (
	"errors"
	"strings"
	"testing"
)

// Proves: CEPH-13, CEPH-14
func TestPrivateServiceOptions(t *testing.T) {
	for _, field := range []string{"initial_admin_password", "snmp_community", "snmp_v3_auth_password", "snmp_v3_priv_password", "unknown_vendor_option"} {
		_, err := decodeCephExample(t, func(doc string) string {
			if strings.HasPrefix(field, "snmp") {
				doc = strings.Replace(doc, "service_type: grafana", "service_type: snmp-gateway", 1)
				return strings.Replace(doc, "anonymous_access: false", "credentials:\n            "+field+": synthetic-marker", 1)
			}
			return strings.Replace(doc, "anonymous_access: false", field+": synthetic-marker", 1)
		})
		var issue *InputIssue
		if !errors.As(err, &issue) || issue.Code != "ceph.invalid" || strings.Contains(err.Error(), "synthetic-marker") {
			t.Errorf("%s: %v", field, err)
		}
	}
}

// Proves: ENGINE-23
func TestDelegatedScope(t *testing.T) {
	for _, k := range []ResourceKind{{"authorization.openshift.io", "Role"}, {"authorization.openshift.io", "RoleBinding"}, {"storage.k8s.io", "StorageClass"}, {"apiextensions.k8s.io", "CustomResourceDefinition"}, {"admissionregistration.k8s.io", "MutatingWebhookConfiguration"}, {"example.test", "Unknown"}, {"core", "Secret"}, {"core", "ServiceAccount"}, {"core", "ConfigMap"}, {"apps", "Deployment"}} {
		a := ProjectAccess{Namespaces: []string{"demo"}, Kinds: []ResourceKind{k}}
		if (a.validate() == nil) != (k.Kind == "Deployment" || k.Kind == "ConfigMap") {
			t.Errorf("unexpected scope for %v", k)
		}
	}
}

// Proves: TRUST-1, OS-38
func TestRepositorySources(t *testing.T) {
	const good = "https://repo.example.test/content"
	for _, url := range []string{"file:///tmp/packages", "http://repo.example.test", "https://user@repo.example.test", "https:///path", good} {
		for _, field := range []string{"baseURL", "gpgKeyURL"} {
			r := OSRepository{ID: "one", BaseURL: good, GPGKeyURL: good}
			if field == "baseURL" {
				r.BaseURL = url
			} else {
				r.GPGKeyURL = url
			}
			var s MachineInstallProfileSpec
			s.OS.Version = "9.5"
			s.Installer = new(OSInstaller)
			s.Customizations = &OSCustomizations{Repositories: &OSRepositories{Configure: []OSRepository{r}}}
			if err := s.validate(); (err == nil) != (url == good) || err != nil && !strings.Contains(err.Error(), "[0]."+field) {
				t.Errorf("%s: %v", field, err)
			}
		}
	}
}
