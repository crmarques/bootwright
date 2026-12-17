package addons

import (
	"errors"
	"fmt"
	"io"

	"path"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"go.yaml.in/yaml/v3"
)

func checkFiles(tree map[string]File, s *api.AddonSpec) error {
	regular := func(name string) bool {
		_, ok := tree[name]
		return ok

	}
	if !regular("README.md") {
		return errors.New("missing README.md")
	}
	for _, step := range s.Flow {
		if a := step.Ansible; a != nil {
			for _, file := range []string{a.Playbook, a.Observe, a.Undo} {
				if file != "" && !regular(file) {
					return fmt.Errorf("missing playbook %s", file)
				}
			}
		}
		if k := step.K8s; k != nil && k.Source != "repository" {
			chart := regular(path.Join(k.Path, "Chart.yaml"))
			kustomize := regular(path.Join(k.Path, "kustomization.yaml"))
			if chart == kustomize {
				return fmt.Errorf("%s needs exactly one Helm chart or kustomization", step.Name)
			}
			if k.Target != nil && slices.Contains(k.Target.Facts, "members") && (!chart || s.Target.Kind != api.Fleet) {
				return fmt.Errorf("%s: members requires a Fleet Helm chart", step.Name)
			}
			if k.Target != nil && slices.Contains(k.Target.Facts, "bindingName") && (!chart || s.Repeatable == nil || !*s.Repeatable) {
				return fmt.Errorf("%s: bindingName requires a repeatable Helm step", step.Name)
			}
			if kustomize && s.Inputs != nil {
				for _, input := range s.Inputs.Values {
					if slices.Contains(k.Values, input.Name) && slices.Contains([]string{"list", "object", "addressRanges", "addressPools", "networkAttachments"}, input.Type) {
						return fmt.Errorf("%s: structured input %s needs Helm", step.Name, input.Name)
					}
				}
			}
		}
	}
	return nil
}

func checkPlaybook(r io.Reader) error {
	dec := yaml.NewDecoder(r)
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := checkTasks(&doc); err != nil {
			return err
		}
	}
}

func checkTasks(node *yaml.Node) error {
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 {
			name := child.Value
			if at := strings.LastIndexByte(name, '.'); at >= 0 {
				name = name[at+1:]
			}
			switch name {
			case "delegate_to", "local_action", "add_host":
				return fmt.Errorf("forbidden Ansible action %s", name)
			}
			if name == "action" && i+1 < len(node.Content) {
				value := node.Content[i+1]
				words := strings.Fields(value.Value)
				if len(words) > 0 && (words[0] == "add_host" || strings.HasSuffix(words[0], ".add_host")) {
					return errors.New("forbidden Ansible action add_host")
				}
			}
		}
		if err := checkTasks(child); err != nil {
			return err
		}
	}
	return nil
}
