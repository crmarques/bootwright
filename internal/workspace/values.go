package workspace

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Keep the refusal independent of parser messages and operator data.
var invalidValue = errors.New("secrets.value-invalid")

func requiredParts(spec *api.SecretSpec) []string {
	switch spec.Type {
	case "token":
		return []string{"token"}
	case "usernamePassword":
		return []string{"username", "password"}
	case "caBundle":
		return []string{"ca.crt"}
	case "tlsCertificate":
		return []string{"tls.crt", "tls.key"}
	case "sshKeyPair":
		return []string{"ssh-privatekey", "ssh-publickey"}
	case "dockerConfigJson":
		return []string{".dockerconfigjson"}
	case "opaque":
		return spec.Parts
	}
	return nil
}

func validatedVersion(spec *api.SecretSpec, parts map[string][]byte, expires string) (Version, error) {
	v := Version{ID: randomID(), Type: spec.Type, Parts: parts}
	required := requiredParts(spec)
	for _, key := range required {
		if len(parts[key]) == 0 {
			return Version{}, invalidValue
		}
	}
	for name, data := range parts {
		if !slices.Contains(required, name) && !(spec.Type == "tlsCertificate" && name == "ca.crt") {
			return Version{}, invalidValue
		}
		if (spec.Type == "tlsCertificate" || spec.Type == "caBundle") && name != "tls.key" {
			if len(bytes.TrimSpace(data)) == 0 {
				return Version{}, invalidValue
			}
			for len(bytes.TrimSpace(data)) != 0 {
				block, rest := pem.Decode(data)
				if block == nil || block.Type != "CERTIFICATE" {
					return Version{}, invalidValue
				}
				cert, err := x509.ParseCertificate(block.Bytes)
				if err != nil {
					return Version{}, invalidValue
				}
				if key, ok := cert.PublicKey.(*rsa.PublicKey); ok && key.N.BitLen() < 2048 {
					return Version{}, invalidValue
				}
				if v.Expires.IsZero() || cert.NotAfter.Before(v.Expires) {
					v.Expires = cert.NotAfter
				}
				data = rest
			}
		}
	}
	switch spec.Type {
	case "tlsCertificate":
		if _, err := tls.X509KeyPair(parts["tls.crt"], parts["tls.key"]); err != nil {
			return Version{}, invalidValue
		}
	case "sshKeyPair":
		key, err := ssh.ParseRawPrivateKey(parts["ssh-privatekey"])
		if err != nil {
			return Version{}, invalidValue
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return Version{}, invalidValue
		}
		if rsaKey, ok := signer.(*rsa.PrivateKey); ok && rsaKey.N.BitLen() < 3072 {
			return Version{}, invalidValue
		}
		public, err := ssh.NewPublicKey(signer.Public())
		if err != nil {
			return Version{}, invalidValue
		}
		held, _, opts, rest, err := ssh.ParseAuthorizedKey(parts["ssh-publickey"])
		if err != nil || len(opts) != 0 || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(held.Marshal(), public.Marshal()) {
			return Version{}, invalidValue
		}
	case "dockerConfigJson":
		var config map[string]any
		if json.Unmarshal(parts[".dockerconfigjson"], &config) != nil || config == nil {
			return Version{}, invalidValue
		}
	}
	if expires != "" {
		date, err := time.Parse(time.DateOnly, expires)
		if err != nil {
			return Version{}, invalidValue
		}
		if v.Expires.IsZero() || date.Before(v.Expires) {
			v.Expires = date
		}
	}
	return v, nil
}

// Set replaces one complete version after validation. A multipart update
// must name the current version seen during review.
func (c Context) Set(name string, spec *api.SecretSpec, part, expires string, data []byte, expected string, dry bool) (string, error) {
	return c.set(name, spec, part, expires, data, expected, false, dry)
}

// SetAccessLogin stores an access login that an unfinished plan pins. The
// operation keeps its pin until a reviewed rebind (SECRETS-71).
func (c Context) SetAccessLogin(name string, spec *api.SecretSpec, part, expires string, data []byte, expected string, dry bool) (string, error) {
	return c.set(name, spec, part, expires, data, expected, true, dry)
}

func (c Context) set(name string, spec *api.SecretSpec, part, expires string, data []byte, expected string, login, dry bool) (string, error) {
	unlock, err := c.lock("keyring", dry)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err = c.CheckReplacement(); err != nil {
		return "", err
	}
	k, err := c.Keyring()
	if err != nil {
		return "", err
	}
	state, err := c.Records()
	if err != nil {
		return "", err
	}
	old := k.Current(name)
	if old.ID != "" && pinnedChange(state, name) && !(login && !state.OpenIntents().HasRotation()) {
		return "", c.pinned(name)
	}
	if !dry && old.ID != expected {
		return "", errors.New("credential changed during review")
	}
	required := requiredParts(spec)
	parts := map[string][]byte{}
	switch {
	case part != "":
		if old.ID != "" && old.Type == spec.Type {
			parts = maps.Clone(old.Parts)
		}
		parts[part] = data
	case len(required) == 1:
		parts[required[0]] = data
	default:
		var input map[string]string
		if yaml.Unmarshal(data, &input) != nil {
			return "", invalidValue
		}
		for key, value := range input {
			parts[key] = []byte(value)
		}
	}
	v, err := validatedVersion(spec, parts, expires)
	if err != nil {
		return "", err
	}
	if part != "" && len(parts) > 1 && expires == "" && !old.Expires.IsZero() && (v.Expires.IsZero() || old.Expires.Before(v.Expires)) {
		v.Expires = old.Expires
	}
	if dry {
		return old.ID, nil
	}
	k[name] = append(k[name], v)
	return v.ID, c.save(k)
}

// EnrollToken holds the operation, snapshot and keyring locks through the
// one-time exchange. Persist intent before POST so a lost reply cannot
// cause a retry to mint a second credential.
func (c Context) EnrollToken(name, marker, expiry string, issue func(func() error) ([]byte, error)) error {
	release, err := c.Maintenance()
	if err != nil {
		return err
	}
	defer release()
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	key := "outputs/enrollment/" + marker
	if len(ring[name]) != 0 {
		return errors.New("credential changed during review")
	}
	uncertain := errors.New("git.invalid: inspect and revoke any orphaned Owner token on the server before recovering with secret set")
	if len(ring[key]) != 0 {
		return uncertain
	}
	reserved := false
	data, err := issue(func() error {
		if reserved {
			return uncertain
		}
		ring[key] = []Version{{ID: randomID(), Type: "opaque", Parts: map[string][]byte{"intent": []byte(name)}}}
		if err := c.save(ring); err != nil {
			return err
		}
		reserved = true
		return nil
	})
	defer clear(data)
	if !reserved && err != nil {
		return err
	}
	if !reserved || err != nil {
		return uncertain
	}
	v, err := validatedVersion(&api.SecretSpec{Type: "token"}, map[string][]byte{"token": data}, expiry)
	if err != nil {
		return uncertain
	}
	ring[name] = []Version{v}
	delete(ring, key)
	if c.save(ring) != nil {
		return uncertain
	}
	return nil
}
