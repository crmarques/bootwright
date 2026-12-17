package ambientroute

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { v, ok := values[name]; return v, ok }
}

// Proves: CLI-38
func TestRouteFromEnvironment(t *testing.T) {
	r, err := FromEnvironment(env(map[string]string{"https_proxy": "HTTP://Proxy.Example.com:3128/", "NO_PROXY": " .example.org, 192.0.2.0/24,.example.org,Host.Example.NET "}))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Assignments(); !slices.Equal(got, []string{"HTTPS_PROXY=http://proxy.example.com:3128", "NO_PROXY=.example.org,192.0.2.0/24,host.example.net"}) {
		t.Fatalf("assignments %q", got)
	}
	if got := r.Environment(); !slices.Equal(got, []string{"https_proxy=http://proxy.example.com:3128", "no_proxy=.example.org,192.0.2.0/24,host.example.net"}) {
		t.Fatalf("environment %q", got)
	}
	if r.Host() != "proxy.example.com:3128" {
		t.Fatal(r.Host())
	}
	direct, err := FromEnvironment(env(map[string]string{"NO_PROXY": "example.com", "HTTP_PROXY": "http://other.example.com", "ALL_PROXY": "socks5://x.example.com"}))
	if err != nil || !direct.Direct() || direct.Assignments() != nil || direct.Environment() != nil {
		t.Fatalf("an unset HTTPS_PROXY connects directly and reads no other variable: %v %v", direct, err)
	}
}

// Proves: CLI-38
func TestRouteRefusesWithoutEchoingTheValue(t *testing.T) {
	secret := "pa55-s3cret"
	for name, values := range map[string]map[string]string{
		"scheme":      {"HTTPS_PROXY": "ftp://proxy.example.com"},
		"socks":       {"HTTPS_PROXY": "socks5://proxy.example.com:1080"},
		"user":        {"HTTPS_PROXY": "http://alice:" + secret + "@proxy.example.com"},
		"no host":     {"HTTPS_PROXY": "http://:3128"},
		"bare host":   {"HTTPS_PROXY": "proxy.example.com:3128"},
		"path":        {"HTTPS_PROXY": "http://proxy.example.com/" + secret},
		"query":       {"HTTPS_PROXY": "http://proxy.example.com?" + secret},
		"fragment":    {"HTTPS_PROXY": "http://proxy.example.com#" + secret},
		"port":        {"HTTPS_PROXY": "http://proxy.example.com:0"},
		"big port":    {"HTTPS_PROXY": "http://proxy.example.com:70000"},
		"both cases":  {"HTTPS_PROXY": "http://a.example.com", "https_proxy": "http://b.example.com"},
		"wildcard":    {"HTTPS_PROXY": "http://proxy.example.com", "NO_PROXY": "*.example.com"},
		"star":        {"HTTPS_PROXY": "http://proxy.example.com", "NO_PROXY": "*"},
		"host port":   {"HTTPS_PROXY": "http://proxy.example.com", "NO_PROXY": "example.com:8080"},
		"bypass both": {"NO_PROXY": "a.example.com", "no_proxy": "b.example.com"},
		"control":     {"HTTPS_PROXY": "http://proxy.example.com\x01" + secret},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := FromEnvironment(env(values))
			if err == nil || !strings.HasPrefix(err.Error(), "cli.proxy-invalid: ") || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "PROXY") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// Proves: CLI-38
func TestRouteProxyHonoursTheBypassList(t *testing.T) {
	r, err := FromEnvironment(env(map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "NO_PROXY": "internal.example.com,.corp.example.net,198.51.100.0/24,203.0.113.7"}))
	if err != nil {
		t.Fatal(err)
	}
	for target, direct := range map[string]bool{
		"https://internal.example.com/a":   true,
		"https://INTERNAL.example.com./a":  true,
		"https://x.corp.example.net/a":     true,
		"https://corp.example.net/a":       false,
		"https://198.51.100.9/a":           true,
		"https://198.51.101.9/a":           false,
		"https://203.0.113.7/a":            true,
		"https://mirror.example.com/a":     false,
		"https://notinternal.example.com/": false,
	} {
		u, _ := url.Parse(target)
		got, err := r.Proxy(&http.Request{URL: u})
		if err != nil || (got == nil) != direct || got != nil && got.String() != "http://proxy.example.com:3128" {
			t.Errorf("%s: proxy %v direct=%v", target, got, direct)
		}
	}
	u, _ := url.Parse("https://mirror.example.com/")
	if got, _ := (Route{}).Proxy(&http.Request{URL: u}); got != nil {
		t.Fatal("the zero route connects directly")
	}
}

// Proves: CLI-38
func TestContextCarriesRouteToItsCallOnly(t *testing.T) {
	r, _ := FromEnvironment(env(map[string]string{"HTTPS_PROXY": "https://proxy.example.com"}))
	if FromContext(WithContext(t.Context(), r)).Host() != "proxy.example.com" {
		t.Fatal("route lost")
	}
	if !FromContext(t.Context()).Direct() {
		t.Fatal("a bare context is direct")
	}
}
