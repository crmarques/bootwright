// Package addons reads the same immutable package format for shipped and
// operator-provided add-ons. Only validated archive entries reach a runner.
package addons

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

//go:embed */addon.yaml */README.md all:*/ansible all:*/k8s
var assets embed.FS

type Package struct {
	Ref        api.AddonRef `json:"addon"`
	Digest     string       `json:"sha256"`
	Size       int          `json:"size"`
	Descriptor api.Object   `json:"-"`
	archive    []byte
	files      map[string]File
}

type File struct {
	Data []byte
	Mode int64
}

// Archive returns the exact admitted bytes, including the original archive metadata.
func (p Package) Archive() []byte { return bytes.Clone(p.archive) }

// Tree returns a private copy of each verified file below a directory.
func (p Package) Tree(dir string) map[string]File {
	files := map[string]File{}
	if dir != "" {
		dir += "/"
	}
	for path := range p.files {
		if name, ok := strings.CutPrefix(path, dir); ok {
			files[name], _ = p.File(path)
		}
	}
	return files
}

func (p Package) File(name string) (File, bool) {
	f, ok := p.files[name]
	f.Data = bytes.Clone(f.Data)
	return f, ok
}

// Bytecode returns the first file of the package that is a Python bytecode
// cache. A cache is a build by-product, never package content.
func (p Package) Bytecode() (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(p.files)) {
		if isBytecode(name) {
			return name, true
		}
	}
	return "", false
}

func isBytecode(name string) bool {
	return path.Ext(name) == ".pyc" || slices.Contains(strings.Split(name, "/"), "__pycache__")
}

func Catalog() ([]Package, error) { return catalog(assets) }

func catalog(fsys fs.FS) ([]Package, error) {
	paths, err := fs.Glob(fsys, "*/addon.yaml")
	if err != nil {
		return nil, err
	}
	var packages []Package
	for _, name := range paths {
		root := path.Dir(name)
		files := map[string]File{}
		err := fs.WalkDir(fsys, root, func(filename string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if isBytecode(filename) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			data, err := fs.ReadFile(fsys, filename)
			if err != nil {
				return err
			}
			files[strings.TrimPrefix(filename, root+"/")] = File{Data: data, Mode: 0644}
			return nil
		})
		if err != nil {
			return nil, err
		}
		data, err := Pack(root, files)
		if err != nil {
			return nil, err
		}
		p, err := Read(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		packages = append(packages, p)
	}
	return packages, nil
}

// Pack fixes order, timestamps, owner and compression so the same input
// tree yields identical bytes on every controller.
func Pack(root string, files map[string]File) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: root + "/" + name, Mode: f.Mode, Size: int64(len(f.Data)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func Read(data []byte) (Package, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return Package{}, err
	}
	defer gz.Close()
	// Bound decompression including tar headers and padding. Never extract
	// paths to disk or follow links while verifying an operator archive.
	const limit = 2 * desiredstate.MaxAllFileBytes
	raw, err := io.ReadAll(io.LimitReader(gz, limit+1))
	if err != nil || len(raw) > limit {
		return Package{}, errors.New("invalid or oversized package")
	}
	reader := bytes.NewReader(raw)
	tr := tar.NewReader(reader)
	var root string
	files := map[string]File{}
	total := int64(0)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Package{}, err
		}
		full := strings.TrimSuffix(h.Name, "/")
		dir, name, _ := strings.Cut(full, "/")
		if !fs.ValidPath(full) || full == "." || strings.ContainsAny(full, "\\\x00\n\r") || root != "" && root != dir {
			return Package{}, errors.New("unsafe package path")
		}
		root = dir
		if h.Typeflag == tar.TypeDir {
			continue
		}
		total += h.Size
		if h.Typeflag != tar.TypeReg || name == "" || h.Mode&^0777 != 0 || h.Size > desiredstate.MaxFileBytes || total > desiredstate.MaxAllFileBytes || len(files) >= desiredstate.MaxFiles {
			return Package{}, errors.New("invalid package entry")
		}
		if _, ok := files[name]; ok {
			return Package{}, errors.New("duplicate package entry")
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			return Package{}, err
		}
		if strings.HasPrefix(name, "ansible/") && (path.Ext(name) == ".yaml" || path.Ext(name) == ".yml") {
			if err = checkPlaybook(bytes.NewReader(content)); err != nil {
				return Package{}, fmt.Errorf("%s: %w", name, err)
			}
		}
		files[name] = File{content, h.Mode}
	}
	if len(bytes.Trim(raw[len(raw)-reader.Len():], "\x00")) > 0 {
		return Package{}, errors.New("trailing package data")
	}
	docs, err := api.Decode(files["addon.yaml"].Data)
	if err != nil {
		return Package{}, err
	}
	if len(docs) != 1 || docs[0].Kind != api.Addon || docs[0].Metadata.Name != root {
		return Package{}, errors.New("expected one Addon matching the top folder")
	}
	spec := docs[0].Spec.(*api.AddonSpec)
	if err = checkFiles(files, spec); err != nil {
		return Package{}, err
	}
	return Package{Ref: api.AddonRef{Name: root, Version: spec.Version}, Descriptor: docs[0], Digest: fmt.Sprintf("%x", sha256.Sum256(data)), Size: len(data), files: files, archive: bytes.Clone(data)}, nil
}
