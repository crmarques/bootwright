package providers

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/runner"
)

func cephRetireJob(host runner.SSH, values map[string]any) runner.PackageJob {
	return runner.PackageJob{Book: "ansible/retire.yml", Books: ansible.CephRetirement(), Groups: map[string]map[string]runner.SSH{"ceph_admin": {"admin": host}}, Values: values, Outputs: []string{"response"}}
}

func cephDaemonsJob(host runner.SSH, fsid string) (runner.PackageJob, error) {
	if fsid == "" {
		return runner.PackageJob{}, errors.New("missing Ceph identity")
	}
	return runner.PackageJob{Book: "ansible/resource.yml", Books: map[string][]byte{"resource.yml": ansible.CephResource()}, Groups: map[string]map[string]runner.SSH{"ceph_admin": {"admin": host}}, Values: map[string]any{"fsid": fsid}, Outputs: []string{"response"}}, nil
}

func (d storage) retire(ctx context.Context, host runner.SSH, values map[string]any) (string, error) {
	result, err := d.run.Package(ctx, cephRetireJob(host, values))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(result["response"])), nil
}

func (d storage) daemons(ctx context.Context, host runner.SSH, fsid string) ([]byte, error) {
	job, err := cephDaemonsJob(host, fsid)
	if err != nil {
		return nil, err
	}
	result, err := d.run.Package(ctx, job)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(string(result["response"]))
}
