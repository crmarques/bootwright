// Package driver implements managed, dedicated Gitea instances using REST v1.
package driver

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

var refused = gitserver.Refused
var missing = errors.New("git.invalid: Gitea resource not found")

var refusal = gitserver.Refusal

type object = map[string]any

type server struct {
	gitserver.Config
	client    *http.Client
	basicUser string
}

func New(c gitserver.Config) gitserver.Server {
	s := server{Config: c}
	u, err := url.Parse(c.URL)
	pool := x509.NewCertPool()
	if err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && c.Token != "" && pool.AppendCertsFromPEM(c.CA) {
		s.client = &http.Client{Timeout: time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return s
}

func (s server) call(ctx context.Context, method, path string, body, out any) error {
	if s.client == nil {
		return refused
	}
	var in io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return refused
		}
		defer clear(data)
		in = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(s.URL, "/")+"/api/v1"+path, in)
	if err != nil {
		return refused
	}
	req.Header.Set("Content-Type", "application/json")
	if s.basicUser != "" {
		req.SetBasicAuth(s.basicUser, s.Token)
	} else {
		req.Header.Set("Authorization", "token "+s.Token)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return gitserver.Unavailable
	}
	defer res.Body.Close()
	if method == "GET" && res.StatusCode == 404 {
		return missing
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return gitserver.RefusedStatus(res.StatusCode)
	}
	if out == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	defer clear(data)
	if err != nil || len(data) >= 1<<20 || json.Unmarshal(data, out) != nil {
		return refused
	}
	return nil
}

// Do not follow pagination links or assume the server honored the page size.
func list[T any](ctx context.Context, s server, path string) ([]T, error) {
	var result []T
	for i := 1; i <= 100; i++ {
		var page []T
		if err := s.call(ctx, "GET", path+"?limit=50&page="+strconv.Itoa(i), nil, &page); err != nil {
			return nil, err
		}
		if page == nil || len(page) > 50 {
			return nil, refused
		}
		if len(page) == 0 {
			return result, nil
		}
		result = append(result, page...)
	}
	return nil, refused
}
