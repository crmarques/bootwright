package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativegate"
)

func TestIsolatedRunner(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	a := &Ansible{}
	defer a.Close()
	if err := a.stage(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Only a local protocol fixture. Never invoke a native observation or action.
	const play = `---
- name: Check the local channel
  hosts: bootwright_target
  gather_facts: false
  tasks:
    - name: Open the result channel
      bootwright.core.infra_service_protocol:
        kind: managed-service
        phase: loaded

    - name: Mark the controller
      ansible.builtin.set_fact:
        controller_marker: ready

- name: Collect one result per port
  hosts: bootwright_nodes
  gather_facts: false
  any_errors_fatal: true
  tasks:
    - name: Check the local alias and controller
      ansible.builtin.assert:
        that:
          - ansible_connection == 'local'
          - ansible_host == 'localhost'
          - hostvars[bootwright_controller_host].controller_marker == 'ready'

    - name: Record the per-node observation
      ansible.builtin.set_fact:
        containercluster_install_agent_node_read:
          machine: '{{ bootwright_cluster_install_request.nodes[bootwright_node_index].machine }}'

- name: Check the installer aggregation
  hosts: bootwright_target
  gather_facts: false
  tasks:
    - name: Run the installer aggregation
      ansible.builtin.import_role:
        name: bootwright.core.containercluster_install_agent
        tasks_from: collect_nodes

    - name: Require both results in declaration order
      ansible.builtin.assert:
        that:
          - groups.bootwright_nodes | length == 2
          - containercluster_install_agent_controllers.results[0].machine == 'zulu'
          - containercluster_install_agent_controllers.results[1].machine == 'alpha'

    - name: Verify native pre-boot custody
      ansible.builtin.import_role:
        name: bootwright.core.containercluster_install_agent
        tasks_from: custody

    - name: Report synthetic absence
      bootwright.core.infra_service_protocol:
        kind: managed-service
        phase: completed
        observed: true
        removed: true
        outcome: unchanged
        digest: '{{ digest }}'
        observation: '{{ dict() }}'
`
	const book = "containercluster/install_fixture.yml"
	path := filepath.Join(a.dir, "collections/ansible_collections/bootwright/core/playbooks", book)
	if err := os.WriteFile(path, []byte(play), 0600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]any{
		"digest": "abcde0123456789fabcde0123456789fabcde0123456789fabcde0123456789f",
		"bootwright_cluster_install_request": map[string]any{
			"nodes": []map[string]any{{"machine": "zulu"}, {"machine": "alpha"}},
		},
	}
	before := map[string]any{"booted": true, "inserted": true, "identity": "original"}
	state := map[string]any{"powered": []string{"alpha"}, "media": []string{"alpha"}, "ownMedia": []string{"alpha"}, "cluster": "", "release": ""}
	values := map[string]any{"resumeMode": "continue", "resumeIdentity": "original"}
	vars["bootwright_cluster_install_values"] = values
	vars["containercluster_install_agent_before"] = map[string]any{"observation": before}
	vars["containercluster_install_agent_state"] = state
	check := func(allow bool) {
		t.Helper()
		data, err := a.Local(t.Context(), Book{book, short, ClusterNodes}, vars)
		if (err == nil && len(data) > 0) != allow {
			t.Fatal("unexpected custody result", allow, err)
		}
	}
	check(true)
	state["powered"] = []string{"alpha", "zulu"}
	check(false)
	values["resumeMode"] = "wait"
	check(false)
	state["cluster"] = "original"
	check(true)
	state["cluster"] = "foreign"
	check(false)
	for _, key := range []string{"powered", "media", "ownMedia"} {
		state[key] = []string{}
	}
	state["cluster"] = ""
	before["booted"], before["inserted"] = false, false
	vars["bootwright_cluster_install_values"] = map[string]any{}
	check(true)
	testNetworkProtocol(t, a)
}

// Exercise the shipped role and template. Only the per-test copy of the
// module is replaced, so this cannot contact a hypervisor.
func testNetworkProtocol(t *testing.T, a *Ansible) {
	t.Helper()
	path := filepath.Join(a.dir, "collections/ansible_collections/bootwright/core/plugins/modules/libvirt_network.py")
	const module = `#!/usr/bin/python
from ansible.module_utils.basic import AnsibleModule
from xml.etree import ElementTree
m=AnsibleModule(argument_spec=dict(request=dict(type="dict"),creator=dict(type="str"),operation=dict(type="str"),definition=dict(type="str")))
net=m.params["request"]["network"]
xml=ElementTree.fromstring(m.params["definition"])
if xml.findtext("name")!=net["name"] or xml.findtext("uuid")!=net["uuid"] or m.params["operation"]!="observe":
    m.fail_json(msg="invalid template")
m.exit_json(changed=False,evidence=dict(answered=True,owned=True,absent=False,system=net["uuid"],postcondition=True))
`
	if err := os.WriteFile(path, []byte(module), 0600); err != nil {
		t.Fatal(err)
	}
	const id = "11111111-2222-8333-8444-555555555555"
	vars := map[string]any{
		"bootwright_substrate_network_digest": strings.Repeat("a", 64),
		"bootwright_substrate_network_values": map[string]string{"creator": "op-" + strings.Repeat("f", 32), "operation": "observe"},
		"bootwright_substrate_network_request": map[string]any{
			"network":  map[string]any{"uuid": id, "name": "test", "bridge": "br-test", "address": "192.0.2.1/24", "forward": "nat"},
			"provider": map[string]any{"identity": map[string]string{"object": "local", "context": "lab", "ownershipId": "ctx-" + strings.Repeat("c", 32)}},
		},
	}
	answer, err := a.Local(t.Context(), mustBook(t, "substrate/libvirt_network.yml"), vars)
	if err != nil || !strings.Contains(string(answer), id) {
		t.Fatal("network evidence", err)
	}
}

func TestPreparationRequiresDurableProof(t *testing.T) {
	ctx := t.Context()
	ready := protocol.Moment{Open: true}
	loaded := protocol.Record{Phase: "loaded"}
	prepared := protocol.Record{Phase: "prepared", Preparation: []byte(`{"identity":"fixture"}`)}
	done := protocol.Record{Phase: "completed"}
	failure := errors.New("write failed")
	for _, err := range []error{nil, failure} {
		calls := 0
		h := handoff{record: func(b []byte) error { calls++; return err }}
		if h.Judge(ctx, prepared, ready).Valid {
			t.Fatal("prepared before load")
		}
		h.Acknowledged(loaded)
		if h.Judge(ctx, done, ready).Valid {
			t.Fatal("skipped preparation")
		}
		decision := h.Judge(ctx, prepared, ready)
		if !decision.Valid || decision.Acknowledge != (err == nil) || decision.Failure != err || calls != 1 {
			t.Fatal(decision)
		}
		if err == nil {
			h.Acknowledged(prepared)
			if h.Judge(ctx, prepared, ready).Valid || calls != 1 {
				t.Fatal("duplicate preparation")
			}
			if !h.Judge(ctx, done, ready).Valid {
				t.Fatal("completion refused")
			}
		}
	}
}

func TestInstallerInventoryRequiresLocalNodes(t *testing.T) {
	book, err := BookFor("containercluster/install_observe.yml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycleInventory(book, nil, nil); err == nil {
		t.Fatal("empty node group accepted")
	}
	vars := map[string]any{"bootwright_cluster_install_request": map[string]any{"nodes": []map[string]any{{"machine": "one"}}}}
	if _, err := lifecycleInventory(book, vars, map[string]any{"ansible_connection": "ssh"}); err == nil {
		t.Fatal("remote installer accepted")
	}
}

// Proves: MACHINES-44, OUTPUT-27
func TestTransportRefusal(t *testing.T) {
	for _, reason := range []string{"target-unanswered", "adapter-transport", "unexpected"} {
		for _, token := range []string{"certificate", "credential", "timeout", "unreachable", "dns", "proxy", "certificate-private"} {
			err := refusal(protocol.Record{Reason: reason, Detail: "fault:" + token})
			known := reason != "unexpected" && token != "certificate-private"
			if strings.HasPrefix(err.Error(), "safety.unknown-state: ") != known || strings.Contains(err.Error(), "private") {
				t.Fatal(reason, token, err)
			}
		}
	}
}

// Proves: MACHINES-19
func TestMediaTrustRefusalKeepsItsCode(t *testing.T) {
	err := refusal(protocol.Record{Reason: "media-trust-unavailable"})
	if code, ok := diagnostics.RefusalCode(err); !ok || code != "machines.media-trust-unavailable" {
		t.Fatal(err)
	}
	if code, ok := diagnostics.RefusalCode(refusal(protocol.Record{Reason: "media-insert"})); ok {
		t.Fatal("a failed insert named a trust refusal", code)
	}
}

// Proves: OUTPUT-26, OUTPUT-32.
func TestObserveRunningGroup(t *testing.T) {
	var groups []string
	ctx := WithGroupObserver(t.Context(), func(group string) { groups = append(groups, group) })
	h := &handoff{}
	r := protocol.Record{Phase: "group", Group: "read-state", Status: "running", Detail: "private"}
	m := protocol.Moment{Open: true}
	if h.Judge(ctx, r, m).Valid {
		t.Fatal("early group")
	}
	h.loaded = true
	if !h.Judge(ctx, r, m).Valid {
		t.Fatal("invalid group")
	}
	r.Status = "ok"
	h.Judge(ctx, r, m)
	if len(groups) != 1 || groups[0] != "read-state" {
		t.Fatal(groups)
	}
}
