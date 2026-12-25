// Package kubetest is a small Kubernetes API for tests, over TLS on this machine. It behaves like a real one in what
// Bootwright uses: server-side apply with managed fields, UIDs and their preconditions, generations, finalizers, CRDs
// that are served late, and namespaces that take their content with them.
package kubetest

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
)

// Token is the login that the API takes.
const Token = "a-token-of-a-test"

// Refusal is an answer in place of the real one. With Status 0, the API ends the connection.
type Refusal struct {
	Status          int
	Reason, Message string
}

// Server is the API. A test changes its functions only between two calls.
type Server struct {
	Kubeconfig []byte
	URL        string
	// Limited takes the rights of an administrator from the login.
	Limited bool
	// Before is asked before each request, and can change the cluster. verb is `get`, `list`, `apply`, `delete`, `review`
	// or `discover`.
	Before func(verb string, ref kube.Ref) *Refusal
	// After can change an object right after a write or a deletion, as a controller of the cluster does.
	After func(o kube.Object)
	// Late is how many reads a new CRD, and a namespace that is deleted, take until they are done.
	Late int
	// Writes has each write that changed something: `apply Kind/name in namespace` or `delete ...`.
	Writes []string

	mu      sync.Mutex
	kinds   []kind
	objects map[kube.Ref]*object // by a Ref with the group in place of the version
	count   int
}

type kind struct {
	version, name, plural string
	namespaced            bool
}

type object struct {
	kube.Object
	owners map[string]map[string]bool // per field manager, the paths of its fields
	late   int
}

// Start runs an API with a few kinds of the core and those that more names: `group/version Kind plural`, with a `*` at
// the end for one without namespaces.
func Start(t testing.TB, more ...string) *Server {
	s := &Server{objects: map[kube.Ref]*object{}}
	for _, one := range append([]string{"v1 Namespace namespaces*", "v1 Secret secrets", "v1 ConfigMap configmaps", "v1 ServiceAccount serviceaccounts",
		"v1 PersistentVolumeClaim persistentvolumeclaims", "v1 Service services", "v1 Event events", "apps/v1 Deployment deployments",
		"apiextensions.k8s.io/v1 CustomResourceDefinition customresourcedefinitions*"}, more...) {
		part := strings.Fields(one)
		plural, cluster := strings.CutSuffix(part[2], "*")
		s.kinds = append(s.kinds, kind{part[0], part[1], plural, !cluster})
	}
	server := httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(server.Close)
	server.Config.ErrorLog = log.New(io.Discard, "", 0) // of connections that a test cuts
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	s.URL = server.URL
	s.Kubeconfig = fmt.Appendf(nil, `apiVersion: v1
kind: Config
current-context: test
contexts: [{name: test, context: {cluster: one, user: admin}}]
clusters: [{name: one, cluster: {server: %q, certificate-authority-data: %s}}]
users: [{name: admin, user: {token: %s}}]
`, server.URL, base64.StdEncoding.EncodeToString(ca), Token)
	return s
}

// Connect gives a client of the API.
func (s *Server) Connect(t testing.TB) *kube.Cluster {
	c, err := kube.Connect(s.Kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Put makes or changes an object, as somebody else with the field manager `someone` does.
func (s *Server) Put(o kube.Object) kube.Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	live, refused := s.apply(kube.RefOf(o), plain(o), "someone")
	if refused != nil {
		panic(refused.Message)
	}
	return plain(live.Object)
}

// Get gives an object, or nil.
func (s *Server) Get(ref kube.Ref) kube.Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.objects[key(ref)]; o != nil {
		return plain(o.Object)
	}
	return nil
}

// Remove takes an object away at once, whatever its finalizers say.
func (s *Server) Remove(ref kube.Ref) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gone(ref)
}

// Names gives all objects, sorted.
func (s *Server) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for _, o := range s.objects {
		names = append(names, kube.RefOf(o.Object).String())
	}
	slices.Sort(names)
	return names
}

// Owners gives the field managers of an object.
func (s *Server) Owners(ref kube.Ref) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects[key(ref)].owners))
}

func key(ref kube.Ref) kube.Ref {
	return kube.Ref{APIVersion: ref.Group(), Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name}
}

func plain(o kube.Object) kube.Object {
	data, err := json.Marshal(o)
	var copied kube.Object
	if err != nil || json.Unmarshal(data, &copied) != nil {
		panic("no JSON object")
	}
	return copied
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	refuse := func(no *Refusal) {
		if no.Status == 0 {
			panic(http.ErrAbortHandler)
		}
		if no.Reason == "" && no.Status != 500 { // from a proxy, or a path that is not served
			http.Error(w, no.Message, no.Status)
			return
		}
		answer(no.Status, kube.Object{"apiVersion": "v1", "kind": "Status", "status": "Failure", "code": no.Status, "reason": no.Reason, "message": no.Message})
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		refuse(&Refusal{401, "Unauthorized", "Unauthorized"})
		return
	}
	verb, ref, k := s.route(r)
	if s.Before != nil {
		s.mu.Unlock()
		no := s.Before(verb, ref)
		s.mu.Lock()
		if no != nil {
			refuse(no)
			return
		}
	}
	if verb == "discover" {
		if found := s.discover(r.URL.Path); found != nil {
			answer(200, found)
			return
		}
	}
	if verb == "review" && r.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" {
		answer(201, kube.Object{"apiVersion": ref.APIVersion, "kind": "SelfSubjectAccessReview", "status": kube.Object{"allowed": !s.Limited}})
		return
	}
	if verb == "discover" || k == nil {
		refuse(&Refusal{404, "", "404 page not found"})
		return
	}
	var body kube.Object
	if verb == "apply" || verb == "delete" {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(&Refusal{400, "BadRequest", err.Error()})
			return
		}
	}
	missing := &Refusal{404, "NotFound", fmt.Sprintf("%s %q not found", k.plural, ref.Name)}
	switch o := s.objects[key(ref)]; verb {
	case "list":
		found := []any{}
		name, only := strings.CutPrefix(r.URL.Query().Get("fieldSelector"), "metadata.name=")
		for _, one := range s.objects {
			have := kube.RefOf(one.Object)
			if have.Kind == ref.Kind && have.Group() == ref.Group() && (ref.Namespace == "" || ref.Namespace == have.Namespace) && (!only || name == have.Name) {
				item := maps.Clone(one.Object)
				delete(item, "kind")
				delete(item, "apiVersion")
				found = append(found, item)
			}
		}
		answer(200, kube.Object{"apiVersion": ref.APIVersion, "kind": ref.Kind + "List", "items": found})
	case "get":
		if o != nil && o.late > 0 {
			if o.late--; o.late == 0 {
				s.done(ref, o)
				o = s.objects[key(ref)]
			}
		}
		if o == nil {
			refuse(missing)
			return
		}
		answer(200, o.Object)
	case "apply":
		query := r.URL.Query()
		if query.Get("fieldValidation") != "Strict" || query.Get("force") != "true" || query.Get("fieldManager") == "" ||
			r.Header.Get("Content-Type") != "application/apply-patch+yaml" || kube.RefOf(body) != ref {
			refuse(&Refusal{400, "BadRequest", "this is no apply of the object in the path"})
			return
		}
		live, no := s.apply(ref, body, query.Get("fieldManager"))
		if no != nil {
			refuse(no)
			return
		}
		s.Writes = append(s.Writes, "apply "+ref.String())
		answer(200, live.Object)
	case "delete":
		if o == nil {
			refuse(missing)
			return
		}
		if uid := kube.Text(body, "preconditions.uid"); uid != kube.Text(o.Object, "metadata.uid") {
			refuse(&Refusal{409, "Conflict", "the UID in the precondition does not match"})
			return
		}
		s.Writes = append(s.Writes, "delete "+ref.String())
		s.delete(ref, o)
		if s.After != nil {
			s.After(o.Object)
		}
		answer(200, o.Object)
	default:
		refuse(&Refusal{405, "MethodNotAllowed", "no such method"})
	}
}

// route finds what a request is for.
func (s *Server) route(r *http.Request) (string, kube.Ref, *kind) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	version, rest := "v1", parts[min(2, len(parts)):]
	if parts[0] == "apis" && len(parts) > 2 {
		version, rest = parts[1]+"/"+parts[2], parts[3:]
	}
	if len(rest) == 0 || parts[0] != "api" && len(parts) <= 3 || parts[0] == "openapi" {
		return "discover", kube.Ref{}, nil
	}
	ref := kube.Ref{APIVersion: version}
	if rest[0] == "namespaces" && len(rest) > 2 {
		ref.Namespace, rest = rest[1], rest[2:]
	}
	if len(rest) > 1 {
		ref.Name = rest[1]
	}
	verb := map[string]string{"GET": "get", "PATCH": "apply", "DELETE": "delete", "POST": "review"}[r.Method]
	if verb == "get" && ref.Name == "" {
		verb = "list"
	}
	for _, k := range s.kinds {
		if k.version == version && k.plural == rest[0] {
			ref.Kind = k.name
			return verb, ref, &k
		}
	}
	return verb, ref, nil
}

func (s *Server) discover(path string) any {
	switch path {
	case "/version":
		return kube.Object{"gitVersion": "v1.34.2"}
	case "/api":
		return kube.Object{"kind": "APIVersions", "versions": []string{"v1"}}
	}
	groups := map[string][]any{}
	resources := []any{}
	documents, operations := kube.Object{}, kube.Object{} // `kubectl` looks there whether the API checks the fields of an object
	for _, k := range s.kinds {
		group, short, named := strings.Cut(k.version, "/")
		version := kube.Object{"groupVersion": k.version, "version": short}
		at, about := "/apis/"+k.version, kube.Object{"group": group, "version": short, "kind": k.name}
		if !named {
			at, about = "/api/"+k.version, kube.Object{"group": "", "version": k.version, "kind": k.name}
		}
		documents[at[1:]] = kube.Object{"serverRelativeURL": "/openapi/v3" + at}
		if path == "/openapi/v3"+at {
			operations["/"+k.plural] = kube.Object{"patch": kube.Object{"responses": kube.Object{}, "x-kubernetes-group-version-kind": about,
				"parameters": []any{kube.Object{"name": "fieldValidation", "in": "query"}}}}
		}
		if named && !slices.ContainsFunc(groups[group], func(one any) bool { return reflect.DeepEqual(one, version) }) {
			groups[group] = append(groups[group], version)
		}
		if path == "/apis/"+k.version || path == "/api/"+k.version {
			resources = append(resources, kube.Object{"name": k.plural, "kind": k.name, "namespaced": k.namespaced, "verbs": []string{"get", "list", "patch", "delete"}},
				kube.Object{"name": k.plural + "/status", "kind": k.name, "namespaced": k.namespaced, "verbs": []string{"get"}})
		}
	}
	switch {
	case len(resources) > 0:
		return kube.Object{"kind": "APIResourceList", "resources": resources}
	case len(operations) > 0:
		return kube.Object{"openapi": "3.0.0", "info": kube.Object{"title": "a test", "version": "1"}, "paths": operations}
	case path == "/openapi/v3":
		return kube.Object{"paths": documents}
	}
	all := []any{}
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		group := kube.Object{"name": name, "versions": groups[name], "preferredVersion": groups[name][0]}
		if path == "/apis/"+name {
			return group
		}
		all = append(all, group)
	}
	if path == "/apis" {
		return kube.Object{"kind": "APIGroupList", "groups": all}
	}
	return nil
}

func (s *Server) apply(ref kube.Ref, sent kube.Object, manager string) (*object, *Refusal) {
	o := s.objects[key(ref)]
	metadata := sent["metadata"].(map[string]any)
	uid, _ := metadata["uid"].(string)
	delete(metadata, "uid")
	version := metadata["resourceVersion"]
	delete(metadata, "resourceVersion")
	conflict := func(why string) *Refusal {
		plural := s.kinds[slices.IndexFunc(s.kinds, func(k kind) bool { return k.name == ref.Kind })].plural
		return &Refusal{409, "Conflict", fmt.Sprintf("Operation cannot be fulfilled on %s %q: %s", plural, ref.Name, why)}
	}
	if o != nil && version != nil { // the objects here show no version, so none is the right one
		return nil, conflict("the object has been modified; please apply your changes to the latest version and try again")
	}
	if spec, _ := sent["spec"].(map[string]any); ref.Kind == "Deployment" && reflect.TypeOf(spec["replicas"]) == reflect.TypeFor[string]() {
		return nil, &Refusal{500, "", fmt.Sprintf("failed to create typed patch object (%s/%s; apps/v1, Kind=Deployment): .spec.replicas: expected numeric (int or float), got string", ref.Namespace, ref.Name)}
	}
	if o == nil {
		if uid != "" {
			return nil, conflict("uid mismatch: the provided object specified uid " + uid + ", and no existing object was found")
		}
		if space := s.objects[kube.Ref{Kind: "Namespace", Name: ref.Namespace}]; ref.Namespace != "" && space == nil {
			return nil, &Refusal{404, "NotFound", fmt.Sprintf("namespaces %q not found", ref.Namespace)}
		} else if space != nil && kube.Text(space.Object, "metadata.deletionTimestamp") != "" {
			return nil, &Refusal{403, "Forbidden", fmt.Sprintf("unable to create new content in namespace %s because it is being terminated", ref.Namespace)}
		}
		s.count++
		o = &object{Object: kube.Object{"apiVersion": ref.APIVersion, "kind": ref.Kind, "metadata": map[string]any{"name": ref.Name, "uid": fmt.Sprintf("uid-%d", s.count)}},
			owners: map[string]map[string]bool{}}
		if ref.Namespace != "" {
			o.Object["metadata"].(map[string]any)["namespace"] = ref.Namespace
		}
		s.objects[key(ref)] = o
		if ref.Kind == "CustomResourceDefinition" {
			o.late = s.Late + 1
		}
	} else if uid != "" && uid != kube.Text(o.Object, "metadata.uid") {
		return nil, &Refusal{422, "Invalid", fmt.Sprintf("%s %q is invalid: metadata.uid: Invalid value: %q: field is immutable", ref.Kind, ref.Name, uid)}
	}
	before := plain(o.Object)
	fields := map[string]bool{}
	merge(o.Object, sent, "", fields)
	old := o.owners[manager]
	o.owners[manager] = fields
	for name, owned := range o.owners { // force takes each field that is sent
		if name != manager {
			maps.DeleteFunc(owned, func(path string, _ bool) bool { return fields[path] })
			if len(owned) == 0 {
				delete(o.owners, name)
			}
		}
	}
	for path := range old {
		if !slices.ContainsFunc(slices.Collect(maps.Values(o.owners)), func(owned map[string]bool) bool { return owned[path] }) {
			drop(o.Object, strings.Split(path, "\x00")[1:])
		}
	}
	generation, _ := o.Object["metadata"].(map[string]any)["generation"].(float64)
	same := reflect.DeepEqual(without(before), without(plain(o.Object)))
	if !same || generation == 0 {
		o.Object["metadata"].(map[string]any)["generation"] = generation + 1
	}
	if s.After != nil {
		s.After(o.Object)
	}
	return o, nil
}

// without leaves only what a new generation is for.
func without(o kube.Object) kube.Object {
	o = maps.Clone(o)
	delete(o, "metadata")
	delete(o, "status")
	return o
}

// merge sets the fields that are sent, and notes the path of each one. A list is one field.
func merge(into, from map[string]any, path string, fields map[string]bool) {
	for name, value := range from {
		here := path + "\x00" + name
		inner, isMap := value.(map[string]any)
		if have, ok := into[name].(map[string]any); isMap && len(inner) > 0 {
			if !ok {
				have = map[string]any{}
				into[name] = have
			}
			merge(have, inner, here, fields)
			continue
		}
		into[name] = value
		fields[here] = true
	}
}

func drop(o map[string]any, path []string) {
	if len(path) == 1 {
		delete(o, path[0])
	} else if inner, ok := o[path[0]].(map[string]any); ok {
		drop(inner, path[1:])
		if len(inner) == 0 {
			delete(o, path[0])
		}
	}
}

func (s *Server) delete(ref kube.Ref, o *object) {
	metadata := o.Object["metadata"].(map[string]any)
	metadata["deletionTimestamp"] = "2026-01-01T00:00:00Z"
	finalizers, _ := metadata["finalizers"].([]any)
	switch {
	case ref.Kind == "Namespace" && s.Late > 0:
		o.late = s.Late
	case len(finalizers) == 0:
		s.gone(ref)
	}
}

// gone removes an object with everything that lives in it.
func (s *Server) gone(ref kube.Ref) {
	o := s.objects[key(ref)]
	delete(s.objects, key(ref))
	if o == nil {
		return
	}
	for other := range s.objects {
		if ref.Kind == "Namespace" && other.Namespace == ref.Name || ref.Kind == "CustomResourceDefinition" &&
			other.APIVersion == kube.Text(o.Object, "spec.group") && other.Kind == kube.Text(o.Object, "spec.names.kind") {
			delete(s.objects, other)
		}
	}
	if ref.Kind == "CustomResourceDefinition" {
		s.kinds = slices.DeleteFunc(s.kinds, func(k kind) bool { return k.plural+"."+strings.Split(k.version, "/")[0] == ref.Name })
	}
}

// done ends what takes a while: a CRD is served now, and a deleted namespace is gone.
func (s *Server) done(ref kube.Ref, o *object) {
	if kube.Text(o.Object, "metadata.deletionTimestamp") != "" {
		s.gone(ref)
		return
	}
	o.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Established", "status": "True"}}}
	for _, one := range o.Object["spec"].(map[string]any)["versions"].([]any) {
		s.kinds = append(s.kinds, kind{kube.Text(o.Object, "spec.group") + "/" + one.(map[string]any)["name"].(string), kube.Text(o.Object, "spec.names.kind"),
			kube.Text(o.Object, "spec.names.plural"), kube.Text(o.Object, "spec.scope") == "Namespaced"})
	}
}
