// Package keyring holds the secret values of one context: what a value consists of, which one fits its declaration,
// how it is generated, and the encrypted form of all of them. It reads and writes no file.
package keyring

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
)

// Who gave a value. Any other text in Value.From is the unit that gave it.
const (
	Operator  = "operator"
	Generated = "generated"
)

// Value is what the keyring holds under one name.
type Value struct {
	Type    string            `json:"type"`
	From    string            `json:"from"`
	Since   time.Time         `json:"since"`
	Expires time.Time         `json:"expires,omitzero"`
	Parts   map[string][]byte `json:"parts"`
}

// Ring maps a name to its value. The names are those of specs/trust/secrets.md, for example `Secret/registry-login` or
// `KubernetesCluster/hub/kubeconfig`.
type Ring map[string]Value

// Name is the name of the value of a declared Secret.
func Name(secret string) string { return "Secret/" + secret }

// Spec is the effective `spec` of a Secret, with its defaults.
type Spec struct {
	Type     string    `json:"type"`
	Parts    []string  `json:"parts"`
	Generate *Generate `json:"generate"`
}

// Generate says how Bootwright makes the value.
type Generate struct {
	Bytes         int      `json:"bytes"`
	Username      string   `json:"username"`
	Authority     bool     `json:"authority"`
	IssuerRef     string   `json:"issuerRef"`
	CommonName    string   `json:"commonName"`
	DNSNames      []string `json:"dnsNames"`
	IPAddresses   []string `json:"ipAddresses"`
	ValidityDays  int      `json:"validityDays"`
	AuthorityRefs []string `json:"authorityRefs"`
	KeyType       string   `json:"keyType"`
	Comment       string   `json:"comment"`
}

// ParseSpec takes the `spec` of a validated Secret object.
func ParseSpec(spec map[string]any) (Spec, error) {
	var s Spec
	data, err := json.Marshal(spec)
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return s, dec.Decode(&s)
}

type part struct {
	name             string
	secret, optional bool
	oneLine          bool // written by hand: its last line break does not count
}

var types = map[string][]part{
	"token":            {{name: "token", secret: true, oneLine: true}},
	"usernamePassword": {{name: "username", oneLine: true}, {name: "password", secret: true, oneLine: true}},
	"caBundle":         {{name: "ca.crt"}},
	"tlsCertificate":   {{name: "tls.crt"}, {name: "tls.key", secret: true}, {name: "ca.crt", optional: true}},
	"sshKeyPair":       {{name: "ssh-privatekey", secret: true}, {name: "ssh-publickey"}},
	"dockerConfigJson": {{name: ".dockerconfigjson", secret: true}},
}

func (s Spec) parts() []part {
	if s.Type != "opaque" {
		return types[s.Type]
	}
	var parts []part
	for _, name := range s.Parts {
		parts = append(parts, part{name: name, secret: true})
	}
	return parts
}

// IsSecret says whether a part must not be shown.
func (v Value) IsSecret(name string) bool {
	return !slices.ContainsFunc(types[v.Type], func(p part) bool { return p.name == name && !p.secret })
}

// Missing names the parts that the declaration needs and the keyring lacks. A value of another type counts as none.
func (r Ring) Missing(name string, spec Spec) []string {
	v := r[name]
	var missing []string
	for _, p := range spec.parts() {
		if !p.optional && (v.Type != spec.Type || len(v.Parts[p.name]) == 0) {
			missing = append(missing, p.name)
		}
	}
	return missing
}

// Set takes parts from the operator. An empty part name means the only part of the type. Parts that are not given keep
// their value, and the result is checked as a whole.
func (r Ring) Set(name string, spec Spec, given map[string][]byte) error {
	parts := map[string][]byte{}
	if old := r[name]; old.Type == spec.Type {
		for _, p := range spec.parts() {
			parts[p.name] = old.Parts[p.name]
		}
	}
	for part, data := range given {
		if part == "" {
			if len(spec.parts()) != 1 {
				return invalid(name, "", "the type `%s` has several parts, so each one needs its name", spec.Type)
			}
			part = spec.parts()[0].name
		}
		parts[part] = data
	}
	if given["ssh-privatekey"] != nil && given["ssh-publickey"] == nil {
		delete(parts, "ssh-publickey")
	}
	v, err := spec.check(name, parts)
	if err != nil {
		return err
	}
	v.From = Operator
	r[name] = v
	return nil
}

// Give takes a value from the call of a unit. It replaces only what the same unit gave before (SECRETS-114). Expires is
// the end that the product reports, or zero.
func (r Ring) Give(name string, spec Spec, unit string, parts map[string][]byte, expires time.Time) error {
	if old, ok := r[name]; ok && old.From != unit {
		e := invalid(name, "", "%s gives this value, but it is there already (from: %s)", unit, old.From)
		e.Next = "When that one does not work any more, store a good one with `bootwright secret set --name " + name + "`. Then run the command again."
		return e
	}
	v, err := spec.check(name, parts)
	if err != nil {
		return err
	}
	v.From = unit
	if !expires.IsZero() && (v.Expires.IsZero() || expires.Before(v.Expires)) {
		v.Expires = expires.UTC()
	}
	r[name] = v
	return nil
}

// SetFor does what Set does, for a page of a runbook: the value is then one of the unit that the page builds. Like Give, it
// replaces none of somebody else. When that one is the same, there is nothing to store.
func (r Ring) SetFor(unit, name string, spec Spec, given map[string][]byte) error {
	old, there := r[name]
	if err := r.Set(name, spec, given); err != nil {
		return err
	}
	v := r[name]
	if there && old.From != unit {
		r[name] = old
		if maps.EqualFunc(v.Parts, old.Parts, bytes.Equal) {
			return nil
		}
		e := invalid(name, "", "%s gives this value, but another one is there already (from: %s)", unit, old.From)
		e.Next = "When that one is right, go on with the next block. Else store the right one with `bootwright secret set --name " + name + "`, and paste this block again."
		return e
	}
	v.From = unit
	r[name] = v
	return nil
}

// Drop deletes every value that a unit gave (SECRETS-115), but not those of keeps, and says whether there was one. Names
// are those of its record: such a value goes also when the operator has replaced it since.
func (r Ring) Drop(unit string, names []string, keeps ...string) bool {
	before := len(r)
	maps.DeleteFunc(r, func(name string, v Value) bool {
		return (v.From == unit || slices.Contains(names, name)) && !slices.Contains(keeps, name)
	})
	return len(r) < before
}

// FoundIn names a value of which a secret part is inside the text, as it is or as JSON writes it. Values below 8
// characters do not count, because they are also ordinary words.
func (r Ring) FoundIn(text []byte) string {
	for name, v := range r {
		for part, data := range v.Parts {
			data = bytes.TrimSpace(data)
			if len(data) < 8 || !v.IsSecret(part) {
				continue
			}
			quoted, _ := json.Marshal(string(data))
			encoded, _ := json.Marshal(data)
			for _, form := range [][]byte{data, quoted[1 : len(quoted)-1], bytes.TrimRight(encoded[1:len(encoded)-1], "=")} {
				if bytes.Contains(text, form) {
					return name
				}
			}
		}
	}
	return ""
}

// NewKey makes the key of a new keyring.
func NewKey() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

func newCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("the key has another length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Seal encrypts the values for one context.
func (r Ring) Seal(key []byte, context string) ([]byte, error) {
	c, err := newCipher(key)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return c.Seal(nil, nil, plain, []byte(context)), nil
}

// Open decrypts what Seal made with the same key for the same context.
func Open(key, sealed []byte, context string) (Ring, error) {
	c, err := newCipher(key)
	if err != nil {
		return nil, err
	}
	plain, err := c.Open(nil, nil, sealed, []byte(context))
	if err != nil {
		return nil, errors.New("it was changed, or belongs to another key or context")
	}
	defer clear(plain)
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	var r Ring
	if dec.Decode(&r) != nil || r == nil {
		return nil, errors.New("another build of Bootwright wrote it")
	}
	return r, nil
}

func invalid(name, part, format string, args ...any) *fail.Error {
	e := fail.New("secrets.value-invalid", format, args...)
	e.Object, e.Path = name, part
	return e
}
