package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/toolpolicy"
)

type keyChange struct {
	Action      string `json:"action"`
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
	SHA256      string `json:"sha256,omitempty"`
	Problem     string `json:"problem,omitempty"`
}

// trustChange is what a controller trust command shows before it writes
// (CONTROLLER-48): the diff of tools.json from the digest it read, each key
// file it adds or removes, and the changes that are new approvals.
type trustChange struct {
	File         string                `json:"file"`
	SHA256       string                `json:"sha256,omitempty"`
	Diff         []string              `json:"diff"`
	Keys         []keyChange           `json:"keys,omitempty"`
	NewApprovals []toolpolicy.Approval `json:"newApprovals,omitempty"`
	Warning      string                `json:"warning,omitempty"`
}

// trustEdit is one command's change of the policy it read.
type trustEdit struct {
	next    toolpolicy.Policy
	signer  string
	key     []byte
	drop    bool
	effects []map[string]any
	warning string
}

var objectBusy = errors.New("safety.object-busy: " + toolpolicy.Root + "/" + toolpolicy.File + " or a signer key changed, or another controller trust command is writing them; review the change again")

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func keyName(signer string) string { return toolpolicy.SignerDir + "/" + signer + ".asc" }

// trustChange reads tools.json, shows the change, asks, and writes it only
// when tools.json and its keys still have the bytes the change was made from.
func (c *command) trustChange(ctx context.Context) error {
	current, data, err := toolpolicy.Current()
	if err != nil {
		return err
	}
	edit, err := c.trustEdit(ctx, current)
	if err != nil {
		return err
	}
	if err = edit.next.Validate(); err != nil {
		return invalid(err.Error())
	}
	encoded, err := toolpolicy.Encode(edit.next)
	if err != nil {
		return err
	}
	change := trustChange{File: toolpolicy.Root + "/" + toolpolicy.File, SHA256: current.Digest(), Diff: toolpolicy.Diff(data, encoded), Warning: edit.warning}
	keyChanged := edit.key != nil && !bytes.Equal(edit.key, current.Key(edit.signer))
	if keyChanged {
		action := "add"
		if _, declared := current.Signers[edit.signer]; declared {
			action = "replace"
		}
		change.Keys = append(change.Keys, keyChange{action, toolpolicy.KeyFile(edit.signer), edit.next.Signers[edit.signer].Fingerprint, digestOf(edit.key), current.KeyProblem(edit.signer)})
	}
	if edit.drop {
		old := current.Signers[edit.signer]
		removed := keyChange{Action: "remove", Path: old.KeyFile, Fingerprint: old.Fingerprint, Problem: current.KeyProblem(edit.signer)}
		if key := current.Key(edit.signer); key != nil {
			removed.SHA256 = digestOf(key)
		}
		change.Keys = append(change.Keys, removed)
	}
	change.NewApprovals = toolpolicy.NewApprovals(current, edit.next)
	if bytes.Equal(encoded, data) && !keyChanged && !edit.drop {
		c.result = map[string]string{"message": "Nothing to do."}
		return nil
	}
	preview := map[string]any{"change": change}
	if c.attended() {
		err = c.sensitive("controller", c.path, nil, nil, edit.effects, preview)
	} else {
		err = c.authorize(preview)
	}
	if err != nil || c.dry {
		return err
	}
	// The controller lock is held only from confirmation to the end of the
	// write, never while the operator reads the change (CONTROLLER-48).
	finish, err := c.lockForWrite(ctx)
	if err != nil {
		return err
	}
	return finish(c.writeTrust(ctx, current, edit, encoded, keyChanged))
}

func (c *command) lockForWrite(ctx context.Context) (func(error) error, error) {
	switch {
	case c.enterWrite != nil:
		return c.enterWrite(ctx)
	case c.trustLock != nil:
		return c.trustLock(ctx)
	}
	return func(err error) error { return err }, nil
}

func (c *command) writeTrust(ctx context.Context, read toolpolicy.Policy, edit trustEdit, encoded []byte, keyChanged bool) error {
	release, err := protected.Lock()
	if errors.Is(err, protected.ErrBusy) {
		return objectBusy
	}
	if err != nil {
		return diagnostics.ErrContentUnavailable.Detail(toolpolicy.Root + " is missing or unsafe")
	}
	defer release()
	again, _, err := toolpolicy.Current()
	if err != nil {
		return err
	}
	if again.Digest() != read.Digest() || !slices.Equal(slices.Sorted(maps.Keys(again.Signers)), slices.Sorted(maps.Keys(read.Signers))) {
		return objectBusy
	}
	for name := range read.Signers {
		if !bytes.Equal(again.Key(name), read.Key(name)) || again.KeyProblem(name) != read.KeyProblem(name) {
			return objectBusy
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	previous := read.Key(edit.signer)
	restore := func() error {
		if previous == nil {
			return protected.RemoveInput(keyName(edit.signer))
		}
		return replaceInput(context.WithoutCancel(ctx), keyName(edit.signer), previous)
	}
	if keyChanged {
		// An unusable file may be unsafe, so it is never the template of the
		// owner and mode of its replacement (CONTROLLER-48).
		if read.KeyProblem(edit.signer) != "" {
			if err = protected.RemoveInput(keyName(edit.signer)); err != nil {
				return err
			}
		}
		if err = replaceInput(ctx, keyName(edit.signer), edit.key); err != nil {
			return errors.Join(err, restore())
		}
	}
	checked, err := toolpolicy.Check(encoded)
	if err == nil && keyChanged && checked.KeyProblem(edit.signer) != "" {
		err = diagnostics.ErrContentUnavailable.Detail("the new key of signer " + edit.signer + " cannot be read back: " + checked.KeyProblem(edit.signer))
	}
	if err == nil {
		err = replaceInput(ctx, toolpolicy.File, encoded)
	}
	var unsynced *nativefs.UnsyncedError
	if errors.As(err, &unsynced) {
		// The rename happened: the new tools.json names the new key.
		if edit.drop {
			err = errors.Join(err, protected.RemoveInput(keyName(edit.signer)))
		}
		return diagnostics.ErrContentUnavailable.Detailf("%s was replaced but its directory could not be synced; run bootwright controller trust show to check it: %w", toolpolicy.Root+"/"+toolpolicy.File, err)
	}
	if err != nil {
		if keyChanged {
			err = errors.Join(err, restore())
		}
		return err
	}
	if edit.drop {
		return protected.RemoveInput(keyName(edit.signer))
	}
	return nil
}

// replaceInput is protected.ReplaceInput; tests inject a failed sync.
var replaceInput = protected.ReplaceInput

func (c *command) trustEdit(ctx context.Context, current toolpolicy.Policy) (trustEdit, error) {
	edit := trustEdit{next: current.Clone()}
	p := &edit.next
	t := c.trust
	switch c.path {
	case "controller trust signer add":
		return c.addSigner(ctx, current)
	case "controller trust signer remove":
		if _, ok := current.Signers[c.name]; !ok {
			return edit, invalid("no signer " + c.name + " is declared")
		}
		delete(p.Signers, c.name)
		edit.signer, edit.drop = c.name, true
	case "controller trust approve":
		switch {
		case t.remove:
			if _, ok := current.Downloads[t.artifact]; !ok {
				return edit, invalid("downloads holds no approval of " + t.artifact)
			}
			delete(p.Downloads, t.artifact)
			return edit, nil
		case c.url != "":
			hash, size, source, err := c.measure(ctx)
			if err != nil {
				return edit, err
			}
			c.sha = hash
			effect := map[string]any{"class": "trust", "artifact": t.artifact, "sha256": hash, "size": size, "source": source}
			family, version, _ := toolpolicy.SplitArtifact(t.artifact)
			vendor, _ := toolpolicy.VendorURL(family, version)
			if host := toolpolicy.Host(c.url); host != toolpolicy.Host(vendor) {
				edit.warning = "The file came from " + host + ", not from " + toolpolicy.Host(vendor) + ", the vendor location of " + t.artifact + ". Approve its SHA-256 only after comparing it with the one the vendor publishes."
				effect["warning"] = edit.warning
			}
			edit.effects = []map[string]any{effect}
		}
		if current.IsRevoked(c.sha) {
			return edit, invalid("revoked holds " + c.sha + "; it cannot be approved")
		}
		p.Downloads = setKey(p.Downloads, t.artifact, c.sha)
	case "controller trust revoke":
		if t.remove {
			if !current.IsRevoked(c.sha) {
				return edit, invalid("revoked does not hold " + c.sha)
			}
			p.Revoked = slices.DeleteFunc(p.Revoked, func(h string) bool { return h == c.sha })
			edit.warning = "The bytes with this SHA-256 become usable again through every approval, signature, pin and catalog artifact that names them. Undo a revocation only after its reason is resolved."
			edit.effects = []map[string]any{{"class": "trust", "unrevoke": c.sha, "warning": edit.warning}}
			return edit, nil
		}
		if !current.IsRevoked(c.sha) {
			p.Revoked = append(p.Revoked, c.sha)
			slices.Sort(p.Revoked)
		}
	case "controller trust client set":
		if t.release != "" {
			p.RunningClients = setKey(p.RunningClients, t.release, toolpolicy.Client{Version: c.version, SHA256: c.sha})
		} else {
			p.Virtualization = setKey(p.Virtualization, t.provider, toolpolicy.Client{Version: c.version, SHA256: c.sha, ServerVersion: t.serverVersion})
		}
	case "controller trust client remove":
		target, key := &p.RunningClients, t.release
		if t.provider != "" {
			target, key = &p.Virtualization, t.provider
		}
		if _, ok := (*target)[key]; !ok {
			return edit, invalid("no client pair of " + key + " is approved")
		}
		delete(*target, key)
	case "controller trust release-image set":
		p.ReleaseImages = setKey(p.ReleaseImages, c.version, c.sha)
	case "controller trust release-image remove":
		if _, ok := current.ReleaseImages[c.version]; !ok {
			return edit, invalid("no release image of " + c.version + " is approved")
		}
		delete(p.ReleaseImages, c.version)
	}
	return edit, nil
}

func setKey[V any](m map[string]V, key string, value V) map[string]V {
	if m == nil {
		m = map[string]V{}
	}
	m[key] = value
	return m
}

func splitList(list string) []string {
	var out []string
	for item := range strings.SplitSeq(list, ",") {
		if item = strings.TrimSpace(item); item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.Sort(out)
	return out
}

// addSigner inspects the one key and requires the typed fingerprint to equal
// its own before the signer enters the policy (CONTROLLER-49).
func (c *command) addSigner(ctx context.Context, current toolpolicy.Policy) (trustEdit, error) {
	t := c.trust
	s := toolpolicy.Signer{KeyFile: toolpolicy.KeyFile(c.name), Tools: splitList(t.tools), Origins: splitList(t.origins)}
	for _, host := range s.Origins {
		if !toolpolicy.ValidHost(host) {
			return trustEdit{}, invalid("--origins takes lower-case host names without a port, such as cdn.example.com; " + host + " is not one")
		}
	}
	for _, family := range s.Tools {
		if !toolpolicy.Signable(family) {
			return trustEdit{}, invalid("--tools takes the families " + strings.Join(toolpolicy.Families(), ", "))
		}
		if origin := toolpolicy.Origin(family); !slices.Contains(s.Origins, origin) {
			s.Origins = append(s.Origins, origin)
		}
	}
	slices.Sort(s.Origins)
	switch {
	case t.signedList != "":
		s.SignedList = &toolpolicy.SignedList{File: t.signedList}
	case t.checksumList != "":
		s.ChecksumList = &toolpolicy.ChecksumList{File: t.checksumList, Signature: t.signatureOfList}
	default:
		s.PerFile = &toolpolicy.PerFile{Suffix: t.suffix}
	}
	raw, err := c.readKey(ctx)
	if err != nil {
		return trustEdit{}, err
	}
	key, err := toolpolicy.KeyBlock(raw)
	if err != nil {
		return trustEdit{}, err
	}
	k, err := toolpolicy.Inspect(ctx, key)
	if err != nil {
		return trustEdit{}, err
	}
	if s.Fingerprint, err = toolpolicy.MatchFingerprint(t.fingerprint, k); err != nil {
		return trustEdit{}, err
	}
	if other, _, ok := current.SignerByFingerprint(s.Fingerprint); ok && other != c.name {
		return trustEdit{}, invalid("signer " + other + " already declares this fingerprint")
	}
	edit := trustEdit{next: current.Clone(), signer: c.name, key: key}
	edit.next.Signers = setKey(edit.next.Signers, c.name, s)
	effect := map[string]any{"class": "trust", "object": "signer/" + c.name, "fingerprint": s.Fingerprint, "algorithm": k.Algorithm,
		"created": k.Created, "tools": s.Tools, "origins": s.Origins, "layout": s.LayoutValue(), "keySHA256": digestOf(key)}
	if len(k.UserIDs) > 0 {
		effect["userIds"] = k.UserIDs
	}
	if !k.Expires.IsZero() {
		effect["expires"] = k.Expires
	}
	if old, declared := current.Signers[c.name]; declared {
		effect["currentKey"], edit.warning = replacedKey(ctx, current, c.name, old, s.Fingerprint)
		if edit.warning != "" {
			effect["warning"] = edit.warning
		}
	}
	edit.effects = []map[string]any{effect}
	return edit, nil
}

// replacedKey describes the key that signer add replaces (CONTROLLER-49).
// A copy of the same key that drops a revocation the current file records
// would make the key usable again, so the operator is warned as by
// controller trust revoke --remove.
func replacedKey(ctx context.Context, current toolpolicy.Policy, name string, old toolpolicy.Signer, fpr string) (map[string]any, string) {
	k, state := toolpolicy.Status(ctx, current.Key(name), old.Fingerprint)
	view := map[string]any{"fingerprint": old.Fingerprint, "state": state}
	if problem := current.KeyProblem(name); problem != "" {
		view["problem"] = problem
	}
	if !k.Created.IsZero() {
		view["created"] = k.Created
	}
	if !k.Expires.IsZero() {
		view["expires"] = k.Expires
	}
	if state == toolpolicy.KeyRevoked && old.Fingerprint == fpr {
		return view, "The current key file of signer " + name + " records that this key is revoked, and the new copy does not. The key becomes usable again for every download in the signer's scope. Replace it only after the vendor confirms that the key is not revoked."
	}
	return view, ""
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, diagnostics.ErrSignerKeyRefused.Detail("the key is larger than 64 KiB")
	}
	return b.Buffer.Write(p)
}

func (c *command) readKey(ctx context.Context) ([]byte, error) {
	if c.file != "" {
		return c.Reader.ReadFile(ctx, c.file, toolpolicy.MaxKeySize)
	}
	u, err := artifactURL(c.url, false)
	if err != nil {
		return nil, err
	}
	route, err := c.ambientRoute()
	if err != nil {
		return nil, err
	}
	buf := &boundedBuffer{limit: toolpolicy.MaxKeySize}
	if err = downloadVia(ctx, u, buf, route.Proxy, trustDownloadCA); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// trustDownloadCA extends system trust for the --from-url downloads of the
// trust commands. Only tests set it.
var trustDownloadCA []byte

type counter struct{ n int64 }

func (w *counter) Write(p []byte) (int, error) { w.n += int64(len(p)); return len(p), nil }

// measure downloads the whole file over verified TLS and keeps only its
// SHA-256 and size (CONTROLLER-50).
func (c *command) measure(ctx context.Context) (string, int64, string, error) {
	u, err := artifactURL(c.url, false)
	if err != nil {
		return "", 0, "", err
	}
	route, err := c.ambientRoute()
	if err != nil {
		return "", 0, "", err
	}
	hash, size := sha256.New(), &counter{}
	if err = downloadVia(ctx, u, io.MultiWriter(hash, size), route.Proxy, trustDownloadCA); err != nil {
		return "", 0, "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), size.n, u.Host + u.EscapedPath(), nil
}
