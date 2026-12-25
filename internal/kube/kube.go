package kube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Object is one object as plain values. A number from the API is a json.Number.
type Object = map[string]any

// Ref names one object.
type Ref struct{ APIVersion, Kind, Namespace, Name string }

func (r Ref) String() string {
	if r.Namespace != "" {
		return r.Kind + "/" + r.Name + " in " + r.Namespace
	}
	return r.Kind + "/" + r.Name
}

// Group gives the API group. That of the core is empty.
func (r Ref) Group() string {
	group, _, named := strings.Cut(r.APIVersion, "/")
	if !named {
		return ""
	}
	return group
}

// Same says whether two names are for one object. The version of the API makes no other object.
func (r Ref) Same(other Ref) bool {
	return r.Group() == other.Group() && r.Kind == other.Kind && r.Namespace == other.Namespace && r.Name == other.Name
}

// RefOf gives the name of an object.
func RefOf(o Object) Ref {
	return Ref{Text(o, "apiVersion"), Text(o, "kind"), Text(o, "metadata.namespace"), Text(o, "metadata.name")}
}

// Text gives the value at a path as text, and an empty one when nothing is there.
func Text(o Object, path string) string {
	if value, ok := yamltext.Lookup(o, path); ok && value != nil {
		return yamltext.Text(value)
	}
	return ""
}

// Resource is how the API serves a kind.
type Resource struct {
	APIVersion string
	Kind       string
	Namespaced bool
	Verbs      []string
	name       string // in a path, for example `secrets`
}

func (r *Resource) path(namespace, name string) string {
	path := base(r.APIVersion)
	if r.Namespaced && namespace != "" {
		path += "/namespaces/" + url.PathEscape(namespace)
	}
	if path += "/" + r.name; name != "" {
		path += "/" + url.PathEscape(name)
	}
	return path
}

func base(version string) string {
	if strings.Contains(version, "/") {
		return "/apis/" + version
	}
	return "/api/" + version
}

// kinds gives what one version of a group serves. None is proved by the API.
func (c *Cluster) kinds(ctx context.Context, version string) ([]*Resource, error) {
	answer, err := c.ask(ctx, http.MethodGet, base(version), nil)
	if notServed(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []*Resource
	for _, one := range list(answer, "resources") {
		r := &Resource{APIVersion: version, Kind: Text(one, "kind"), Namespaced: one["namespaced"] == true, name: Text(one, "name")}
		for _, verb := range items(one, "verbs") {
			r.Verbs = append(r.Verbs, fmt.Sprint(verb))
		}
		if !strings.Contains(r.name, "/") {
			found = append(found, r)
		}
	}
	return found, nil
}

// notServed says that no path begins like this. An API that still starts answers 503 instead.
func notServed(err error) bool {
	answer, ok := errors.AsType[*Error](err)
	return ok && answer.Status == http.StatusNotFound
}

// Find gives how a kind is served, or nil when the API proves that it is not. When the version is gone, it takes
// another one of the group, so that an object is still found after an upgrade.
func (c *Cluster) Find(ctx context.Context, version, kind string) (*Resource, error) {
	if known, ok := c.served.Load(version + " " + kind); ok {
		return known.(*Resource), nil
	}
	versions := []string{version}
	if group, _, named := strings.Cut(version, "/"); named {
		answer, err := c.ask(ctx, http.MethodGet, "/apis/"+group, nil)
		if err != nil && !notServed(err) {
			return nil, err
		}
		for _, one := range list(answer, "versions") {
			versions = append(versions, Text(one, "groupVersion"))
		}
	}
	for _, one := range versions {
		served, err := c.kinds(ctx, one)
		if err != nil {
			return nil, err
		}
		for _, r := range served {
			if r.Kind == kind {
				c.served.Store(version+" "+kind, r)
				return r, nil
			}
		}
	}
	return nil, nil
}

// Kinds gives everything that the API serves, the preferred version of each group first.
func (c *Cluster) Kinds(ctx context.Context) ([]*Resource, error) {
	groups, err := c.ask(ctx, http.MethodGet, "/apis", nil)
	if err != nil {
		return nil, err
	}
	versions := []string{"v1"}
	for _, group := range list(groups, "groups") {
		first := Text(group, "preferredVersion.groupVersion")
		versions = append(versions, first)
		for _, one := range list(group, "versions") {
			if name := Text(one, "groupVersion"); name != first {
				versions = append(versions, name)
			}
		}
	}
	found := make([][]*Resource, len(versions))
	err = parallel.Each(ctx, len(versions), func(ctx context.Context, i int) error {
		var err error
		found[i], err = c.kinds(ctx, versions[i])
		return err
	})
	return slices.Concat(found...), err
}

// Version gives the version of the cluster, for example `v1.34.2`.
func (c *Cluster) Version(ctx context.Context) (string, error) {
	answer, err := c.ask(ctx, http.MethodGet, "/version", nil)
	return Text(answer, "gitVersion"), err
}

// at gives the path of an object, or an empty one when the API proves that it does not serve the kind.
func (c *Cluster) at(ctx context.Context, ref Ref) (*Resource, string, error) {
	r, err := c.Find(ctx, ref.APIVersion, ref.Kind)
	switch {
	case err != nil || r == nil:
		return nil, "", err
	case ref.Name == "" || r.Namespaced && ref.Namespace == "":
		return nil, "", &Error{Message: "it has no name, or no namespace although its kind needs one"}
	}
	return r, r.path(ref.Namespace, ref.Name), nil
}

// Get gives an object, or nil when the API proves that it does not exist. A kind that is not served has no objects.
func (c *Cluster) Get(ctx context.Context, ref Ref) (Object, error) {
	_, path, err := c.at(ctx, ref)
	if err != nil || path == "" {
		return nil, err
	}
	o, err := c.ask(ctx, http.MethodGet, path, nil)
	if missing(err) {
		return nil, nil
	}
	return o, c.changed(ref, err)
}

// changed forgets how a kind was served when its path is gone. The next try looks it up again.
func (c *Cluster) changed(ref Ref, err error) error {
	if notServed(err) && !missing(err) {
		c.served.Delete(ref.APIVersion + " " + ref.Kind)
		return NotYet(fmt.Sprintf("the cluster does not serve the kind `%s` any more", ref.Kind))
	}
	return err
}

// List gives all objects of a kind in a namespace, or everywhere for an empty one.
func (c *Cluster) List(ctx context.Context, r *Resource, namespace string) ([]Object, error) {
	answer, err := c.ask(ctx, http.MethodGet, r.path(namespace, ""), nil)
	found := list(answer, "items")
	for _, o := range found { // the items do not say what they are
		o["apiVersion"], o["kind"] = r.APIVersion, r.Kind
	}
	return found, err
}

// Apply gives an object the declared fields by one server-side apply with force (ADDONS-31), and returns it as the
// cluster has it then. With `metadata.uid` in it, the cluster refuses to change or make any other object. With
// `metadata.resourceVersion` "1", it refuses to change any.
func (c *Cluster) Apply(ctx context.Context, o Object, manager string) (Object, error) {
	ref := RefOf(o)
	r, path, err := c.at(ctx, ref)
	if err != nil {
		return nil, err
	}
	if r == nil || r.APIVersion != ref.APIVersion {
		c.served.Delete(ref.APIVersion + " " + ref.Kind) // perhaps only another version is there until now
		return nil, NotYet(fmt.Sprintf("the cluster does not know the kind `%s` of `%s`", ref.Kind, ref.APIVersion))
	}
	query := "?force=true&fieldValidation=Strict&fieldManager=" + url.QueryEscape(manager)
	live, err := c.ask(ctx, http.MethodPatch, path+query, o)
	if answer, ok := errors.AsType[*Error](err); ok && (answer.Status == http.StatusConflict || strings.Contains(answer.Message, " metadata.uid: ")) {
		answer.Again = true // somebody deleted or replaced it meanwhile: the caller looks again
	}
	return live, c.changed(ref, err)
}

// Delete deletes the object with this UID, and first what belongs to it. It is no error when that one is gone.
func (c *Cluster) Delete(ctx context.Context, ref Ref, uid string) error {
	_, path, err := c.at(ctx, ref)
	if err != nil || path == "" {
		return err
	}
	_, err = c.ask(ctx, http.MethodDelete, path, Object{"apiVersion": "v1", "kind": "DeleteOptions",
		"preconditions": Object{"uid": uid}, "propagationPolicy": "Foreground"})
	if answer, ok := errors.AsType[*Error](err); missing(err) || ok && answer.Status == http.StatusConflict {
		return nil // the conflict: another object has this name now, or a namespace is on its way out
	}
	return c.changed(ref, err)
}

// Condition says what is there instead of the wanted condition, and nothing when it holds. One that is older than the
// object does not count (ADDONS-39).
func Condition(o Object, kind, status string) string {
	generation := Text(o, "metadata.generation")
	whole, _ := o["status"].(Object)
	for _, one := range list(whole, "conditions") {
		if one["type"] != kind {
			continue
		}
		for _, place := range []Object{whole, one} {
			if seen, ok := place["observedGeneration"]; ok && fmt.Sprint(seen) != generation {
				return fmt.Sprintf("`%s` is from an older state of the object", kind)
			}
		}
		if one["status"] == status {
			return ""
		}
		why := cmp.Or(strings.Trim(Text(one, "reason")+": "+Text(one, "message"), ": "), "without a reason")
		return fmt.Sprintf("`%s` is `%s`: %s", kind, Text(one, "status"), why)
	}
	return fmt.Sprintf("it has no condition `%s`", kind)
}

// Field says what stands at a path instead of one of the wanted values, compared as text, and nothing when it fits.
func Field(o Object, path string, wanted ...string) string {
	value, ok := yamltext.Lookup(o, path)
	switch {
	case !ok || value == nil:
		return fmt.Sprintf("`%s` is not there", path)
	case !slices.Contains(wanted, yamltext.Text(value)):
		return fmt.Sprintf("`%s` is `%s`", path, yamltext.Text(value))
	}
	return ""
}

func items(o Object, name string) []any {
	found, _ := o[name].([]any)
	return found
}

func list(o Object, name string) []Object {
	var found []Object
	for _, one := range items(o, name) {
		if entry, ok := one.(Object); ok {
			found = append(found, entry)
		}
	}
	return found
}
