package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

type ExternalBackup struct {
	Service   string    `yaml:"service" json:"service"`
	Reference string    `yaml:"reference" json:"reference"`
	Captured  time.Time `yaml:"capturedAt" json:"capturedAt"`
	Location  string    `yaml:"location" json:"location"`
}
type CopyReceipt struct {
	ID       string    `yaml:"pointId" json:"pointId"`
	Location string    `yaml:"location" json:"location"`
	Copied   time.Time `yaml:"copiedAt" json:"copiedAt"`
	Verified time.Time `yaml:"verifiedAt" json:"verifiedAt"`
	File     string    `yaml:"file" json:"-"`
}
type Rehearsal struct {
	ID        string    `yaml:"pointId" json:"pointId"`
	Tested    time.Time `yaml:"testedAt" json:"testedAt"`
	Duration  int       `yaml:"durationSeconds" json:"durationSeconds"`
	Result    string    `yaml:"result" json:"result"`
	Recovered string    `yaml:"lastRecoveredChange" json:"lastRecoveredChange"`
	Gaps      []string  `yaml:"gaps" json:"gaps,omitempty"`
}
type Evidence struct {
	Backups   []ExternalBackup `yaml:"backups"`
	Copy      *CopyReceipt     `yaml:"copy"`
	Rehearsal *Rehearsal       `yaml:"rehearsal"`
	retrieved []byte
}

type PriorPoint struct {
	Gaps          []string     `json:"gaps,omitempty"`
	KeyringSHA256 string       `json:"keyringSHA256,omitempty"`
	SHA256        string       `json:"sha256"`
	Captured      time.Time    `json:"capturedAt"`
	Copy          *CopyReceipt `json:"copy,omitempty"`
	Rehearsal     *Rehearsal   `json:"rehearsal,omitempty"`
}

var incomplete = diagnostics.ErrRecoveryIncomplete.Detail("invalid recovery evidence")

func ParseEvidence(data []byte, read func(string) ([]byte, error)) (Evidence, error) {
	var e Evidence
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if dec.Decode(&e) != nil || dec.Decode(new(any)) != io.EOF {
		return Evidence{}, incomplete
	}
	if e.Copy != nil {
		if e.Copy.File == "" {
			return Evidence{}, incomplete
		}
		raw, err := read(e.Copy.File)
		if err != nil {
			return Evidence{}, incomplete
		}
		e.retrieved = raw
		e.Copy.File = ""
	}
	return e, nil
}

func location(s string) bool {
	u, err := url.Parse(s)
	return err == nil && s != "" && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "?#@\r\n") && u.User == nil && u.Opaque == ""
}

func validTime(t time.Time) bool {
	return !t.IsZero() && t.Location() == time.UTC && !t.After(time.Now())
}

// No receipt can advance coverage for the point being created. A retrieved
// archive must match its prior digest, authenticated identity and owner.
func (c Context) history(ctx context.Context, pass []byte, e Evidence) (map[string]PriorPoint, error) {
	status, err := c.BackupStatus(ctx)
	if err != nil {
		return nil, err
	}
	prior := map[string]PriorPoint{}
	maps.Copy(prior, status.Point.Previous)
	if p := status.Point; p.ID != "" {
		prior[p.ID] = PriorPoint{SHA256: status.SHA256, Captured: p.Created}
	}
	seen := map[string]bool{}
	for _, b := range e.Backups {
		if seen[b.Service] || !location(b.Service) || !location(b.Reference) || !location(b.Location) || !validTime(b.Captured) {
			return nil, incomplete
		}
		seen[b.Service] = true
	}
	if r := e.Copy; r != nil {
		p, ok := prior[r.ID]
		if !ok || !validTime(r.Copied) || !validTime(r.Verified) || r.Copied.Before(p.Captured) || r.Verified.Before(r.Copied) || !location(r.Location) || p.SHA256 != fmt.Sprintf("%x", sha256.Sum256(e.retrieved)) {
			return nil, incomplete
		}
		a, err := decryptArchive(e.retrieved, pass)
		if err != nil || a.Point.ID != r.ID || a.Point.Owner != c.ID || a.Point.Name != c.Name {
			return nil, incomplete
		}
		if p.Copy != nil && (p.Copy.Verified.After(r.Verified) || p.Copy.Verified.Equal(r.Verified) && !reflect.DeepEqual(p.Copy, r)) {
			return nil, incomplete
		}
		p.Gaps = a.Point.Gaps
		p.KeyringSHA256 = fmt.Sprintf("%x", sha256.Sum256(a.Keyring))
		p.Copy = r
		prior[r.ID] = p
	}
	if r := e.Rehearsal; r != nil {
		p, ok := prior[r.ID]
		if !ok || p.Copy == nil || !validTime(r.Tested) || r.Tested.Before(p.Copy.Verified) || r.Duration <= 0 || r.Result != "passed" && r.Result != "failed" || strings.TrimSpace(r.Recovered) == "" || r.Result == "passed" && (len(r.Gaps) > 0 || len(p.Gaps) > 0) || p.Rehearsal != nil && (r.Tested.Before(p.Rehearsal.Tested) || r.Tested.Equal(p.Rehearsal.Tested) && !reflect.DeepEqual(p.Rehearsal, r)) {
			return nil, incomplete
		}
		p.Rehearsal = r
		prior[r.ID] = p
	}
	return prior, nil
}

// A copy receipt counts only after authenticated retrieval of the exact
// encrypted keyring. A newer local version invalidates the receipt.
func (c Context) VerifiedKeyring(ctx context.Context, point string) bool {
	status, err := c.BackupStatus(ctx)
	if err != nil || point == "" {
		return false
	}
	prior := status.Point.Previous[point]
	if prior.Copy == nil || prior.Copy.ID != point {
		return false
	}
	key, envelope, err := c.sealed()
	defer clear(key)
	return err == nil && prior.KeyringSHA256 == fmt.Sprintf("%x", sha256.Sum256(envelope))
}
