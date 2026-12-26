package runbook

import (
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store/keyring"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// work says what the pages of these kinds do. The flows below say it for the others.
var work = map[string]string{
	"StorageCluster": "Builds the storage cluster on its machines.",
	"StoragePool":    "Makes a pool of the storage cluster.",
	"FileSystem":     "Makes a file system of the storage cluster.",
	"ObjectGateway":  "Starts a gateway of the storage cluster. Programs store objects through it (S3).",
	"ObjectUser":     "Makes a user of the object storage, with the keys for it.",
	"Bucket":         "Makes a bucket of the object storage.",
}

// flow adds the instructions of the unit, in the order of its row in the table "Flows" of calls.md. What the core does
// itself there is an instruction too.
func (p *page) flow() {
	o := p.unit.Object
	switch o.Kind.Name {
	case "Machine":
		p.machine(o)
	case "KubernetesCluster":
		p.kubernetes(o)
	case "ArtifactServer":
		p.artifactServer(o)
	case "GitServer":
		p.gitServer(o)
	case "GitRepository":
		p.gitRepository(o)
	case "GitOpsEngine":
		p.engine(o)
	case "AddonBinding":
		p.addon()
	default:
		p.does = work[o.Kind.Name]
		p.own("create", nil)
		p.own("read", nil)
	}
}

// own asks the extension that serves the unit.
func (p *page) own(operation string, inputs in) in {
	return p.ask(p.unit.Object.Kind.ServedBy[0].Interface, p.unit.Object, operation, inputs)
}

func (p *page) machine(o *input.Object) {
	provider := func(operation string, inputs in) in { return p.ask("MachineProvider", o, operation, inputs) }
	system := func(operation string, inputs in) in { return p.ask("MachineOS", o, operation, inputs) }
	if o.Implementation("MachineProvider") == nil {
		p.does = "Checks the login to this machine. Others installed it."
		about := "Its host key proves that it is the right machine."
		if p.hands.Host(o).Local {
			about = "It is the computer on which you work."
		}
		p.do(step{Title: "Check the login", About: about,
			Run: fmt.Sprintf("user=$(on %s id --user)\n[ \"$user\" = 0 ] || stop 'This login does not become root.'", o.Name)})
		return
	}
	made := provider("create", p.hand.Spread())
	if o.Implementation("MachineOS") == nil {
		p.does = "Gets the machine ready. A cluster installs its operating system later."
		provider("read", nil)
		return
	}
	p.does = "Installs the operating system of the machine."
	f := p.files(p.Model.Object("MachineOS", o.Text("spec.os.install.osRef")))
	inputs := f.inputs()
	inputs["nativeID"], inputs["macAddresses"] = made["nativeID"], made["macAddresses"]
	media := f.publish(system("media", inputs))
	f.start(o, media)
	system("wait", f.report())
	provider("read", in{"until": "off"})
	provider("eject", nil)
	f.remove()
	provider("power", in{"state": "on"})
	system("create", in{"hostKey": p.output("hostKey")})
	provider("read", nil)
	system("read", in{"hostKey": p.output("hostKey")})
}

// output gives what an operation of this page gave.
func (p *page) output(name string) any { return p.hands.Record(p.unit.ID).Outputs[name] }

func (p *page) kubernetes(o *input.Object) {
	p.does = "Checks the login to the cluster. Others run it."
	if o.Built() {
		p.does = "Installs the cluster on its machines."
		f := p.files(o)
		inputs := f.inputs()
		inputs["members"] = p.hand.Addresses()
		media := f.publish(p.own("media", inputs))
		for _, m := range plan.Members(p.Model, o) {
			f.start(m, media)
		}
		inputs = f.report()
		inputs["members"], inputs["folder"] = p.hand.Addresses(), f.folder+"/wait"
		p.own("wait", inputs)
		for _, m := range plan.Members(p.Model, o) {
			p.ask("MachineProvider", m, "eject", nil)
		}
		f.remove()
		p.own("create", nil)
	}
	p.hand.Learn(o, p.own("read", nil))
	if o.Built() || len(p.Model.RunsOn(o)) == 0 {
		return
	}
	p.do(step{Title: "Check the rights of the login", About: "Later pages make objects of all kinds in this cluster, so it must be the login of an administrator.",
		Files: map[string]string{"rights.json": `{"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectAccessReview",
 "spec": {"resourceAttributes": {"verb": "*", "group": "*", "resource": "*"}}}
`},
		Run: "kubectl --kubeconfig " + p.kubeconfig(o) + ` create --filename "$FILES/rights.json" \
  --raw /apis/authorization.k8s.io/v1/selfsubjectaccessreviews > "$FILES/answer"
allowed=$(jq .status.allowed "$FILES/answer")
[ "$allowed" = true ] || stop 'This login does not have the rights of an administrator. Give a better one, as step 2 of README.md says.'`},
		"kubectl", "jq") // CLUSTERS-29
}

func (p *page) artifactServer(o *input.Object) {
	served := p.served(o) + "/served"
	host := o.Text("spec.machineRef")
	p.does = "Starts the server that gives the installers their files."
	p.do(step{Title: "Make the folder for the files", About: "The server later gives the files of this folder, and shows no list of them.",
		Run: fmt.Sprintf("on %s mkdir -p -- \"%s\"\non %[1]s chmod 0711 \"%[2]s\"", host, served)})
	p.own("create", in{"served": served})
	p.own("read", nil)
}

// served is the folder of an artifact server on the controller.
func (b *book) served(server *input.Object) string { return "${SERVICES}/" + server.Name }

// files is the place for the files of one install: a private folder of the person, and a part of an artifact server when
// the object names one.
type files struct {
	*page
	from, to int // the steps of the page that all its machines share
	folder   string
	server   *input.Object
	path     string // the variable of its random path
	url      string // of this path
	log      any
}

func (p *page) files(from *input.Object) *files {
	f := &files{page: p, from: len(p.steps), folder: "${WORK}/media/" + p.unit.Object.Kind.Name + "-" + p.unit.Object.Name}
	s := step{Title: "Make a private folder for the install files",
		About: "They can hold secrets. A later block of this page removes them: paste that one too when you give up.",
		Run:   fmt.Sprintf("rm -rf -- \"%s\"\nmkdir -p -- \"%[1]s/wait\"", f.folder)}
	if f.server = p.Model.Object("ArtifactServer", from.Text("spec.artifactServer.serverRef")); f.server != nil {
		outputs := p.hands.Record(f.server.ID()).Outputs
		urls, _ := outputs["urls"].(in)
		endpoint := from.Text("spec.artifactServer.endpointRef")
		for name := range urls {
			if endpoint == "" { // it is the only one
				endpoint = name
			}
		}
		f.path, f.log = p.prefix(p.unit.ID)+"_PATH", outputs["accessLog"]
		f.url = yamltext.Text(urls[endpoint]) + "/" + quoted(f.path)
		s.Makes, s.Run = []string{f.path}, f.withdraw()+s.Run+"\n"+f.path+"=$(openssl rand -hex 32)"
	}
	p.do(s, "openssl")
	return f
}

// start lets a machine start from its medium. From then on, each block that leads there stops (RUNBOOK-14): the installer
// runs, or it has ended, and a second start erases the machine.
func (f *files) start(machine *input.Object, media map[string]in) {
	own := len(f.steps)
	started, _ := f.ask("MachineProvider", machine, "start", in{"medium": media[machine.Name]})["started"].(string)
	name := bare(started)
	for _, s := range slices.Concat(f.steps[f.from:f.to], f.steps[own:]) {
		if !slices.Contains(s.Makes, name) {
			s.unless = append(s.unless, name)
			continue
		}
		if plan.Physical(machine) { // these pages can be old (SAFETY-12)
			s.Run = "# This stops when a context of Bootwright has this machine now.\n" +
				"bootwright runbook --context \"$CONTEXT\" --to \"$FILES/now\" > /dev/null\n\n" + strings.Trim(s.Run, "\n")
			s.needs = slices.Sorted(slices.Values(append(s.needs, "CONTEXT")))
		}
		return
	}
	f.fail(fail.New("calls.no-result", "`runbook` for `start`: no block makes the variable of the output `started`."))
}

// withdraw is the command that takes the files off the server.
func (f *files) withdraw() string {
	return wrapped("withdraw", f.server.Text("spec.machineRef"), quote(f.served(f.server)), f.path) + "\n"
}

// trust is the variable with the authority of the artifact server. Whoever fetches a file from it needs this part.
func (f *files) trust() string {
	value := string(f.hands.Value(keyring.Name(f.server.Text("spec.tls.secretRef"))).Parts[authority])
	f.required[strings.Trim(value, "${}")] = true
	return value
}

// inputs are what `media` gets.
func (f *files) inputs() in {
	inputs := in{"folder": f.folder, "baseURL": f.url, "trustBundle": ""}
	if f.server != nil {
		inputs["trustBundle"] = f.trust()
	}
	return inputs
}

// report is where `wait` finds what an installer tells.
func (f *files) report() in {
	if f.server == nil {
		return in{}
	}
	return in{"path": quoted(f.path), "accessLog": f.log}
}

// publish puts the files that `media` made on the server, and gives the input `medium` of `start` for each machine. A
// medium for a provider that takes a file stays where it is.
func (f *files) publish(made in) map[string]in {
	media, public := map[string]in{}, []string{}
	list, _ := made["media"].([]any)
	for _, one := range list {
		medium, _ := one.(in)
		machine := f.Model.Object("Machine", yamltext.Text(medium["machine"]))
		if machine == nil {
			continue
		}
		name := yamltext.Text(medium["file"])
		beside, _ := medium["files"].([]any)
		media[machine.Name] = in{"file": f.folder + "/" + name}
		if machine.Implementation("MachineProvider").MediaBy == "url" {
			beside = append(slices.Clone(beside), name)
			media[machine.Name] = in{"file": f.served(f.server) + "/served/" + quoted(f.path) + "/" + name, "url": f.url + "/" + name, "trustBundle": f.trust()}
		}
		for _, one := range beside {
			public = append(public, yamltext.Text(one))
		}
	}
	slices.Sort(public)
	if public = slices.Compact(public); len(public) > 0 {
		words := []string{"publish", f.server.Text("spec.machineRef"), quote(f.served(f.server)), quote(quoted(f.path)), quote(f.folder)}
		fetch := "cacert = \"" + pathOf(f.trust()) + "\"\nnoproxy = \"*\"\nrange = \"0-0\"\nfail\nfail-early\nsilent\nshow-error\n"
		for _, name := range public {
			words = append(words, shell(name))
			fetch += fmt.Sprintf("url = \"%s/%s\"\noutput = \"/dev/null\"\n", f.url, name)
		}
		f.do(step{Title: "Put the files on the artifact server",
			About: "Only who knows the random part of the address can fetch them. The last line proves that the server gives each one.",
			Files: map[string]string{"fetch": fetch}, Run: wrapped(words...) + "\ncurl --config \"$FILES/fetch\""}, "curl")
	}
	f.to = len(f.steps)
	return media
}

// remove takes the files away again (SERVICES-40).
func (f *files) remove() {
	s := step{Title: "Remove the install files", About: "Nobody needs them any more.", Run: "rm -rf -- \"" + f.folder + "\""}
	if f.server != nil {
		s.Run = f.withdraw() + s.Run
	}
	f.do(s)
}
