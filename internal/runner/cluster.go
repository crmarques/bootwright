package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

var InvalidAccess = diagnostics.ErrAccessNotReady

// Only static, self-contained administrator credentials are admissible.
// No exec plugins, file paths, proxies, impersonation or insecure overrides.
func ValidateAccess(data []byte, endpoint string) error {
	var cfg struct {
		APIVersion  string `yaml:"apiVersion"`
		Kind        string
		Current     string `yaml:"current-context"`
		Preferences map[string]any
		Clusters    []struct {
			Name    string
			Cluster map[string]any
		}
		Users []struct {
			Name string
			User map[string]any
		}
		Contexts []struct {
			Name    string
			Context map[string]string
		}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF || !(cfg.APIVersion == "" && cfg.Kind == "" || cfg.APIVersion == "v1" && cfg.Kind == "Config") || len(cfg.Clusters) != 1 || len(cfg.Contexts) != 1 || len(cfg.Users) != 1 || cfg.Current == "" || cfg.Contexts[0].Name != cfg.Current {
		return InvalidAccess
	}
	context := cfg.Contexts[0].Context
	user, cluster := cfg.Users[0], cfg.Clusters[0]
	if context["cluster"] != cluster.Name || context["user"] != user.Name || cluster.Name == "" || user.Name == "" || len(context) != 2 || len(cluster.Cluster) != 2 || cluster.Cluster["server"] != endpoint || !strings.HasPrefix(endpoint, "https://") {
		return InvalidAccess
	}
	required := func(m map[string]any, key string) bool { v, _ := m[key].(string); return v != "" }
	if !required(cluster.Cluster, "certificate-authority-data") {
		return InvalidAccess
	}
	if len(user.User) == 1 && required(user.User, "token") || len(user.User) == 2 && required(user.User, "client-certificate-data") && required(user.User, "client-key-data") {
		return nil
	}
	return InvalidAccess
}

type Cluster struct {
	config []byte
	binary string
}

func OpenCluster(config []byte, endpoint, binary string) (Cluster, error) {
	if err := ValidateAccess(config, endpoint); err != nil {
		return Cluster{}, err
	}
	binary, err := nativeexec.Qualify(binary)
	if err != nil {
		return Cluster{}, err
	}
	return Cluster{config, binary}, nil
}
func (c Cluster) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	timeout := "--request-timeout=30s"
	// A remote process may need longer than a single API read to start.
	if len(args) > 0 && args[0] == "exec" {
		timeout = "--request-timeout=5m"
	}
	return c.run(ctx, in, append([]string{timeout}, args...)...)
}

// AccessIdentity names the API server and client credential of a single
// cluster kubeconfig. The installer rewrites its trust bundle in place.
func AccessIdentity(config []byte) (string, error) {
	var data struct {
		Clusters []struct{ Cluster struct{ Server string } }
		Users    []struct {
			User struct {
				Certificate string `yaml:"client-certificate-data"`
				Key         string `yaml:"client-key-data"`
			}
		}
	}
	if yaml.Unmarshal(config, &data) != nil || len(data.Clusters) != 1 || len(data.Users) != 1 {
		return "", InvalidAccess
	}
	server, user := data.Clusters[0].Cluster.Server, data.Users[0].User
	if !strings.HasPrefix(server, "https://") || user.Certificate == "" || user.Key == "" {
		return "", InvalidAccess
	}
	sum := sha256.Sum256([]byte(server + "\x00" + user.Certificate + "\x00" + user.Key))
	return hex.EncodeToString(sum[:]), nil
}

// VirtualizationVersion probes only the client and the configured host.
// virtctl lacks the oc request-timeout flag.
func VirtualizationVersion(ctx context.Context, config []byte, binary string) ([]byte, error) {
	var data struct {
		Clusters []struct{ Cluster struct{ Server string } }
	}
	if yaml.Unmarshal(config, &data) != nil || len(data.Clusters) != 1 {
		return nil, InvalidAccess
	}
	client, err := OpenCluster(config, data.Clusters[0].Cluster.Server, binary)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return client.run(ctx, nil, "version")
}

func (c Cluster) run(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	paths, cleanup, err := Lend(map[string][]byte{"kubeconfig": c.config})
	if err != nil {
		return nil, err
	}
	defer cleanup()
	dir, err := os.MkdirTemp("", "bootwright-oc-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, c.binary, args...)
	cmd.Env = []string{"LC_ALL=C", "HOME=" + dir, "PATH=/usr/bin:/bin", "KUBECONFIG=" + paths["kubeconfig"]}
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(in)
	var out limitedOutput
	cmd.Stdout = &out
	if err = nativeexec.Marked(ctx, cmd).Run(); err != nil {
		return nil, errors.New("cluster command failed")
	}
	return out, nil
}

type limitedOutput []byte

func (o *limitedOutput) Write(p []byte) (int, error) {
	if len(*o)+len(p) > 32<<20 {
		return 0, errors.New("cluster response too large")
	}
	*o = append(*o, p...)
	return len(p), nil
}
