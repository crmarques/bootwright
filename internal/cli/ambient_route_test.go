package cli

import (
	"bytes"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/ambientroute"
)

func withEnvironment(t *testing.T, values map[string]string) *[]string {
	t.Helper()
	var read []string
	saved := lookupEnvironment
	lookupEnvironment = func(name string) (string, bool) {
		read = append(read, name)
		v, ok := values[name]
		return v, ok
	}
	t.Cleanup(func() { lookupEnvironment = saved })
	return &read
}

// Proves: CLI-38
func TestSudoArgvPutsAssignmentsBeforeTheTerminator(t *testing.T) {
	route, err := ambientroute.FromEnvironment(func(name string) (string, bool) {
		return map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "no_proxy": "example.org"}[name], true
	})
	if err != nil {
		t.Fatal(err)
	}
	got := sudoArgv("/usr/bin/sudo", route.Assignments(), "/proc/1/exe", []string{"controller", "install"})
	want := []string{"/usr/bin/sudo", "HTTPS_PROXY=http://proxy.example.com:3128", "NO_PROXY=example.org", "--", "/proc/1/exe", "controller", "install"}
	if !slices.Equal(got, want) {
		t.Fatalf("argv %q", got)
	}
	if got = sudoArgv("/usr/bin/sudo", nil, "/proc/1/exe", []string{"status"}); !slices.Equal(got, []string{"/usr/bin/sudo", "--", "/proc/1/exe", "status"}) {
		t.Fatalf("a direct route adds nothing: %q", got)
	}
}

// Proves: CLI-38, CLI-39
func TestOnlyAContextFreeAcquisitionReadsTheProxyVariables(t *testing.T) {
	read := withEnvironment(t, map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "NO_PROXY": "example.org"})
	for _, c := range []*command{
		{path: "apply"}, {path: "preflight"}, {path: "controller prepare"}, {path: "controller uninstall"}, {path: "controller status"},
		{path: "machine discover"}, {path: "git sync"}, {path: "recovery restore"},
		{path: "catalog artifact add", options: options{file: "/x.iso"}},
		{path: "catalog artifact add", options: options{url: "https://example.com/a", dry: true}},
		{path: "controller install", options: options{dry: true}},
	} {
		route, err := c.ambientRoute()
		if err != nil || !route.Direct() {
			t.Errorf("%s: %v %v", c.path, route, err)
		}
	}
	if len(*read) != 0 {
		t.Fatalf("read %q", *read)
	}
	for _, c := range []*command{
		{path: "controller install"},
		{path: "catalog artifact add", options: options{url: "https://example.com/a"}},
		{path: "catalog artifact add", options: options{urlFile: "-"}},
	} {
		route, err := c.ambientRoute()
		if err != nil || route.Host() != "proxy.example.com:3128" {
			t.Errorf("%s: %v %v", c.path, route, err)
		}
	}
}

// Proves: CLI-38
func TestAnInvalidProxyRefusesBeforeSudo(t *testing.T) {
	withEnvironment(t, map[string]string{"HTTPS_PROXY": "ftp://alice:s3cret@proxy.example.com"})
	_, err := (&command{path: "catalog artifact add", options: options{url: "https://example.com/a"}}).ambientRoute()
	if err == nil || !strings.HasPrefix(err.Error(), "cli.proxy-invalid: HTTPS_PROXY") || strings.Contains(err.Error(), "s3cret") {
		t.Fatal(err)
	}
	if err = (&command{path: "controller install"}).elevate(t.Context()); err == nil || !strings.HasPrefix(err.Error(), "cli.proxy-invalid") {
		t.Fatalf("elevate must refuse before it asks sudo: %v", err)
	}
}

// Proves: CLI-38
func TestDownloadConnectsThroughTheAmbientProxy(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "media") }))
	defer origin.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: origin.Certificate().Raw})
	var mu sync.Mutex
	var connects []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connects = append(connects, r.Method+" "+r.Host)
		mu.Unlock()
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, "x", http.StatusBadGateway)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		io.WriteString(client, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { io.Copy(upstream, client); upstream.Close() }()
		io.Copy(client, upstream)
		client.Close()
	}))
	defer proxy.Close()
	target, _ := url.Parse(origin.URL + "/media.iso")
	proxied := func(no string) ambientroute.Route {
		values := map[string]string{"HTTPS_PROXY": proxy.URL, "NO_PROXY": no}
		r, err := ambientroute.FromEnvironment(func(name string) (string, bool) { v, ok := values[name]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	var got bytes.Buffer
	if err := downloadVia(t.Context(), target, &got, proxied("").Proxy, ca); err != nil || got.String() != "media" {
		t.Fatalf("%v %q", err, got.String())
	}
	if want := "CONNECT " + target.Host; !slices.Equal(connects, []string{want}) {
		t.Fatalf("proxy saw %q, want %q", connects, want)
	}
	got.Reset()
	if err := downloadVia(t.Context(), target, &got, proxied("127.0.0.1").Proxy, ca); err != nil || got.String() != "media" || len(connects) != 1 {
		t.Fatalf("a NO_PROXY destination connects directly: %v %q", err, connects)
	}
}
