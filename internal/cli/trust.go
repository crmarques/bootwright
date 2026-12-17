package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/crmarques/bootwright/internal/toolpolicy"
)

type trustOptions struct {
	fingerprint, tools, origins               string
	signedList, checksumList, signatureOfList string
	suffix, artifact, release, provider       string
	serverVersion                             string
	remove                                    bool
}

type flagAdder func(*cobra.Command, string, string, func(context.Context) error) *pflag.FlagSet

// The controller trust commands of CONTROLLER-48 to CONTROLLER-51.
func (c *command) trustCommands(trust *cobra.Command, group func(*cobra.Command, string, string) *cobra.Command, add flagAdder, consent func(*pflag.FlagSet)) {
	add(trust, "show", "Show signers, approved downloads, client pairs, release images and revocations", c.trustShow)
	signers := group(trust, "signer", "Declare the signing keys of tool vendors")
	f := add(signers, "add", "Declare a vendor signing key whose full fingerprint you typed (attended only)", c.trustChange)
	f.StringVar(&c.name, "name", "", "Signer name")
	f.StringVar(&c.file, "from-file", "", "ASCII-armored public key file")
	f.StringVar(&c.url, "from-url", "", "Public HTTPS URL of the key")
	f.StringVar(&c.trust.fingerprint, "fingerprint", "", "Full fingerprint that the vendor publishes")
	f.StringVar(&c.trust.tools, "tools", "", "Comma-separated families the signer may approve")
	f.StringVar(&c.trust.origins, "origins", "", "Comma-separated extra hosts that the families' fixed locations redirect to, such as a vendor CDN")
	f.StringVar(&c.trust.signedList, "signed-list", "", "File name of the vendor's signed checksum message")
	f.StringVar(&c.trust.checksumList, "checksum-list", "", "File name of the vendor's checksum list")
	f.StringVar(&c.trust.signatureOfList, "checksum-signature", "", "File name of the detached signature of the checksum list")
	f.StringVar(&c.trust.suffix, "signature-suffix", "", "Suffix of the detached signature of each file, for example .asc")
	f.BoolVar(&c.dry, "dry-run", false, "Preview without changing anything")
	f = add(signers, "remove", "Remove a signer and its key file", c.trustChange)
	f.StringVar(&c.name, "name", "", "Signer name")
	consent(f)
	f = add(trust, "approve", "Approve or withdraw the SHA-256 of one exact vendor download", c.trustChange)
	f.StringVar(&c.trust.artifact, "artifact", "", "Artifact name: family and full version")
	f.StringVar(&c.sha, "sha256", "", "SHA-256 that the vendor publishes")
	f.StringVar(&c.url, "from-url", "", "Download the file to show its SHA-256 (attended only)")
	f.BoolVar(&c.trust.remove, "remove", false, "Withdraw the approval of the artifact")
	consent(f)
	f = add(trust, "revoke", "Revoke the SHA-256 of bytes that must never be used, or undo a revocation", c.trustChange)
	f.StringVar(&c.sha, "sha256", "", "SHA-256 of the bytes")
	f.BoolVar(&c.trust.remove, "remove", false, "Undo the revocation (attended only)")
	consent(f)
	clients := group(trust, "client", "Approve client pairs of running clusters and providers")
	for _, verb := range []string{"set", "remove"} {
		summary := "Approve the client pair of a running cluster or the virtctl of a MachineProvider"
		if verb == "remove" {
			summary = "Remove a client pair approval"
		}
		f = add(clients, verb, summary, c.trustChange)
		f.StringVar(&c.trust.release, "release", "", "Verified OpenShift release version")
		f.StringVar(&c.trust.provider, "provider", "", "MachineProvider name")
		if verb == "set" {
			f.StringVar(&c.version, "version", "", "Full version of the client artifact")
			f.StringVar(&c.sha, "sha256", "", "SHA-256 of the client artifact")
			f.StringVar(&c.trust.serverVersion, "server-version", "", "Version that the virtualization host reports")
		}
		consent(f)
	}
	images := group(trust, "release-image", "Approve release images for FIPS installer extraction")
	for _, verb := range []string{"set", "remove"} {
		summary := "Approve the release image digest of one exact OpenShift version"
		if verb == "remove" {
			summary = "Remove a release image approval"
		}
		f = add(images, verb, summary, c.trustChange)
		f.StringVar(&c.version, "version", "", "Exact OpenShift version")
		if verb == "set" {
			f.StringVar(&c.sha, "sha256", "", "SHA-256 of the release image")
		}
		consent(f)
	}
}

var unattended = errors.New("cli.not-confirmed: this command is attended only; run it at a terminal with text output and type the acceptance id")

// attended reports a command or flag that CLI-31 names for controller trust.
func (c *command) attended() bool {
	switch c.path {
	case "controller trust signer add":
		return true
	case "controller trust approve":
		return c.url != ""
	case "controller trust revoke":
		return c.trust.remove
	}
	return false
}

// checkTrust refuses a malformed controller trust command before sudo runs.
func (c *command) checkTrust(cmd *cobra.Command) error {
	c.sha = strings.ToLower(c.sha)
	if c.sha != "" && !toolpolicy.ValidDigest(c.sha) {
		return invalid("--sha256 takes 64 hex digits")
	}
	t := c.trust
	switch c.path {
	case "controller trust signer add":
		if !toolpolicy.ValidSignerName(c.name) {
			return invalid("--name takes 1 to 63 lower-case letters, digits and -, starting with a letter")
		}
		if !oneOf(c.file, c.url) {
			return invalid("choose exactly one of --from-file or --from-url")
		}
		if t.tools == "" {
			return invalid("required: --tools")
		}
		if t.signatureOfList != "" && t.checksumList == "" || !oneOf(t.signedList, t.checksumList, t.suffix) || t.checksumList != "" && t.signatureOfList == "" {
			return invalid("choose exactly one layout: --signed-list, --checksum-list with --checksum-signature, or --signature-suffix")
		}
		if c.dry && c.url != "" {
			return invalid("--from-url downloads the key; preview with --from-file")
		}
		if _, ok := toolpolicy.NormalizeFingerprint(t.fingerprint); !ok {
			_, err := toolpolicy.MatchFingerprint(t.fingerprint, toolpolicy.Key{})
			return err
		}
	case "controller trust signer remove":
		if c.name == "" {
			return invalid("required: --name")
		}
	case "controller trust approve":
		family, _, ok := toolpolicy.SplitArtifact(t.artifact)
		if !ok || !toolpolicy.Signable(family) {
			return invalid("--artifact takes one of the families " + strings.Join(toolpolicy.Families(), ", ") + " and a full version, for example helm-4.3.10")
		}
		if n := len(slices.DeleteFunc([]bool{c.sha != "", c.url != "", t.remove}, func(b bool) bool { return !b })); n != 1 {
			return invalid("choose exactly one of --sha256, --from-url or --remove")
		}
		if c.url != "" && c.dry {
			return invalid("--from-url downloads the file; preview with --sha256")
		}
	case "controller trust revoke":
		if c.sha == "" {
			return invalid("required: --sha256")
		}
	case "controller trust client set", "controller trust client remove":
		if !oneOf(t.release, t.provider) {
			return invalid("choose exactly one of --release or --provider")
		}
		if c.path == "controller trust client set" {
			if c.version == "" || c.sha == "" {
				return invalid("required: --version, --sha256")
			}
			if (t.provider != "") != (t.serverVersion != "") {
				return invalid("--provider requires --server-version, and --release takes none")
			}
		}
	case "controller trust release-image set", "controller trust release-image remove":
		if c.version == "" || c.path == "controller trust release-image set" && c.sha == "" {
			return invalid("required: --version and, to set, --sha256")
		}
	}
	if c.attended() {
		if c.yes {
			return invalid("this command is attended only and takes no --yes")
		}
		if !c.dry && !c.terminal() {
			return unattended
		}
	}
	return nil
}

type signerView struct {
	Name        string         `json:"name"`
	Fingerprint string         `json:"fingerprint"`
	Tools       []string       `json:"tools"`
	Origins     []string       `json:"origins"`
	Layout      map[string]any `json:"layout"`
	KeyFile     string         `json:"keyFile"`
	Key         string         `json:"key"`
	KeyProblem  string         `json:"keyProblem,omitempty"`
	UserIDs     []string       `json:"userIds,omitempty"`
	Created     time.Time      `json:"created,omitzero"`
	Expires     time.Time      `json:"expires,omitzero"`
}

type trustView struct {
	File                 string                       `json:"file"`
	SHA256               string                       `json:"sha256,omitempty"`
	Signers              []signerView                 `json:"signers"`
	Downloads            map[string]string            `json:"downloads"`
	RunningClients       map[string]toolpolicy.Client `json:"runningClients"`
	Virtualization       map[string]toolpolicy.Client `json:"virtualization"`
	ReleaseImages        map[string]string            `json:"releaseImages"`
	ReleaseSigner        string                       `json:"releaseImageSigner,omitempty"`
	ReleaseSignerProblem string                       `json:"releaseImageSignerProblem,omitempty"`
	Revoked              []string                     `json:"revoked"`
}

func orEmpty[V any](m map[string]V) map[string]V {
	if m == nil {
		return map[string]V{}
	}
	return m
}

// trustShow reads only and never prints key material (CONTROLLER-50).
func (c *command) trustShow(ctx context.Context) error {
	p, err := toolpolicy.Read()
	if err != nil {
		return err
	}
	view := trustView{
		File: toolpolicy.Root + "/" + toolpolicy.File, SHA256: p.Digest(), Signers: []signerView{},
		Downloads: orEmpty(p.Downloads), RunningClients: orEmpty(p.RunningClients), Virtualization: orEmpty(p.Virtualization),
		ReleaseImages: orEmpty(p.ReleaseImages), Revoked: slices.Clone(p.Revoked),
	}
	if view.Revoked == nil {
		view.Revoked = []string{}
	}
	// A signer's scope is per family and host, never per version, so any
	// version answers for all (CONTROLLER-40 step 3).
	if name, _, ok := p.ReleaseSigner("0.0.0"); ok {
		if problem := p.KeyProblem(name); problem != "" {
			view.ReleaseSignerProblem = "signer " + name + " is unusable because " + problem
		} else {
			view.ReleaseSigner = name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Signers)) {
		s := p.Signers[name]
		k, state := toolpolicy.Status(ctx, p.Key(name), s.Fingerprint)
		view.Signers = append(view.Signers, signerView{
			Name: name, Fingerprint: s.Fingerprint, Tools: s.Tools, Origins: s.Origins, Layout: s.LayoutValue(),
			KeyFile: s.KeyFile, Key: state, KeyProblem: p.KeyProblem(name), UserIDs: k.UserIDs, Created: k.Created, Expires: k.Expires,
		})
	}
	c.result = view
	return ctx.Err()
}
