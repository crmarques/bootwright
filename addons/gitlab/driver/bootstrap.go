package driver

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/crmarques/bootwright/addons/gitserver"
)

//go:embed bootstrap.rb
var bootstrapOwner string

const (
	systemNamespace = "gitlab-system"
	toolboxImage    = "registry.gitlab.com/gitlab-org/build/cng/gitlab-toolbox-ee:v19.6.1"
	instanceKey     = "apps.gitlab.com/v1beta1/GitLab/gitlab-system/gitlab"
)

type workload struct {
	Metadata struct {
		Name, UID, Namespace string
		DeletionTimestamp    *string
		OwnerReferences      []struct {
			Kind, Name, UID string
			Controller      bool
		}
	}
	Spec struct {
		Chart      struct{ Version string }
		Containers []struct{ Name, Image string }
	}
	Status struct {
		Phase             string
		ContainerStatuses []struct {
			Name  string
			Ready bool
		}
	}
}

func (w workload) owned(kind, name, id string) bool {
	if id == "" || w.Metadata.UID == "" || w.Metadata.DeletionTimestamp != nil || w.Metadata.Namespace != systemNamespace {
		return false
	}
	for _, ref := range w.Metadata.OwnerReferences {
		if ref.Controller {
			return ref.Kind == kind && ref.Name == name && ref.UID == id
		}
	}
	return false
}

func toolbox(ctx context.Context, i gitserver.Installation) (string, error) {
	get := func(resource, name string) (workload, error) {
		var w workload
		raw, err := i.Command(ctx, nil, "get", resource, name, "-n", systemNamespace, "-o", "json")
		if err != nil || json.Unmarshal(raw, &w) != nil || w.Metadata.Name != name || w.Metadata.UID == "" || w.Metadata.Namespace != systemNamespace || w.Metadata.DeletionTimestamp != nil {
			return workload{}, grantRefused
		}
		return w, nil
	}
	instance, err := get("gitlabs.apps.gitlab.com", "gitlab")
	if err != nil || instance.Metadata.UID != i.Resources[instanceKey] || instance.Status.Phase != "Running" || instance.Spec.Chart.Version != "10.6.1" {
		return "", grantRefused
	}
	deploy, err := get("deployments.apps", "gitlab-toolbox")
	if err != nil || !deploy.owned("GitLab", "gitlab", instance.Metadata.UID) {
		return "", grantRefused
	}
	var list struct{ Items []workload }
	data, err := i.Command(ctx, nil, "get", "pods", "-n", systemNamespace, "-l", "app=toolbox,release=gitlab", "-o", "json")
	if err != nil || json.Unmarshal(data, &list) != nil || len(list.Items) != 1 {
		return "", grantRefused
	}
	pod := list.Items[0]
	if pod.Metadata.Name == "" || pod.Status.Phase != "Running" || len(pod.Metadata.OwnerReferences) != 1 {
		return "", grantRefused
	}
	parent := pod.Metadata.OwnerReferences[0]
	if parent.Kind != "ReplicaSet" || !strings.HasPrefix(parent.Name, "gitlab-toolbox-") || !pod.owned("ReplicaSet", parent.Name, parent.UID) {
		return "", grantRefused
	}
	rs, err := get("replicasets.apps", parent.Name)
	if err != nil || rs.Metadata.UID != parent.UID || !rs.owned("Deployment", "gitlab-toolbox", deploy.Metadata.UID) {
		return "", grantRefused
	}
	for _, c := range pod.Spec.Containers {
		if c.Name == "toolbox" && c.Image == toolboxImage {
			for _, status := range pod.Status.ContainerStatuses {
				if status.Name == "toolbox" && status.Ready {
					return pod.Metadata.Name, nil
				}
			}
		}
	}
	return "", grantRefused
}

func (g gitLab) Issue(ctx context.Context, i gitserver.Installation, a gitserver.Account) (gitserver.IssuedOwner, error) {
	pod, err := toolbox(ctx, i)
	if err != nil {
		return gitserver.IssuedOwner{}, err
	}
	input, err := json.Marshal(a)
	if err != nil {
		return gitserver.IssuedOwner{}, grantRefused
	}
	if err = i.Reserve(); err != nil {
		return gitserver.IssuedOwner{}, err
	}
	raw, err := i.Command(ctx, input, "exec", "-i", "-n", systemNamespace, pod, "-c", "toolbox", "--", "/usr/local/bin/gitlab-rails", "runner", bootstrapOwner)
	defer clear(raw)
	var result apiToken
	if err != nil || json.Unmarshal(raw, &result) != nil || result.ID <= 0 || result.UserID <= 0 || result.Token == "" || strings.ContainsAny(result.Token, " \r\n\t") {
		return gitserver.IssuedOwner{}, grantRefused
	}
	return gitserver.IssuedOwner{UserID: result.UserID, TokenID: result.ID, Token: []byte(result.Token)}, nil
}

func (g gitLab) Verify(ctx context.Context, a gitserver.Account, result gitserver.IssuedOwner) error {
	g.Token = string(result.Token)
	client, err := g.api()
	if err != nil {
		return err
	}
	var user struct {
		ID                     int64
		Username, Email, State string
		Bot                    bool
		Admin                  bool `json:"is_admin"`
		CanCreate              bool `json:"can_create_group"`
	}
	var pat apiToken
	if client.call(ctx, "GET", "/user", nil, &user) != nil || user.ID != result.UserID || user.Username != a.Username || user.Email != a.Email || user.State != "active" || user.Admin || user.Bot || !user.CanCreate ||
		client.call(ctx, "GET", "/personal_access_tokens/self", nil, &pat) != nil || !pat.valid("api", 0) || pat.ID != result.TokenID || pat.UserID != result.UserID || pat.Name != a.Marker || pat.Expires != a.Expires {
		return grantRefused
	}
	return nil
}
