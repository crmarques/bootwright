package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/crmarques/bootwright/ansible"
)

func (a *Ansible) CephRetire(ctx context.Context, host SSH, values map[string]any) (string, error) {
	job := PackageJob{Book: "ansible/retire.yml", Groups: map[string]map[string]SSH{"ceph_admin": {"admin": host}}, Values: values, Outputs: []string{"response"}}
	result, err := a.play(ctx, job, ansible.CephRetirement())
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(result["response"])), nil
}
func (a *Ansible) CephDaemons(ctx context.Context, host SSH, fsid string) ([]byte, error) {
	if fsid == "" {
		return nil, errors.New("missing Ceph identity")
	}
	job := PackageJob{Book: "ansible/resource.yml", Groups: map[string]map[string]SSH{"ceph_admin": {"admin": host}}, Values: map[string]any{"fsid": fsid}, Outputs: []string{"response"}}
	result, err := a.play(ctx, job, map[string][]byte{"resource.yml": ansible.CephResource()})
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(string(result["response"]))
}
