package providers

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

type gitServer struct {
	*runtime
	spec *api.GitServerSpec
}
type gitAccess struct {
	base           string
	namespace      string
	reader, writer workspace.HTTPSRemote
	pins           map[string]string
}

func gitLogin(parts map[string][]byte, ca []byte) (workspace.HTTPSRemote, error) {
	r := workspace.HTTPSRemote{User: parts["username"], Password: parts["password"], CA: ca}
	if token := parts["token"]; len(token) > 0 {
		r.User = []byte("git")
		r.Password = token
	}
	if len(r.User) == 0 || len(r.Password) == 0 {
		return r, services.PendingCredential
	}
	return r, nil
}

type gitUse uint8

const (
	fetchGit gitUse = iota
	publishGit
	repairManagedReader
)

func (g gitServer) accessGit() (gitAccess, error)    { return g.resolveGit(publishGit) }
func (g gitServer) readerAccess() (gitAccess, error) { return g.resolveGit(fetchGit) }
func (g gitServer) resolveGit(use gitUse) (gitAccess, error) {
	writable := use == publishGit
	var result gitAccess
	if g.spec.Managed != nil {
		a, err := g.managedBase()
		if err != nil || use == repairManagedReader {
			return a, err
		}
		p := g.grants()
		a.reader, err = p.login("reader", a.reader.CA)
		if err != nil {
			return gitAccess{}, err
		}
		if writable {
			a.writer, err = p.login("writer", a.reader.CA)
			if err != nil {
				return gitAccess{}, err
			}
			if bytes.Equal(a.reader.Password, a.writer.Password) {
				return gitAccess{}, grantRefused
			}
		}
		return a, nil
	}
	if use == repairManagedReader {
		return gitAccess{}, grantRefused
	}
	ext := g.spec.External
	result.base = ext.URL
	read, write, trust := ext.ReadCredentialsRef, ext.WriteCredentialsRef, ext.TrustBundleRef
	result.pins = map[string]string{}
	var ca []byte
	if trust != "" {
		parts, err := g.secret(trust)
		if err != nil {
			return result, err
		}
		ca = parts["ca.crt"]
		if !x509.NewCertPool().AppendCertsFromPEM(ca) {
			return result, services.PendingCredential
		}
		result.pins[trust] = g.op.SecretVersions[trust]
	}
	for _, item := range []struct {
		name string
		dst  *workspace.HTTPSRemote
	}{{read, &result.reader}, {write, &result.writer}} {
		if !writable && item.dst == &result.writer {
			continue
		}
		if item.name == "" {
			return result, services.PendingCredential
		}
		parts, err := g.secret(item.name)
		if err != nil {
			return result, err
		}
		*item.dst, err = gitLogin(parts, ca)
		if err != nil {
			return result, err
		}
		result.pins[item.name] = g.op.SecretVersions[item.name]
	}
	if bytes.Equal(result.reader.Password, result.writer.Password) {
		return result, errors.New("git.invalid: shared controller grant")
	}
	return result, nil
}

func (g gitServer) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if g.spec.Managed != nil {
		return g.configure(ctx, false)
	}
	access, err := g.accessGit()
	if err != nil {
		return engine.Observation{}, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(access.reader.CA) > 0 {
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(access.reader.CA) {
			return engine.Observation{}, services.PendingCredential
		}
	}
	transport := &http.Transport{TLSClientConfig: conf, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, access.base, nil)
	if err != nil {
		return engine.Observation{}, workspace.RemoteUnavailable
	}
	client := http.Client{Timeout: 20 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return engine.Observation{}, workspace.RemoteUnavailable
	}
	res.Body.Close()
	if res.TLS == nil || len(res.TLS.VerifiedChains) == 0 || res.StatusCode >= 400 && res.StatusCode != 401 && res.StatusCode != 403 {
		return engine.Observation{}, workspace.RemoteUnavailable
	}
	return engine.Observation{State: "present", Verified: true, Refresh: true, Identity: access.base, Pin: access.base, Note: "TLS endpoint verified. Project access is checked per repository."}, nil
}

func (g gitServer) Act(ctx context.Context, _ plan.Step, r engine.Record) error {
	if g.spec.Managed == nil {
		return grantRefused
	}
	a, err := g.managedBase()
	if err != nil || digest(a.pins) != r.ApprovedPin {
		return reviewRequired
	}
	_, err = g.configure(ctx, true)
	return err
}

func (a gitAccess) project(spec *api.GitRepositorySpec) (gitAccess, error) {
	if a.namespace != "" && !strings.HasPrefix(spec.Project, a.namespace+"/") {
		return a, errors.New("git.invalid: project outside namespace")
	}
	endpoint := strings.TrimSuffix(a.base, "/") + "/" + strings.TrimSuffix(spec.Project, ".git") + ".git"
	a.reader.URL, a.writer.URL = endpoint, endpoint
	a.reader.Branch, a.writer.Branch = spec.Branch, spec.Branch
	return a, nil
}
