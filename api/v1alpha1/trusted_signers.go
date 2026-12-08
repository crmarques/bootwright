package v1alpha1

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
)

const (
	LexicalPublicKey  LexicalRule = "public-key"
	LexicalOpenPGPKey LexicalRule = "openpgp-public-key"

	PackageSignerRoleCeph     = "ceph"
	PackageSignerRolePlatform = "platform"

	maxSignerKeyBytes = 64 << 10
	openPGPBegin      = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	openPGPEnd        = "-----END PGP PUBLIC KEY BLOCK-----"
	openPGPPublicKey  = 6
)

func init() {
	register(TrustedSigner, trustedSignerSchema)
	lexicalRules[LexicalPublicKey] = func(value string) bool { _, ok := PublicKeyBlock(value); return ok }
	lexicalRules[LexicalOpenPGPKey] = func(value string) bool { _, ok := OpenPGPKeyBlock(value); return ok }
}

func trustedSignerSchema() *Shape {
	return choice(
		field("sigstoreSigned", record(required("keyData", lexical(LexicalPublicKey)))),
		field("signedBy", record(required("keyData", lexical(LexicalOpenPGPKey)))),
	)
}

func PublicKeyBlock(value string) (string, bool) {
	if !keyText(value) {
		return "", false
	}
	block, rest := pem.Decode([]byte(value))
	if block == nil || block.Type != "PUBLIC KEY" || len(block.Headers) != 0 || strings.TrimSpace(string(rest)) != "" {
		return "", false
	}
	if _, err := x509.ParsePKIXPublicKey(block.Bytes); err != nil {
		return "", false
	}
	return string(pem.EncodeToMemory(block)), true
}

func OpenPGPKeyBlock(value string) (string, bool) {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	start, end := strings.Index(value, openPGPBegin), strings.Index(value, openPGPEnd)
	if !keyText(value) || start < 0 || end < start || strings.Count(value, openPGPBegin) != 1 || strings.Count(value, openPGPEnd) != 1 ||
		strings.TrimSpace(value[end+len(openPGPEnd):]) != "" {
		return "", false
	}
	block := value[start : end+len(openPGPEnd)]
	lines := strings.Split(block, "\n")
	if len(lines) < 3 {
		return "", false
	}
	body := lines[1 : len(lines)-1]
	headers := 0
	for headers < len(body) && strings.Contains(body[headers], ": ") {
		headers++
	}
	if headers < len(body) && strings.TrimSpace(body[headers]) == "" {
		headers++
	} else if headers > 0 {
		return "", false
	}
	var data strings.Builder
	for index, line := range body[headers:] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "=") && (len(line) != 5 || index != len(body[headers:])-1) {
			return "", false
		}
		if !strings.HasPrefix(line, "=") {
			data.WriteString(line)
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(data.String())
	if err != nil || len(decoded) == 0 || !openPGPPublicKeyPacket(decoded[0]) {
		return "", false
	}
	return block + "\n", true
}

func openPGPPublicKeyPacket(header byte) bool {
	if header&0xC0 == 0xC0 {
		return header&0x3F == openPGPPublicKey
	}
	return header&0xC0 == 0x80 && header>>2&0x0F == openPGPPublicKey
}

func keyText(value string) bool {
	if len(value) > maxSignerKeyBytes {
		return false
	}
	for index := range len(value) {
		if character := value[index]; (character < 0x20 || character > 0x7e) && character != '\n' && character != '\r' && character != '\t' {
			return false
		}
	}
	return true
}
