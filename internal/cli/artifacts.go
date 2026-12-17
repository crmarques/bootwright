package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace"
)

var invalidSource = diagnostics.ErrContentUnavailable.Detail("expected a verified HTTPS download")

func artifactURL(raw string, private bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Fragment != "" || !private && (u.User != nil || u.RawQuery != "") {
		return nil, invalidSource
	}
	return u, nil
}

func downloadVia(ctx context.Context, source *url.URL, dst io.Writer, proxy func(*http.Request) (*url.URL, error), ca []byte) error {
	_, err := downloadFrom(ctx, source, dst, proxy, ca, nil)
	return err
}

// downloadFrom is downloadVia that returns the URL it finally read after
// redirects. A reached hook sees that URL before the body is read and may
// refuse it with its own error.
func downloadFrom(ctx context.Context, source *url.URL, dst io.Writer, proxy func(*http.Request) (*url.URL, error), ca []byte, reached func(*url.URL) error) (*url.URL, error) {
	// Never put a credential-bearing URL into errors, tracing or a Referer.
	transport := &http.Transport{Proxy: proxy, DisableCompression: true, TLSHandshakeTimeout: 30 * time.Second, ResponseHeaderTimeout: time.Minute}
	if len(ca) > 0 {
		roots, err := x509.SystemCertPool()
		if err != nil || !roots.AppendCertsFromPEM(ca) {
			return nil, invalidSource
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 2 * time.Hour, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) >= 10 {
			return invalidSource
		}
		r.Header.Del("Referer")
		if !strings.EqualFold(r.URL.Host, via[0].URL.Host) {
			r.Header.Del("Authorization")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.String(), nil)
	if err != nil {
		return nil, invalidSource
	}
	resp, err := client.Do(request)
	if err != nil {
		return nil, invalidSource
	}
	defer resp.Body.Close()
	final := resp.Request.URL
	if reached != nil {
		if err = reached(final); err != nil {
			return nil, err
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, invalidSource
	}
	if _, err = io.Copy(dst, resp.Body); err != nil {
		return nil, invalidSource
	}
	return final, nil
}

func (c *command) artifacts(ctx context.Context) error {
	if c.path == "catalog artifact list" || c.path == "catalog artifact show" {
		entries, err := c.Store.ArtifactsContext(ctx, false)
		if err == nil && c.path == "catalog artifact show" {
			for _, entry := range entries {
				if entry.Name == c.name {
					c.result = entry.Summary()
					return nil
				}
			}
			return diagnostics.ErrContentUnavailable.Detail("artifact absent from catalog")
		}
		c.result = summaries(entries)
		return err
	}
	inputs := 0
	for _, v := range []string{c.file, c.url, c.urlFile} {
		if v != "" {
			inputs++
		}
	}
	if c.name == "" || inputs != 1 {
		return invalid("choose --name and exactly one of --from-file, --from-url or --from-url-file")
	}
	route, err := c.ambientRoute()
	if err != nil {
		return err
	}
	origin := "local file"
	source := func(w io.Writer) error { return c.Reader.CopyArtifact(ctx, c.file, w) }
	if c.file == "" {
		raw := c.url
		if c.urlFile != "" {
			var data []byte
			var err error
			if c.urlFile == "-" {
				if c.In == nil {
					return invalidSource
				}
				if err := c.refuseLoggedInput(ctx, "the URL on standard input"); err != nil {
					return err
				}
				data, err = io.ReadAll(io.LimitReader(c.In, 65537))
			} else {
				data, err = c.Reader.ReadPrivate(ctx, c.urlFile)
			}
			if err != nil || len(data) > 65536 {
				return invalidSource
			}
			defer clear(data)
			raw = strings.TrimSpace(string(data))
		}
		u, err := artifactURL(raw, c.urlFile != "")
		if err != nil {
			return err
		}
		origin = "https://" + u.Host
		source = func(w io.Writer) error { return downloadVia(ctx, u, w, route.Proxy, nil) }
	}
	a, err := c.Store.ImportArtifact(ctx, c.name, origin, c.sha, c.packaging, source, func(a workspace.Artifact) (bool, error) {
		return !c.dry, c.authorize(a)
	})
	c.result = a
	return err
}
