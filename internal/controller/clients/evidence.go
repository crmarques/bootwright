package clients

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const maxEvidenceBytes = 64 << 10

// ToolRecord is one published client's durable identity: what it is and the
// exact publisher bytes it came from. It names no path.
type ToolRecord struct {
	Kind    ToolKind               `json:"kind"`
	SHA256  adapterprotocol.Digest `json:"sha256"`
	Version ToolVersion            `json:"version"`
}

// PackageRecord is one installed provider of a host package requirement: its
// NEVRA and the repository dnf installed it from, when dnf records one.
type PackageRecord struct {
	Package     adapterprotocol.NameText `json:"package"`
	Repository  adapterprotocol.NameText `json:"repository"`
	Requirement adapterprotocol.NameText `json:"requirement"`
}

// Evidence is what this block proved. Area is the shared closure the clients
// were published into, Packages names each installed provider of the
// selected host package requirements, and Retained records that a removal
// keeps the shared prerequisites other contexts on this host may still need.
type Evidence struct {
	Area     adapterprotocol.Digest `json:"area"`
	Libvirt  bool                   `json:"libvirt"`
	Packages []PackageRecord        `json:"packages"`
	Request  adapterprotocol.Digest `json:"request"`
	Retained bool                   `json:"retained"`
	Tools    []ToolRecord           `json:"tools"`
}

func newEvidence(digest, area string, libvirt bool, tools []prerequisites.ToolDefinition, packages []prerequisites.HostPackageEvidence) Evidence {
	evidence := Evidence{Area: adapterprotocol.Digest(area), Libvirt: libvirt, Packages: []PackageRecord{}, Request: adapterprotocol.Digest(digest), Tools: []ToolRecord{}}
	for _, tool := range tools {
		evidence.Tools = append(evidence.Tools, ToolRecord{Kind: ToolKind(tool.Kind), SHA256: adapterprotocol.Digest(tool.Source.SHA256), Version: ToolVersion(tool.Version)})
	}
	slices.SortFunc(evidence.Tools, func(x, y ToolRecord) int {
		if order := strings.Compare(string(x.Kind), string(y.Kind)); order != 0 {
			return order
		}
		return strings.Compare(string(x.Version), string(y.Version))
	})
	for _, installed := range packages {
		evidence.Packages = append(evidence.Packages, PackageRecord{Package: adapterprotocol.NewNameText(installed.Package), Repository: adapterprotocol.NewNameText(installed.Repository), Requirement: adapterprotocol.NewNameText(installed.Requirement)})
	}
	slices.SortFunc(evidence.Packages, func(x, y PackageRecord) int {
		if order := strings.Compare(x.Requirement.Render(), y.Requirement.Render()); order != 0 {
			return order
		}
		return strings.Compare(x.Package.Render(), y.Package.Render())
	})
	evidence.Packages = slices.CompactFunc(evidence.Packages, func(x, y PackageRecord) bool { return x == y })
	return evidence
}

func (e Evidence) encode() (json.RawMessage, error) {
	data, err := json.Marshal(e)
	if err != nil || len(data) > maxEvidenceBytes {
		return nil, clientsEvidenceUnencodable.Fail("the controller prerequisites evidence cannot be encoded", "use a compatible executable")
	}
	return data, nil
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return err
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, maxEvidenceBytes, "controller prerequisites")
	if err != nil {
		return err
	}
	retained := verb == reconciliation.Destroy
	switch {
	case string(evidence.Request) != block.RequestDigest:
		return refuse("controller.state", "the controller prerequisites evidence names another request", "use a compatible executable")
	case evidence.Retained != retained || evidence.Libvirt != request.LibvirtClient:
		return refuse("controller.state", "the controller prerequisites evidence is not the "+string(verb)+" form its block proves", "use a compatible executable")
	case retained && (evidence.Area != "" || len(evidence.Packages) != 0 || len(evidence.Tools) != 0):
		return refuse("controller.state", "the controller prerequisites removal evidence names a closure its removal retains", "use a compatible executable")
	case !retained && evidence.Area == "":
		return refuse("controller.state", "the controller prerequisites evidence names no client area", "use a compatible executable")
	}
	return nil
}

func (Capability) ProvedClients(block reconciliation.Block, proved lifecycle.BlockEvidence) []lifecycle.ProvedClient {
	if proved.State != reconciliation.BlockDone {
		return nil
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](proved.Evidence, maxEvidenceBytes, "controller prerequisites")
	if err != nil || evidence.Retained || string(evidence.Request) != block.RequestDigest {
		return nil
	}
	clients := make([]lifecycle.ProvedClient, 0, len(evidence.Tools))
	for _, tool := range evidence.Tools {
		clients = append(clients, lifecycle.ProvedClient{Kind: string(tool.Kind), Version: string(tool.Version)})
	}
	return clients
}
