//go:build linux && amd64

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// B394: the engine renders a refusal of the controller stage as it renders any
// capability's, naming the Environment, the reason and the remedy, for a
// preview and for an apply that would register. A lifecycle test cannot import the clients, so the real
// capability is driven through the whole command here.
func TestAControllerShapeThisBuildCannotRealizeIsRefusedByThePlanAndTheApplyAsTheEngineRendersIt(t *testing.T) {
	t.Parallel()
	services, input, _ := labContextServices(t)
	path := filepath.Join(input, "infra", "machines", "controller.yaml")
	data, err := os.ReadFile(path)
	if err != nil || strings.Count(string(data), "    direct: {}\n") != 1 {
		t.Fatalf("the controller Machine does not hold its direct proxy exactly once: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "    direct: {}\n", "    proxyRef: lab-proxy\n", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	contextRun(t, services, 0, "context", "init", "--name", "lab-rhel", "--input-dir", input)
	const reason = "this executable's controller stage acquires only directly or through an external Proxy that is already ready, and Machine/controller selects the managed Proxy/lab-proxy"
	const remedy = "select direct: {} or an external Proxy in spec.proxy on Machine/controller"
	for _, args := range [][]string{
		{"apply", "--dry-run", "--context", "lab-rhel", "--output", "json"},
		{"apply", "--yes", "--context", "lab-rhel", "--output", "json"},
	} {
		stdout, stderr := contextRun(t, services, 4, args...)
		var reported struct {
			Diagnostics []struct {
				Code, Message, Remediation string
				Object                     *struct{ Kind, Name string }
			}
		}
		if err := json.Unmarshal([]byte(stdout+stderr), &reported); err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, stdout, stderr)
		}
		found := false
		for _, entry := range reported.Diagnostics {
			if entry.Object != nil && entry.Object.Kind == "Environment" {
				found = true
				if entry.Code != "plan.object-unsupported" || entry.Object.Name != "lab-rhel" || entry.Message != reason || entry.Remediation != remedy {
					t.Fatalf("%v: the Environment refusal reads %+v", args, entry)
				}
			}
		}
		if !found {
			t.Fatalf("%v: no Environment refusal in %s%s", args, stdout, stderr)
		}
	}
}
