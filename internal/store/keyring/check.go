package keyring

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/fail"
)

// A part becomes a file with its name, and a key in Kubernetes.
var partName = regexp.MustCompile(`^\.{0,2}[-_a-zA-Z0-9][-._a-zA-Z0-9]{0,250}$`)

// check makes a value of the parts, or says which part does not fit. No message holds a value.
func (s Spec) check(name string, parts map[string][]byte) (Value, error) {
	v := Value{Type: s.Type, Since: time.Now().UTC().Truncate(time.Second), Parts: map[string][]byte{}}
	known := s.parts()
	if known == nil {
		return v, invalid(name, "", "the type `%s` is unknown, or it has no parts", s.Type)
	}
	for given := range parts {
		if !slices.ContainsFunc(known, func(p part) bool { return p.name == given }) {
			return v, invalid(name, given, "the type `%s` has no such part", s.Type)
		}
	}
	if private := parts["ssh-privatekey"]; s.Type == "sshKeyPair" && len(private) > 0 && len(parts["ssh-publickey"]) == 0 {
		public, err := publicKey(private)
		if err != nil {
			return v, invalid(name, "ssh-privatekey", "%v", err)
		}
		v.Parts["ssh-publickey"] = ssh.MarshalAuthorizedKey(public)
	}
	for _, p := range known {
		if !partName.MatchString(p.name) {
			return v, invalid(name, p.name, "a part cannot have this name")
		}
		data := bytes.Clone(parts[p.name])
		if p.oneLine {
			data = bytes.TrimSuffix(bytes.TrimSuffix(data, []byte("\n")), []byte("\r"))
			if bytes.ContainsAny(data, "\r\n\x00") {
				return v, invalid(name, p.name, "it has a line break inside")
			}
		}
		if len(data) > 0 {
			v.Parts[p.name] = data
		} else if !p.optional && v.Parts[p.name] == nil {
			return v, invalid(name, p.name, "this part is missing")
		}
	}
	for _, part := range []string{"tls.crt", "ca.crt"} {
		if data := v.Parts[part]; data != nil && s.Type != "opaque" {
			clean, end, err := certificates(data)
			if err != nil {
				return v, invalid(name, part, "%v", err)
			}
			v.Parts[part] = clean
			if v.Expires.IsZero() || end.Before(v.Expires) {
				v.Expires = end.UTC()
			}
		}
	}
	if err := s.checkKeys(name, v.Parts); err != nil {
		return v, err
	}
	return v, nil
}

func (s Spec) checkKeys(name string, parts map[string][]byte) *fail.Error {
	switch s.Type {
	case "tlsCertificate":
		block, _ := pem.Decode(parts["tls.key"])
		if block == nil {
			return invalid(name, "tls.key", "it is no private key in the PEM format")
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["DEK-Info"] != "" {
			return invalid(name, "tls.key", "the key has a passphrase")
		}
		if _, err := tls.X509KeyPair(parts["tls.crt"], parts["tls.key"]); err != nil {
			return invalid(name, "tls.key", "it cannot be read, or it is not the key of the first certificate in `tls.crt`")
		}
	case "sshKeyPair":
		public, err := publicKey(parts["ssh-privatekey"])
		if err != nil {
			return invalid(name, "ssh-privatekey", "%v", err)
		}
		given, _, options, rest, err := ssh.ParseAuthorizedKey(parts["ssh-publickey"])
		if err != nil || len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
			return invalid(name, "ssh-publickey", "it is no single public key in the OpenSSH format")
		}
		if !bytes.Equal(given.Marshal(), public.Marshal()) {
			return invalid(name, "ssh-publickey", "it belongs to another private key")
		}
	case "dockerConfigJson":
		var config map[string]any
		if json.Unmarshal(parts[".dockerconfigjson"], &config) != nil || config == nil {
			return invalid(name, ".dockerconfigjson", "it is no JSON object")
		}
	}
	return nil
}

// certificates checks every certificate of a PEM text. It gives them without any other text, because these parts are
// public, and the first end of one. A comment before a certificate is usual.
func certificates(data []byte) (clean []byte, end time.Time, err error) {
	for clean == nil || len(bytes.TrimSpace(data)) > 0 {
		block, rest := pem.Decode(data)
		// Decode jumps over a block that it cannot read, without a word.
		text := data[:len(data)-len(rest)]
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) > 0 ||
			bytes.Count(text, []byte("-----BEGIN")) != 1 || bytes.Count(text, []byte("-----END")) != 1 {
			return nil, end, errors.New("it must hold only certificates in the PEM format")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, end, errors.New("a certificate in it cannot be read")
		}
		if weak(cert.PublicKey) {
			return nil, end, errShort
		}
		clean = append(clean, pem.EncodeToMemory(block)...)
		if end.IsZero() || cert.NotAfter.Before(end) {
			end = cert.NotAfter
		}
		data = rest
	}
	return clean, end, nil
}

var errShort = errors.New("an RSA key needs 2048 bits or more")

func weak(public crypto.PublicKey) bool {
	key, ok := public.(*rsa.PublicKey)
	return ok && key.N.BitLen() < 2048
}

func publicKey(private []byte) (ssh.PublicKey, error) {
	key, err := ssh.ParseRawPrivateKey(private)
	var locked *ssh.PassphraseMissingError
	if errors.As(err, &locked) {
		return nil, errors.New("the key has a passphrase")
	}
	signer, ok := key.(crypto.Signer)
	if err != nil || !ok {
		return nil, errors.New("it is no private key that can be read")
	}
	if weak(signer.Public()) {
		return nil, errShort
	}
	public, err := ssh.NewPublicKey(signer.Public())
	if err != nil {
		return nil, errors.New("SSH does not know this type of key")
	}
	if strings.HasPrefix(public.Type(), "sk-") {
		return nil, errors.New("a key of a security token cannot be used")
	}
	return public, nil
}
