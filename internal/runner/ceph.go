package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/crmarques/bootwright/ansible"
)

func cephRetireJob(host SSH, values map[string]any) (PackageJob, map[string][]byte) {
	return PackageJob{Book: "ansible/retire.yml", Groups: map[string]map[string]SSH{"ceph_admin": {"admin": host}}, Values: values, Outputs: []string{"response"}}, ansible.CephRetirement()
}

func cephDaemonsJob(host SSH, fsid string) (PackageJob, map[string][]byte, error) {
	if fsid == "" {
		return PackageJob{}, nil, errors.New("missing Ceph identity")
	}
	return PackageJob{Book: "ansible/resource.yml", Groups: map[string]map[string]SSH{"ceph_admin": {"admin": host}}, Values: map[string]any{"fsid": fsid}, Outputs: []string{"response"}}, map[string][]byte{"resource.yml": ansible.CephResource()}, nil
}

func (a *Ansible) CephRetire(ctx context.Context, host SSH, values map[string]any) (string, error) {
	job, books := cephRetireJob(host, values)
	result, err := a.play(ctx, job, books)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(result["response"])), nil
}
func (a *Ansible) CephDaemons(ctx context.Context, host SSH, fsid string) ([]byte, error) {
	job, books, err := cephDaemonsJob(host, fsid)
	if err != nil {
		return nil, err
	}
	result, err := a.play(ctx, job, books)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(string(result["response"]))
}
