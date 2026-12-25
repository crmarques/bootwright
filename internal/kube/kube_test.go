package kube_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
)

func thing(kind, namespace, name string, more kube.Object) kube.Object {
	version := map[string]string{"Deployment": "apps/v1", "Thing": "example.test/v1", "CustomResourceDefinition": "apiextensions.k8s.io/v1"}[kind]
	if version == "" {
		version = "v1"
	}
	metadata := map[string]any{"name": name}
	if namespace != "" {
		metadata["namespace"] = namespace
	}
	o := kube.Object{"apiVersion": version, "kind": kind, "metadata": metadata}
	for key, value := range more {
		o[key] = value
	}
	return o
}

func short(t *testing.T, limit time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	t.Cleanup(cancel)
	return ctx
}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

// Proves: ADDONS-31
func TestApply(t *testing.T) {
	s := kubetest.Start(t)
	c, ctx := s.Connect(t), t.Context()
	s.Put(thing("Namespace", "", "one", nil))
	o := thing("ConfigMap", "one", "settings", kube.Object{"data": map[string]any{"a": "1", "b": "2"}})
	first := must[kube.Object](t)(c.Apply(ctx, o, "bootwright"))
	s.Put(thing("ConfigMap", "one", "settings", kube.Object{"data": map[string]any{"b": "3", "c": "4"}}))

	o["data"] = map[string]any{"b": "5"}
	live := must[kube.Object](t)(c.Apply(ctx, o, "bootwright"))
	if want := (map[string]any{"b": "5", "c": "4"}); !reflect.DeepEqual(live["data"], want) {
		t.Errorf("a field that is not sent any more must go, and one of somebody else must stay: %v", live["data"])
	}
	if kube.Text(first, "metadata.uid") != kube.Text(live, "metadata.uid") {
		t.Error("it was made again")
	}

	// With the UID of another object, nothing is changed or made.
	for name, status := range map[string]int{"settings": 422, "not-there": 409} {
		o["metadata"] = map[string]any{"name": name, "namespace": "one", "uid": "of-another"}
		_, err := c.Apply(ctx, o, "bootwright")
		if answer, ok := errors.AsType[*kube.Error](err); !ok || !answer.Again || answer.Status != status {
			t.Errorf("%s: %v", name, err)
		}
	}
	// With the version 1, only a new object is made.
	for _, name := range []string{"settings", "new"} {
		o["metadata"] = map[string]any{"name": name, "namespace": "one", "resourceVersion": "1"}
		_, err := c.Apply(ctx, o, "bootwright")
		if answer, ok := errors.AsType[*kube.Error](err); name == "new" && err != nil || name == "settings" && (!ok || !answer.Again || answer.Reason != "Conflict") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.Writes) != 3 {
		t.Errorf("writes: %v", s.Writes)
	}
	if _, err := c.Apply(ctx, thing("ConfigMap", "", "lost", nil), "bootwright"); err == nil || !strings.Contains(err.Error(), "namespace") {
		t.Errorf("an object without its namespace: %v", err)
	}
}

// Proves: SAFETY-3
func TestAbsentNeedsProof(t *testing.T) {
	s := kubetest.Start(t, "example.test/v2 Thing things")
	c, ctx := s.Connect(t), t.Context()
	s.Put(thing("Namespace", "", "one", nil))
	s.Put(kube.Object{"apiVersion": "example.test/v2", "kind": "Thing", "metadata": map[string]any{"name": "x", "namespace": "one"}})
	ref := kube.Ref{APIVersion: "example.test/v1", Kind: "Thing", Namespace: "one", Name: "x"}
	if o := must[kube.Object](t)(c.Get(ctx, ref)); o == nil {
		t.Error("an object whose old version is not served any more looks absent")
	}
	ref.Name = "y"
	if o := must[kube.Object](t)(c.Get(ctx, ref)); o != nil {
		t.Errorf("got %v", o)
	}
	if o := must[kube.Object](t)(c.Get(ctx, kube.Ref{APIVersion: "nobody.test/v1", Kind: "Other", Name: "x"})); o != nil {
		t.Errorf("got %v", o)
	}
	for name, no := range map[string]*kubetest.Refusal{
		"a page of a proxy":    {Status: 404, Message: "no such page"},
		"a cut":                {},
		"a server that starts": {Status: 503, Reason: "ServiceUnavailable", Message: "not yet"},
		"no right":             {Status: 403, Reason: "Forbidden", Message: "no"},
	} {
		s.Before = func(verb string, _ kube.Ref) *kubetest.Refusal {
			if verb == "get" {
				return no
			}
			return nil
		}
		o, err := c.Get(ctx, ref)
		answer, ok := errors.AsType[*kube.Error](err)
		if o != nil || !ok || answer.Again != (no.Status != 403) {
			t.Errorf("%s: %v, %v", name, o, err)
		}
	}
	s.Before = func(verb string, _ kube.Ref) *kubetest.Refusal {
		if verb == "discover" {
			return &kubetest.Refusal{Status: 503, Reason: "ServiceUnavailable", Message: "not yet"}
		}
		return nil
	}
	if _, err := s.Connect(t).Get(ctx, ref); err == nil {
		t.Error("a cluster that does not say what it serves proves nothing")
	}
}

// Proves: ADDONS-43
func TestDelete(t *testing.T) {
	s := kubetest.Start(t)
	c, ctx := s.Connect(t), t.Context()
	s.Put(thing("Namespace", "", "one", nil))
	ref := kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "one", Name: "x"}
	old := kube.Text(s.Put(thing("ConfigMap", "one", "x", nil)), "metadata.uid")
	s.Remove(ref)
	s.Put(thing("ConfigMap", "one", "x", nil))
	if err := c.Delete(ctx, ref, old); err != nil || s.Get(ref) == nil {
		t.Errorf("a new object with the old name must stay: %v", err)
	}
	if err := c.Delete(ctx, ref, kube.Text(s.Get(ref), "metadata.uid")); err != nil || s.Get(ref) != nil {
		t.Errorf("it is still there: %v", err)
	}
	if err := c.Delete(ctx, ref, old); err != nil {
		t.Error(err)
	}
}

// Proves: ADDONS-33
func TestRetry(t *testing.T) {
	s := kubetest.Start(t)
	c := s.Connect(t)
	s.Put(thing("Namespace", "", "one", nil))
	answers := []*kubetest.Refusal{{}, {Status: 429, Reason: "TooManyRequests", Message: "busy"},
		{Status: 500, Reason: "InternalError", Message: `failed calling webhook "check.example.test"`}, {Status: 503, Message: "starting"}}
	s.Before = func(verb string, _ kube.Ref) *kubetest.Refusal {
		if verb != "apply" || len(answers) == 0 {
			return nil
		}
		first := answers[0]
		answers = answers[1:]
		return first
	}
	apply := func(ctx context.Context, o kube.Object) error {
		return kube.Retry(ctx, func() error { _, err := c.Apply(ctx, o, "bootwright"); return err })
	}
	if err := apply(short(t, 20*time.Second), thing("ConfigMap", "one", "x", nil)); err != nil || len(answers) > 0 {
		t.Errorf("%v, %d answers left", err, len(answers))
	}

	// The API answers 500 without a reason for an object that no try makes right.
	wrong := kube.Object{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "x", "namespace": "one"}, "spec": map[string]any{"replicas": "2"}}
	answer, ok := errors.AsType[*kube.Error](apply(short(t, 2*time.Second), wrong))
	if !ok || answer.Again || answer.Reason != "Invalid" || answer.Message != "failed to create typed patch object (one/x; apps/v1, Kind=Deployment): .spec.replicas: expected numeric (int or float), got string" {
		t.Errorf("a wrong object gives %+v", answer)
	}

	// A kind that comes later.
	s.Late = 2
	crd := thing("CustomResourceDefinition", "", "things.example.test", kube.Object{"spec": map[string]any{"group": "example.test", "scope": "Namespaced",
		"names": map[string]any{"kind": "Thing", "plural": "things"}, "versions": []any{map[string]any{"name": "v1"}}}})
	if err := apply(short(t, 100*time.Millisecond), thing("Thing", "one", "early", nil)); err == nil || !strings.Contains(err.Error(), "does not know the kind") {
		t.Error(err)
	}
	early := make(chan error)
	go func() { early <- apply(short(t, 20*time.Second), thing("Thing", "one", "early", nil)) }()
	if err := apply(t.Context(), crd); err != nil {
		t.Fatal(err)
	}
	for o := kube.Object(nil); kube.Condition(o, "Established", "True") != ""; {
		o = must[kube.Object](t)(c.Get(t.Context(), kube.RefOf(crd)))
	}
	if err := <-early; err != nil {
		t.Error(err)
	}
}

func TestRetryEnds(t *testing.T) {
	ctx := short(t, 200*time.Millisecond)
	err := kube.Retry(ctx, func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return kube.NotYet("the last words")
	})
	if err == nil || err.Error() != "the last words" {
		t.Errorf("got %v", err)
	}
	calls := 0
	err = kube.Retry(t.Context(), func() error { calls++; return &kube.Error{Status: 422, Message: "no"} })
	if err == nil || calls != 1 {
		t.Errorf("%v after %d calls", err, calls)
	}
}

// Proves: ADDONS-39
func TestCondition(t *testing.T) {
	o := func(generation, inStatus, inCondition any, status string) kube.Object {
		condition := map[string]any{"type": "Ready", "status": status, "reason": "Why", "message": "words"}
		whole := map[string]any{"conditions": []any{map[string]any{"type": "Other", "status": "False"}, condition}}
		if inStatus != nil {
			whole["observedGeneration"] = inStatus
		}
		if inCondition != nil {
			condition["observedGeneration"] = inCondition
		}
		return kube.Object{"metadata": map[string]any{"generation": generation}, "status": whole}
	}
	for _, one := range []struct {
		object kube.Object
		want   string
	}{
		{o(2, nil, nil, "True"), ""},
		{o(2, 2, 2, "True"), ""},
		{o(2, 1, nil, "True"), "older"},
		{o(2, nil, 1, "True"), "older"},
		{o(2, 2, nil, "False"), "`Ready` is `False`: Why: words"},
		{kube.Object{}, "no condition"},
		{nil, "no condition"},
	} {
		if got := kube.Condition(one.object, "Ready", "True"); (one.want == "") != (got == "") || !strings.Contains(got, one.want) {
			t.Errorf("got %q, want %q", got, one.want)
		}
	}
	live := kube.Object{"status": map[string]any{"count": 3, "on": true, "state": "Done"}}
	for path, wanted := range map[string]string{"status.count": "3", "status.on": "true", "status.state": "Done"} {
		if got := kube.Field(live, path, "other", wanted); got != "" {
			t.Errorf("%s: %s", path, got)
		}
	}
	if kube.Field(live, "status.state", "done") == "" || kube.Field(live, "status.none", "") == "" {
		t.Error("another text and a missing field do not fit")
	}
}

// Proves: CLUSTERS-28
func TestConnect(t *testing.T) {
	s := kubetest.Start(t)
	good := string(s.Kubeconfig)
	for name, change := range map[string][2]string{
		"no check of the certificate": {"certificate-authority-data", "insecure-skip-tls-verify: true, x"},
		"a program as login":          {"token: " + kubetest.Token, "exec: {command: /bin/true}"},
		"a token in a file":           {"token: ", "tokenFile: "},
		"no TLS":                      {"https://", "http://"},
		"another context":             {"current-context: test", "current-context: none"},
		"a CA that is none":           {"certificate-authority-data: ", "certificate-authority-data: AAAA #"},
		"no CA":                       {"certificate-authority-data: ", "x: "},
		"a CA in a file":              {"certificate-authority-data: ", "certificate-authority: /x, certificate-authority-data: "},
		"a program beside a token":    {"token: ", "exec: {command: /bin/true}, token: "},
		"a proxy":                     {"{server: ", "{proxy-url: \"http://192.0.2.1\", server: "},
		"a second user":               {"users: [", "users: [{name: other, user: {token: x}}, "},
		"a second cluster":            {"clusters: [", "clusters: [{name: other, cluster: {server: \"https://192.0.2.1\"}}, "},
		"a context of another user":   {"user: admin", "user: other"},
	} {
		text := strings.Replace(good, change[0], change[1], 1)
		if text == good {
			t.Fatalf("%s changes nothing", name)
		}
		if _, err := kube.Connect([]byte(text)); fail.Code(err) != "clusters.login" || strings.Contains(err.Error(), kubetest.Token) {
			t.Errorf("%s: %v", name, err)
		}
	}
	key := must[*ecdsa.PrivateKey](t)(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	about := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der := must[[]byte](t)(x509.CreateCertificate(rand.Reader, about, about, key.Public(), key))
	other := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	from, to := strings.Index(good, "certificate-authority-data: ")+len("certificate-authority-data: "), strings.Index(good, "}}]\nusers")
	c, err := kube.Connect([]byte(good[:from] + other + good[to:]))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Version(t.Context())
	if answer, ok := errors.AsType[*kube.Error](err); !ok || answer.Again || fail.Code(kube.Refused(err)) != "clusters.login" {
		t.Errorf("a server with a certificate of another CA: %v", err)
	}
	if v := must[string](t)(s.Connect(t).Version(t.Context())); v != "v1.34.2" {
		t.Errorf("got %q", v)
	}
	for server, want := range map[string]string{"https://api.west.example.test:6443/k8s": "api.west.example.test", "https://[2001:db8::1]:6443": "2001:db8::1"} {
		text := strings.Replace(good, good[strings.Index(good, "https://"):strings.Index(good, ", certificate-authority-data")], "\""+server+"\"", 1)
		c, err := kube.Connect([]byte(strings.Replace(text, "\"\"", "\"", 2)))
		if err != nil || c.Host() != want {
			t.Errorf("%s: %v %v", server, c, err)
		}
	}
}

// Proves: CLUSTERS-29
func TestAdministrator(t *testing.T) {
	s := kubetest.Start(t)
	c := s.Connect(t)
	if err := c.Administrator(t.Context()); err != nil {
		t.Error(err)
	}
	s.Limited = true
	if err := c.Administrator(t.Context()); fail.Code(err) != "clusters.login" || !strings.Contains(err.Error(), "rights") {
		t.Error(err)
	}
	for code, no := range map[string]*kubetest.Refusal{"clusters.login": {Status: 401, Reason: "Unauthorized", Message: "Unauthorized"}, "internal": {Status: 503, Message: "starting"}} {
		s.Before = func(verb string, _ kube.Ref) *kubetest.Refusal {
			if verb != "review" {
				t.Error(verb)
			}
			return no
		}
		if err := c.Administrator(t.Context()); err == nil || fail.Code(err) != code {
			t.Errorf("%q: %v", code, err)
		}
	}
}

func TestClientCertificate(t *testing.T) {
	key := must[*ecdsa.PrivateKey](t)(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	about := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "administrator"}, NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der := must[[]byte](t)(x509.CreateCertificate(rand.Reader, about, about, key.Public(), key))
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"gitVersion": %q}`, r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	defer server.Close()
	text := func(kind string, data []byte) string {
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}))
	}
	c, err := kube.Connect(fmt.Appendf(nil, `current-context: x
contexts: [{name: x, context: {cluster: x, user: x}}]
clusters: [{name: x, cluster: {server: %q, certificate-authority-data: %s}}]
users: [{name: x, user: {client-certificate-data: %s, client-key-data: %s}}]
`, server.URL+"/", text("CERTIFICATE", server.Certificate().Raw), text("CERTIFICATE", der), text("PRIVATE KEY", must[[]byte](t)(x509.MarshalPKCS8PrivateKey(key)))))
	if err != nil {
		t.Fatal(err)
	}
	if name := must[string](t)(c.Version(t.Context())); name != "administrator" {
		t.Errorf("the server sees %q", name)
	}
}

func TestKindsAndList(t *testing.T) {
	s := kubetest.Start(t, "example.test/v2 Thing things*", "example.test/v1 Thing things*")
	c, ctx := s.Connect(t), t.Context()
	var names []string
	for _, r := range must[[]*kube.Resource](t)(c.Kinds(ctx)) {
		if r.Kind == "Thing" || r.Kind == "Namespace" {
			names = append(names, r.APIVersion+"/"+r.Kind)
		}
	}
	if got := strings.Join(names, " "); got != "v1/Namespace example.test/v2/Thing example.test/v1/Thing" {
		t.Errorf("got %s", got)
	}
	s.Put(thing("Namespace", "", "one", nil))
	s.Put(thing("ConfigMap", "one", "x", nil))
	r := must[*kube.Resource](t)(c.Find(ctx, "v1", "ConfigMap"))
	for space, want := range map[string]int{"one": 1, "": 1, "two": 0} {
		if found := must[[]kube.Object](t)(c.List(ctx, r, space)); len(found) != want || want == 1 && kube.RefOf(found[0]).String() != "ConfigMap/x in one" {
			t.Errorf("%q: %v", space, found)
		}
	}
}
