package controller

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// Programs brings the programs that implementations name in `tools`. Units can use it in parallel.
type Programs struct {
	Host      Host
	Proxy     call.Proxy // of the controller
	Authority []byte     // of a proxy that opens TLS, as PEM

	// Show hears of a download, and gives what to call at its end. Nil: nobody hears of it.
	Show func(program string) (ended func())

	checked sync.Map // by download: the function that brings and checks it once in this command (CONTROLLER-89)
}

// download is one program of a vendor in one version.
type download struct {
	extension, tool, version, url string
	list                          string // the name of the signed message with the checksums, beside url
}

func (d download) file() string { return path.Base(d.url) }

func (d download) beside(name string) string { return strings.TrimSuffix(d.url, d.file()) + name }

// folder holds the files of one download. Two versions stand side by side (CONTROLLER-83).
func (p *Programs) folder(d download) string {
	return filepath.Join(p.Host.Base(), "downloads", d.extension, d.version, d.tool)
}

func (p *Programs) program(d download) string { return filepath.Join(p.folder(d), "bin", d.tool) }

var version = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// tools gives the programs of packages with their paths, and the downloads.
func (p *Programs) tools(object *input.Object, implementation *definition.Implementation) (map[string]string, []download, error) {
	paths := map[string]string{}
	var downloads []download
	for _, tool := range implementation.Tools {
		if tool.FIPS {
			if object.Get("spec.security.fips.enabled") != true {
				continue
			}
			if err := p.Host.fips(tool.Name); err != nil {
				err.Object = object.ID()
				return nil, nil, err
			}
		}
		if tool.Package != "" {
			if paths[tool.Name] = p.Host.Program(tool.Name); paths[tool.Name] == "" {
				e := notReady("the program %s of the package %s is missing", tool.Name, tool.Package)
				e.Object, e.Next = object.ID(), "Run `bootwright controller install`."
				return nil, nil, e
			}
			continue
		}
		d := download{extension: implementation.Extension, tool: tool.Name, version: object.Text(tool.VersionFrom)}
		if tool.Signature == nil || !version.MatchString(d.version) {
			return nil, nil, fail.New("internal", "the extension %s must say for the program %s where its version and its signature are", d.extension, d.tool)
		}
		d.url, d.list = strings.ReplaceAll(tool.URL, "{version}", d.version), tool.Signature.List
		downloads = append(downloads, d)
	}
	return paths, downloads, nil
}

// Missing names each program that `apply` has to download, with its version.
func (p *Programs) Missing(object *input.Object, implementation *definition.Implementation) ([]string, error) {
	_, downloads, err := p.tools(object, implementation)
	var missing []string
	for _, d := range downloads {
		if !p.isKept(d) {
			missing = append(missing, d.tool+" "+d.version)
		}
	}
	return missing, err
}

func (p *Programs) isKept(d download) bool {
	_, err := os.Stat(filepath.Join(p.folder(d), d.file()))
	return err == nil
}

// Get gives the path of each program, and downloads the ones that are not there.
func (p *Programs) Get(ctx context.Context, object *input.Object, implementation *definition.Implementation) (map[string]string, error) {
	return p.paths(ctx, object, implementation, true)
}

// Kept gives the path of each program without the network. That of one that is not there is empty.
func (p *Programs) Kept(ctx context.Context, object *input.Object, implementation *definition.Implementation) (map[string]string, error) {
	return p.paths(ctx, object, implementation, false)
}

func (p *Programs) paths(ctx context.Context, object *input.Object, implementation *definition.Implementation, fetch bool) (map[string]string, error) {
	paths, downloads, err := p.tools(object, implementation)
	for _, d := range downloads {
		if !fetch && !p.isKept(d) {
			paths[d.tool] = ""
			continue
		}
		once, _ := p.checked.LoadOrStore(d, sync.OnceValue(func() error { return p.bring(ctx, d) }))
		if err := once.(func() error)(); err != nil {
			var problems fail.List
			for _, e := range fail.All(err) { // other objects share this error
				own := *e
				own.Object = object.ID()
				problems = append(problems, &own)
			}
			return nil, problems
		}
		paths[d.tool] = p.program(d)
	}
	return paths, err
}

// bring checks the kept files, or downloads them into a folder of its own, checks them there, and then gives them their
// place in one step (CONTROLLER-88).
func (p *Programs) bring(ctx context.Context, d download) error {
	key, err := p.Host.key(ctx, d.extension)
	if err != nil {
		return err
	}
	folder := p.folder(d)
	if p.isKept(d) {
		return verified(ctx, key, d, folder)
	}
	if err := os.MkdirAll(filepath.Dir(folder), 0o700); err != nil {
		return err
	}
	unfinished, err := os.MkdirTemp(filepath.Dir(folder), ".unfinished-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(unfinished)
	if p.Show != nil {
		defer p.Show(d.tool + " " + d.version)()
	}
	for _, one := range []struct {
		name  string
		limit int64
	}{{d.list, 1 << 20}, {d.file(), 1 << 40}} {
		if err := p.fetch(ctx, d.beside(one.name), filepath.Join(unfinished, one.name), one.limit); err != nil {
			for _, e := range fail.All(err) {
				e.Next = fmt.Sprintf("Check the proxy and the way to the named host. Or put %s and %s into %s by hand.", d.file(), d.list, folder)
			}
			return err
		}
	}
	if err := verified(ctx, key, d, unfinished); err != nil {
		return err
	}
	if p.isKept(d) { // another command was faster, and can use its program already
		return verified(ctx, key, d, folder)
	}
	if err := os.RemoveAll(folder); err != nil { // what is there lacks the download itself
		return err
	}
	if err := os.Rename(unfinished, folder); err != nil && !p.isKept(d) { // another command can be faster
		return err
	}
	return nil
}

// verified makes the checks of CONTROLLER-47, and only then takes the program out of the download.
func verified(ctx context.Context, key *key, d download, folder string) error {
	list, err := key.list(ctx, d, folder)
	if err != nil {
		return err
	}
	want, err := listed(list, d)
	if err != nil {
		return err
	}
	archive, err := os.Open(filepath.Join(folder, d.file()))
	if err != nil {
		return err
	}
	defer archive.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, archive); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return notGenuine(d, "%s has another SHA-256 than the signed list says", archive.Name())
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return takeOut(archive, d, filepath.Join(folder, "bin"))
}

// takeOut writes the program. It comes from the verified file each time, so a changed program never stays.
func takeOut(archive io.Reader, d download, folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	out, err := os.CreateTemp(folder, ".unfinished-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if strings.HasSuffix(d.file(), ".tar.gz") || strings.HasSuffix(d.file(), ".tgz") {
		err = member(archive, d.tool, out)
	} else {
		_, err = io.Copy(out, archive)
	}
	if err != nil {
		return fail.New("downloads.archive", "%s: %v", d.file(), err)
	}
	if err := errors.Join(out.Chmod(0o700), out.Sync()); err != nil {
		return err
	}
	return os.Rename(out.Name(), filepath.Join(folder, d.tool))
}

// member copies the only regular file with this name (CONTROLLER-87).
func member(archive io.Reader, name string, out io.Writer) error {
	plain, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	files, found := tar.NewReader(plain), 0
	for {
		head, err := files.Next()
		switch {
		case err == io.EOF && found == 1:
			return nil
		case err == io.EOF:
			return fmt.Errorf("it holds %d files with the name %s, not one", found, name)
		case err != nil:
			return err
		case head.Typeflag == tar.TypeReg && path.Base(head.Name) == name:
			if found++; found == 1 {
				if _, err := io.Copy(out, files); err != nil {
					return err
				}
			}
		}
	}
}

// needsKey names the extensions with a download.
func needsKey(set *definition.Set) []string {
	var names []string
	for name, extension := range set.Extensions {
		for _, implementation := range extension.Implementations {
			if slices.ContainsFunc(implementation.Tools, func(t definition.Tool) bool { return t.URL != "" }) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
