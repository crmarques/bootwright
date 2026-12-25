// Package probe looks whether a service that others run answers as its object says (SERVICES-76). It changes nothing. When
// Wrong says so of an error, the answer is not that of the declared service. Any other error says that nothing answered.
package probe

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Wrong says whether something answered that is not the declared service: with another certificate, login or name.
func Wrong(err error) bool {
	_, certificate := errors.AsType[*tls.CertificateVerificationError](err)
	return certificate || fail.Code(err) == "services.wrong"
}

func wrong(format string, args ...any) error { return fail.New("services.wrong", format, args...) }

// Authorities are the declared ones, else those of the system, with that of a proxy that opens TLS.
func Authorities(declared, opener []byte) *x509.CertPool {
	pool := x509.NewCertPool()
	if system, err := x509.SystemCertPool(); len(declared) == 0 && err == nil {
		pool = system
	}
	pool.AppendCertsFromPEM(declared)
	pool.AppendCertsFromPEM(opener)
	return pool
}

func Client(proxy call.Proxy, trust *x509.CertPool) *http.Client {
	return &http.Client{
		Timeout: time.Minute,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trust}, IdleConnTimeout: 5 * time.Second,
			Proxy: func(r *http.Request) (*url.URL, error) { return proxy.For(r.URL) }},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // TRUST-59
	}
}

// Get asks for one address. A server that has a fault gives no good answer, and still the answer that it gave.
func Get(ctx context.Context, speaks *http.Client, address string, header map[string]string) (*http.Response, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	for name, value := range header {
		request.Header.Set(name, value)
	}
	answer, err := speaks.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(io.LimitReader(answer.Body, 1<<20))
	if answer.StatusCode >= 500 {
		err = fmt.Errorf("it answers %s", answer.Status)
	}
	return answer, body, err
}

var inChallenge = regexp.MustCompile(`(\w+)="([^"]*)"`)

// Registry proves that a registry answers, and that it takes the declared login.
func Registry(ctx context.Context, speaks *http.Client, address string, login keyring.Value) error {
	answer, _, err := Get(ctx, speaks, address+"/v2/", nil)
	switch {
	case err != nil:
		return err
	case answer.StatusCode != http.StatusOK && answer.StatusCode != http.StatusUnauthorized:
		return wrong("it answers `GET /v2/` with %s, so it is no registry", answer.Status)
	case login.Parts == nil:
		return nil
	}
	authorization := basic(login, answer.Request.URL.Host)
	if authorization == "" {
		return wrong("the declared login has no entry for it")
	}
	if asks := answer.Header.Get("WWW-Authenticate"); strings.HasPrefix(strings.ToLower(asks), "bearer ") {
		challenge := map[string]string{}
		for _, one := range inChallenge.FindAllStringSubmatch(asks, -1) {
			challenge[strings.ToLower(one[1])] = one[2]
		}
		if !strings.HasPrefix(challenge["realm"], "https://") {
			return wrong("it wants the login at `%s`, which is no `https` address", challenge["realm"])
		}
		at := challenge["realm"] + "?service=" + url.QueryEscape(challenge["service"])
		token, body, err := Get(ctx, speaks, at, map[string]string{"Authorization": authorization})
		if err != nil {
			return err
		}
		var given struct {
			Token string
			Other string `json:"access_token"`
		}
		if token.StatusCode != http.StatusOK || json.Unmarshal(body, &given) != nil {
			return wrong("it refuses the declared login with %s", token.Status)
		}
		authorization = "Bearer " + cmp.Or(given.Token, given.Other)
	}
	answer, _, err = Get(ctx, speaks, address+"/v2/", map[string]string{"Authorization": authorization})
	if err == nil && answer.StatusCode != http.StatusOK {
		err = wrong("it refuses the declared login with %s", answer.Status)
	}
	return err
}

// basic gives the declared login for a registry as a header, or nothing when it has none for this host.
func basic(login keyring.Value, host string) string {
	header := func(user, password string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	}
	if login.Type == "usernamePassword" {
		return header(string(login.Parts["username"]), string(login.Parts["password"]))
	}
	var config struct {
		Auths map[string]struct{ Auth, Username, Password string }
	}
	_ = json.Unmarshal(login.Parts[".dockerconfigjson"], &config) // the keyring has checked it
	for _, name := range slices.Sorted(maps.Keys(config.Auths)) {
		if of, _, _ := strings.Cut(strings.TrimPrefix(name, "https://"), "/"); of != host {
			continue
		}
		entry := config.Auths[name]
		if entry.Auth != "" {
			return "Basic " + entry.Auth
		}
		return header(entry.Username, entry.Password)
	}
	return ""
}

func OIDCProvider(ctx context.Context, speaks *http.Client, issuer string) error {
	answer, body, err := Get(ctx, speaks, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return err
	}
	var document struct{ Issuer string }
	if answer.StatusCode != http.StatusOK || json.Unmarshal(body, &document) != nil {
		return wrong("it has no discovery document for this issuer: it answers %s", answer.Status)
	}
	if document.Issuer != issuer {
		return wrong("its discovery document names the issuer `%s`", document.Issuer)
	}
	return nil
}

// LDAPServer proves that the TLS connection to one of the URLs stands.
func LDAPServer(ctx context.Context, trust *x509.CertPool, urls []any) error {
	var errs []error
	for _, one := range urls {
		at, err := url.Parse(fmt.Sprint(one))
		if err != nil {
			return err
		}
		address := net.JoinHostPort(at.Hostname(), cmp.Or(at.Port(), "636"))
		connection, err := (&tls.Dialer{Config: &tls.Config{RootCAs: trust}}).DialContext(ctx, "tcp", address)
		if err == nil {
			return connection.Close()
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ProxyServer proves that each address of a proxy answers HTTP. A refusal is an answer too.
func ProxyServer(ctx context.Context, speaks *http.Client, addresses ...string) error {
	var errs []error
	for _, address := range slices.Compact(addresses) {
		if address == "" {
			continue
		}
		if answer, _, err := Get(ctx, speaks, address, nil); answer == nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func DNSServer(ctx context.Context, address, name string) error {
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	_, err := resolver.LookupTXT(ctx, name+".") // a look for its address could be answered by /etc/hosts
	if none, ok := errors.AsType[*net.DNSError](err); ok && none.IsNotFound {
		return nil
	}
	return err
}

func NTPServer(ctx context.Context, address string) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "udp", address)
	if err != nil {
		return err
	}
	defer connection.Close()
	defer context.AfterFunc(ctx, func() { connection.Close() })()
	question, answer := make([]byte, 48), make([]byte, 48)
	question[0] = 4<<3 | 3 // version 4, from a client
	for range 3 {          // a packet can get lost
		_ = connection.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err = connection.Write(question); err == nil {
			_, err = connection.Read(answer)
		}
		if err == nil {
			break
		}
	}
	if err == nil && (answer[0]&7 != 4 || answer[0]>>6 == 3 || answer[1] == 0) {
		err = errors.New("it answers, but it has no time")
	}
	return err
}
