package call

import (
	"net/url"
	"testing"
)

// Proves: NETWORKS-43
func TestTheWayToAnAddress(t *testing.T) {
	proxy := Proxy{HTTPS: "http://proxy.example.test:3128", Exceptions: "direct.example.test, .internal.test,192.0.2.0/24,2001:db8::1"}
	for host, direct := range map[string]bool{
		"mirror.example.test": false, "direct.example.test": true, "Direct.example.test:443": true, "a.internal.test": true, "internal.test": false,
		"192.0.2.7": true, "198.51.100.7": false, "[2001:db8::1]:443": true, "[2001:db8::2]": false,
	} {
		way, err := proxy.For(&url.URL{Scheme: "https", Host: host})
		if err != nil || (way == nil) != direct || way != nil && way.Host != "proxy.example.test:3128" {
			t.Errorf("%s: %v %v", host, way, err)
		}
	}
	for _, none := range []Proxy{{}, {HTTPS: "http://proxy.example.test:3128", Exceptions: "*"}} {
		if way, err := none.For(&url.URL{Host: "mirror.example.test"}); way != nil || err != nil {
			t.Errorf("%+v: %v %v", none, way, err)
		}
	}
}
