package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

var unverifiedImage = errors.New("compatibility.source-unknown: image digest or contents unverified")
var digestPattern = regexp.MustCompile("^sha256:[a-f0-9]{64}$")

type RegistryLogin struct {
	Username, Password, CA []byte
	Proxy                  string
}

func (r RegistryLogin) command(ctx context.Context, ref, destination string) ([]byte, error) {
	host, rest, ok := strings.Cut(ref, "/")
	if !ok || host == "" || rest == "" || !strings.ContainsAny(host, ".:") || strings.ContainsAny(ref, " \t\n\r\\?#") || strings.Contains(host, "@") || strings.Contains(ref, "//") {
		return nil, unverifiedImage
	}
	tool, err := nativeexec.Qualify("/usr/bin/skopeo")
	if err != nil {
		return nil, err
	}
	entries := map[string]any{}
	if len(r.Username)+len(r.Password) > 0 {
		if len(r.Username) == 0 || len(r.Password) == 0 || bytes.ContainsRune(r.Username, ':') {
			return nil, unverifiedImage
		}
		entries[host] = map[string]string{"auth": base64.StdEncoding.EncodeToString(bytes.Join([][]byte{r.Username, r.Password}, []byte(":")))}
	}
	auth, err := json.Marshal(map[string]any{"auths": entries})
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{"auth.json": auth}
	if len(r.CA) > 0 {
		files["ca.crt"] = r.CA
	}
	names, release, err := Lend(files)
	if err != nil {
		return nil, err
	}
	defer release()
	dir := filepath.Dir(names["auth.json"])
	args := []string{"--command-timeout=10m", "--registries.d", dir}
	if destination == "" {
		args = append(args, "inspect", "--raw", "--authfile", names["auth.json"], "--cert-dir", dir, "--tls-verify=true", "docker://"+ref)
	} else {
		args = append(args, "copy", "--preserve-digests", "--src-authfile", names["auth.json"], "--src-cert-dir", dir, "--src-tls-verify=true", "docker://"+ref, "dir:"+destination)
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=" + dir, "LC_ALL=C"}
	if r.Proxy != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+r.Proxy)
	}
	var out limitedOutput
	cmd.Stdout = &out
	if nativeexec.Marked(ctx, cmd).Run() != nil {
		return nil, unverifiedImage
	}
	return out, nil
}

type descriptor struct {
	Digest   string
	Size     int64
	Platform struct{ OS, Architecture string }
}
type imageManifest struct {
	SchemaVersion int
	Layers        []descriptor
	Manifests     []descriptor
}

func imageSum(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (r RegistryLogin) manifest(ctx context.Context, ref string) (imageManifest, string, error) {
	data, err := r.command(ctx, ref, "")
	var m imageManifest
	if err != nil || json.Unmarshal(data, &m) != nil || m.SchemaVersion != 2 || ((len(m.Layers) == 0) == (len(m.Manifests) == 0)) {
		return m, "", unverifiedImage
	}
	sum := imageSum(data)
	if _, want, pinned := strings.Cut(ref, "@"); pinned && want != sum {
		return m, "", unverifiedImage
	}
	return m, sum, nil
}
func (r RegistryLogin) Digest(ctx context.Context, ref string) (string, error) {
	_, sum, err := r.manifest(ctx, ref)
	return sum, err
}

// Read only regular release files. Never unpack image paths, follow links
// or run image content. A later layer may replace or remove an earlier file.
func readLayer(file string, layer descriptor, keep func(string) bool, files map[string][]byte) error {
	if !digestPattern.MatchString(layer.Digest) || layer.Size <= 0 {
		return unverifiedImage
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != layer.Size || fmt.Sprintf("sha256:%x", h.Sum(nil)) != layer.Digest {
		return unverifiedImage
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	var src io.Reader = f
	var magic [2]byte
	if _, err = f.ReadAt(magic[:], 0); err != nil {
		return err
	}
	if magic == [2]byte{31, 139} {
		z, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer z.Close()
		src = z
	}
	tarball := tar.NewReader(io.LimitReader(src, 8<<30))
	for {
		hdr, err := tarball.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return unverifiedImage
		}
		name := path.Clean(hdr.Name)
		if !filepath.IsLocal(name) {
			return unverifiedImage
		}
		if base, ok := strings.CutPrefix(path.Base(name), ".wh."); ok {
			target := path.Join(path.Dir(name), base)
			if base == ".wh..opq" {
				target = path.Dir(name)
			}
			for old := range files {
				if target == "." || old == target || strings.HasPrefix(old, target+"/") {
					delete(files, old)
				}
			}
			continue
		}
		if !keep(name) {
			continue
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Size <= 0 || hdr.Size > 32<<20 || len(files) > 1024 {
			return unverifiedImage
		}
		data, err := io.ReadAll(tarball)
		if err != nil {
			return err
		}
		files[name] = data
		total := 0
		for _, v := range files {
			total += len(v)
		}
		if total > 128<<20 {
			return unverifiedImage
		}
	}
}

func (r RegistryLogin) Files(ctx context.Context, ref string, keep func(string) bool) (map[string][]byte, error) {
	repo, sum, ok := strings.Cut(ref, "@")
	if !ok || !digestPattern.MatchString(sum) {
		return nil, unverifiedImage
	}
	m, _, err := r.manifest(ctx, ref)
	if err != nil {
		return nil, err
	}
	if len(m.Manifests) > 0 {
		selected := ""
		for _, child := range m.Manifests {
			if child.Platform.OS == "linux" && child.Platform.Architecture == runtime.GOARCH {
				if selected != "" || !digestPattern.MatchString(child.Digest) {
					return nil, unverifiedImage
				}
				selected = child.Digest
			}
		}
		if selected == "" {
			return nil, unverifiedImage
		}
		ref = repo + "@" + selected
		m, _, err = r.manifest(ctx, ref)
		if err != nil || len(m.Layers) == 0 {
			return nil, unverifiedImage
		}
	}
	dir, err := os.MkdirTemp("", "bootwright-release-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if _, err = r.command(ctx, ref, dir); err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, layer := range m.Layers {
		if !digestPattern.MatchString(layer.Digest) {
			return nil, unverifiedImage
		}
		file := filepath.Join(dir, strings.TrimPrefix(layer.Digest, "sha256:"))
		if err = readLayer(file, layer, keep, files); err != nil {
			return nil, err
		}
	}
	return files, nil
}
