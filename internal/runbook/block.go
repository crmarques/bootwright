package runbook

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/store/keyring"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// block is the first block of the start page while it is written: what sets the variables that the pages use.
type block struct {
	*book
	used     map[string]bool // the names of variables, those of a Secret without `_FILE`
	words    map[string]bool // in the commands of all pages: the names of functions and machines are among them
	programs []string
	lines    []string
}

var word = regexp.MustCompile(`[a-z0-9][a-z0-9.-]*`)

// block gives the first block of the start page, the programs that must be there, and the commands that give each Secret
// its value.
func (b *book) block(pages []*page, last *step) (text string, programs, give []string) {
	k := &block{book: b, used: map[string]bool{}, words: map[string]bool{}, programs: []string{"bootwright"}}
	steps := []*step{last}
	for _, p := range pages {
		k.programs, steps = append(k.programs, p.programs...), append(steps, p.steps...)
	}
	for _, s := range steps {
		for _, name := range slices.Concat(s.needs, s.inFiles, s.Makes) { // `keep` must know that a value is a secret
			k.used[b.secretOf(name)] = true
		}
		for _, one := range word.FindAllString(s.Run, -1) {
			k.words[one] = true
		}
		if strings.Contains(s.Run, "apply \"$") { // the function
			k.programs = append(k.programs, "kubectl", "jq")
		}
	}
	k.used["REPOSITORY"] = k.words["content"] || k.words["push"] // these functions read the input files
	machines, proxy := k.machines(), k.proxy()
	k.values()
	missing := k.secrets()
	k.say("How to reach the machines", machines...)
	k.say("The way out of this network", proxy...)
	slices.Sort(k.programs)
	k.programs = slices.Compact(k.programs)
	return fmt.Sprintf("source ./functions.sh\ncontext %s %s %s\n%s\n%s\n\nready\n", shell(b.Context), b.ID, b.Commit,
		wrapped(append([]string{"programs"}, k.programs...)...), strings.Join(k.lines, "\n")), k.programs, b.give(missing)
}

func (k *block) say(title string, lines ...string) {
	if len(lines) > 0 {
		slices.Sort(lines)
		k.lines = append(append(k.lines, "", "# "+title), lines...)
	}
}

// values sets the values of the input, together for each object.
func (k *block) values() {
	by := map[string][]string{}
	for _, v := range k.all {
		if k.used[v.name] && v.value != nil {
			line := "value " + v.name + " " + shell(yamltext.Text(v.value))
			if v.about != "" {
				line += "  # " + v.about
			}
			by[v.of] = append(by[v.of], line)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(by)) {
		title := id
		if id == "" {
			title = "This computer"
		}
		k.say(title, by[id]...)
	}
}

// secrets says where each secret comes from. It gives the parts that somebody must store before, by the name of the Secret.
func (k *block) secrets() map[string][]string {
	missing := map[string][]string{}
	var given, later []string
	for name, value := range k.hands.Values() {
		for part, text := range value.Parts {
			variable := bare(string(text))
			if !k.used[variable] {
				continue
			}
			if value.From != "" { // RUNBOOK-45
				line := "later " + variable + " " + shell(name)
				if len(value.Parts) > 1 {
					line += " " + part
				}
				later = append(later, line)
				continue
			}
			secret, kind := strings.TrimPrefix(name, keyring.Name("")), "secret"
			if value.Type == "tlsCertificate" && part == authority && !k.required[variable] {
				kind = "optional"
			} else {
				missing[secret] = append(missing[secret], part)
			}
			line := kind + " " + variable + " bootwright secret reveal --context \"$CONTEXT\" --name " + secret
			if len(value.Parts) > 1 {
				line += " --part " + part
			}
			given = append(given, line)
		}
	}
	k.say("Secrets. You can write the command of another vault here.", given...)
	k.say("Secrets that a page makes", later...)
	return missing
}

// give gives the commands that store the parts of each Secret, first those that the operator has.
func (b *book) give(missing map[string][]string) (commands []string) {
	generate := false
	var add func(name string, parts []string)
	done := map[string]bool{}
	add = func(name string, parts []string) {
		if done[name] {
			return
		}
		done[name] = true
		o := b.Model.Object("Secret", name)
		if o.Get("spec.generate") != nil {
			generate = true
			for _, r := range o.References { // the authority that signs it
				if r.Object.Kind.Name == "Secret" {
					add(r.Object.Name, nil)
				}
			}
			return
		}
		if parts == nil {
			value := b.hands.Value(keyring.Name(name))
			parts = slices.Sorted(maps.Keys(value.Parts))
		}
		command := "bootwright secret set --context \"$CONTEXT\" --yes --name " + name
		if kind := o.Text("spec.type"); kind != "token" && kind != "usernamePassword" { // the command asks for these
			slices.Sort(parts)
			for _, part := range parts {
				if part == "ssh-publickey" { // it comes from the private one
					continue
				}
				if len(parts) > 1 {
					command += " --part " + part
				}
				command += " --from-file " + name + "." + strings.TrimPrefix(part, ".")
			}
		}
		commands = append(commands, command)
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		add(name, missing[name])
	}
	if slices.Sort(commands); generate {
		commands = append(commands, "bootwright secret generate --context \"$CONTEXT\" --yes")
	}
	return commands
}

// machines says how `on` reaches each machine that a page names.
func (k *block) machines() (lines []string) {
	for _, o := range k.Model.Objects("Machine") {
		if !k.words[o.Name] {
			continue
		}
		h := k.hands.Host(o)
		if h.Local {
			lines = append(lines, "machine "+o.Name+" local")
			continue
		}
		key, hostKey := bare(string(h.Key.Value)), h.HostKey
		if hostKey != "" && !strings.HasPrefix(hostKey, "${") { // the input declares it
			shown, _ := yamltext.Lookup(k.specs[o.ID()], "access.ssh.hostKey")
			hostKey, _ = shown.(string)
		}
		if hostKey = bare(hostKey); key == "" || hostKey == "" { // no page logs in there
			continue
		}
		k.used[key], k.used[hostKey] = true, true
		k.programs = append(k.programs, "ssh")
		lines = append(lines, fmt.Sprintf("machine %s %s %d %s %s", o.Name, shell(h.User+"@"+h.Address), h.Port, key, hostKey))
	}
	return lines
}

// proxy is that of the controller, when it has one.
func (k *block) proxy() []string {
	for _, machine := range k.Model.Objects("Machine") {
		profile := k.Model.Object("EgressProfile", machine.Text("spec.egressProfileRef"))
		if profile == nil || machine.Get("spec.access.local") == nil {
			continue
		}
		o := k.Model.Object("Proxy", profile.Text("spec.proxyRef"))
		direct := slices.Clone(k.Direct)
		for _, server := range k.Model.Objects("GitServer") { // it runs in a cluster of this platform
			if address, err := url.Parse(server.Text("spec.url")); err == nil && server.Get("spec.managed") != false && !slices.Contains(direct, address.Hostname()) {
				direct = append(direct, address.Hostname())
			}
		}
		words := []string{"proxy", shell(o.Text("spec.httpProxy")), shell(o.Text("spec.httpsProxy")), shell(strings.Join(direct, ","))}
		login := k.hands.Value(keyring.Name(o.Text("spec.credentialsRef")))
		for _, part := range []string{"username", "password"} {
			if name := bare(string(login.Parts[part])); name != "" {
				words, k.used[name] = append(words, name), true
			}
		}
		return []string{strings.Join(words, " ")}
	}
	return nil
}

// secretOf gives the variable of a part of a Secret for the variable of its file. Another name stays.
func (n *names) secretOf(name string) string {
	if base, ok := strings.CutSuffix(name, "_FILE"); ok && n.all[base] != nil && n.all[base].file {
		return base
	}
	return name
}
