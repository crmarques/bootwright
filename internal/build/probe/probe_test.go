package probe

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/call"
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

// outcome says how a look at a service ended: `wrong`, `certificate`, `silent`, or empty when all is well.
func outcome(err error) string {
	if _, certificate := errors.AsType[*tls.CertificateVerificationError](err); certificate {
		return "certificate"
	}
	switch {
	case err == nil:
		return ""
	case Wrong(err):
		return "wrong"
	}
	return "silent"
}

// Proves: SERVICES-76, SERVICES-77, TRUST-59
func TestARegistry(t *testing.T) {
	t.Parallel()
	good := keyring.Value{Type: "usernamePassword", Parts: map[string][]byte{"username": []byte("reader"), "password": []byte("right")}}
	bad := keyring.Value{Type: "usernamePassword", Parts: map[string][]byte{"username": []byte("reader"), "password": []byte("old")}}
	const right = "Basic cmVhZGVyOnJpZ2h0"
	var realm string
	var leaked []string // logins that went to another place than the registry and its own login server
	other, _ := server(t, func(_ http.ResponseWriter, r *http.Request) { leaked = append(leaked, r.Header.Get("Authorization")) })
	handler := func(way string) http.HandlerFunc {
		return func(answer http.ResponseWriter, r *http.Request) {
			login := r.Header.Get("Authorization")
			switch {
			case way == "open", r.URL.Path == "/v2/" && (way == "basic" && login == right || login == "Bearer a-token"):
			case way == "page":
				http.NotFound(answer, r)
			case way == "broken":
				http.Error(answer, "no", http.StatusBadGateway)
			case way == "moved":
				http.Redirect(answer, r, other+"/v2/", http.StatusTemporaryRedirect)
			case way == "basic":
				answer.Header().Set("WWW-Authenticate", `Basic realm="here"`)
				http.Error(answer, "", http.StatusUnauthorized)
			case r.URL.Path == "/token" && login == right && r.URL.Query().Get("service") == "the registry":
				_, _ = io.WriteString(answer, `{"access_token": "a-token"}`)
			default:
				answer.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`/token",service="the registry"`)
				http.Error(answer, "", http.StatusUnauthorized)
			}
		}
	}
	for _, one := range []struct {
		way   string
		login keyring.Value
		want  string
	}{
		{"open", keyring.Value{}, ""}, {"open", good, ""}, {"page", keyring.Value{}, "wrong"}, {"broken", good, "silent"}, {"moved", good, "wrong"},
		{"basic", keyring.Value{}, ""}, {"basic", good, ""}, {"basic", bad, "wrong"},
		{"token", good, ""}, {"token", bad, "wrong"}, {"token without TLS", good, "wrong"},
	} {
		address, trust := server(t, handler(one.way))
		if realm = address; one.way == "token without TLS" {
			realm = "http" + strings.TrimPrefix(address, "https")
		}
		if err := Registry(t.Context(), Client(call.Proxy{}, Authorities(trust, nil)), address, one.login); outcome(err) != one.want {
			t.Errorf("%s: %v", one.way, err)
		}
	}
	if len(leaked) > 0 {
		t.Errorf("another server got the logins %q", leaked)
	}

	address, trust := server(t, handler("basic"))
	host := strings.TrimPrefix(address, "https://")
	for config, want := range map[string]string{
		`{"auths": {"` + host + `": {"auth": "cmVhZGVyOnJpZ2h0"}}}`:                                "",
		`{"auths": {"https://` + host + `/v2/": {"username": "reader", "password": "right"}}}`:     "",
		`{"auths": {"` + host + `.example.test": {"auth": "cmVhZGVyOnJpZ2h0"}}, "credsStore": ""}`: "wrong",
	} {
		login := keyring.Value{Type: "dockerConfigJson", Parts: map[string][]byte{".dockerconfigjson": []byte(config)}}
		if err := Registry(t.Context(), Client(call.Proxy{}, Authorities(trust, nil)), address, login); outcome(err) != want {
			t.Errorf("%s: %v", config, err)
		}
	}
	if err := Registry(t.Context(), Client(call.Proxy{}, Authorities([]byte("none"), nil)), address, good); outcome(err) != "certificate" {
		t.Errorf("another authority: %v", err)
	}
	if err := Registry(t.Context(), Client(call.Proxy{}, Authorities([]byte("none"), trust)), address, good); err != nil {
		t.Errorf("a proxy opens the connection: %v", err)
	}
}

// Proves: SERVICES-76, SERVICES-77
func TestTheOtherServices(t *testing.T) {
	t.Parallel()
	issuer := ""
	address, trust := server(t, func(answer http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/one/.well-known/openid-configuration" {
			_, _ = io.WriteString(answer, `{"issuer": "`+issuer+`"}`)
			return
		}
		http.Error(answer, "", http.StatusProxyAuthRequired)
	})
	ctx, speaks := t.Context(), Client(call.Proxy{}, Authorities(trust, nil))
	issuer = address + "/one"
	host := strings.TrimPrefix(address, "https://")
	dead := "127.0.0.1:1"
	for name, one := range map[string]struct {
		err  error
		want string
	}{
		"the issuer":                   {OIDCProvider(ctx, speaks, issuer), ""},
		"another path":                 {OIDCProvider(ctx, speaks, address), "wrong"},
		"a directory":                  {LDAPServer(ctx, Authorities(trust, nil), []any{"ldaps://" + dead, "ldaps://" + host}), ""},
		"a dead directory":             {LDAPServer(ctx, Authorities(trust, nil), []any{"ldaps://" + dead}), "silent"},
		"a directory of others":        {LDAPServer(ctx, Authorities([]byte("none"), nil), []any{"ldaps://" + host}), "certificate"},
		"a proxy that wants a login":   {ProxyServer(ctx, speaks, address, address), ""},
		"a proxy for one of the two":   {ProxyServer(ctx, speaks, "", address), ""},
		"a proxy that is not there":    {ProxyServer(ctx, speaks, address, "http://"+dead), "silent"},
		"a proxy with another name":    {ProxyServer(ctx, Client(call.Proxy{}, Authorities([]byte("none"), nil)), address), "certificate"},
		"names":                        {DNSServer(ctx, datagrams(t, func(q []byte) []byte { q[2], q[3] = q[2]|0x80, 3; return q }), "one.example.test"), ""},
		"a server that refuses names":  {DNSServer(ctx, datagrams(t, func(q []byte) []byte { q[2], q[3] = q[2]|0x80, 5; return q }), "one.example.test"), "silent"},
		"a clock":                      {NTPServer(ctx, datagrams(t, func(q []byte) []byte { q[0], q[1] = 4<<3|4, 2; return q })), ""},
		"a clock that is not set":      {NTPServer(ctx, datagrams(t, func(q []byte) []byte { q[0], q[1] = 3<<6|4<<3|4, 2; return q })), "silent"},
		"a clock that sends us away":   {NTPServer(ctx, datagrams(t, func(q []byte) []byte { q[0], q[1] = 4<<3|4, 0; return q })), "silent"},
		"a clock that is not there":    {NTPServer(brief(t), datagrams(t, func([]byte) []byte { return nil })), "silent"},
		"a name server that is silent": {DNSServer(brief(t), datagrams(t, func([]byte) []byte { return nil }), "one.example.test"), "silent"},
	} {
		if outcome(one.err) != one.want {
			t.Errorf("%s: %v", name, one.err)
		}
	}
	issuer = "https://other.example.test"
	if err := OIDCProvider(ctx, speaks, address+"/one"); outcome(err) != "wrong" {
		t.Errorf("another issuer: %v", err)
	}
}

func brief(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

// datagrams answers each packet over UDP, and gives its address. Without an answer it stays silent.
func datagrams(t *testing.T, answer func([]byte) []byte) string {
	connection, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	go func() {
		packet := make([]byte, 1500)
		for {
			n, from, err := connection.ReadFrom(packet)
			if err != nil {
				return
			}
			if reply := answer(slices.Clone(packet[:n])); reply != nil {
				_, _ = connection.WriteTo(reply, from)
			}
		}
	}()
	return connection.LocalAddr().String()
}
