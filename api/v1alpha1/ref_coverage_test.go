package v1alpha1

import (
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

type refField struct {
	owner string
	name  string
}

func (f refField) String() string { return f.owner + "." + f.name }

func isRefName(name string) bool {
	return strings.HasSuffix(name, "Ref") || strings.HasSuffix(name, "Refs")
}

func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" {
		return f.Name
	}
	return name
}

// declaredRefFields lists every string or string-list field whose name ends
// in Ref or Refs on a type reachable from a registered spec. A shared struct
// is one entry, because its validation is shared too.
func declaredRefFields() []refField {
	var out []refField
	visited := map[reflect.Type]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || visited[t] {
			return
		}
		visited[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if isRefName(f.Name) && refShape(f.Type) {
				out = append(out, refField{t.Name(), jsonName(f)})
				continue
			}
			walk(f.Type)
		}
	}
	for _, kind := range Kinds() {
		walk(documents[kind].spec)
	}
	slices.SortFunc(out, func(a, b refField) int { return strings.Compare(a.String(), b.String()) })
	return out
}

func refShape(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.String || (t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String)
}

type refSite struct {
	field refField
	owner Object
	value string
	set   func(string)
}

func collectRefSites(objects []Object) []refSite {
	var sites []refSite
	var walk func(o Object, v reflect.Value, seen []reflect.Type, commit func())
	walk = func(o Object, v reflect.Value, seen []reflect.Type, commit func()) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				walk(o, v.Elem(), seen, commit)
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(o, v.Index(i), seen, commit)
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				entry := reflect.New(v.Type().Elem()).Elem()
				entry.Set(v.MapIndex(k))
				walk(o, entry, seen, func() { v.SetMapIndex(k, entry); commit() })
			}
		case reflect.Struct:
			t := v.Type()
			if slices.Contains(seen, t) {
				return
			}
			seen = append(seen, t)
			for i := range t.NumField() {
				f := t.Field(i)
				if !f.IsExported() {
					continue
				}
				fv := v.Field(i)
				if !isRefName(f.Name) || !refShape(f.Type) {
					walk(o, fv, seen, commit)
					continue
				}
				add := func(target reflect.Value) {
					if target.String() != "" {
						sites = append(sites, refSite{refField{t.Name(), jsonName(f)}, o, target.String(), func(s string) { target.SetString(s); commit() }})
					}
				}
				switch {
				case fv.Kind() == reflect.String:
					add(fv)
				case fv.Kind() == reflect.Pointer && !fv.IsNil():
					add(fv.Elem())
				case fv.Kind() == reflect.Slice:
					for j := range fv.Len() {
						add(fv.Index(j))
					}
				}
			}
		}
	}
	for _, o := range objects {
		if v := reflect.ValueOf(o.Spec); v.IsValid() {
			walk(o, v, nil, func() {})
		}
	}
	return sites
}

// A refCorpus is a set of valid input files and package documents.
type refCorpus struct {
	name  string
	files map[string][]byte
	docs  map[string][]byte
}

// refSession holds a private decoded copy that a worker may mutate.
type refSession struct {
	corpus    refCorpus
	objects   []Object
	docs      []Object
	fileOf    map[string]string
	docFileOf map[string]string
	pristine  map[string][]Object
}

func openRefSession(c refCorpus) (*refSession, error) {
	b, err := ResolveBlueprint(c.files)
	if err != nil {
		return nil, err
	}
	s := &refSession{corpus: c, objects: b.Objects, fileOf: map[string]string{}, docFileOf: map[string]string{}, pristine: map[string][]Object{}}
	for _, o := range b.Objects {
		s.fileOf[o.Identity()] = b.File(o.Identity())
	}
	for _, name := range slices.Sorted(maps.Keys(c.docs)) {
		objects, err := Decode(c.docs[name])
		if err != nil {
			return nil, err
		}
		s.pristine[name] = objects
		for _, o := range objects {
			s.docFileOf[o.Identity()] = name
		}
		s.docs = append(s.docs, objects...)
	}
	return s, nil
}

// admit runs the whole admission path. The changed object is written out and
// read back with the strict decoder, so a decode-time check observes it too.
func (s *refSession) admit(changed Object) (*Dependencies, error) {
	files, docs := s.corpus.files, s.corpus.docs
	if file, ok := s.fileOf[changed.Identity()]; ok {
		files = maps.Clone(files)
		var out []byte
		for _, o := range s.objects {
			if s.fileOf[o.Identity()] != file {
				continue
			}
			if o.Identity() == changed.Identity() {
				o = changed
			}
			data, err := o.YAML()
			if err != nil {
				return nil, err
			}
			out = append(out, "---\n"...)
			out = append(out, data...)
		}
		files[file] = out
	} else if file, ok := s.docFileOf[changed.Identity()]; ok {
		docs = maps.Clone(docs)
		data, err := changed.YAML()
		if err != nil {
			return nil, err
		}
		docs[file] = data
	}
	decoded, err := DecodeBlueprint(files)
	if err != nil {
		return nil, err
	}
	var packages []Object
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		if name != s.docFileOf[changed.Identity()] {
			packages = append(packages, s.pristine[name]...)
			continue
		}
		objects, err := Decode(docs[name])
		if err != nil {
			return nil, err
		}
		packages = append(packages, objects...)
	}
	return ResolveDependencies(decoded, packages)
}

// graph checks the typed objects as they stand. It is the cheap tier: a
// refusal here is an admission check, and a pass says only that decode-time
// validation, which needs admit, may still refuse.
func (s *refSession) graph() (*Dependencies, error) {
	return ResolveDependencies(s.objects, s.docs)
}

type refObservation struct {
	instances int
	checked   bool
	edge      bool
	settled   bool // the edge has been judged once
}

// swapCandidate picks another object of the kind that a reference may accept,
// a Secret of the same type first.
func swapCandidate(objects []Object, value string) (string, bool) {
	var want string
	for _, o := range objects {
		if s, ok := o.Spec.(*SecretSpec); ok && o.Metadata.Name == value {
			want = s.Type
		}
	}
	other := ""
	for _, o := range objects {
		if o.Metadata.Name == value {
			continue
		}
		if s, ok := o.Spec.(*SecretSpec); !ok || s.Type == want {
			return o.Metadata.Name, true
		}
		other = o.Metadata.Name
	}
	return other, other != ""
}

const refProbe = "ref-probe-missing"

func hasEdge(needs []string, value string) (Kind, bool) {
	for _, dep := range needs {
		for _, kind := range Kinds() {
			x := string(kind) + "/" + value
			if dep == x || strings.HasPrefix(dep, x+" on ") {
				return kind, true
			}
		}
	}
	return "", false
}

func ownerNeeds(d *Dependencies, owner string) []string {
	names := map[string]string{}
	for _, run := range d.Bindings {
		names[run.ID()] = run.BindingGoal.ID()
	}
	authored := func(key string) string {
		if name := names[key]; name != "" {
			return name
		}
		return key
	}
	var out []string
	for key, deps := range d.Needs {
		key = authored(key)
		if key == owner || strings.HasPrefix(key, owner+" on ") {
			for _, dep := range deps {
				out = append(out, authored(dep))
			}
		}
	}
	return out
}

// observeRefs probes each field of one corpus on separate private copies.
func observeRefs(t *testing.T, c refCorpus, done map[refField]*refObservation) map[refField]*refObservation {
	t.Helper()
	first, err := openRefSession(c)
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	base, err := first.graph()
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	fields := map[refField]bool{}
	for _, site := range append(collectRefSites(first.objects), collectRefSites(first.docs)...) {
		fields[site.field] = true
	}
	ordered := slices.SortedFunc(maps.Keys(fields), func(a, b refField) int { return strings.Compare(a.String(), b.String()) })
	ordered = slices.DeleteFunc(ordered, func(f refField) bool { o := done[f]; return o != nil && o.checked && o.edge })
	workers := max(1, min(runtime.GOMAXPROCS(0), 16, len(ordered)))
	var mu sync.Mutex
	var wg sync.WaitGroup
	merged := map[refField]*refObservation{}
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := first
			if w > 0 {
				var err error
				if s, err = openRefSession(c); err != nil {
					t.Errorf("%s: %v", c.name, err)
					return
				}
			}
			byKind := map[Kind][]Object{}
			for _, o := range append(slices.Clone(s.objects), s.docs...) {
				byKind[o.Kind] = append(byKind[o.Kind], o)
			}
			mine := map[refField]bool{}
			for i, f := range ordered {
				if i%workers == w {
					mine[f] = true
				}
			}
			local := map[refField]*refObservation{}
			controlled := map[string]bool{}
			for _, site := range append(collectRefSites(s.objects), collectRefSites(s.docs)...) {
				if !mine[site.field] {
					continue
				}
				o := local[site.field]
				if o == nil {
					o = &refObservation{}
					local[site.field] = o
				}
				o.instances++
				if kind, here := hasEdge(ownerNeeds(base, site.owner.Identity()), site.value); here && !o.settled {
					o.settled = true
					o.edge = true
					// A moved reference must move the edge, when another
					// object of the kind is accepted in its place.
					if other, ok := swapCandidate(byKind[kind], site.value); ok {
						site.set(other)
						next, err := s.graph()
						site.set(site.value)
						if err == nil {
							_, o.edge = hasEdge(ownerNeeds(next, site.owner.Identity()), other)
						}
					}
				}
				if o.checked {
					continue
				}
				site.set(refProbe)
				_, err := s.graph()
				site.set(site.value)
				if err == nil {
					// Decode-time validation: the control must pass, or a
					// refusal of the probe proves nothing.
					if !controlled[site.owner.Identity()] {
						controlled[site.owner.Identity()] = true
						if _, err := s.admit(site.owner); err != nil {
							t.Errorf("%s: unchanged %s is refused after a round trip: %v", c.name, site.owner.Identity(), err)
							continue
						}
					}
					site.set(refProbe)
					_, err = s.admit(site.owner)
					site.set(site.value)
				}
				o.checked = err != nil
			}
			mu.Lock()
			maps.Copy(merged, local)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return merged
}

func refCorpora(t *testing.T) []refCorpus {
	t.Helper()
	_, docs := exampleDocuments(t)
	packages := map[string][]byte{}
	for _, o := range docs {
		data, err := o.YAML()
		if err != nil {
			t.Fatal(err)
		}
		packages[o.Identity()] = data
	}
	platform := refCorpus{"cloud-platform", exampleInputs(t, "cloud-platform/input-files"), packages}
	lab := refCorpus{"libvirt-lab", exampleInputs(t, "libvirt-lab/input-files"), nil}
	return []refCorpus{
		platform, cephExtras(t, platform), cephReplication(t, platform), serviceExtras(t, platform), vsphereExtras(t, platform),
		lab, libvirtExtras(t, lab),
		{"blank-vm", exampleInputs(t, "blank-vm/input-files"), nil},
		{"standalone", exampleInputs(t, "standalone/input-files"), nil},
	}
}

// localRefs name something declared inside the same document, or inside the
// object that a sibling reference already names. Nothing else exists to order
// after, but a missing name must still be refused.
var localRefs = map[string]string{
	"BindingOutput.outputRef":                "names an output of the binding that bindingRef orders after",
	"CapabilityOutput.inputRef":              "names an input declared by the same Addon",
	"CephNFSExportSpec.serviceRef":           "names a service of the cluster document that clusterRef orders after",
	"CephNVMeoFSubsystemSpec.serviceRef":     "names a service of the cluster document that clusterRef orders after",
	"CephObjectGatewaySpec.serviceRef":       "names a service of the cluster document that clusterRef orders after",
	"CephServiceSecret.serviceRef":           "names a service of the same cluster document",
	"CephStretch.dataSiteRefs":               "names a site that the Environment declares",
	"CephSubvolumeSpec.groupRef":             "names a subvolume group of the filesystem that filesystemRef orders after",
	"EgressProfileSpec.endpointRef":          "names an endpoint of the proxy that proxyRef orders after",
	"ExternalRequirement.inputRef":           "names an input declared by the same Addon",
	"HostGroup.inputRef":                     "names an input declared by the same Addon",
	"InterfaceMatch.nicRef":                  "names a NIC of the same Machine",
	"MachineHardware.profileRef":             "names a profile of the provider that providerRef orders after",
	"MachineNetwork.installAddressRef":       "names an address of the same Machine",
	"MachineProfile.placementRef":            "names a placement of the same provider",
	"MachineSSH.addressRef":                  "names a contact of the same Machine",
	"MachineSpec.siteRef":                    "names a site that the Environment declares",
	"NetworkSpec.siteRefs":                   "names a site that the Environment declares",
	"OpenShiftEndpointSource.bindAddressRef": "names a bind address of the load balancer that loadBalancerRef orders after",
	"OutputRef.outputRef":                    "names an output of a step of the same Addon",
	"OutputRef.stepRef":                      "names a step of the same Addon",
	"PhysicalNIC.attachmentRef":              "names an attachment of the provider that providerRef orders after",
	"PlacedSecret.inputRef":                  "names an input declared by the same Addon",
	"RegistryLocation.endpointRef":           "names an endpoint of the registry that registryRef orders after",
	"ServerReference.endpointRef":            "names an endpoint of the server that serverRef orders after",
	"StepTrust.inputRef":                     "names an input declared by the same Addon",
	"ServiceEndpoint.addressRef":             "names an address or contact of the Machine that machineRef orders after",
	"VCenterCredential.vCenterRef":           "names a vCenter of the provider that providerRef orders after",
	"VSpherePlacement.vCenterRef":            "names a vCenter of the same provider",
}

// noEdge names another object, and a missing one is refused, but this field
// adds no ordering edge of its own.
var noEdge = map[string]string{
	"CephObjectBucketSpec.clusterRef":      "ordered after the cluster through objectGatewayRef, which the gateway checks against this cluster",
	"CephObjectUserSpec.clusterRef":        "ordered after the cluster through objectGatewayRef, which the gateway checks against this cluster",
	"FleetHubs.passiveClusterRefs":         "a passive hub is a failover target that Fleet installs nothing on, so no run waits for it",
	"GitOpsBindingSpec.engineRef":          "Git delivery follows the bootstrap and adoption stages, not installation edges",
	"GitPlacement.repositoryRef":           "Git delivery follows the bootstrap and adoption stages, not installation edges",
	"LibvirtNetwork.routedNetworkRefs":     "routing is symmetric and belongs to the hypervisor, so a route creates no lifecycle dependency",
	"ManagedEngine.addonBindingRef":        "Git delivery follows the bootstrap and adoption stages, not installation edges",
	"ManagedGitServer.addonBindingRef":     "Git delivery follows the bootstrap and adoption stages, not installation edges",
	"NetworkAttachment.taggedNetworkRefs":  "an attachment only maps a provider NIC to a Network, and a Machine orders after the Networks it claims",
	"NetworkAttachment.untaggedNetworkRef": "an attachment only maps a provider NIC to a Network, and a Machine orders after the Networks it claims",
}

// Proves: OBJECTS-21, OBJECTS-22
// Every field named *Ref or *Refs on a registered spec must refuse a missing
// name at admission and order its owner after what it names, or be listed
// above with the reason it does not.
func TestReferenceCoverage(t *testing.T) {
	observed := map[refField]*refObservation{}
	for _, c := range refCorpora(t) {
		for f, o := range observeRefs(t, c, observed) {
			m := observed[f]
			if m == nil {
				m = &refObservation{}
				observed[f] = m
			}
			m.instances += o.instances
			m.checked = m.checked || o.checked
			m.edge = m.edge || o.edge
		}
	}
	declared := declaredRefFields()
	known := map[string]bool{}
	for _, f := range declared {
		known[f.String()] = true
	}
	for name, list := range map[string]map[string]string{"localRefs": localRefs, "noEdge": noEdge} {
		for key, reason := range list {
			if !known[key] || reason == "" {
				t.Errorf("%s entry %q is not a declared reference field with a reason", name, key)
			}
			if _, both := map[string]map[string]string{"localRefs": noEdge, "noEdge": localRefs}[name][key]; both {
				t.Errorf("%q is in both allowlists", key)
			}
		}
	}
	for _, f := range declared {
		t.Run(f.String(), func(t *testing.T) {
			o := observed[f]
			if o == nil {
				t.Fatalf("no fixture sets %s: add one to refCorpora", f)
			}
			if !o.checked {
				t.Errorf("admission accepts a %s that names nothing", f)
			}
			_, local := localRefs[f.String()]
			_, unordered := noEdge[f.String()]
			switch {
			case o.edge && (local || unordered):
				t.Errorf("%s orders its owner: drop it from the allowlist", f)
			case !o.edge && !local && !unordered:
				t.Errorf("%s orders nothing: add an edge, or list it in localRefs or noEdge with a reason", f)
			}
		})
	}
}
