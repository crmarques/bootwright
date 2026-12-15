package providers

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var mediaUnavailable = diagnostics.ErrContentUnavailable
var changedMedia = diagnostics.ErrInitialFieldChanged

type machineMedia struct {
	*runtime
	spec   *api.MachineImageSpec
	source *url.URL
}

func (d machineMedia) TrustSource() string {
	return "Machine image from https://" + d.source.Host + d.source.EscapedPath()
}

func (d machineMedia) fetch(ctx context.Context, out io.Writer) error {
	roots, err := x509.SystemCertPool()
	if err != nil {
		return mediaUnavailable
	}
	if ref := d.spec.TrustBundleRef; ref != "" {
		ca, err := d.secret(ref)
		if err != nil {
			return err
		}
		if !roots.AppendCertsFromPEM(ca["ca.crt"]) {
			return mediaUnavailable
		}
	}
	transport := &http.Transport{DisableCompression: true, TLSHandshakeTimeout: 30 * time.Second, ResponseHeaderTimeout: time.Minute, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 2 * time.Hour, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.User != nil || !strings.EqualFold(req.URL.Host, d.source.Host) || len(via) >= 10 {
			return mediaUnavailable
		}
		req.Header.Del("Referer")
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, d.source.String(), nil)
	if err != nil {
		return mediaUnavailable
	}
	response, err := client.Do(request)
	if err != nil {
		return mediaUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return mediaUnavailable
	}
	n, err := io.Copy(out, response.Body)
	if err != nil || n == 0 {
		return mediaUnavailable
	}
	return nil
}

func (d machineMedia) resolve(ctx context.Context) (string, error) {
	if want := d.spec.SHA256; want != "" {
		if _, _, err := d.store.InstallMedia(workspace.ImageArtifact(want), want); err == nil {
			return want, nil
		}
	}
	hash := sha256.New()
	if err := d.fetch(ctx, hash); err != nil {
		return "", err
	}
	sum := fmt.Sprintf("%x", hash.Sum(nil))
	if d.spec.SHA256 != "" && d.spec.SHA256 != sum {
		return "", mediaUnavailable
	}
	return sum, nil
}

func (d machineMedia) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var o engine.Observation
	sum := r.ApprovedPin
	// A fresh plan with a mutable URL must see the bytes at that URL.
	// A pending or just-completed attempt may only confirm its approved bytes.
	if r.Outcome == "" || r.Outcome == "done" && r.Operation != d.op.ID {
		var err error
		sum, err = d.resolve(ctx)
		if err != nil {
			return o, err
		}
	}
	if len(sum) != 64 || d.spec.SHA256 != "" && sum != d.spec.SHA256 {
		return o, mediaUnavailable
	}
	o.Pin, o.Note = sum, d.TrustSource()+" SHA-256 "+sum
	if r.Request != "" && r.Request != s.Request || r.Identity != "" && r.Identity != sum {
		return o, changedMedia
	}
	if r.Outcome == "" {
		o.State, o.Stopped = "absent", true
		return o, nil
	}
	if _, _, err := d.store.InstallMedia(workspace.ImageArtifact(sum), sum); err != nil {
		// A cache entry can be recreated only from the originally approved bytes.
		if r.Identity != "" {
			return o, mediaUnavailable
		}
		o.State, o.Stopped, o.RetrySafe = "partial", true, true
		return o, nil
	}
	o.State, o.Verified, o.Identity = "present", true, sum
	return o, nil
}
func (d machineMedia) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	sum := r.ApprovedPin
	if len(sum) != 64 || s.Request != r.Request || d.spec.SHA256 != "" && sum != d.spec.SHA256 {
		return mediaUnavailable
	}
	name := workspace.ImageArtifact(sum)
	if _, _, err := d.store.InstallMedia(name, sum); err == nil {
		return nil
	}
	_, err := d.store.ImportArtifact(ctx, name, "https://"+d.source.Host, sum, workspace.Packaging{Format: "binary"}, func(w io.Writer) error { return d.fetch(ctx, w) }, func(a workspace.Artifact) (bool, error) { return a.Digest == sum && a.Size > 0, nil })
	return err
}
