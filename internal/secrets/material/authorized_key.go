package material

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"

	"github.com/crmarques/bootwright/internal/secrets"
	"golang.org/x/crypto/ssh"
)

func AuthorizedKey(material secrets.Material, reference string) (string, error) {
	value, ok := material.Part(secrets.PublicKeyPart)
	if !ok {
		value, ok = material.Part(secrets.ValuePart)
	}
	defer clear(value)
	line := bytes.TrimRight(value, "\n")
	_, _, options, rest, err := ssh.ParseAuthorizedKey(line)
	if !ok || len(line) == 0 || bytes.ContainsAny(line, "\r\n") || !secrets.SSHComment(string(line)) || err != nil || len(options) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return "", secrets.Refusal("part", "the selected public key must contain exactly one authorized-key line without options", "", reference, "set Secret/"+reference+" to an sshKeyPair public key or an opaque authorized-key line")
	}
	return strings.TrimSpace(string(line)), nil
}

// ReadHostPublicKey opens a public-key file through the operator file boundary.
func (s *Service) ReadHostPublicKey(ctx context.Context, path string) ([]byte, error) {
	parts, err := s.readFileParts(ctx, []fileRequest{{Part: secrets.PublicKeyPart, Path: path}})
	return parts[secrets.PublicKeyPart], err
}

// PublicKeyDigest reads the public part, or derives it from the private part.
func (s *Service) PublicKeyDigest(material secrets.Material) ([sha256.Size]byte, bool) {
	if public, ok := material.Part(secrets.PublicKeyPart); ok && len(public) != 0 {
		if key, _, _, _, err := ssh.ParseAuthorizedKey(public); err == nil {
			return sha256.Sum256(key.Marshal()), true
		}
	}
	private, ok := material.Part(secrets.PrivateKeyPart)
	if !ok {
		return [sha256.Size]byte{}, false
	}
	defer clear(private)
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(signer.PublicKey().Marshal()), true
}
