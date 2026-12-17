package workspace

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/xi2/xz"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Packaging describes operator intent. Artifact records only the resolved recipe.
type Packaging struct {
	Format  string
	Members []string
}

type Payload struct {
	Member string `json:"member,omitempty"`
	Digest string `json:"sha256"`
	Size   int64  `json:"size"`
}

var badPackage = diagnostics.ErrContentUnavailable.Detail("invalid or unsafe artifact package")
var badSelection = diagnostics.ErrContentUnavailable.Detail("missing or ambiguous payload, specify an exact --member per output")

func packageLimit(name string) int64 {
	if outputs(name)[0] == "media" {
		return 32 << 30
	}
	return 3 << 30
}

// Enforce the input limit while streaming, before allocating more disk.
type packageWriter struct {
	ctx       context.Context
	dst       io.Writer
	remaining int64
}

func (w *packageWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(b)) > w.remaining {
		return 0, badPackage
	}
	n, err := w.dst.Write(b)
	w.remaining -= int64(n)
	return n, err
}

func outputs(name string) []string {
	for _, tool := range []string{"openshift-clients", "openshift-install-fips", "openshift-install", "virtctl", "helm", "kustomize"} {
		if version, ok := strings.CutPrefix(name, tool+"-"); ok && len(version) > 0 && version[0] >= '0' && version[0] <= '9' {
			if tool == "openshift-clients" {
				return []string{"oc", "kubectl"}
			}
			return []string{tool}
		}
	}
	return []string{"media"}
}

func safeMember(name string) bool {
	return name != "." && len(name) <= 1024 && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (p Packaging) selections(name string) (map[string]string, error) {
	switch p.Format {
	case "", "auto", "tar.gz", "tar.xz", "zip", "binary":
	default:
		return nil, errors.New("use --format auto, binary, tar.gz, tar.xz or zip")
	}
	targets := outputs(name)
	if p.Format == "binary" && (len(p.Members) > 0 || len(targets) > 1) {
		return nil, errors.New("binary requires one output and no --member")
	}
	want := map[string]string{}
	if len(p.Members) == 0 {
		return want, nil
	}
	for _, item := range p.Members {
		key, member := targets[0], item
		if len(targets) > 1 {
			key, member, _ = strings.Cut(item, "=")
			if member == "" {
				key, member = path.Base(item), item
			}
			if key != "oc" && key != "kubectl" {
				return nil, errors.New("use --member oc=path and --member kubectl=path")
			}
		}
		member = strings.TrimPrefix(member, "./")
		if !safeMember(member) || want[key] != "" {
			return nil, errors.New("use one safe relative --member path per output")
		}
		want[key] = member
	}
	if len(want) != len(targets) || len(targets) > 1 && want["oc"] == want["kubectl"] {
		return nil, errors.New("select distinct --member paths for oc and kubectl")
	}
	return want, nil
}

func (p Packaging) Validate(name string) error {
	_, err := p.selections(name)
	return err
}

func detectFormat(f *os.File) (string, error) {
	var b [6]byte
	n, err := f.ReadAt(b[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	switch {
	case bytes.HasPrefix(b[:n], []byte("\x1f\x8b")):
		return "tar.gz", nil
	case bytes.HasPrefix(b[:n], []byte("\xfd7zXZ\x00")):
		return "tar.xz", nil
	case bytes.HasPrefix(b[:n], []byte("PK\x03\x04")), bytes.HasPrefix(b[:n], []byte("PK\x05\x06")):
		return "zip", nil
	}
	return "binary", nil
}

// Resolve hashes without writing during review. During extraction the same
// code writes only fixed output names, never a path from an archive.
func (a *Artifact) resolve(f *os.File, p Packaging, dir string) error {
	format, err := detectFormat(f)
	if err != nil {
		return err
	}
	if p.Format != "" && p.Format != "auto" && p.Format != format {
		return diagnostics.ErrContentUnavailable.Detail("--format does not match the download")
	}
	p.Format = format
	want, err := p.selections(a.Name)
	if err != nil {
		return err
	}
	a.Format = format
	a.Members = map[string]Payload{}
	targets := outputs(a.Name)
	limit := packageLimit(a.Name)
	if a.Size <= 0 || a.Size > limit {
		return badPackage
	}
	stream := io.NewSectionReader(f, 0, a.Size)
	if format == "binary" {
		// The source hash already covers every byte of raw media.
		if targets[0] == "media" {
			a.Members["media"] = Payload{Digest: a.Digest, Size: a.Size}
			return nil
		}
		return a.readPayload(targets[0], "", stream, dir)
	}
	visit := func(member string, r io.Reader, executable bool) error {
		for _, target := range targets {
			match := path.Base(member) == target
			if target == "media" {
				ext := strings.ToLower(path.Ext(member))
				match = ext == ".iso" || ext == ".img"
			}
			if len(want) > 0 {
				match = want[target] == member
			}
			if !match {
				continue
			}
			if _, ok := a.Members[target]; ok {
				return badSelection
			}
			if target != "media" && !executable {
				return badPackage
			}
			return a.readPayload(target, member, r, dir)
		}
		return nil
	}
	// Red Hat publishes kubectl as a hard link to oc. Never follow an
	// archive link. Copy only our already verified, fixed-name output.
	clientAlias := func() error {
		oc, ok := a.Members["oc"]
		if len(targets) != 2 || !ok || oc.Member != "oc" || len(a.Members) != 1 || len(want) > 0 && want["kubectl"] != "kubectl" {
			return badPackage
		}
		if dir == "" {
			oc.Member = "kubectl"
			a.Members["kubectl"] = oc
			return nil
		}
		src, err := os.Open(filepath.Join(dir, "oc"))
		if err != nil {
			return err
		}
		defer src.Close()
		return a.readPayload("kubectl", "kubectl", src, dir)
	}
	if err = walkPackage(stream, format, limit, visit, clientAlias); err != nil {
		return err
	}
	if len(a.Members) != len(targets) {
		return badSelection
	}
	return nil
}

func (a *Artifact) readPayload(target, member string, r io.Reader, dir string) error {
	var mode os.FileMode = 0600
	limit := int64(32 << 30)
	if target != "media" {
		mode = 0500
		limit = 1 << 30
		// Check the fixed ELF header without loading untrusted section tables.
		var header [64]byte
		if _, err := io.ReadFull(r, header[:]); err != nil || !linuxAMD64(header[:]) {
			return diagnostics.ErrContentUnavailable.Detail("expected a Linux amd64 executable")
		}
		r = io.MultiReader(bytes.NewReader(header[:]), r)
	}
	h := sha256.New()
	var w io.Writer = h
	var file *os.File
	if dir != "" {
		var err error
		file, err = os.OpenFile(filepath.Join(dir, target), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		w = io.MultiWriter(h, file)
	}
	n, err := io.Copy(w, io.LimitReader(r, limit+1))
	if file != nil {
		if err == nil {
			err = file.Sync()
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil || n <= 0 || n > limit {
		return badPackage
	}
	a.Members[target] = Payload{Member: member, Digest: fmt.Sprintf("%x", h.Sum(nil)), Size: n}
	return nil
}

func linuxAMD64(b []byte) bool {
	le := binary.LittleEndian
	kind := le.Uint16(b[16:])
	return string(b[:7]) == "\x7fELF\x02\x01\x01" && (b[7] == 0 || b[7] == 3) &&
		(kind == 2 || kind == 3) && le.Uint16(b[18:]) == 62 && le.Uint32(b[20:]) == 1 &&
		le.Uint64(b[24:]) != 0 && le.Uint16(b[52:]) == 64 && le.Uint16(b[54:]) == 56 && le.Uint16(b[56:]) != 0
}

func walkPackage(src *io.SectionReader, format string, limit int64, visit func(string, io.Reader, bool) error, clientAlias func() error) error {
	seen := map[string]bool{}
	check := func(name string, dir bool) (string, error) {
		if dir {
			name = strings.TrimSuffix(name, "/")
		}
		name = strings.TrimPrefix(name, "./")
		if len(seen) >= 10000 || seen[name] || !(name == "." && dir) && !safeMember(name) {
			return "", badPackage
		}
		seen[name] = true
		return name, nil
	}
	if format == "zip" {
		z, err := zip.NewReader(src, src.Size())
		if err != nil || len(z.File) > 10000 {
			return badPackage
		}
		for _, entry := range z.File {
			mode := entry.Mode()
			name, err := check(entry.Name, mode.IsDir())
			if err != nil || entry.Flags&1 != 0 || entry.UncompressedSize64 > uint64(limit) {
				return badPackage
			}
			limit -= int64(entry.UncompressedSize64)
			if mode.IsDir() {
				continue
			}
			if !mode.IsRegular() {
				return badPackage
			}
			r, err := entry.Open()
			if err != nil {
				return badPackage
			}
			err = visit(name, r, true)
			closeErr := r.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return badPackage
			}
		}
		return nil
	}
	var stream io.Reader
	if format == "tar.gz" {
		gz, err := gzip.NewReader(src)
		if err != nil {
			return badPackage
		}
		defer gz.Close()
		stream = gz
	} else {
		x, err := xz.NewReader(src, 64<<20)
		if err != nil {
			return badPackage
		}
		stream = x
	}
	expanded := &io.LimitedReader{R: stream, N: limit + 1}
	tr := tar.NewReader(expanded)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return badPackage
		}
		name, err := check(h.Name, h.Typeflag == tar.TypeDir)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeLink:
			if name != "kubectl" || h.Linkname != "oc" || h.Size != 0 {
				return badPackage
			}
			if err = clientAlias(); err != nil {
				return err
			}
		case tar.TypeReg:
			if err = visit(name, tr, h.Mode&0111 != 0); err != nil {
				return err
			}
		default:
			return badPackage
		}
	}
	// Consume padding and compression trailers, including checksum failures.
	var buf [32768]byte
	for {
		n, err := expanded.Read(buf[:])
		if expanded.N == 0 || len(bytes.Trim(buf[:n], "\x00")) != 0 {
			return badPackage
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return badPackage
		}
	}
}

func (a Artifact) validRecipe() bool {
	targets := outputs(a.Name)
	if len(a.Members) != len(targets) {
		return false
	}
	for _, target := range targets {
		m := a.Members[target]
		if m.Size <= 0 || len(m.Digest) != 64 || strings.Trim(m.Digest, "0123456789abcdef") != "" {
			return false
		}
		switch a.Format {
		case "binary":
			if len(targets) != 1 || m.Member != "" || m.Digest != a.Digest || m.Size != a.Size {
				return false
			}
		case "tar.gz", "tar.xz", "zip":
			if !safeMember(m.Member) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a Artifact) replay(f *os.File, dir string) error {
	p := Packaging{Format: a.Format}
	for target, m := range a.Members {
		if m.Member == "" {
			continue
		}
		name := m.Member
		if len(a.Members) > 1 {
			name = target + "=" + name
		}
		p.Members = append(p.Members, name)
	}
	resolved := a
	if err := resolved.resolve(f, p, dir); err != nil {
		return err
	}
	if !maps.Equal(a.Members, resolved.Members) {
		return badArtifact
	}
	return nil
}
