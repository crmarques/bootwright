package plan

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: OBJECTS-28
//
// Each kind that hashes an immutable identity states in its field table which
// fields are `immutable`. The test changes one field of a fully populated spec
// at a time and compares the effect on the digest with the table.

func tableCells(line string) []string {
	parts := strings.Split(strings.ReplaceAll(line, `\|`, "\x00"), "|")
	var cells []string
	for _, part := range parts[1 : len(parts)-1] {
		cells = append(cells, strings.TrimSpace(strings.ReplaceAll(part, "\x00", "|")))
	}
	return cells
}

// changeClasses maps each field path of the table under heading to its class.
// An empty cell takes the class that the introduction gives to the kind.
func changeClasses(t *testing.T, heading string) map[string]string {
	t.Helper()
	classes := map[string]string{}
	_ = filepath.WalkDir("../../specs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, section, ok := strings.Cut(string(b), "\n## Fields\n")
		if !ok {
			return nil
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for block := range strings.SplitSeq(section, "\n### ") {
			title, rest, _ := strings.Cut(block, "\n")
			if strings.TrimPrefix(title, "### ") != heading {
				continue
			}
			intro, _, _ := strings.Cut(rest, "\n| Field |")
			intro = strings.Join(strings.Fields(intro), " ")
			fallback := ""
			if _, after, ok := strings.Cut(intro, "A field is `"); ok {
				fallback, _, _ = strings.Cut(after, "`")
			}
			column := -1
			for line := range strings.SplitSeq(rest, "\n") {
				if strings.HasPrefix(line, "| Field |") {
					column = slices.Index(tableCells(line), "Change")
					continue
				}
				if column < 0 || !strings.HasPrefix(line, "| `") {
					continue
				}
				cells := tableCells(line)
				class := cells[column]
				if class == "" {
					class = fallback
				}
				for _, name := range strings.Split(cells[0], ", ") {
					classes[strings.Trim(name, "`")] = class
				}
			}
		}
		return nil
	})
	if len(classes) == 0 {
		t.Fatalf("no field table under %q", heading)
	}
	return classes
}

func fill(v reflect.Value, depth int) {
	if depth > 16 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), depth+1)
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.IsExported() && field.Tag.Get("json") != "-" {
				fill(v.Field(i), depth+1)
			}
		}
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(7)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, depth+1)
		fill(value, depth+1)
		m.SetMapIndex(key, value)
		v.Set(m)
	case reflect.Interface:
		if v.NumMethod() == 0 {
			v.Set(reflect.ValueOf(map[string]any{"k": "v"}))
		}
	}
}

func populated[T any]() *T {
	spec := new(T)
	fill(reflect.ValueOf(spec).Elem(), 0)
	return spec
}

// nodes lists every path of a JSON tree. A list contributes its first element.
func nodes(node any, path string, visit func(path string, node any)) {
	visit(path, node)
	switch node := node.(type) {
	case map[string]any:
		for key, child := range node {
			nodes(child, path+"."+key, visit)
		}
	case []any:
		if len(node) > 0 {
			nodes(node[0], path+"[]", visit)
		}
	}
}

// edit returns a copy of the tree in which the node at tokens is changed: a
// container is removed and a value takes another value.
func edit(node any, tokens []string) any {
	m := node.(map[string]any)
	token := tokens[0]
	key := strings.TrimSuffix(token, "[]")
	copied := map[string]any{}
	for k, v := range m {
		copied[k] = v
	}
	child := m[key]
	if len(tokens) == 1 && !strings.HasSuffix(token, "[]") {
		switch child := child.(type) {
		case string:
			copied[key] = child + "-changed"
		case float64:
			copied[key] = child + 1
		case bool:
			copied[key] = !child
		default:
			delete(copied, key)
		}
		return copied
	}
	if !strings.HasSuffix(token, "[]") {
		copied[key] = edit(child, tokens[1:])
		return copied
	}
	list := child.([]any)
	if len(tokens) == 1 {
		switch element := list[0].(type) {
		case string:
			copied[key] = []any{element + "-changed"}
		case float64:
			copied[key] = []any{element + 1}
		default:
			delete(copied, key)
		}
		return copied
	}
	copied[key] = append([]any{edit(list[0], tokens[1:])}, list[1:]...)
	return copied
}

// Rows that the harness cannot change in a valid spec, or that a driver
// enforces from its record, with the reason. A key "Kind/variant row" applies
// to one variant only. An entry that the identity hashes in every variant
// where it appears fails as stale.
var unhashable = map[string]string{
	"CephCluster spec.access.dashboard.oidc.providerRef":                       cephRecorded,
	"CephCluster spec.access.dashboard.oidc.clientId":                          cephRecorded,
	"CephCluster spec.access.dashboard.oidc.clientSecretRef":                   cephRecorded,
	"CephCluster spec.access.dashboard.oidc.cookieSecretRef":                   cephRecorded,
	"CephCluster spec.access.dashboard.oidc.serviceSpec.provider_display_name": cephRecorded,
	"CephCluster spec.access.dashboard.oidc.serviceSpec.redirect_url":          cephRecorded,
	"CephCluster spec.access.dashboard.oidc.serviceSpec.allowlist_domains":     cephRecorded,
	"OpenShiftCluster spec.security.diskEncryption.unlock.tpm2":                "the type holds an empty struct that is always present",
	"Machine/physical spec.hardware.nics[].name":                               "a physical Machine refuses nics; the identity hashes the host's NICs",
	"Machine/physical spec.hardware.nics[].macAddress":                         "a physical Machine refuses nics; the identity hashes the host's NICs",
	"Machine/physical spec.hardware.nics[].attachmentRef":                      "a physical Machine refuses nics; the identity hashes the host's NICs",
}

const cephRecorded = "a sign-on may be added to a built cluster (CEPH-95); the CephCluster driver compares the applied one with the digest its record holds (CEPH-52)"

func expandBraces(path string) []string {
	before, rest, ok := strings.Cut(path, "{")
	if !ok {
		return []string{path}
	}
	choices, after, _ := strings.Cut(rest, "}")
	var paths []string
	for choice := range strings.SplitSeq(choices, ",") {
		paths = append(paths, expandBraces(before+strings.TrimSpace(choice)+after)...)
	}
	return paths
}

// leaf reports a path that holds a value or an empty container.
func leaf(node any) bool {
	switch node := node.(type) {
	case map[string]any:
		return len(node) == 0
	case []any:
		return len(node) == 0
	}
	return true
}

func hashedPaths[T any](t *testing.T, kind api.Kind, variant string, prepare func(*T), index func() map[string]api.Object) (hashed, all map[string]bool) {
	t.Helper()
	build := func(spec *T) (digest string) {
		// Removing the one arm that a spec holds makes it invalid, which the
		// identity may not survive. That counts as a change.
		defer func() {
			if recover() != nil {
				digest = "panic"
			}
		}()
		g := graph{index: index()}
		object := api.Object{Metadata: api.Metadata{Name: "subject"}, Spec: spec}
		g.index[string(kind)+"/subject"] = object
		digest, err := g.immutable(object)
		if err != nil {
			return "error: " + err.Error()
		}
		return digest
	}
	base := populated[T]()
	prepare(base)
	baseDigest := build(base)
	if strings.HasPrefix(baseDigest, "error: ") {
		t.Fatalf("%s %s: %s", kind, variant, baseDigest)
	}
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		t.Fatal(err)
	}
	hashed, all = map[string]bool{}, map[string]bool{}
	nodes(tree, "spec", func(path string, node any) {
		if path == "spec" {
			return
		}
		all[path] = leaf(node)
		changed, err := json.Marshal(edit(tree, strings.Split(strings.TrimPrefix(path, "spec."), ".")))
		if err != nil {
			t.Fatal(err)
		}
		spec := new(T)
		if err := json.Unmarshal(changed, spec); err != nil {
			t.Fatalf("%s %s %s: %v", kind, variant, path, err)
		}
		// A membership edit is live. Within each surviving member, test
		// the recorded backing separately from the enclosing identity.
		before, after := immutableMembers(base), immutableMembers(spec)
		changedMember := false
		if len(before) > 0 && len(before) == len(after) {
			changedMember = !maps.Equal(before, after)
			if kind == api.CephNVMeoFSubsystem {
				changedMember = !slices.Equal(slices.Sorted(maps.Values(before)), slices.Sorted(maps.Values(after)))
			}
		}
		if build(spec) != baseDigest || changedMember {
			hashed[path] = true
		}
	})
	return hashed, all
}

func TestImmutableIdentityMatchesFieldTables(t *testing.T) {
	empty := func() map[string]api.Object { return map[string]api.Object{} }
	environment := func() map[string]api.Object {
		return map[string]api.Object{"Environment/env": {Metadata: api.Metadata{Name: "env"}, Spec: populated[api.EnvironmentSpec]()}}
	}
	host := func() map[string]api.Object {
		return map[string]api.Object{"BareMetalHost/x": {Metadata: api.Metadata{Name: "x"}, Spec: populated[api.BareMetalHostSpec]()}}
	}
	binding := func() map[string]api.Object {
		return map[string]api.Object{
			"AddonBinding/x":         {Metadata: api.Metadata{Name: "x"}, Spec: populated[api.AddonBindingSpec]()},
			"AddonBinding/x-changed": {Metadata: api.Metadata{Name: "x-changed"}, Spec: populated[api.AddonBindingSpec]()},
		}
	}
	type result struct{ hashed, all map[string]bool }
	check := func(t *testing.T, kind api.Kind, results map[string]result) {
		classes := changeClasses(t, string(kind))
		switch kind {
		case api.Proxy, api.Registry, api.DNSServer, api.NTPServer:
			maps.Copy(classes, changeClasses(t, "Fields of every managed service"))
		}
		type row struct {
			name, class   string
			exact, prefix *regexp.Regexp
		}
		var rows []row
		for name, class := range classes {
			for _, expanded := range expandBraces(name) {
				pieces := regexp.MustCompile(`<[^>]+>`).Split(expanded, -1)
				for i := range pieces {
					pieces[i] = regexp.QuoteMeta(pieces[i])
				}
				pattern := strings.Join(pieces, `[^.\[]+`)
				rows = append(rows, row{expanded, class, regexp.MustCompile("^" + pattern + "$"), regexp.MustCompile("^" + pattern + `(\.|\[\]|$)`)})
			}
		}
		allowed := func(variant, name string) string {
			for _, key := range []string{string(kind) + "/" + variant + " " + name, string(kind) + " " + name} {
				if unhashable[key] != "" {
					return key
				}
			}
			return ""
		}
		used := map[string]bool{}
		stale := map[string]bool{}
		found := map[string]bool{}
		for _, variant := range slices.Sorted(maps.Keys(results)) {
			r := results[variant]
			label := string(kind)
			if variant != "" {
				label += " (" + variant + ")"
			}
			for _, rw := range rows {
				for path := range r.all {
					if !rw.exact.MatchString(path) {
						continue
					}
					found[rw.name] = true
					if key := allowed(variant, rw.name); key != "" {
						used[key] = true
						if _, seen := stale[key]; !seen {
							stale[key] = true
						}
						if !r.hashed[path] {
							stale[key] = false
						}
						continue
					}
					if rw.class == "immutable" && !r.hashed[path] {
						t.Errorf("%s: %s is immutable in the table but the identity ignores it", label, path)
					}
					if rw.class != "immutable" && r.hashed[path] {
						t.Errorf("%s: %s is %q in the table but the identity hashes it", label, path, rw.class)
					}
				}
			}
			for path := range r.hashed {
				if !r.all[path] {
					continue
				}
				covered := false
				for _, rw := range rows {
					covered = covered || rw.class == "immutable" && rw.prefix.MatchString(path)
				}
				if !covered {
					t.Errorf("%s: the identity hashes %s but no immutable row covers it", label, path)
				}
			}
		}
		for _, rw := range rows {
			if !found[rw.name] && rw.class == "immutable" {
				t.Errorf("%s: the table row %s is not a field of the spec", kind, rw.name)
			}
		}
		for key := range unhashable {
			name, _, _ := strings.Cut(key, " ")
			if name != string(kind) && !strings.HasPrefix(name, string(kind)+"/") {
				continue
			}
			if !used[key] {
				t.Errorf("stale allowlist entry %q: it matches no field of any variant", key)
			} else if stale[key] {
				t.Errorf("stale allowlist entry %q: the identity hashes it in every variant", key)
			}
		}
	}
	t.Run("Machine", func(t *testing.T) {
		virtual := func(m *api.MachineSpec) { m.Hardware.HostRef = "" }
		physical := func(m *api.MachineSpec) { m.Hardware.HostRef = "x" }
		a, b := &result{}, &result{}
		a.hashed, a.all = hashedPaths(t, api.Machine, "virtual", virtual, empty)
		b.hashed, b.all = hashedPaths(t, api.Machine, "physical", physical, host)
		check(t, api.Machine, map[string]result{"virtual": *a, "physical": *b})
	})
	t.Run("MachineProvider", func(t *testing.T) {
		results := map[string]result{}
		arms := map[string]func(*api.MachineProviderSpec){
			"libvirt":   func(s *api.MachineProviderSpec) { s.VSphere, s.KubeVirt, s.Baremetal = nil, nil, nil },
			"vsphere":   func(s *api.MachineProviderSpec) { s.Libvirt, s.KubeVirt, s.Baremetal = nil, nil, nil },
			"kubevirt":  func(s *api.MachineProviderSpec) { s.Libvirt, s.VSphere, s.Baremetal = nil, nil, nil },
			"baremetal": func(s *api.MachineProviderSpec) { s.Libvirt, s.VSphere, s.KubeVirt = nil, nil, nil },
		}
		for name, prepare := range arms {
			var r result
			r.hashed, r.all = hashedPaths(t, api.MachineProvider, name, prepare, empty)
			results[name] = r
		}
		check(t, api.MachineProvider, results)
	})
	t.Run("OpenShiftCluster", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.OpenShiftCluster, "", func(*api.OpenShiftClusterSpec) {}, environment)
		check(t, api.OpenShiftCluster, map[string]result{"": r})
	})
	t.Run("GitServer", func(t *testing.T) {
		results := map[string]result{}
		var managed, external result
		managed.hashed, managed.all = hashedPaths(t, api.GitServer, "managed", func(s *api.GitServerSpec) { s.External = nil }, binding)
		external.hashed, external.all = hashedPaths(t, api.GitServer, "external", func(s *api.GitServerSpec) { s.Managed = nil }, empty)
		results["managed"], results["external"] = managed, external
		check(t, api.GitServer, results)
	})
	t.Run("GitRepository", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.GitRepository, "", func(*api.GitRepositorySpec) {}, empty)
		check(t, api.GitRepository, map[string]result{"": r})
	})
	t.Run("CephObjectUser", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephObjectUser, "", func(*api.CephObjectUserSpec) {}, empty)
		check(t, api.CephObjectUser, map[string]result{"": r})
	})
	t.Run("CephObjectBucket", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephObjectBucket, "", func(*api.CephObjectBucketSpec) {}, empty)
		check(t, api.CephObjectBucket, map[string]result{"": r})
	})
	t.Run("CephCluster", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephCluster, "", func(*api.CephClusterSpec) {}, empty)
		check(t, api.CephCluster, map[string]result{"": r})
	})
	t.Run("CephPlacementPolicy", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephPlacementPolicy, "", func(*api.CephPlacementPolicySpec) {}, empty)
		check(t, api.CephPlacementPolicy, map[string]result{"": r})
	})
	t.Run("CephPool", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephPool, "", func(*api.CephPoolSpec) {}, empty)
		check(t, api.CephPool, map[string]result{"": r})
	})
	t.Run("CephFilesystem", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephFilesystem, "", func(*api.CephFilesystemSpec) {}, empty)
		check(t, api.CephFilesystem, map[string]result{"": r})
	})
	t.Run("CephSubvolume", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephSubvolume, "", func(*api.CephSubvolumeSpec) {}, empty)
		check(t, api.CephSubvolume, map[string]result{"": r})
	})
	t.Run("CephRBDImage", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephRBDImage, "", func(*api.CephRBDImageSpec) {}, empty)
		check(t, api.CephRBDImage, map[string]result{"": r})
	})
	t.Run("CephClient", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephClient, "", func(*api.CephClientSpec) {}, empty)
		check(t, api.CephClient, map[string]result{"": r})
	})
	t.Run("CephObjectGateway", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephObjectGateway, "", func(*api.CephObjectGatewaySpec) {}, empty)
		check(t, api.CephObjectGateway, map[string]result{"": r})
	})
	t.Run("CephNFSExport", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephNFSExport, "", func(*api.CephNFSExportSpec) {}, empty)
		check(t, api.CephNFSExport, map[string]result{"": r})
	})
	t.Run("CephSMBResource", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephSMBResource, "", func(*api.CephSMBResourceSpec) {}, empty)
		check(t, api.CephSMBResource, map[string]result{"": r})
	})
	t.Run("CephNVMeoFSubsystem", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephNVMeoFSubsystem, "", func(*api.CephNVMeoFSubsystemSpec) {}, empty)
		check(t, api.CephNVMeoFSubsystem, map[string]result{"": r})
	})
	t.Run("CephReplication", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.CephReplication, "", func(*api.CephReplicationSpec) {}, empty)
		check(t, api.CephReplication, map[string]result{"": r})
	})
	t.Run("ArtifactServer", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.ArtifactServer, "", func(*api.ArtifactServerSpec) {}, empty)
		check(t, api.ArtifactServer, map[string]result{"": r})
	})
	t.Run("Registry", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.Registry, "", func(*api.RegistrySpec) {}, empty)
		check(t, api.Registry, map[string]result{"": r})
	})
	t.Run("Proxy", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.Proxy, "", func(*api.ProxySpec) {}, empty)
		check(t, api.Proxy, map[string]result{"": r})
	})
	t.Run("DNSServer", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.DNSServer, "", func(*api.DNSServerSpec) {}, empty)
		check(t, api.DNSServer, map[string]result{"": r})
	})
	t.Run("NTPServer", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.NTPServer, "", func(*api.NTPServerSpec) {}, empty)
		check(t, api.NTPServer, map[string]result{"": r})
	})
	t.Run("GitOpsEngine", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.GitOpsEngine, "", func(*api.GitOpsEngineSpec) {}, empty)
		check(t, api.GitOpsEngine, map[string]result{"": r})
	})
	t.Run("GitOpsBinding", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.GitOpsBinding, "", func(*api.GitOpsBindingSpec) {}, empty)
		check(t, api.GitOpsBinding, map[string]result{"": r})
	})
	t.Run("AddonBinding", func(t *testing.T) {
		var r result
		r.hashed, r.all = hashedPaths(t, api.AddonBinding, "", func(*api.AddonBindingSpec) {}, empty)
		check(t, api.AddonBinding, map[string]result{"": r})
	})
}
