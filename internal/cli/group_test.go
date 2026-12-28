package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/plan"
)

const (
	head     = "apiVersion: bootwright.io/v1alpha1\nkind: "
	pair     = head + "ClusterGroup\nmetadata:\n  name: pair\nspec:\n  clusterRefs: [hub, west]\n  primaryRef: hub\n"
	workload = head + "AddonBinding\nmetadata:\n  name: moving\nspec:\n  addon: member\n  targets:\n    kind: ClusterGroup\n    names: [pair]\n" +
		"  gitOps:\n    repositoryRef: base\n  inputs:\n    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n"
)

// `destroy` waits for an answer. Meanwhile a person moves the root of a group, or stops the command while it looks again.
// Nothing changes, and the exit code says which one it was.
//
// Proves: GROUPS-10, OUTPUT-12
func TestTheRootMovesDuringTheQuestionOfDestroy(t *testing.T) {
	root, err := os.MkdirTemp("/dev/shm", "bootwright-cli-")
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	base, folder := root+"/var/lib/bootwright", root+"/worlds/demo"
	ok(t, errors.Join(os.MkdirAll(base+"/services/demo", 0o700), os.Chmod(base, 0o700), os.MkdirAll(folder, 0o755),
		os.Symlink(base, folder+"/store"), os.Symlink(base+"/services/demo", folder+"/services")))
	write(t, root+"/usr/bin/demo-client", "#!/bin/sh\n", 0o755)
	files, err := buildtest.Files(root + "/worlds")
	ok(t, err)
	w := buildtest.New(t, folder)
	w.Input(func(files map[string]string) {
		const cloud = "input-files/machines/cloud.yaml" // else west stands in hub
		files[cloud] = strings.Replace(files[cloud], "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n", 1)
		files["input-files/pair.yaml"], files["input-files/addons/moving.yaml"] = pair, workload
	})
	buildWorld(t, w, files, root)

	b := &bench{t: t, root: root, Program: Program{Files: files, Host: controller.Host{Root: root, Owner: os.Getuid()}, User: os.Getuid()}}
	gz, sum := packed(t)
	for _, name := range []string{"helm", "kustomize"} {
		files[".cache/render/"+name+".gz"], files[".cache/render/"+name+".sha256"] = &fstest.MapFile{Data: gz}, &fstest.MapFile{Data: []byte(sum)}
	}
	state := func() string {
		records, err := w.Store().Records()
		ok(t, err)
		text, err := json.Marshal(records)
		ok(t, err)
		effects, err := os.ReadFile(folder + "/effects")
		ok(t, err)
		return strings.Join(slices.Concat(w.APIs["hub"].Writes, w.APIs["west"].Writes, []string{string(text), string(effects)}), "\n")
	}
	answers := w.APIs["hub"].Before
	running, end := context.WithCancel(t.Context())
	defer end()
	for _, c := range []struct {
		code   int
		says   string
		during func(cmd *exec.Cmd)
	}{
		{exitInterrupted, "Interrupted.", func(cmd *exec.Cmd) {
			w.APIs["hub"].Before = func(string, kube.Ref) *kubetest.Refusal {
				_ = cmd.Process.Signal(syscall.SIGINT)
				<-running.Done()
				return nil
			}
		}},
		{exitRefused, "Now it is found on KubernetesCluster/west.", func(*exec.Cmd) {
			w.APIs["hub"].Before = answers
			w.Change("engine/west", map[string]any{"groups": w.Thing("engine/hub")["groups"]})
			w.Change("engine/hub", map[string]any{"groups": nil, "applications": map[string]any{}})
		}},
	} {
		cmd, screen, _ := b.onTerminal("destroy", "--context", "demo", "--name", "AddonBinding/moving@pair,GitOpsEngine/engine@hub")
		screen.wait(t, "Type the name of the context (demo) to go on: ")
		before := state()
		c.during(cmd)
		_, err := screen.WriteString("demo\n")
		ok(t, err)
		_ = cmd.Wait()
		end()
		if code := cmd.ProcessState.ExitCode(); code != c.code || state() != before {
			t.Fatalf("exit code %d, want %d, or something changed", code, c.code)
		}
		screen.wait(t, c.says)
	}
}

// buildWorld builds the platform with the package, because `apply` would get programs of vendors.
func buildWorld(t *testing.T, w *buildtest.World, files fstest.MapFS, root string) {
	t.Helper()
	kustomize, err := buildtest.Program("kustomize")
	ok(t, err)
	helm, err := buildtest.Program("helm")
	ok(t, err)
	unpacked, err := call.Unpack(files, root+"/unpacked")
	ok(t, err)
	writer, err := w.Store().Lock("apply")
	ok(t, err)
	defer writer.Unlock()
	b, err := build.New(build.Settings{Context: w.Store(), Writer: writer, Command: "apply", Files: files,
		Calls: &call.Place{Context: "demo", Files: unpacked, Private: root + "/private", Large: root + "/large", Grace: 5 * time.Second},
		Tools: func(_ context.Context, _ *input.Object, i *definition.Implementation) (map[string]string, error) {
			tools := map[string]string{}
			for _, tool := range i.Tools {
				tools[tool.Name] = "/usr/bin/true"
			}
			return tools, nil
		},
		Render: addon.Tools{Kustomize: kustomize, Helm: helm}, Services: root + "/var/lib/bootwright/services/demo"})
	ok(t, err)
	defer b.Close()
	commit, repository, err := w.Store().Input(t.Context())
	ok(t, err)
	set, err := definition.Load(files, repository)
	ok(t, err)
	model, err := input.Load(repository, set, plan.Order)
	ok(t, err)
	work, err := b.Look(t.Context(), commit, repository, model, nil)
	ok(t, err)
	outcomes, err := b.Apply(t.Context(), work)
	ok(t, err)
	for _, o := range outcomes {
		if o.Err != nil {
			t.Fatalf("%s: %v %q", o.Unit, o.Err, o.Err.Detail)
		}
	}
}
