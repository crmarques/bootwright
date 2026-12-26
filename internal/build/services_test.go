package build

import (
	"encoding/pem"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// server answers over TLS. The test gets its address and its certificate as PEM.
func server(t *testing.T, handler http.HandlerFunc) (url string, trust []byte) {
	s := httptest.NewUnstartedServer(handler)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s.URL, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
}

// A storage cluster takes its images from a registry of others.
//
// Proves: SERVICES-2, SERVICES-76, SERVICES-77, TRUST-58, NETWORKS-42, NETWORKS-44
func TestTheServicesOfAPlatform(t *testing.T) {
	t.Parallel()
	status := http.StatusOK
	address, trust := server(t, func(answer http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s can change a service of others", r.Method)
		}
		answer.WriteHeader(status)
	})
	w := newWorld(t)
	for file, text := range map[string]string{
		"mirror":       "kind: Registry\nmetadata:\n  name: mirror\nspec:\n  url: " + address + "\n  trustBundleRef: mirror-trust\n",
		"mirror-trust": "kind: Secret\nmetadata:\n  name: mirror-trust\nspec:\n  type: caBundle\n",
	} {
		w.must(os.WriteFile(w.path("input/input-files/services", file+".yaml"), []byte("apiVersion: bootwright.io/v1alpha1\n"+text), 0o600))
	}
	uses := edit{"input-files/storage/store.yaml", "  config:\n", "  registry:\n    registryRef: mirror\n\n  config:\n"}
	w.input(uses)
	set := func(authority []byte) {
		w.Ring(func(ring keyring.Ring) error {
			return ring.Set("Secret/mirror-trust", keyring.Spec{Type: "caBundle"}, map[string][]byte{"ca.crt": authority})
		})
	}
	set(trust)
	of := func(r report) string {
		for _, n := range r.Notes {
			if n.Object == "Registry/mirror" {
				return n.Code
			}
		}
		return r.Code
	}
	if r := w.run(t.Context(), "plan"); of(r) != "" || r.Error != "" {
		t.Errorf("the registry answers: %s, %v", r.failures(), r.Notes)
	}
	status = http.StatusInternalServerError
	if r := w.run(t.Context(), "plan"); of(r) != "services.no-answer" || r.Error != "" {
		t.Errorf("no good answer is only a note: %s, %v", r.failures(), r.Notes)
	}
	status = http.StatusNotFound
	r := w.run(t.Context(), "apply")
	if effects := w.lines("effects"); of(r) != "services.wrong" || r.Error == "" || len(effects) > 0 {
		t.Errorf("a wrong answer: %s, %v", r.failures(), effects)
	}
	if r := w.run(t.Context(), "plan", "KubernetesCluster/hub"); of(r) != "" || r.Error != "" {
		t.Errorf("a cluster does not use the registry: %s, %v", r.failures(), r.Notes)
	}

	// What the proxy of the controller opens has another authority. No kubeconfig is reached through it.
	b, end, err := w.open("plan")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	store := s.model.Object("StorageCluster", "store")
	given := func(here bool) string {
		of := b.try(s, plan.Find(s.model, "StorageCluster/store")).service("StorageCluster", store).secrets(here)
		return string(of["mirror-trust"]["ca.crt"].Value)
	}
	b.Authority = []byte("of the proxy")
	if got := given(true); got != string(trust) {
		t.Errorf("without a proxy: %s", got)
	}
	b.Calls.Proxy = call.Proxy{HTTPS: "http://proxy.example.test:3128", Exceptions: "one.example.test"}
	b.ring["Secret/other-login"] = keyring.Value{Type: "opaque", Parts: map[string][]byte{"kubeconfig": []byte(strings.ReplaceAll(string(w.APIs["other"].Kubeconfig), "127.0.0.1", "api.example.test"))}}
	if got := b.proxy().Exceptions; !slices.Contains(strings.Split(got, ","), "api.example.test") || !strings.HasPrefix(got, "one.example.test,") {
		t.Errorf("these are reached without the proxy: %s", got)
	}
	if got := given(true); got != string(trust)+"\nof the proxy" {
		t.Errorf("through a proxy that opens TLS: %s", got)
	}
	if got := given(false); got != string(trust) {
		t.Errorf("for work on machines: %s", got)
	}
	b.Calls.Proxy.Exceptions = "127.0.0.0/8"
	if got := given(true); got != string(trust) {
		t.Errorf("an exception of the proxy: %s", got)
	}
}

// The programs on a member go out through the proxy of its machine. They get the authority of this proxy, and nothing
// else that only the machine names.
//
// Proves: TRUST-58, SECRETS-111
func TestTheProxyOfAMember(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	names := func() []string {
		b, end, err := w.open("plan")
		w.must(err)
		defer end()
		s, err := present(t.Context(), b)
		w.must(err)
		of := b.try(s, plan.Find(s.model, "StorageCluster/store")).service("StorageCluster", s.model.Object("StorageCluster", "store"))
		return slices.Sorted(maps.Keys(of.secrets(false)))
	}
	before := names()
	_, trust := server(t, http.NotFound)
	const head = "apiVersion: bootwright.io/v1alpha1\nkind: "
	for file, text := range map[string]string{
		"member-way":   "EgressProfile\nmetadata:\n  name: member-way\nspec:\n  proxyRef: member-proxy\n",
		"member-proxy": "Proxy\nmetadata:\n  name: member-proxy\nspec:\n  httpsProxy: http://proxy.example.test:3128\n  credentialsRef: member-login\n  trustBundleRef: member-trust\n",
		"member-login": "Secret\nmetadata:\n  name: member-login\nspec:\n  type: usernamePassword\n",
		"member-trust": "Secret\nmetadata:\n  name: member-trust\nspec:\n  type: caBundle\n",
	} {
		w.must(os.WriteFile(w.path("input/input-files/services", file+".yaml"), []byte(head+text), 0o600))
	}
	w.input(edit{"input-files/services/system.yaml", "  extension: demo\n", "  extension: demo\n  egressProfileRef: member-way\n"})
	w.Ring(func(ring keyring.Ring) error {
		return errors.Join(ring.Set("Secret/member-login", keyring.Spec{Type: "usernamePassword"}, map[string][]byte{"username": []byte("a"), "password": []byte("b")}),
			ring.Set("Secret/member-trust", keyring.Spec{Type: "caBundle"}, map[string][]byte{"ca.crt": trust}))
	})
	if got, want := names(), append([]string{"member-trust"}, before...); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("the call gets the Secrets %v, and not %v", got, want)
	}
}
