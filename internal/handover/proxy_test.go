package handover

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
)

// startProxy is a proxy with a login. It counts the ways that it opened, all of them to one address.
func startProxy(t *testing.T, to string, opened *atomic.Int64) string {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Header.Get("Proxy-Authorization") != "Basic b3BzOnBAc3M=" { // ops:p@ss
			w.Header().Set("Proxy-Authenticate", `Basic realm="proxy"`)
			http.Error(w, "no", http.StatusProxyAuthRequired)
			return
		}
		far, err := net.Dial("tcp", to)
		if err != nil {
			t.Error(err)
			return
		}
		opened.Add(1)
		w.WriteHeader(http.StatusOK)
		near, begun, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		go func() { _, _ = io.Copy(far, begun); far.Close() }() // the server can have read the first byte already
		_, _ = io.Copy(near, far)
		near.Close()
	}))
	t.Cleanup(proxy.Close)
	return "http://ops:p%40ss@" + strings.TrimPrefix(proxy.URL, "http://")
}

// Proves: GIT-96, NETWORKS-42, NETWORKS-44, TRUST-58
func TestTheProxyOfTheController(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	address := strings.TrimPrefix(s.web.URL, "https://")
	for name, one := range map[string]struct {
		change func(*Repository)
		used   bool
		fails  bool
	}{
		"a server outside":                     {func(*Repository) {}, true, false},
		"a proxy that opens TLS":               {func(r *Repository) { r.Trust, r.Authority = nil, r.Trust }, true, false},
		"an exception of the profile":          {func(r *Repository) { r.Proxy.Exceptions = "127.0.0.1" }, false, false},
		"a server of the platform":             {func(r *Repository) { r.ours = true }, false, false},
		"no way around a proxy that is silent": {func(r *Repository) { r.Proxy.HTTPS = "http://127.0.0.1:1" }, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			var opened atomic.Int64
			r := s.repository()
			r.Proxy = call.Proxy{HTTPS: startProxy(t, address, &opened)}
			one.change(r)
			_, _, err := r.Look(t.Context(), nil, nil)
			if (err != nil) != one.fails || (opened.Load() > 0) != one.used {
				t.Errorf("the proxy opened %d ways, %v", opened.Load(), err)
				for _, e := range fail.All(err) {
					t.Log(e.Detail)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Read.File), "copy-*")); len(left) > 0 {
				t.Error("left:", left)
			}
		})
	}
	if _, err := os.Stat(systemTrust); err != nil {
		t.Log("not proved here, because this host has no such file:", err)
	}
}
