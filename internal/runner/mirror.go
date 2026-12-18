package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

// The writer login reaches the destination host alone; Pull reaches the origin alone.
type ReleaseMirror struct {
	Tool, Version, Channel       string
	Origin, Destination          string
	Pull, Username, Password, CA []byte
	Proxy, NoProxy               string
}

type MirrorSource struct {
	Source  string   `yaml:"source"`
	Mirrors []string `yaml:"mirrors"`
}

var errMirrorSources = errors.New("oc-mirror reported no image digest mirror set")

func (m ReleaseMirror) auth() ([]byte, error) {
	var config struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if json.Unmarshal(m.Pull, &config) != nil || config.Auths[m.Origin].Auth == "" {
		return nil, fmt.Errorf("the pull secret holds no login for %s", m.Origin)
	}
	host, _, _ := strings.Cut(m.Destination, "/")
	if len(m.Username) == 0 || len(m.Password) == 0 || strings.ContainsAny(string(m.Username), ":\r\n") {
		return nil, errors.New("the writer login is not a usable username and password")
	}
	writer := base64.StdEncoding.EncodeToString(append(append(append([]byte{}, m.Username...), ':'), m.Password...))
	return json.Marshal(map[string]any{"auths": map[string]any{
		m.Origin: map[string]string{"auth": config.Auths[m.Origin].Auth},
		host:     map[string]string{"auth": writer},
	}})
}

func (m ReleaseMirror) config() []byte {
	return fmt.Appendf(nil, `kind: ImageSetConfiguration
apiVersion: mirror.openshift.io/v2alpha1
mirror:
  platform:
    channels:
      - name: %s
        minVersion: %s
        maxVersion: %s
        type: ocp
`, m.Channel, m.Version, m.Version)
}

// Vendor messages are classified, never forwarded: they can carry tokens.
func MirrorRelease(ctx context.Context, m ReleaseMirror) ([]MirrorSource, error) {
	auth, err := m.auth()
	if err != nil {
		return nil, err
	}
	material := map[string][]byte{"auth.json": auth}
	if len(m.CA) > 0 {
		bundle, err := releaseRoots(m.CA)
		if err != nil {
			return nil, err
		}
		material["ca.crt"] = bundle
	}
	files, release, err := Lend(material)
	if err != nil {
		return nil, err
	}
	defer release()
	dir, err := os.MkdirTemp("", "bootwright-mirror-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	set := filepath.Join(dir, "imageset.yaml")
	if err = os.WriteFile(set, m.config(), 0600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Tool, "--v2", "-c", set, "--workspace", "file://"+dir, "--authfile", files["auth.json"],
		"--src-tls-verify=true", "--dest-tls-verify=true", "docker://"+m.Destination)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "KUBECONFIG=/dev/null", "LC_ALL=C"}
	if ca := files["ca.crt"]; ca != "" {
		cmd.Env = append(cmd.Env, "SSL_CERT_FILE="+ca)
	}
	if m.Proxy != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+m.Proxy, "NO_PROXY="+m.NoProxy)
	}
	var stderr releaseStderr
	cmd.Stderr = &stderr
	if err = nativeexec.Marked(ctx, cmd).Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, errors.New("unable to start the verified oc-mirror, check executable permissions and controller libraries")
		}
		return nil, fmt.Errorf("oc-mirror (%s): %s", exit.ProcessState, stderr.reason())
	}
	return mirrorSources(filepath.Join(dir, "working-dir", "cluster-resources"))
}

func mirrorSources(dir string) ([]MirrorSource, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "idms-oc-mirror.yaml"))
	if err != nil {
		return nil, errMirrorSources
	}
	var sources []MirrorSource
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	for {
		var set struct {
			Kind string `yaml:"kind"`
			Spec struct {
				Mirrors []MirrorSource `yaml:"imageDigestMirrors"`
			} `yaml:"spec"`
		}
		if err := decoder.Decode(&set); err != nil {
			break
		}
		if set.Kind == "ImageDigestMirrorSet" {
			sources = append(sources, set.Spec.Mirrors...)
		}
	}
	if len(sources) == 0 {
		return nil, errMirrorSources
	}
	return sources, nil
}
