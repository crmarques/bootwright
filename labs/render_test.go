package labs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/plan"
)

// A render is one selection of a case's feature switches. refuses marks a
// render whose plan the current build refuses: the text the refusal carries.
// The planning test fails when a render refuses otherwise or does not
// refuse, so the mark leaves with the gap it names.
type render struct {
	name    string
	sets    []string
	refuses string
}

var renders = map[string][]render{
	"lab-rhel": {
		{name: "default"},
		{name: "fips", sets: []string{"security.fips=true"}},
		{name: "tpm2", sets: []string{"security.tpm2=true"}},
		{name: "registration", sets: []string{"registration.enabled=true"}},
		{name: "registration and release updates", sets: []string{"registration.enabled=true", "registration.updateWithinRelease=true"}},
		{name: "proxy off", sets: []string{"proxy.enabled=false"}},
		{name: "ipv6", sets: []string{"ipv6=true"}},
	},
	"lab-sno": {
		{name: "default"},
		{name: "fips", sets: []string{"security.fips=true"}},
		{name: "tpm2", sets: []string{"security.tpm2=true"}},
		{name: "proxy on", sets: []string{"proxy.enabled=true"}},
		{name: "ipv6", sets: []string{"ipv6=true"}},
		{name: "nmstate on", sets: nmstatePins("addons.nmstate=true")},
		{name: "metallb on", sets: metallbPins("addons.metallb=true")},
	},
	"lab-3-nodes-ceph": withRefusal(osdRefusal, []render{
		{name: "default"},
		{name: "recovery", sets: []string{"recovery.enabled=true"}},
		{name: "fips", sets: []string{"security.fips=true"}},
		{name: "proxy off", sets: []string{"proxy.enabled=false"}},
		{name: "block off", sets: []string{"ceph.services.block=false"}},
		{name: "file off", sets: []string{"ceph.services.file=false"}},
		{name: "object off", sets: []string{"ceph.services.object=false"}},
		{name: "nfs off", sets: []string{"ceph.services.nfs=false"}},
		{name: "smb off", sets: []string{"ceph.services.smb=false"}},
		{name: "observability off", sets: []string{"ceph.services.observability=false"}},
		{name: "nvmeof on", sets: []string{"ceph.services.nvmeof=true"}},
		{name: "nvmeof on block off", sets: []string{"ceph.services.nvmeof=true", "ceph.services.block=false"}},
		{name: "nvmeof on file off", sets: []string{"ceph.services.nvmeof=true", "ceph.services.file=false"}},
		{name: "nvmeof on object off", sets: []string{"ceph.services.nvmeof=true", "ceph.services.object=false"}},
		{name: "nvmeof on observability off", sets: []string{"ceph.services.nvmeof=true", "ceph.services.observability=false"}},
		{name: "nvmeof only", sets: []string{
			"ceph.services.nvmeof=true",
			"ceph.services.block=false", "ceph.services.file=false", "ceph.services.object=false",
			"ceph.services.nfs=false", "ceph.services.smb=false", "ceph.services.observability=false",
		}},
		{name: "every group off", sets: []string{
			"ceph.services.block=false", "ceph.services.file=false", "ceph.services.object=false",
			"ceph.services.nfs=false", "ceph.services.smb=false", "ceph.services.observability=false",
		}},
	}),
}

// osdRefusal names the gap that stops every Ceph render: the OSD rule selects
// disks by the serial or WWN of a declared data disk, and a virtual Machine
// cannot declare one.
const osdRefusal = "must select unused declared data disks"

func withRefusal(refuses string, list []render) []render {
	for i := range list {
		list[i].refuses = refuses
	}
	return list
}

func nmstatePins(extra ...string) []string {
	return append(extra, "addons.subscriptions.nmstate.channel=stable", "addons.subscriptions.nmstate.startingCSV=kubernetes-nmstate-operator.v4.22.0")
}

func metallbPins(extra ...string) []string {
	return append(extra, "addons.subscriptions.metallb.channel=stable", "addons.subscriptions.metallb.startingCSV=metallb-operator.v4.22.0")
}

const probeAddress = "203.0.113.10"

func requireHelm(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		nativegate.Missing(t, "helm is required to render a lab case")
	}
}

// route writes an ip command that answers a route probe with a fixed
// documentation address, so that no render reads this host's routes.
func route(t testing.TB, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func probe(t testing.TB) string {
	return route(t, "echo '192.0.2.1 via 203.0.113.1 dev eth0 src "+probeAddress+" uid 1000'")
}

type result struct {
	stdout, stderr string
	err            error
}

func renderScript(t testing.TB, script, tools, name string, args ...string) result {
	t.Helper()
	command := exec.Command(script, append([]string{name}, args...)...)
	command.Env = append(os.Environ(), "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	return result{stdout.String(), stderr.String(), err}
}

func scriptPath(t testing.TB) string {
	t.Helper()
	script, err := filepath.Abs("render.sh")
	if err != nil {
		t.Fatal(err)
	}
	return script
}

func caseNames(t testing.TB) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "_base" {
			continue
		}
		for _, required := range []string{"values.yaml", "templates"} {
			if _, err := os.Stat(filepath.Join(entry.Name(), required)); err != nil {
				t.Fatalf("labs/%s is not a case: %v", entry.Name(), err)
			}
		}
		names = append(names, entry.Name())
	}
	return names
}

func renderCase(t testing.TB, name string, sets ...string) string {
	t.Helper()
	requireHelm(t)
	out := filepath.Join(t.TempDir(), "input")
	args := []string{"--out-dir", out}
	for _, set := range sets {
		args = append(args, "--set", set)
	}
	if r := renderScript(t, scriptPath(t), probe(t), name, args...); r.err != nil {
		t.Fatalf("render %s %v: %v\n%s", name, sets, r.err, r.stderr)
	}
	return out
}

func admit(t testing.TB, dir string) (*blueprint.Admission, error) {
	t.Helper()
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	return blueprint.Resolve(t.Context(), src.Files, catalog)
}

func describe(err error) string {
	var failure *diagnostics.Failure
	if !errors.As(err, &failure) {
		return err.Error()
	}
	var lines []string
	for _, d := range failure.Diagnostics {
		lines = append(lines, d.Code+": "+d.Message)
	}
	return strings.Join(lines, "\n")
}

// Proves: REHEARSAL-1
func TestEveryCaseHasRenders(t *testing.T) {
	names := caseNames(t)
	for name := range renders {
		if !slices.Contains(names, name) {
			t.Errorf("renders names %q, which is not a case under labs/", name)
		}
	}
	for _, name := range names {
		if len(renders[name]) == 0 {
			t.Errorf("labs/%s has no entry in renders; list the renders its README selects", name)
		}
	}
}

// Proves: REHEARSAL-1
func TestEveryRenderValidates(t *testing.T) {
	requireHelm(t)
	for name, list := range renders {
		for _, r := range list {
			t.Run(name+"/"+r.name, func(t *testing.T) {
				t.Parallel()
				_, err := admit(t, renderCase(t, name, r.sets...))
				switch {
				case err == nil && r.refuses == "":
				case err == nil:
					t.Errorf("validate no longer refuses with %q; drop the refuses mark", r.refuses)
				case r.refuses != "" && strings.Contains(describe(err), r.refuses):
				default:
					t.Errorf("validate refuses the render:\n%s", describe(err))
				}
			})
		}
	}
}

// A render validates when its objects are well formed; only a plan proves
// that the build can reconcile them. A render that validate refuses with its
// mark has no plan to build.
// Proves: REHEARSAL-1
func TestEveryRenderPlans(t *testing.T) {
	requireHelm(t)
	for name, list := range renders {
		for _, r := range list {
			t.Run(name+"/"+r.name, func(t *testing.T) {
				t.Parallel()
				b, err := admit(t, renderCase(t, name, r.sets...))
				if err != nil {
					if r.refuses == "" {
						t.Fatalf("validate refuses the render:\n%s", describe(err))
					}
					t.Skipf("validate refuses the render with %q", r.refuses)
				}
				p, err := plan.Build(b, nil, false)
				if err != nil {
					t.Fatalf("the plan refuses: %s", describe(err))
				}
				for _, o := range b.Objects {
					if o.Kind != api.Machine && o.Kind != api.OpenShiftCluster && o.Kind != api.CephCluster {
						continue
					}
					id := string(o.Kind) + "/" + o.Metadata.Name
					if !slices.ContainsFunc(p.Steps, func(s plan.Step) bool { return s.Object == id }) {
						t.Errorf("the plan has no step for %s", id)
					}
				}
			})
		}
	}
}

// claims lists what a context takes on its controller host: a listening
// port per managed service, each libvirt bridge and each NAT or routed
// prefix, and each guest address.
func claims(t testing.TB, b *blueprint.Admission) (ports map[string]bool, bridges map[string]bool, prefixes []netip.Prefix) {
	t.Helper()
	ports, bridges = map[string]bool{}, map[string]bool{}
	listen := func(machine string, kind api.Kind, declared *int) {
		ports[fmt.Sprintf("%s:%d", machine, api.ServicePort(kind, declared))] = true
	}
	for _, o := range b.Objects {
		switch s := o.Spec.(type) {
		case *api.ProxySpec:
			if s.Managed != nil {
				listen(s.Managed.MachineRef, api.Proxy, s.Managed.Port)
			}
		case *api.DNSServerSpec:
			if s.Managed != nil {
				listen(s.Managed.MachineRef, api.DNSServer, nil)
			}
		case *api.NTPServerSpec:
			if s.Managed != nil {
				listen(s.Managed.MachineRef, api.NTPServer, nil)
			}
		case *api.RegistrySpec:
			if s.Managed != nil {
				listen(s.Managed.MachineRef, api.Registry, s.Managed.Port)
			}
		case *api.ArtifactServerSpec:
			listen(s.MachineRef, api.ArtifactServer, s.Port)
		case *api.NetworkSpec:
			if s.Libvirt == nil {
				continue
			}
			bridges[s.Libvirt.Bridge] = true
			for _, subnet := range []*api.Subnet{s.IPv4, s.IPv6} {
				if subnet != nil {
					prefixes = append(prefixes, netip.MustParsePrefix(subnet.CIDR))
				}
			}
		}
	}
	return ports, bridges, prefixes
}

func conflicts(t testing.TB, a, b *blueprint.Admission) []string {
	t.Helper()
	var found []string
	aPorts, aBridges, aPrefixes := claims(t, a)
	bPorts, bBridges, bPrefixes := claims(t, b)
	for port := range aPorts {
		if bPorts[port] {
			found = append(found, "port "+port)
		}
	}
	for bridge := range aBridges {
		if bBridges[bridge] {
			found = append(found, "bridge "+bridge)
		}
	}
	for _, x := range aPrefixes {
		for _, y := range bPrefixes {
			if x.Overlaps(y) {
				found = append(found, fmt.Sprintf("prefix %s overlaps %s", x, y))
			}
		}
	}
	slices.Sort(found)
	return found
}

// A second context of one host needs its own name, bridge, subnet, guest
// address and ports; the shared defaults of one case claim the same ones.
// Proves: REHEARSAL-7
func TestTwoContextsClaimDisjointHostReservations(t *testing.T) {
	requireHelm(t)
	first, err := admit(t, renderCase(t, "lab-rhel"))
	if err != nil {
		t.Fatal(describe(err))
	}
	same, err := admit(t, renderCase(t, "lab-rhel", "name=lab-other"))
	if err != nil {
		t.Fatal(describe(err))
	}
	if got := conflicts(t, first, same); len(got) < 4 {
		t.Fatalf("two renders with the same defaults must conflict on ports, bridge and prefix, got %v", got)
	}
	second, err := admit(t, renderCase(t, "lab-rhel",
		"name=lab-other",
		"host.bridge=virbr-other",
		"host.cidr=203.0.113.64/26",
		"host.gateway=203.0.113.65",
		"host.cidrV6=2001:db8:52::/64",
		"host.gatewayV6=2001:db8:52::1",
		"host.ports.artifacts=9443",
		"host.ports.proxy=4128",
		"dns.shared="+probeAddress,
		"ntp.shared="+probeAddress,
		"guest.address=203.0.113.70",
	))
	if err != nil {
		t.Fatal(describe(err))
	}
	if got := conflicts(t, first, second); len(got) != 0 {
		t.Fatalf("contexts claim the same host reservations: %v", got)
	}
}

// stage copies the labs tree under a throwaway repository root, so that a
// refusal of the repository, an unknown kit or a surviving template can be
// provoked without touching the real tree.
func stage(t testing.TB) (root, script string) {
	t.Helper()
	root = t.TempDir()
	labs := filepath.Join(root, "labs")
	if err := os.Mkdir(labs, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cp", "-R", "--", ".", labs).CombinedOutput(); err != nil {
		t.Fatalf("copy the labs: %v\n%s", err, out)
	}
	return root, filepath.Join(labs, "render.sh")
}

func addCase(t testing.TB, root, name, kits string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, "labs", name)
	files["values.yaml"] = "host:\n  address: 192.0.2.10\n" + files["values.yaml"]
	if kits != "" {
		files["kits.txt"] = kits
	}
	for path, content := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "templates")); err != nil {
		t.Fatal("a case needs a template")
	}
}

const document = "apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: probe\n"

// Proves: REHEARSAL-2
func TestRenderRefusesWhereItWouldOverwrite(t *testing.T) {
	requireHelm(t)
	root, script := stage(t)
	tools := probe(t)

	inside := filepath.Join(root, "ignored", "out")
	r := renderScript(t, script, tools, "lab-rhel", "--out-dir", inside)
	if r.err == nil || !strings.Contains(r.stderr, "refusing to render inside the repository") {
		t.Fatalf("a render inside the repository was not refused: %v %s", r.err, r.stderr)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatalf("the refused render left %s: %v", inside, err)
	}
	r = renderScript(t, script, tools, "lab-rhel", "--out-dir", root)
	if r.err == nil || !strings.Contains(r.stderr, "inside the repository") {
		t.Fatalf("the repository root was not refused: %v %s", r.err, r.stderr)
	}

	outside := t.TempDir()
	keep := filepath.Join(outside, "notes.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = renderScript(t, script, tools, "lab-rhel", "--out-dir", outside)
	if r.err == nil || !strings.Contains(r.stderr, "not empty and not an earlier render") {
		t.Fatalf("a directory of another purpose was not refused: %v %s", r.err, r.stderr)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "mine" {
		t.Fatalf("the refused render changed the directory: %v %q", err, data)
	}

	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r = renderScript(t, script, tools, "lab-rhel", "--out-dir", file); r.err == nil || !strings.Contains(r.stderr, "is not a directory") {
		t.Fatalf("a file was not refused: %v %s", r.err, r.stderr)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if r = renderScript(t, script, tools, "lab-rhel", "--out-dir", link); r.err == nil || !strings.Contains(r.stderr, "is not a directory") {
		t.Fatalf("a link was not refused: %v %s", r.err, r.stderr)
	}
}

// Proves: REHEARSAL-2
func TestRenderReplacesAnEarlierRenderWhole(t *testing.T) {
	requireHelm(t)
	_, script := stage(t)
	tools := probe(t)
	out := filepath.Join(t.TempDir(), "input")
	if r := renderScript(t, script, tools, "lab-rhel", "--out-dir", out); r.err != nil {
		t.Fatal(r.stderr)
	}
	stale := filepath.Join(out, "stale.yaml")
	if err := os.WriteFile(stale, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := renderScript(t, script, tools, "lab-rhel", "--out-dir", out, "--set", "registration.enabled=true"); r.err != nil {
		t.Fatal(r.stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("an earlier render survived a new one: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "entitlements", "rhel-rhsm.yaml")); err != nil {
		t.Fatalf("the new render lacks its object: %v", err)
	}

	broken := renderScript(t, script, tools, "lab-rhel", "--out-dir", out, "--set", "guest.cpu=[")
	if broken.err == nil {
		t.Fatal("a broken value was accepted")
	}
	if _, err := os.Stat(filepath.Join(out, "entitlements", "rhel-rhsm.yaml")); err != nil {
		t.Fatalf("a failed render damaged the earlier one: %v", err)
	}
}

// Proves: REHEARSAL-3
func TestRenderRefusesSurvivingTemplateSyntaxAndBadKits(t *testing.T) {
	requireHelm(t)
	root, script := stage(t)
	tools := probe(t)
	out := filepath.Join(t.TempDir(), "input")

	addCase(t, root, "literal", "", map[string]string{"templates/environment.yaml": document + "  note: '{{ \"{{\" }} left'\n"})
	r := renderScript(t, script, tools, "literal", "--out-dir", out)
	if r.err == nil || !strings.Contains(r.stderr, "template syntax survived") {
		t.Fatalf("surviving template syntax was accepted: %v %s", r.err, r.stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the refused render left its output: %v", err)
	}

	addCase(t, root, "unknown-kit", "no-such-kit\n", map[string]string{"templates/environment.yaml": document})
	if r = renderScript(t, script, tools, "unknown-kit", "--out-dir", out); r.err == nil || !strings.Contains(r.stderr, "unknown kit: no-such-kit") {
		t.Fatalf("an unknown kit was accepted: %v %s", r.err, r.stderr)
	}

	addCase(t, root, "clash", "helpers\n", map[string]string{"templates/_helpers.tpl": "{{- define \"x\" -}}x{{- end -}}\n", "templates/environment.yaml": document})
	if r = renderScript(t, script, tools, "clash", "--out-dir", out); r.err == nil || !strings.Contains(r.stderr, "both hold templates/_helpers.tpl") {
		t.Fatalf("a kit file that shares a path with a template was accepted: %v %s", r.err, r.stderr)
	}

	if r = renderScript(t, script, tools, "no-such-case", "--out-dir", out); r.err == nil || !strings.Contains(r.stderr, "unknown case") {
		t.Fatalf("an unknown case was accepted: %v %s", r.err, r.stderr)
	}
}

// Proves: REHEARSAL-4
func TestRenderTakesTheDefaultRouteAddressAndNamesItsLoss(t *testing.T) {
	requireHelm(t)
	out := renderCase(t, "lab-rhel")
	data, err := os.ReadFile(filepath.Join(out, "infra", "machines", "controller.yaml"))
	if err != nil || !strings.Contains(string(data), "address: "+probeAddress) {
		t.Fatalf("auto did not take the default-route address: %v\n%s", err, data)
	}

	lost := route(t, "echo 'RTNETLINK answers: Network is unreachable' >&2; exit 2")
	target := filepath.Join(t.TempDir(), "input")
	r := renderScript(t, scriptPath(t), lost, "lab-rhel", "--out-dir", target)
	if r.err == nil {
		t.Fatal("auto rendered without a default route")
	}
	for _, want := range []string{"ip -4 route get 192.0.2.1", "no default route was found"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("the refusal lacks %q:\n%s", want, r.stderr)
		}
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("the refused render left its output: %v", err)
	}

	r = renderScript(t, scriptPath(t), lost, "lab-rhel", "--out-dir", target, "--set", "host.address=192.0.2.77")
	if r.err != nil {
		t.Fatalf("an explicit address needs no route: %s", r.stderr)
	}
}

// Proves: REHEARSAL-5
func TestRenderAppliesValuesFilesThenSets(t *testing.T) {
	requireHelm(t)
	values := filepath.Join(t.TempDir(), "mine.yaml")
	if err := os.WriteFile(values, []byte("guest:\n  cpu: 6\n  memoryMiB: 7168\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "input")
	if r := renderScript(t, scriptPath(t), probe(t), "lab-rhel", "--out-dir", out, "--values", values, "--set", "guest.memoryMiB=5120"); r.err != nil {
		t.Fatal(r.stderr)
	}
	data, err := os.ReadFile(filepath.Join(out, "infra", "providers", "lab-libvirt.yaml"))
	if err != nil || !strings.Contains(string(data), "cpu: 6") || !strings.Contains(string(data), "memoryMiB: 5120") {
		t.Fatalf("the overrides did not apply in order: %v\n%s", err, data)
	}
	if r := renderScript(t, scriptPath(t), probe(t), "lab-rhel", "--out-dir", out, "--values", filepath.Join(t.TempDir(), "absent.yaml")); r.err == nil || !strings.Contains(r.stderr, "values file not found") {
		t.Fatalf("a missing values file was accepted: %v %s", r.err, r.stderr)
	}
}

var documentation = []netip.Prefix{
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
}

// Tracked case files hold documentation addresses only, so that no host's
// real address reaches the repository.
// Proves: REHEARSAL-6
func TestTrackedFilesHoldDocumentationAddressesOnly(t *testing.T) {
	pattern := regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, text := range pattern.FindAllString(string(data), -1) {
			address, err := netip.ParseAddr(text)
			if err != nil || address.IsLoopback() || address.IsUnspecified() || slices.ContainsFunc(documentation, func(p netip.Prefix) bool { return p.Contains(address) }) {
				continue
			}
			t.Errorf("%s names %s, which is no documentation address", path, text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
