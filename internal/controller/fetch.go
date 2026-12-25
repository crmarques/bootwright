package controller

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
)

// silence is how long a server may send nothing.
var silence = time.Minute

// transport is what a test replaces, to trust the certificate of its own server.
var transport = &http.Transport{TLSClientConfig: &tls.Config{}, ForceAttemptHTTP2: true}

// fetch writes what an address gives into a new file (CONTROLLER-85). An error names the host that did not answer.
func (p *Programs) fetch(ctx context.Context, address, file string, limit int64) error {
	last, _ := url.Parse(address)
	ways := &ways{proxy: p.Proxy, direct: transport.Clone(), behind: transport.Clone()}
	defer ways.direct.CloseIdleConnections()
	defer ways.behind.CloseIdleConnections()
	if len(p.Authority) > 0 {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return err
		}
		pool.AppendCertsFromPEM(p.Authority)
		ways.behind.TLSClientConfig.RootCAs = pool
	}
	client := http.Client{Transport: ways, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if last = r.URL; len(via) > 5 {
			return errors.New("it leads from one address to the next")
		}
		return nil
	}}
	alive, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	idle := time.AfterFunc(silence, func() { stop(fmt.Errorf("nothing came for %s", silence)) })
	defer idle.Stop()

	err := func() error {
		request, err := http.NewRequestWithContext(alive, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		answer, err := client.Do(request)
		if where, ok := errors.AsType[*url.Error](err); ok {
			return where.Err
		}
		defer answer.Body.Close()
		if answer.StatusCode != http.StatusOK {
			return fmt.Errorf("the answer is %s", answer.Status)
		}
		out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		defer out.Close()
		n, err := io.Copy(out, io.LimitReader(readerFunc(func(b []byte) (int, error) {
			idle.Reset(silence)
			return answer.Body.Read(b)
		}), limit+1))
		if err == nil && n > limit {
			err = errors.New("the file is larger than it can be")
		}
		return errors.Join(err, out.Sync())
	}()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if cause := context.Cause(alive); cause != nil {
		err = cause
	}
	if err != nil {
		return fail.New("downloads.failed", "%s did not give %s: %v", last.Host, address, err)
	}
	return nil
}

// ways are the two to a server. The authority of a proxy that opens TLS counts only behind this proxy.
type ways struct {
	proxy          call.Proxy
	direct, behind *http.Transport
}

// RoundTrip gets each request, also after a redirect.
func (w *ways) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("the address has no https")
	}
	proxy, err := through(w.proxy, r.URL)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return w.direct.RoundTrip(r)
	}
	w.behind.Proxy = http.ProxyURL(proxy)
	return w.behind.RoundTrip(r)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

// through gives the proxy for an address, or nil for the direct way. An exception is a host name, a domain with a
// leading dot, an IP address or a CIDR (NETWORKS-43).
func through(proxy call.Proxy, to *url.URL) (*url.URL, error) {
	host := strings.ToLower(to.Hostname())
	ip, _ := netip.ParseAddr(host)
	for exception := range strings.SplitSeq(strings.ToLower(proxy.Exceptions), ",") {
		exception = strings.TrimSpace(exception)
		network, err := netip.ParsePrefix(exception)
		if exception == "*" || exception == host || strings.HasPrefix(exception, ".") && strings.HasSuffix(host, exception) ||
			err == nil && ip.IsValid() && network.Contains(ip) {
			return nil, nil
		}
	}
	if proxy.HTTPS == "" {
		return nil, nil
	}
	return url.Parse(proxy.HTTPS)
}
