package mirrorfill

import (
	"regexp"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactcatalog"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	Kind                 = string(api.ArtifactServer)
	FilesImplementation  = "mirror-files-v1"
	FilesEvidenceVersion = "mirror-files-evidence-v1"
	Family               = infrastructureservices.MirrorFillFamily
	MaxFiles             = 128
)

type Artifact struct {
	Bytes           int64
	Location        string
	SHA256          string
	Source          string
	CatalogArtifact string
}

type Artifacts func(api.Catalog) ([]Artifact, error)

type Identity struct {
	Context     string `json:"context"`
	Environment string `json:"environment"`
	OwnershipID string `json:"ownershipId"`
	Server      string `json:"server"`
}

type File struct {
	Bytes           int64  `json:"bytes"`
	CatalogArtifact string `json:"catalogArtifact,omitempty"`
	CatalogIdentity string `json:"catalogIdentity,omitempty"`
	Path            string `json:"path"`
	SHA256          string `json:"sha256"`
	Source          string `json:"source"`
}

type FilesRequest struct {
	Budgets    FillBudgets           `json:"budgets"`
	Egress     managedservice.Egress `json:"egress"`
	Files      []File                `json:"files"`
	Identity   Identity              `json:"identity"`
	Placement  machine.Placement     `json:"placement"`
	Root       string                `json:"root"`
	ServedRoot string                `json:"servedRoot"`
	Version    string                `json:"version"`
}

type FillBudgets struct {
	ItemSeconds     int `json:"itemSeconds"`
	OverheadSeconds int `json:"overheadSeconds"`
}

func (b FillBudgets) valid() bool { return b.ItemSeconds > 0 && b.OverheadSeconds > 0 }

func (b FillBudgets) bound(count int, unit string) lifecycle.Bound {
	each := time.Duration(b.ItemSeconds) * time.Second
	return lifecycle.Bound{Work: time.Duration(b.OverheadSeconds)*time.Second + time.Duration(count)*each,
		Ceiling: lifecycle.MaxDeadline, Count: count, Unit: unit, Each: each}
}

var (
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (r FilesRequest) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "mirror files") }

func DecodeFilesRequest(data []byte) (FilesRequest, error) {
	request, err := reconciliation.ThawVersion[FilesRequest](data, "mirror files", FilesImplementation)
	if err != nil {
		return FilesRequest{}, err
	}
	if err := request.validate(); err != nil {
		return FilesRequest{}, err
	}
	return request, nil
}

func (r FilesRequest) validate() error {
	invalid := mirrorRequestInvalid.Fail("the frozen mirror files request names a file it could not publish beneath its root", "destroy it with the build that applied it")
	if len(r.Files) == 0 || len(r.Files) > MaxFiles || !r.Budgets.valid() || !managedservice.SafeSegment(r.Identity.Context) ||
		!managedservice.SafeSegment(r.Identity.Server) || !managedservice.SafeSegment(r.Identity.Environment) ||
		!reconciliation.ValidContextOwnershipID(r.Identity.OwnershipID) ||
		r.ServedRoot != artifactserver.ServedRoot(r.Identity.Context, r.Identity.Server) ||
		r.Root != infrastructureservices.OwnedMirrorRoot(r.ServedRoot, r.Identity.Environment, r.Identity.OwnershipID) {
		return invalid
	}
	seen := map[string]bool{}
	for _, file := range r.Files {
		if seen[file.Path] || !safePath(file.Path) || !digestPattern.MatchString(file.SHA256) || file.Bytes < 1 || !file.validSource() {
			return invalid
		}
		seen[file.Path] = true
	}
	return nil
}

func (f File) validSource() bool {
	if f.CatalogArtifact == "" {
		return f.CatalogIdentity == "" && strings.HasPrefix(f.Source, "https://")
	}
	entry := artifactcatalog.Entry{Name: f.CatalogArtifact, OriginURL: f.Source, SHA256: f.SHA256, Size: f.Bytes}
	return entry.Valid() && f.CatalogIdentity == entry.Identity()
}

func safePath(path string) bool {
	segments := strings.Split(path, "/")
	for _, segment := range segments {
		if !segmentPattern.MatchString(segment) || segment == "." || segment == ".." {
			return false
		}
	}
	return len(segments) > 1
}

func (r FilesRequest) SecretReferences() []string { return r.Placement.SecretReferences() }

func FilesContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.infrastructureservices.mirror-fill-v1", FilesImplementation, FilesEvidenceVersion, "explicit-https-route-for-each-publisher-hop", "pinned-catalog-sources", "owned-mirror-directory")
}

func FilesBlockID(environment string) string {
	return reconciliation.BlockIdentity("mirror-files-", environment)
}

func refusedOn(object *diagnostics.ObjectIdentity, stop diagnostics.Stop, message, remediation string) error {
	failure := stop.Fail(message, remediation).(*diagnostics.Failure)
	failure.Diagnostics[0].Object = object
	return failure
}

func refusal(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
