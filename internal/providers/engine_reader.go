package providers

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Git invokes the helper only on a credential challenge. Descriptor 3 is
// consumed once. Unread input means an anonymous read, which proves nothing.
const repoServerRead = `set -eu
cd /
exec 3<&0
ca_config=http.sslVerify=true
if [ -n "$3" ]; then ca_config="http.sslCAInfo=$3"; fi
git -c credential.helper= -c 'credential.helper=!f() { if test "$1" = get; then cat <&3; fi; }; f' \
    -c protocol.allow=never -c protocol.https.allow=always -c http.followRedirects=false \
    -c http.sslVerify=true -c "$ca_config" ls-remote --exit-code --refs --heads -- "$1" "refs/heads/$2" </dev/null
if IFS= read -r unused <&3; then exit 1; fi`

func repositoryRead(r workspace.HTTPSRemote, ca string) ([]byte, []string, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !strings.HasSuffix(u.Path, ".git") || strings.ContainsAny(r.URL, "%?#\r\n\\") || r.Branch == "" || len(r.User) == 0 || len(r.Password) == 0 || bytes.ContainsAny(r.User, ":\n\r\x00") || bytes.ContainsAny(r.Password, "\n\r\x00") {
		return nil, nil, grantRefused
	}
	data := bytes.Join([][]byte{[]byte("username="), r.User, []byte("\npassword="), r.Password, []byte("\n\n")}, nil)
	return data, []string{"/usr/bin/env", "-i", "PATH=/usr/bin:/bin", "HOME=/", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "/bin/sh", "-c", repoServerRead, "bootwright", r.URL, r.Branch, ca}, nil
}

func controllerOf(item object, kind string) (string, string) {
	owners, _ := metadata(item)["ownerReferences"].([]any)
	var name, id string
	for _, entry := range owners {
		o, _ := entry.(object)
		if o["controller"] != true {
			continue
		}
		if o["kind"] != kind || id != "" || textField(o, "name") == "" || textField(o, "uid") == "" {
			return "", ""
		}
		name, id = textField(o, "name"), textField(o, "uid")
	}
	return name, id
}

func repoContainer(pod object, deployment string) (string, string) {
	containers, _ := pathValue(pod, "spec.containers").([]any)
	var match, image string
	for _, raw := range containers {
		c, _ := raw.(object)
		name := textField(c, "name")
		if name != "argocd-repo-server" && name != deployment {
			continue
		}
		if match != "" {
			return "", ""
		}
		match, image = name, textField(c, "image")
	}
	return match, image
}

// Follow the operator's controller chain. A matching label alone is never
// sufficient to lend the repository credential to a pod.
func (a routeAccess) repoPod(ctx context.Context, ns string) (object, string, error) {
	ref := api.ResourceCheck{Kind: "ArgoCD", APIVersion: "argoproj.io/v1beta1", Name: a.instance.Name, Namespace: ns}
	instance, err := a.get(ctx, ref)
	if err != nil || a.instance.Kind != "ArgoCD" || a.instance.Basis != a.id || a.instance.UID == "" || uid(instance) != a.instance.UID || textField(instance, "status.phase") != "Available" {
		return nil, "", grantRefused
	}
	dep := ref.Name + "-repo-server"
	deployment, err := a.get(ctx, api.ResourceCheck{Kind: "Deployment", APIVersion: "apps/v1", Name: dep, Namespace: ns})
	owner, id := controllerOf(deployment, "ArgoCD")
	if err != nil || uid(deployment) == "" || metadata(deployment)["generation"] == nil || metadata(deployment)["deletionTimestamp"] != nil || owner != ref.Name || id != a.instance.UID || !condition(deployment, "Available", "True", "") || metadata(deployment)["generation"] != pathValue(deployment, "status.observedGeneration") {
		return nil, "", grantRefused
	}
	labels, _ := pathValue(deployment, "spec.selector.matchLabels").(object)
	if len(labels) == 0 {
		return nil, "", grantRefused
	}
	selector := map[string]string{}
	for k, v := range labels {
		value, ok := v.(string)
		if !ok {
			return nil, "", grantRefused
		}
		selector[k] = value
	}
	pods, err := a.list(ctx, api.ResourceCheck{Kind: "Pod", APIVersion: "v1", Namespace: ns, Selector: &api.ResourceSelector{MatchLabels: selector}})
	if err != nil {
		return nil, "", grantRefused
	}
	for _, pod := range pods {
		if uid(pod) == "" || metadata(pod)["deletionTimestamp"] != nil || !condition(pod, "Ready", "True", "") {
			continue
		}
		name, rsID := controllerOf(pod, "ReplicaSet")
		if name == "" || !strings.HasPrefix(name, dep+"-") {
			return nil, "", grantRefused
		}
		rs, err := a.get(ctx, api.ResourceCheck{Kind: "ReplicaSet", APIVersion: "apps/v1", Name: name, Namespace: ns})
		owner, id = controllerOf(rs, "Deployment")
		container, image := repoContainer(pod, dep)
		for _, controller := range []object{deployment, rs} {
			tmpl, _ := pathValue(controller, "spec.template").(object)
			name, want := repoContainer(tmpl, dep)
			if metadata(controller)["deletionTimestamp"] != nil || image == "" || name != container || image != want {
				return nil, "", grantRefused
			}
		}
		if err != nil || uid(rs) != rsID || owner != dep || id != uid(deployment) || container == "" || !strings.HasPrefix(resource(pod).Name, name+"-") {
			return nil, "", grantRefused
		}
		return pod, container, nil
	}
	return nil, "", grantRefused
}

// A controller fetch cannot prove that the repo server can reach and
// authenticate to the exact reviewed branch with its mounted trust.
func (a routeAccess) engineRead(ctx context.Context, ns string, login workspace.HTTPSRemote) error {
	if !repairHead.MatchString(a.target) || login.URL != a.access.reader.URL || login.Branch != a.access.reader.Branch {
		return grantRefused
	}
	var ca string
	if len(login.CA) > 0 {
		u, err := url.Parse(login.URL)
		if err != nil || u.Hostname() == "" {
			return grantRefused
		}
		bundle, err := a.get(ctx, api.ResourceCheck{Kind: "ConfigMap", APIVersion: "v1", Namespace: ns, Name: "argocd-tls-certs-cm"})
		data, _ := bundle["data"].(object)
		if err != nil || data[u.Hostname()] != string(login.CA) {
			return grantRefused
		}
		ca = path.Join("/app/config/tls", u.Hostname())
	}
	input, args, err := repositoryRead(login, ca)
	if err != nil {
		return err
	}
	defer clear(input)
	pod, container, err := a.repoPod(ctx, ns)
	if err != nil {
		return err
	}
	op, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := []string{"exec", "--stdin", "--namespace=" + ns, "pod/" + resource(pod).Name, "--container=" + container, "--"}
	answer, err := a.Command(op, input, append(cmd, args...)...)
	if err != nil || string(answer) != fmt.Sprintf("%s\trefs/heads/%s\n", a.target, login.Branch) {
		return grantRefused
	}
	after, err := a.get(ctx, resource(pod))
	if err != nil || uid(after) != uid(pod) || !condition(after, "Ready", "True", "") {
		return grantRefused
	}
	return nil
}
