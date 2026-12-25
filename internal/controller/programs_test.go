package controller

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
)

// signer is a vendor with a key of its own.
type signer struct {
	t    *testing.T
	home string
}

func newSigner(t *testing.T, more ...string) *signer {
	t.Helper()
	if _, err := os.Stat("/usr/bin/gpg"); err != nil {
		t.Skip("the program gpg is missing")
	}
	home, err := os.MkdirTemp("", "bw") // the path of its socket must be short
	ok(t, err)
	t.Cleanup(func() {
		_ = exec.Command("/usr/bin/gpgconf", "--homedir", home, "--kill", "all").Run()
		os.RemoveAll(home)
	})
	s := &signer{t, home}
	expires := "never"
	if len(more) > 0 {
		expires = "1d"
	}
	s.gpg(nil, append(more, "--quick-gen-key", "Vendor <vendor@example.test>", "ed25519", "sign", expires)...)
	return s
}

func (s *signer) gpg(in []byte, args ...string) []byte {
	s.t.Helper()
	cmd := exec.Command("/usr/bin/gpg", append([]string{"--homedir", s.home, "--batch", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
	cmd.Stdin = bytes.NewReader(in)
	var complaint bytes.Buffer
	cmd.Stderr = &complaint
	out, err := cmd.Output()
	if err != nil {
		s.t.Fatalf("gpg %v: %v %s", args, err, complaint.String())
	}
	return out
}

func (s *signer) key() string { return string(s.gpg(nil, "--armor", "--export")) }

func packed(files ...string) []byte {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	for i := 0; i < len(files); i += 2 {
		w.WriteHeader(&tar.Header{Name: files[i], Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(files[i+1]))})
		io.WriteString(w, files[i+1])
	}
	w.Close()
	z.Close()
	return out.Bytes()
}

func line(name string, content []byte) string {
	return fmt.Sprintf("%x  %s\n", sha256.Sum256(content), name)
}

// vendor serves files by path and counts the requests.
type vendor struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	count int
}

func newVendor(t *testing.T) *vendor {
	v := &vendor{files: map[string][]byte{}}
	v.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.count++
		content, found := v.files[r.URL.Path]
		if to, ok := strings.CutPrefix(string(content), "to "); ok {
			http.Redirect(w, r, to, http.StatusFound)
		} else if !found {
			http.NotFound(w, r)
		} else {
			w.Write(content)
		}
	}))
	t.Cleanup(v.Close)
	pool := x509.NewCertPool()
	pool.AddCert(v.Certificate())
	old := transport
	transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	t.Cleanup(func() { transport = old })
	return v
}

type setup struct {
	*Programs
	vendor         *vendor
	signer         *signer
	object         *input.Object
	implementation *definition.Implementation
	list           string
}

const archiveName = "demo-install-linux.tar.gz"

func newSetup(t *testing.T) *setup {
	s := &setup{Programs: &Programs{Host: fakeHost(t)}, vendor: newVendor(t), signer: newSigner(t)}
	write(t, s.Host.Root+"/usr/bin/iso", "", 0o755)
	write(t, s.Host.keyFile("demo"), s.signer.key(), 0o644)
	s.implementation = definitions().Extensions["demo"].Implementations["KubernetesCluster"]
	s.implementation.Tools[1].URL = s.vendor.URL + "/pub/{version}/" + archiveName
	s.object = &input.Object{Kind: &definition.Kind{Name: "KubernetesCluster"}, Name: "west", Spec: map[string]any{"version": "4.2.1"}}
	archive := packed("README.md", "read me", "demo-install", "the program 4.2.1")
	s.list = line(archiveName, archive) + line("demo-client-4.2.1.tar.gz", nil)
	s.vendor.files["/pub/4.2.1/"+archiveName] = archive
	s.sign(s.list)
	return s
}

func (s *setup) sign(list string) {
	s.vendor.files["/pub/4.2.1/sums.txt.gpg"] = s.signer.gpg([]byte(list), "--output", "-", "--sign")
}

func (s *setup) get(ctx context.Context) (string, error) {
	paths, err := s.Get(ctx, s.object, s.implementation)
	return paths["demo-install"], err
}

func wantFile(t *testing.T, path, text string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != text {
		t.Fatalf("%q %v", data, err)
	}
}

// Proves: CONTROLLER-22, CONTROLLER-83, CONTROLLER-84, CONTROLLER-88, CONTROLLER-89
func TestAProgramIsDownloadedOnceAndCheckedAgain(t *testing.T) {
	s := newSetup(t)
	missing, err := s.Missing(s.object, s.implementation)
	if err != nil || len(missing) != 1 || missing[0] != "demo-install 4.2.1" {
		t.Fatal(missing, err)
	}
	paths, err := s.Kept(t.Context(), s.object, s.implementation)
	if err != nil || paths["demo-install"] != "" || paths["iso"] != s.Host.Root+"/usr/bin/iso" || s.vendor.count != 0 {
		t.Fatal(paths, err, s.vendor.count)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			if _, err := s.get(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	program, err := s.get(t.Context())
	ok(t, err)
	wantFile(t, program, "the program 4.2.1")
	if s.vendor.count != 2 {
		t.Fatal(s.vendor.count, "requests")
	}

	// The next command needs no network, and takes the program from the verified file again.
	next := &Programs{Host: s.Host}
	s.vendor.Close()
	ok(t, os.WriteFile(program, []byte("changed"), 0o700))
	paths, err = next.Kept(t.Context(), s.object, s.implementation)
	ok(t, err)
	wantFile(t, paths["demo-install"], "the program 4.2.1")

	// A kept file that changed is refused, and stays so.
	archive := filepath.Join(s.Host.Base(), "downloads/demo/4.2.1/demo-install", archiveName)
	ok(t, os.WriteFile(archive, packed("demo-install", "something else"), 0o600))
	_, err = (&Programs{Host: s.Host}).Get(t.Context(), s.object, s.implementation)
	wantCode(t, err, "downloads.signature", "another SHA-256")
	s.object.Spec["version"] = "4.2.2"
	if missing, _ := s.Missing(s.object, s.implementation); len(missing) != 1 {
		t.Fatal("the file of another version counts")
	}
}

// rendered is a build with this program as Helm.
func rendered(program string) fstest.MapFS {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	io.WriteString(z, program)
	z.Close()
	return fstest.MapFS{".cache/render/helm.gz": {Data: packed.Bytes()}, ".cache/render/helm.sha256": {Data: []byte(line("-", []byte(program)))}}
}

// Proves: CONTROLLER-90
func TestAChangedProgramOfTheBuildIsUnpackedAgain(t *testing.T) {
	if !isRoot(t) {
		return
	}
	const genuine = "#!/bin/sh\necho rendered\n"
	build, base := rendered(genuine), t.TempDir()
	program, err := Unpacked(build, "helm", base)
	ok(t, err)
	for what, change := range map[string]func() error{
		"another content": func() error { return os.WriteFile(program, []byte("#!/bin/sh\necho foreign\n"), 0o700) },
		"open to others":  func() error { return os.Chmod(program, 0o777) },
		"a link": func() error {
			return errors.Join(os.Rename(program, base+"/elsewhere"), os.Symlink(base+"/elsewhere", program))
		},
		"of another account": func() error { return os.Chown(program, 1234, 1234) },
	} {
		ok(t, change())
		open, err := os.OpenFile(program, os.O_WRONLY|os.O_APPEND, 0) // whoever changed it
		ok(t, err)
		_, err = Unpacked(build, "helm", base)
		ok(t, err)
		_, err = open.WriteString("echo later\n")
		ok(t, errors.Join(err, open.Close()))
		wantFile(t, program, genuine)
		if info, err := os.Lstat(program); err != nil || info.Mode() != 0o700 || ownerOf(info) != os.Geteuid() {
			t.Error(what, info, err)
		}
	}
}

// Proves: CONTROLLER-90
func TestTheProgramsOfTheBuildAreUnpackedOnce(t *testing.T) {
	build, base := rendered("#!/bin/sh\necho rendered\n"), t.TempDir()
	var paths [4]string
	var group sync.WaitGroup
	for i := range paths {
		group.Go(func() { paths[i], _ = Unpacked(build, "helm", base) })
	}
	group.Wait()
	info, err := os.Stat(paths[0])
	ok(t, err)
	if out, err := exec.Command(paths[0]).Output(); err != nil || string(out) != "rendered\n" || paths[0] != paths[3] {
		t.Fatal(string(out), err, paths)
	}
	again, err := Unpacked(build, "helm", base)
	ok(t, err)
	if now, _ := os.Stat(again); !os.SameFile(info, now) {
		t.Error("it was unpacked again")
	}
	if left, _ := filepath.Glob(filepath.Dir(again) + "/.*"); len(left) > 0 {
		t.Error("left:", left)
	}
	_, err = Unpacked(build, "kustomize", base)
	wantCode(t, err, "internal", "has no kustomize")
	for what, spoil := range map[string]func(gz *[]byte){
		"half a program":  func(gz *[]byte) { *gz = (*gz)[:20] },
		"another program": func(gz *[]byte) { *gz = rendered("another")[".cache/render/helm.gz"].Data },
	} {
		build := rendered("a program")
		spoil(&build[".cache/render/helm.gz"].Data)
		base := t.TempDir()
		_, err = Unpacked(build, "helm", base)
		if left, _ := filepath.Glob(base + "/*/*"); err == nil || len(left) > 0 {
			t.Error(what, "was taken:", err, left)
		}
	}
}

// Proves: CONTROLLER-25
func TestAFIPSProgramIsOnlyForAnObjectWithFIPS(t *testing.T) {
	s := newSetup(t)
	s.implementation.Tools[1].FIPS = true
	program, err := s.get(t.Context())
	if err != nil || program != "" || s.vendor.count != 0 {
		t.Fatal(program, err, s.vendor.count)
	}
	s.object.Spec["security"] = map[string]any{"fips": map[string]any{"enabled": true}}
	mode := s.Host.Root + "/proc/sys/crypto/fips_enabled"
	for _, kernel := range []string{"", "0\n"} { // a kernel without FIPS has no such file
		if kernel != "" {
			write(t, mode, kernel, 0o644)
		}
		_, err = s.Missing(s.object, s.implementation)
		wantCode(t, err, "controller.fips-required", "demo-install")
		_, err = s.get(t.Context())
		if e := wantCode(t, err, "controller.fips-required", "FIPS mode"); e.Object != "KubernetesCluster/west" || s.vendor.count != 0 {
			t.Fatal(e.Object, s.vendor.count)
		}
	}
	write(t, mode, "1\n", 0o644)
	program, err = s.get(t.Context())
	ok(t, err)
	wantFile(t, program, "the program 4.2.1")
}

// Proves: CONTROLLER-47, CONTROLLER-68, CONTROLLER-85, CONTROLLER-86, CONTROLLER-87, CONTROLLER-88
func TestWhatIsNotProvedIsNotKept(t *testing.T) {
	const at = "/pub/4.2.1/"
	for name, c := range map[string]struct {
		spoil      func(*setup)
		code, text string
	}{
		"another file":    {func(s *setup) { s.vendor.files[at+archiveName] = packed("demo-install", "x") }, "downloads.signature", "another SHA-256"},
		"another list":    {func(s *setup) { s.vendor.files[at+"sums.txt.gpg"] = []byte(s.list) }, "downloads.signature", "not good"},
		"a pre-release":   {func(s *setup) { s.sign(strings.ReplaceAll(s.list, "4.2.1", "4.2.1-rc.1")) }, "downloads.signature", "another version"},
		"another release": {func(s *setup) { s.sign(strings.ReplaceAll(s.list, "4.2.1", "4.2.10")) }, "downloads.signature", "another version"},
		"named twice":     {func(s *setup) { s.sign(s.list + s.list) }, "downloads.signature", "2 lines"},
		"not named":       {func(s *setup) { s.sign(line("demo-client-4.2.1.tar.gz", nil)) }, "downloads.signature", "0 lines"},
		"another signer": {func(s *setup) {
			s.vendor.files[at+"sums.txt.gpg"] = newSigner(s.signer.t).gpg([]byte(s.list), "--output", "-", "--sign")
		}, "downloads.signature", "no key"},
		"weak hash": {func(s *setup) {
			s.vendor.files[at+"sums.txt.gpg"] = s.signer.gpg([]byte(s.list), "--output", "-", "--digest-algo", "SHA1", "--allow-weak-digest-algos", "--sign")
		}, "downloads.signature", "not good"},
		"no key":        {func(s *setup) { os.Remove(s.Host.keyFile("demo")) }, "downloads.no-key", "is missing"},
		"no key inside": {func(s *setup) { os.WriteFile(s.Host.keyFile("demo"), []byte("hello"), 0o600) }, "downloads.no-key", "no public key"},
		"expired key": {func(s *setup) {
			old := newSigner(s.signer.t, "--faked-system-time", "20200101T000000!")
			os.WriteFile(s.Host.keyFile("demo"), []byte(old.key()), 0o600)
		}, "downloads.no-key", "expired"},
		"open key file": {func(s *setup) { os.Chmod(s.Host.keyFile("demo"), 0o666) }, "controller.not-ready", "another account"},
		"key behind a link": {func(s *setup) {
			file, open := s.Host.keyFile("demo"), s.Host.Root+"/open"
			ok(t, errors.Join(os.Mkdir(open, 0o700), os.Chmod(open, 0o777), os.Rename(file, open+"/key"), os.Symlink(open+"/key", file)))
		}, "controller.not-ready", "/open"},
		"program twice": {func(s *setup) {
			archive := packed("a/demo-install", "x", "b/demo-install", "y")
			s.vendor.files[at+archiveName] = archive
			s.sign(line(archiveName, archive) + line("client-4.2.1", nil))
		}, "downloads.archive", "2 files"},
		"no program": {func(s *setup) {
			archive := packed("other", "x")
			s.vendor.files[at+archiveName] = archive
			s.sign(line(archiveName, archive) + line("client-4.2.1", nil))
		}, "downloads.archive", "0 files"},
		"not there":    {func(s *setup) { delete(s.vendor.files, at+archiveName) }, "downloads.failed", "127.0.0.1"},
		"no https":     {func(s *setup) { s.vendor.files[at+archiveName] = []byte("to http://127.0.0.1:1/x") }, "downloads.failed", "has no https"},
		"unknown cert": {func(s *setup) { transport = &http.Transport{TLSClientConfig: &tls.Config{}} }, "downloads.failed", "certificate"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t)
			c.spoil(s)
			_, err := s.get(t.Context())
			e := wantCode(t, err, c.code, c.text)
			if c.code != "controller.not-ready" && e.Object != "KubernetesCluster/west" {
				t.Error("no object:", e.Object)
			}
			left, _ := filepath.Glob(s.Host.Base() + "/downloads/demo/*/*")
			hidden, _ := filepath.Glob(s.Host.Base() + "/downloads/demo/*/.*")
			if len(left)+len(hidden) > 0 {
				t.Error("something is left:", left, hidden)
			}
		})
	}
}

// Proves: CONTROLLER-85
func TestASilentServerAndAnInterrupt(t *testing.T) {
	s := newSetup(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer listener.Close()
	s.implementation.Tools[1].URL = "https://" + listener.Addr().String() + "/{version}/x"
	defer func(d time.Duration) { silence = d }(silence)
	silence = 50 * time.Millisecond
	_, err = s.get(t.Context())
	wantCode(t, err, "downloads.failed", "nothing came")
	silence = time.Minute
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	s.Programs = &Programs{Host: s.Host}
	if _, err = s.get(ctx); err == nil {
		t.Fatal("the end of the command does not end the download")
	}
}

// Proves: CONTROLLER-88
func TestAnotherCommandWasFaster(t *testing.T) {
	s := newSetup(t)
	inner, reached, goOn := s.vendor.Config.Handler, make(chan bool), make(chan bool)
	var held atomic.Bool
	s.vendor.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, archiveName) && held.CompareAndSwap(false, true) {
			reached <- true
			<-goOn
		}
		inner.ServeHTTP(w, r)
	})
	slow := make(chan error, 1)
	go func() { _, err := s.get(t.Context()); slow <- err }()
	<-reached
	paths, err := (&Programs{Host: s.Host}).Get(t.Context(), s.object, s.implementation)
	ok(t, err)
	folder := filepath.Dir(filepath.Dir(paths["demo-install"]))
	before, err := os.Stat(folder)
	ok(t, err)
	goOn <- true
	ok(t, <-slow)
	if after, err := os.Stat(folder); err != nil || !os.SameFile(before, after) {
		t.Error("the folder of a program that another command uses was replaced:", err)
	}
	if left, _ := filepath.Glob(filepath.Dir(folder) + "/.*"); len(left) > 0 {
		t.Error("left:", left)
	}
}

// Proves: NETWORKS-43, NETWORKS-44
func TestTheAuthorityOfAProxyCountsOnlyBehindIt(t *testing.T) {
	s := newSetup(t)
	authority := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.vendor.Certificate().Raw})
	transport = &http.Transport{TLSClientConfig: &tls.Config{}} // as in the program: only what the system trusts
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vendor, err := net.Dial("tcp", r.Host)
		if r.Method != http.MethodConnect || err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		client, sent, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		go func() { io.Copy(vendor, sent); vendor.Close() }() // it can have the first byte already
		io.Copy(client, vendor)
		client.Close()
	}))
	defer proxy.Close()
	get := func(exceptions string) error {
		p := &Programs{Host: s.Host, Authority: authority, Proxy: call.Proxy{HTTPS: proxy.URL, Exceptions: exceptions}}
		_, err := p.Get(t.Context(), s.object, s.implementation)
		return err
	}
	wantCode(t, get("127.0.0.1"), "downloads.failed", "certificate")
	ok(t, get(""))
}

// Proves: NETWORKS-43
func TestThroughWhichProxy(t *testing.T) {
	proxy := call.Proxy{HTTPS: "http://proxy.example.test:3128", Exceptions: "direct.example.test, .internal.test,192.0.2.0/24,2001:db8::1"}
	for host, direct := range map[string]bool{
		"mirror.example.test": false, "direct.example.test": true, "a.internal.test": true, "internal.test": false,
		"192.0.2.7": true, "198.51.100.7": false, "[2001:db8::1]": true,
	} {
		way, err := through(proxy, &url.URL{Scheme: "https", Host: host + ":443"})
		if err != nil || (way == nil) != direct {
			t.Error(host, way, err)
		}
	}
	if way, err := through(call.Proxy{}, &url.URL{Host: "x"}); way != nil || err != nil {
		t.Error(way, err)
	}
}

// Proves: CONTROLLER-68
func TestCarries(t *testing.T) {
	for name, want := range map[string]bool{
		"demo-4.2.1.tar.gz": true, "4.2.1": true, "demo-4.2.10.tar.gz": false, "demo-14.2.1": false, "demo-4.2.1.3": false, "x.4.2.1": false,
		"demo-4.2.1-x86_64.rpm": true, "demo-4.2.1-arm64": true, "demo-v4.2.1.zip": true, "demo-4.2.1.": false,
		"demo-4.2.1-rc.1.tar.gz": false, "demo-4.2.1-ec.3.tar.gz": false, "demo-4.2.1-0.nightly-2026-01-01.tar.gz": false, "demo-4.2.1+old.tar.gz": false,
		"demo-4.2.1_test.tar.gz": false, "demo-4.2.1.rc1.tar.gz": false, "demo-4.2.1-arm64-rc.1.tar.gz": false,
	} {
		if carries(name, "4.2.1") != want {
			t.Error(name)
		}
	}
}
